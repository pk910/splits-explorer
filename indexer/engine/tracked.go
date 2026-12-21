package engine

import (
	"bytes"
	"slices"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// KindOf returns the kind of followed contract that an account type stands
// for. ok is false for types that are not followed: users, and v1 splits,
// which live inside SplitMain and emit no logs of their own.
//
// The contract registry stores account types, the log fetcher asks for
// kinds; this function is the single place that connects the two. Oracles
// have a kind but no account type, so the registry cannot hold them.
func KindOf(accountType spxpb.AccountType) (kind chain.Kind, ok bool) {
	switch accountType {
	case spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
		spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1,
		spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2:
		return chain.KindSplitWalletV2, true
	case spxpb.AccountType_ACCOUNT_TYPE_VESTING:
		return chain.KindVestingModule, true
	case spxpb.AccountType_ACCOUNT_TYPE_WATERFALL:
		return chain.KindWaterfallModule, true
	case spxpb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT:
		return chain.KindLiquidSplit, true
	case spxpb.AccountType_ACCOUNT_TYPE_SWAPPER:
		return chain.KindSwapper, true
	case spxpb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET:
		return chain.KindPassThroughWallet, true
	default:
		return chain.KindUnknown, false
	}
}

// KindOfOracle returns the kind under which an oracle is followed. Unknown
// oracles emit nothing the indexer handles and are not followed.
func KindOfOracle(oracle spxpb.OracleType) (kind chain.Kind, ok bool) {
	switch oracle {
	case spxpb.OracleType_ORACLE_TYPE_UNISWAP_V3_TWAP:
		return chain.KindUniV3Oracle, true
	case spxpb.OracleType_ORACLE_TYPE_CHAINLINK:
		return chain.KindChainlinkOracle, true
	default:
		return chain.KindUnknown, false
	}
}

// oracleOfKind is the reverse of KindOfOracle.
func oracleOfKind(kind chain.Kind) spxpb.OracleType {
	switch kind {
	case chain.KindUniV3Oracle:
		return spxpb.OracleType_ORACLE_TYPE_UNISWAP_V3_TWAP
	case chain.KindChainlinkOracle:
		return spxpb.OracleType_ORACLE_TYPE_CHAINLINK
	default:
		return spxpb.OracleType_ORACLE_TYPE_UNSPECIFIED
	}
}

// Tracked is the set of followed contracts of a chain as the contract
// registry holds it at one point in time. It is immutable.
type Tracked struct {
	kinds  map[string]chain.Kind
	byKind map[chain.Kind][][]byte
}

var _ chain.Tracked = (*Tracked)(nil)

// NewTracked builds the set from a contract registry.
func NewTracked(reg *registry.Registry) *Tracked {
	tracked := &Tracked{
		kinds:  make(map[string]chain.Kind, reg.ContractCount()),
		byKind: make(map[chain.Kind][][]byte, 8),
	}

	reg.EachContract(func(contract *spxpb.Contract) {
		kind, ok := KindOf(contract.GetType())
		if !ok {
			kind, ok = KindOfOracle(contract.GetOracle())
		}

		if !ok {
			return
		}

		tracked.kinds[string(contract.GetAddress())] = kind
		tracked.byKind[kind] = append(tracked.byKind[kind], contract.GetAddress())
	})

	// The registry iterates in no particular order; the fetcher's queries
	// should not depend on it.
	for _, addresses := range tracked.byKind {
		slices.SortFunc(addresses, bytes.Compare)
	}

	return tracked
}

// Kind returns the kind of a followed contract.
func (t *Tracked) Kind(address []byte) (chain.Kind, bool) {
	kind, ok := t.kinds[string(address)]

	return kind, ok
}

// Addresses returns the addresses of all followed contracts of a kind, in
// ascending order. The slice must not be modified.
func (t *Tracked) Addresses(kind chain.Kind) [][]byte {
	return t.byKind[kind]
}

// Len returns the number of followed contracts.
func (t *Tracked) Len() int { return len(t.kinds) }
