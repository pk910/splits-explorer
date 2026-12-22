package chain

import (
	"context"
	"errors"
)

// The types in this file are what the chain access code (rpc, abi, log
// fetcher), the engine and the handlers (protocol) have in common.

// Log is one event log as the fetcher delivers it and the handlers see it.
type Log struct {
	// Address is the 20-byte address of the emitting contract.
	Address []byte
	// Topics are the log topics, 32 bytes each; Topics[0] is the event
	// signature hash.
	Topics [][]byte
	// Data is the non-indexed part of the event.
	Data []byte
	// Block is the number of the block the log is in.
	Block uint64
	// Timestamp is the Unix time of that block, in seconds.
	Timestamp uint64
	// TxHash is the 32-byte hash of the transaction.
	TxHash []byte
	// TxIndex is the position of the transaction in the block.
	TxIndex uint32
	// LogIndex is the position of the log in the block.
	LogIndex uint64
}

// Kind is the kind of a contract that is created at run time and followed
// from then on. There is one kind per template of the Splits subgraph
// (subgraph.template.yaml, section "templates").
type Kind uint8

// Contract kinds.
const (
	KindUnknown Kind = iota
	// KindSplitWalletV2 covers the wallets of Splits v2, v2.1 and v2.2.
	KindSplitWalletV2
	KindVestingModule
	KindWaterfallModule
	KindLiquidSplit
	KindUniV3Oracle
	KindChainlinkOracle
	KindSwapper
	KindPassThroughWallet
)

// String returns the subgraph template name of the kind.
func (k Kind) String() string {
	switch k {
	case KindSplitWalletV2:
		return "SplitWalletV2"
	case KindVestingModule:
		return "VestingModule"
	case KindWaterfallModule:
		return "WaterfallModule"
	case KindLiquidSplit:
		return "LiquidSplit"
	case KindUniV3Oracle:
		return "UniV3Oracle"
	case KindChainlinkOracle:
		return "ChainlinkOracle"
	case KindSwapper:
		return "Swapper"
	case KindPassThroughWallet:
		return "PassThroughWallet"
	default:
		return "Unknown"
	}
}

// Source names a contract with a fixed address: a data source of the Splits
// subgraph (subgraph.template.yaml, section "dataSources"). The values are
// the data source names.
type Source string

// Fixed contracts.
const (
	SourceSplitMain                Source = "SplitMain"
	SourceVestingModuleFactory     Source = "VestingModuleFactory"
	SourceWaterfallModuleFactory   Source = "WaterfallModuleFactory"
	SourceChaos                    Source = "Chaos"
	SourceLiquidSplitFactory       Source = "LiquidSplitFactory"
	SourceRecoup                   Source = "Recoup"
	SourceUniV3OracleFactory       Source = "UniV3OracleFactory"
	SourceChainlinkOracleFactory   Source = "ChainlinkOracleFactory"
	SourceSwapperFactory           Source = "SwapperFactory"
	SourcePassThroughWalletFactory Source = "PassThroughWalletFactory"
	SourceDiversifierFactory       Source = "DiversifierFactory"
	SourceSplitsWarehouse          Source = "SplitsWarehouse"
	SourcePullSplitFactory         Source = "PullSplitFactory"
	SourcePushSplitFactory         Source = "PushSplitFactory"
	SourcePullSplitFactoryV2o1     Source = "PullSplitFactoryV2o1"
	SourcePushSplitFactoryV2o1     Source = "PushSplitFactoryV2o1"
	SourcePullSplitFactoryV2o2     Source = "PullSplitFactoryV2o2"
	SourcePushSplitFactoryV2o2     Source = "PushSplitFactoryV2o2"
)

// Feature is a switch of the subgraph's per-network configuration.
type Feature string

// Features.
const (
	// FeatureEthereum marks mainnet-style SplitMain, whose CreateSplit and
	// UpdateSplit events carry no recipients.
	FeatureEthereum   Feature = "ethereum"
	FeatureSwapper    Feature = "swapper"
	FeatureSplitsV2   Feature = "splits-v2"
	FeatureSplitsV2o1 Feature = "splits-v2-1"
	FeatureSplitsV2o2 Feature = "splits-v2-2"
)

// Contracts is what handlers and the fetcher need to know about the fixed
// contracts of one chain. The per-chain configuration implements it.
type Contracts interface {
	// ChainID returns the EIP-155 chain id.
	ChainID() uint64
	// Source tells which fixed contract an address is.
	Source(address []byte) (Source, bool)
	// Address returns the address of a fixed contract and the block it was
	// deployed in, if the chain has it.
	Address(source Source) (address []byte, startBlock uint64, ok bool)
	// Feature reports whether a feature is on for the chain.
	Feature(feature Feature) bool
}

// Tracked answers which run-time created contracts are followed.
type Tracked interface {
	// Kind returns the kind of a followed contract.
	Kind(address []byte) (Kind, bool)
	// Addresses returns the addresses of all followed contracts of a kind.
	Addresses(kind Kind) [][]byte
}

// NewContract is a contract that a log creates.
type NewContract struct {
	Address []byte
	Kind    Kind
}

// Discoverer tells which contracts a log of a fixed contract creates. The
// fetcher uses it to follow contracts that are created and used within the
// same block range: it fetches the factories first and then everything
// else, the new contracts included.
type Discoverer interface {
	Discover(log *Log) ([]NewContract, error)
}

// LogFetcher returns the logs the handlers need.
type LogFetcher interface {
	// Fetch returns all relevant logs of the blocks from..reached
	// (inclusive), ordered by (block, log index), with block timestamps
	// set. reached is to, or an earlier block if the logs up to it are
	// limit or more already: a range that holds far more logs than its
	// caller can take at once is not fetched whole. A limit of zero is
	// none. tracked holds the followed contracts as of block from-1;
	// contracts created inside the range are found through the Discoverer
	// the fetcher was built with.
	//
	// What was fetched stays with the fetcher: a call that starts inside
	// the blocks of the last one does not ask for them again.
	Fetch(ctx context.Context, from, to uint64, limit int, tracked Tracked) (logs []Log, reached uint64, err error)
}

// HeadReader tells how far a chain can be indexed.
type HeadReader interface {
	// FinalizedBlock returns the newest block that will not be reorganised:
	// the "finalized" block, or the head minus a confirmation depth on
	// chains without that tag.
	FinalizedBlock(ctx context.Context) (uint64, error)
}

// ErrReverted is returned by Caller.Call when the contract call reverts or
// the address has no code that answers.
var ErrReverted = errors.New("chain: call reverted")

// Caller performs contract reads at the latest block.
type Caller interface {
	// Call runs eth_call against the latest block and returns the raw
	// return data, or ErrReverted.
	Call(ctx context.Context, to, data []byte) ([]byte, error)
}
