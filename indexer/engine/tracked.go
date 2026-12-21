package engine

import (
	"github.com/pk910/splits-explorer/indexer/catalog"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// KindOf returns the kind of followed contract that an account type stands
// for. ok is false for types that are not followed: users, v1 splits, which
// live inside SplitMain and emit no logs of their own, and oracles, whose
// kind follows from their oracle kind (KindOfOracle).
//
// The catalog stores account types, the log fetcher asks for kinds; this
// function and KindOfOracle are the single place that connects the two.
func KindOf(accountType splitspb.AccountType) (kind chain.Kind, ok bool) {
	switch accountType {
	case splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1,
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2:
		return chain.KindSplitWalletV2, true
	case splitspb.AccountType_ACCOUNT_TYPE_VESTING:
		return chain.KindVestingModule, true
	case splitspb.AccountType_ACCOUNT_TYPE_WATERFALL:
		return chain.KindWaterfallModule, true
	case splitspb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT:
		return chain.KindLiquidSplit, true
	case splitspb.AccountType_ACCOUNT_TYPE_SWAPPER:
		return chain.KindSwapper, true
	case splitspb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET:
		return chain.KindPassThroughWallet, true
	default:
		return chain.KindUnknown, false
	}
}

// KindOfOracle returns the kind under which an oracle is followed. Oracles
// of an unknown kind emit nothing the indexer handles and are not followed.
func KindOfOracle(oracle splitspb.OracleKind) (kind chain.Kind, ok bool) {
	switch oracle {
	case splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP:
		return chain.KindUniV3Oracle, true
	case splitspb.OracleKind_ORACLE_KIND_CHAINLINK:
		return chain.KindChainlinkOracle, true
	default:
		return chain.KindUnknown, false
	}
}

// oracleOfKind is the reverse of KindOfOracle.
func oracleOfKind(kind chain.Kind) splitspb.OracleKind {
	switch kind {
	case chain.KindUniV3Oracle:
		return splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP
	case chain.KindChainlinkOracle:
		return splitspb.OracleKind_ORACLE_KIND_CHAINLINK
	default:
		return splitspb.OracleKind_ORACLE_KIND_UNSPECIFIED
	}
}

// kindOfContract returns the kind under which an entry of the catalog is
// followed.
func kindOfContract(contract *splitspb.Contract) (chain.Kind, bool) {
	if kind, ok := KindOf(contract.GetType()); ok {
		return kind, true
	}

	return KindOfOracle(contract.GetOracle())
}

// Tracked is the set of followed contracts of a chain as its catalog holds
// it at one point in time. It is immutable.
type Tracked struct {
	kinds  map[string]chain.Kind
	byKind map[chain.Kind][][]byte
}

var _ chain.Tracked = (*Tracked)(nil)

// NewTracked builds the set from a catalog.
func NewTracked(contracts *catalog.Catalog) *Tracked {
	all := contracts.Contracts()
	tracked := &Tracked{
		kinds:  make(map[string]chain.Kind, len(all)),
		byKind: make(map[chain.Kind][][]byte, 8),
	}

	// The catalog lists by address, so the addresses of each kind are in
	// ascending order and the fetcher's queries are the same on every run.
	for _, contract := range all {
		kind, ok := kindOfContract(contract)
		if !ok {
			continue
		}

		tracked.kinds[string(contract.GetAddress())] = kind
		tracked.byKind[kind] = append(tracked.byKind[kind], contract.GetAddress())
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
