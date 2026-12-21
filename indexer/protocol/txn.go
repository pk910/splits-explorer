// Package protocol holds the handlers: the port of the Splits subgraph
// mappings. A handler turns one event log into changes of account files.
//
// This file is a frozen contract between the handlers and the engine (package
// indexer, which implements Txn). Change it only through the lead of the
// build. The plan calls the batch view "indexer.Txn" (here engine.Txn); the interface lives
// here, on the consumer's side, because the engine imports this package for
// Dispatch and Go does not allow the import to go both ways.
package protocol

import (
	"context"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// Txn is the view of the store that handlers work on while one batch is
// processed. Nothing a handler does through it is written before the batch
// commits (architecture.md 6.1).
//
// A Txn is used by one goroutine at a time: logs are dispatched in order.
type Txn interface {
	// Chain returns the fixed contracts and feature switches of the chain.
	Chain() chain.Contracts

	// Policy returns the event policy the handlers must follow (D14).
	Policy() account.EventPolicy

	// Account returns the batch's file of an address, loading its head on
	// first use. Within a batch the same address always gives the same
	// *account.File, so changes made by an earlier log are visible to later
	// ones. The engine commits the files; handlers never call File.Commit.
	//
	// File.Emit encodes the event when it is called. A handler must have
	// filled in an event completely (children, upstream copy) before it
	// emits it.
	Account(ctx context.Context, address []byte) (*account.File, error)

	// Tracked returns the kind of a followed contract: one from the
	// registry or one registered with Track earlier in this batch.
	Tracked(address []byte) (chain.Kind, bool)

	// Track registers a contract created by the log being handled, so that
	// it is followed from now on. accountType is the type recorded in the
	// contract registry; it is the unspecified value for contracts that
	// have no account type (oracles).
	Track(contract chain.NewContract, accountType spxpb.AccountType, createdBlock uint64) error

	// Token returns the metadata of a token. On a registry miss the engine
	// reads symbol() and decimals() at the latest block, tolerates reverts
	// (the fields then stay unset) and adds the token to the registry.
	Token(ctx context.Context, address []byte) (*spxpb.Token, error)

	// Tx returns the scratch space shared by the handlers of one
	// transaction. It replaces the subgraph's Transaction entity and is
	// dropped when the batch ends.
	Tx(hash []byte) *TxScratch

	// Call runs eth_call against the latest block. It returns
	// chain.ErrReverted if the call reverts.
	Call(ctx context.Context, to, data []byte) ([]byte, error)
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
