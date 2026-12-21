// Package protocol holds the handlers: the port of the Splits subgraph
// mappings. A handler turns one event log into changes of the files of the
// addresses the event involves.
//
// This file is what the handlers and the engine (which implements Txn) have
// in common. The interface lives here, on the consumer's side, because the
// engine imports this package for Dispatch and Go does not allow the import
// to go both ways.
package protocol

import (
	"context"
	"sort"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// Txn is the view of the store that handlers work on while one batch is
// processed. Nothing a handler does through it is written before the batch
// commits.
//
// A Txn is used by one goroutine at a time: logs are dispatched in order.
type Txn interface {
	// Chain returns the fixed contracts and feature switches of the chain.
	Chain() chain.Contracts

	// Account returns the batch's account of an address, loading its head on
	// first use. Within a batch the same address always gives the same
	// *ledger.Account, so changes made by an earlier log are visible to
	// later ones. The engine writes the files; handlers never call
	// Account.Files.
	Account(ctx context.Context, address []byte) (*ledger.Account, error)

	// Tracked returns the kind of a followed contract: one from the catalog
	// or one registered with Track earlier in this batch.
	Tracked(address []byte) (chain.Kind, bool)

	// Track registers a contract created by the log being handled, so that
	// it is followed from now on. accountType is the type the catalog
	// records, the oracle type for oracles (their kind says which oracle).
	// A contract of the unknown kind is catalogued and not followed.
	Track(contract chain.NewContract, accountType splitspb.AccountType, createdBlock uint64) error

	// Token returns symbol and decimals of a token. For a token it does not
	// know the engine reads symbol() and decimals() at the latest block,
	// tolerates reverts (the fields then stay unset) and remembers the
	// token.
	Token(ctx context.Context, address []byte) (*splitspb.Token, error)

	// Tx returns the scratch space shared by the handlers of one
	// transaction. It replaces the subgraph's Transaction entity and is
	// dropped when the batch ends.
	Tx(hash []byte) *TxScratch

	// Call runs eth_call against the latest block. It returns
	// chain.ErrReverted if the call reverts.
	Call(ctx context.Context, to, data []byte) ([]byte, error)

	// Batch returns what the handlers remember about the batch. The engine
	// creates it with NewBatch when the batch begins and returns the same
	// one until the batch ends.
	Batch() *Batch
}

// TxScratch is per-transaction memory for handlers. The keys are the
// handlers' own.
type TxScratch struct {
	Values map[string]any
}

// Get returns a value stored under key.
func (s *TxScratch) Get(key string) (any, bool) {
	value, ok := s.Values[key]

	return value, ok
}

// Set stores a value under key.
func (s *TxScratch) Set(key string, value any) {
	if s.Values == nil {
		s.Values = make(map[string]any, 4)
	}

	s.Values[key] = value
}

// Handler processes one log.
type Handler func(ctx context.Context, txn Txn, log *chain.Log) error

// FeedLine is a line the batch appended to the log of an account.
type FeedLine struct {
	Account *ledger.Account
	Line    *splitspb.Line
}

// Batch is what the handlers remember from log to log of one batch: the
// roles each changed contract gave when the batch first touched it, the
// changes of roles since, the accounts they used and the lines they wrote.
// Finish works it off when all logs are handled.
type Batch struct {
	// accounts are the accounts the handlers asked for, by address.
	accounts map[string]*ledger.Account
	// contracts holds the roles of every contract whose settings, members
	// or account part a handler changed, as they stand after the last log.
	contracts map[string]*contractRoles
	// changes are the changes of roles in the order the logs made them.
	changes []roleChange
	lines   []FeedLine
}

// NewBatch returns the memory of a batch that begins.
func NewBatch() *Batch {
	return &Batch{
		accounts:  make(map[string]*ledger.Account, 64),
		contracts: make(map[string]*contractRoles, 8),
	}
}

// feedListed reports whether the lines in the log of an account of a type
// appear in the chain's feed: contracts do, users and oracles do not.
func feedListed(accountType splitspb.AccountType) bool {
	switch accountType {
	case splitspb.AccountType_ACCOUNT_TYPE_SPLIT,
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1,
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2,
		splitspb.AccountType_ACCOUNT_TYPE_VESTING,
		splitspb.AccountType_ACCOUNT_TYPE_WATERFALL,
		splitspb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT,
		splitspb.AccountType_ACCOUNT_TYPE_SWAPPER,
		splitspb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET:
		return true
	default:
		return false
	}
}

// FeedLines returns the lines the batch appended to the logs of contracts,
// in the order of ledger.FeedLess: what the chain's feed takes in. Whether
// an address is a contract is asked when the batch is over.
func (b *Batch) FeedLines() []FeedLine {
	out := make([]FeedLine, 0, len(b.lines))

	for _, line := range b.lines {
		if feedListed(line.Account.Type()) {
			out = append(out, line)
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		return ledger.FeedLess(
			&splitspb.FeedLine{Contract: out[i].Account.Address(), Line: out[i].Line},
			&splitspb.FeedLine{Contract: out[j].Account.Address(), Line: out[j].Line},
		)
	})

	return out
}
