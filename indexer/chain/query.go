package chain

import (
	"errors"
	"fmt"

	"github.com/pk910/splits-explorer/indexer/abi"
)

// QueryMode says how a query finds its logs.
type QueryMode uint8

// Query modes.
const (
	// QueryByAddress asks for the logs of a list of addresses, in groups.
	QueryByAddress QueryMode = iota + 1
	// QueryBySignature asks for logs by their first topic from any address
	// and keeps those of the followed contracts. Where a node takes no log
	// query without an address, or the answer stays too large down to a
	// narrow block range, the followed contracts are asked for by address
	// with the same topics.
	QueryBySignature
)

// Query is one line of the fetcher's plan: which logs to ask for and how.
// The query plan is data, so a kind of contract or an event can be added without
// touching the fetcher.
type Query struct {
	// Name appears in log lines and errors.
	Name string
	// Pass is 1 for logs that may create contracts and 2 for the logs of
	// created contracts. Pass 1 runs first; its logs go to the Discoverer,
	// and what it finds is followed by pass 2 of the same range.
	Pass int
	Mode QueryMode
	// Sources are fixed contracts whose logs are wanted (by address only).
	// A contract is left out of ranges that end before its start block.
	Sources []Source
	// Since, if set, names a fixed contract whose start block is also the
	// start of this query: it is skipped in ranges that end earlier and on
	// chains without that contract.
	Since Source
	// Kinds are the kinds of followed contracts whose logs are wanted.
	//
	// By address: the addresses of these kinds are asked for.
	// By signature: a log is kept if its address is a followed contract of
	// one of these kinds. With no kinds at all, every log is kept: that is
	// a query for an event of any contract.
	Kinds []Kind
	// Events are the event signatures whose topics are asked for
	// ("SplitUpdated((address[],uint256[],uint256,uint16))"). By signature
	// they are required; by address they are optional and empty means all
	// logs of the addresses.
	Events []string
}

func (q *Query) validate() error {
	if q.Name == "" {
		return errors.New("chain: query without a name")
	}

	if q.Pass != 1 && q.Pass != 2 {
		return fmt.Errorf("chain: query %s: pass must be 1 or 2", q.Name)
	}

	switch q.Mode {
	case QueryByAddress:
		if len(q.Sources) == 0 && len(q.Kinds) == 0 {
			return fmt.Errorf("chain: query %s: no addresses to ask for", q.Name)
		}
	case QueryBySignature:
		if len(q.Events) == 0 {
			return fmt.Errorf("chain: query %s: a query by signature needs events", q.Name)
		}

		if len(q.Sources) != 0 {
			return fmt.Errorf("chain: query %s: fixed contracts are asked for by address", q.Name)
		}
	default:
		return fmt.Errorf("chain: query %s: unknown mode", q.Name)
	}

	return nil
}

// topics returns the first-topic alternatives of the query's events.
func (q *Query) topics() [][]byte {
	if len(q.Events) == 0 {
		return nil
	}

	topics := make([][]byte, 0, len(q.Events))
	for _, signature := range q.Events {
		topics = append(topics, abi.Keccak256([]byte(signature)))
	}

	return topics
}

// FollowedContractEvents are the events the handlers know of the created
// contracts that are asked for by signature: v2 split wallets, vesting and
// waterfall modules, swappers, pass-through wallets and oracles. Several of
// them (OwnershipTransferred, SetPaused, ExecCalls) are emitted by many
// other contracts too; what does not come from a followed contract is
// dropped.
//
// Liquid splits are not in this list: their events are the transfers of
// ERC-721 and ERC-1155 tokens, which every token contract emits.
var FollowedContractEvents = []string{
	// v2 split wallets
	"SplitDistributed(address,address,uint256)",
	"SplitUpdated((address[],uint256[],uint256,uint16))",
	// wallets, swappers, pass-through wallets, oracles
	"ExecCalls((address,uint256,bytes)[])",
	"OwnershipTransferred(address,address)",
	"SetPaused(bool)",
	// vesting modules
	"CreateVestingStream(uint256,address,uint256)",
	"ReleaseFromVestingStream(uint256,uint256)",
	// waterfall modules
	"WaterfallFunds(address[],uint256[],uint256)",
	"RecoverNonWaterfallFunds(address,address,uint256)",
	// swappers
	"SetBeneficiary(address)",
	"SetTokenToBeneficiary(address)",
	"SetOracle(address)",
	"SetDefaultScaledOfferFactor(uint32)",
	"SetPairScaledOfferFactors(((address,address),uint32)[])",
	"Flash(address,address,((address,address),uint128,bytes)[],address,uint256[],uint256)",
	// pass-through wallets
	"SetPassThrough(address)",
	"PassThrough(address,address[],uint256[])",
	// oracles
	"SetDefaultPeriod(uint32)",
	"SetPairDetails(((address,address),(address,uint32))[])",
	"SetPairDetails(((address,address),(bytes,bool))[])",
}

// DefaultQueries is the default query plan. It covers every data source and
// template of the Splits subgraph manifest:
//
//   - pass 1: every fixed contract of the chain, by address, and
//     CreateLiquidSplit from any contract (the manifest's data source
//     LiquidSplit has no address and starts with the liquid split factory);
//   - pass 2: liquid splits by address, and the events of every other kind
//     of created contract by signature. That is one query per block range
//     however many contracts are followed; by address it is one for every
//     500 of them.
func DefaultQueries(contracts interface{ Sources() []Source }) []Query {
	return []Query{
		{
			Name:    "fixed contracts",
			Pass:    1,
			Mode:    QueryByAddress,
			Sources: contracts.Sources(),
		},
		{
			Name:   "liquid splits of any creator",
			Pass:   1,
			Mode:   QueryBySignature,
			Events: []string{"CreateLiquidSplit(address)"},
			Since:  SourceLiquidSplitFactory,
		},
		{
			Name:  "liquid splits",
			Pass:  2,
			Mode:  QueryByAddress,
			Kinds: []Kind{KindLiquidSplit},
		},
		{
			Name: "created contracts",
			Pass: 2,
			Mode: QueryBySignature,
			Kinds: []Kind{
				KindSplitWalletV2, KindVestingModule, KindWaterfallModule, KindSwapper,
				KindPassThroughWallet, KindUniV3Oracle, KindChainlinkOracle,
			},
			Events: FollowedContractEvents,
		},
	}
}
