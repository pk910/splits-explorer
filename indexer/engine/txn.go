package engine

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"

	"github.com/sirupsen/logrus"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/copies"
	"github.com/pk910/splits-explorer/indexer/feed"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/protocol"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// TxnParams is what a batch view works on.
type TxnParams struct {
	// Store is where account heads are read from. A Txn never writes to it.
	Store store.Store
	// Contracts describes the chain.
	Contracts chain.Contracts
	// Caller performs the contract reads.
	Caller chain.Caller
	// Receipts returns the logs of a transaction. It may be nil; the
	// handlers that need it then fail.
	Receipts chain.ReceiptReader
	// Inputs returns sender, target and input of a transaction. It
	// may be nil; the handlers that need it then fail.
	Inputs chain.TransactionReader
	// Registry is the chain's registry as loaded from the store. The Txn
	// adds new contracts and tokens to it; whoever owns it must reload it
	// when the batch is over and Txn.RegistryChanged reports true, whether
	// the batch was committed or given up.
	Registry *registry.Registry
	// Tracked is the set of followed contracts built from Registry. If nil
	// it is built here.
	Tracked chain.Tracked
	// Limits are the size thresholds of account objects.
	Limits account.Limits
	// Policy is the event policy handed to the handlers.
	Policy account.EventPolicy
}

// Txn is the batch view: what handlers see of the store while the logs of
// one batch are processed. Everything a handler changes
// stays in memory until Batch turns it into the mutations of a journal batch.
//
// A Txn is used by one goroutine and for one batch.
type Txn struct {
	// feedEntries are the activity feed entries of this batch.
	feedEntries []*spxpb.FeedEntry

	log    logrus.FieldLogger
	params TxnParams

	files map[string]*account.File
	// added holds the contracts registered with Track in this batch.
	added   map[string]chain.Kind
	scratch map[string]*protocol.TxScratch

	registryChanged bool
	finished        bool
	// written is the number of account files the batch changed.
	written int
}

var (
	_ protocol.Txn                    = (*Txn)(nil)
	_ protocol.TransactionLogReader   = (*Txn)(nil)
	_ protocol.TransactionInputReader = (*Txn)(nil)
	_ copies.Files                    = (*Txn)(nil)
)

var errTxnFinished = errors.New("engine: batch view used after Batch")

// NewTxn starts the view of one batch.
func NewTxn(log logrus.FieldLogger, params TxnParams) *Txn {
	if params.Tracked == nil {
		params.Tracked = NewTracked(params.Registry)
	}

	return &Txn{
		log:     log,
		params:  params,
		files:   make(map[string]*account.File, 64),
		added:   make(map[string]chain.Kind, 4),
		scratch: make(map[string]*protocol.TxScratch, 16),
	}
}

func checkAddress(address []byte) error {
	if len(address) != spx.AddressSize {
		return fmt.Errorf("engine: address of %d bytes (0x%x)", len(address), address)
	}

	return nil
}

// Chain returns the fixed contracts and feature switches of the chain.
func (t *Txn) Chain() chain.Contracts { return t.params.Contracts }

// Policy returns the event policy the handlers must follow.
func (t *Txn) Policy() account.EventPolicy { return t.params.Policy }

// Account returns the batch's file of an address, loading its head on first
// use.
func (t *Txn) Account(ctx context.Context, address []byte) (*account.File, error) {
	if t.finished {
		return nil, errTxnFinished
	}

	if file, ok := t.files[string(address)]; ok {
		return file, nil
	}

	if err := checkAddress(address); err != nil {
		return nil, err
	}

	file, err := account.Load(ctx, t.params.Store, t.params.Limits,
		t.params.Contracts.ChainID(), address)
	if err != nil {
		return nil, err
	}

	t.files[string(address)] = file

	return file, nil
}

// Loaded returns the account files the batch has loaded so far.
func (t *Txn) Loaded() []*account.File {
	out := make([]*account.File, 0, len(t.files))
	for _, file := range t.files {
		out = append(out, file)
	}

	return out
}

// Contracts returns the address of every contract account in the registry,
// those tracked in this batch included.
func (t *Txn) Contracts() [][]byte {
	out := make([][]byte, 0, t.params.Registry.ContractCount())

	t.params.Registry.EachContract(func(contract *spxpb.Contract) {
		if contract.GetType() != spxpb.AccountType_ACCOUNT_TYPE_UNSPECIFIED {
			out = append(out, contract.GetAddress())
		}
	})

	return out
}

// Tracked returns the kind of a followed contract: one from the registry or
// one registered with Track earlier in this batch.
func (t *Txn) Tracked(address []byte) (chain.Kind, bool) {
	if kind, ok := t.added[string(address)]; ok {
		return kind, true
	}

	return t.params.Tracked.Kind(address)
}

// Track registers a contract created by the log being handled.
//
// The contract registry records an account type per contract, or for a
// contract without one (the oracles) its oracle type. A contract that has
// neither is followed until the end of this batch only.
func (t *Txn) Track(contract chain.NewContract, accountType spxpb.AccountType, createdBlock uint64) error {
	if t.finished {
		return errTxnFinished
	}

	if err := checkAddress(contract.Address); err != nil {
		return err
	}

	if accountType == spxpb.AccountType_ACCOUNT_TYPE_USER {
		return fmt.Errorf("engine: track 0x%x: a user is not a contract", contract.Address)
	}

	if contract.Kind != chain.KindUnknown {
		t.added[string(contract.Address)] = contract.Kind
	}

	oracle := spxpb.OracleType_ORACLE_TYPE_UNSPECIFIED
	if accountType == spxpb.AccountType_ACCOUNT_TYPE_UNSPECIFIED {
		if oracle = oracleOfKind(contract.Kind); oracle == spxpb.OracleType_ORACLE_TYPE_UNSPECIFIED {
			return nil
		}
	}

	known, ok := t.params.Registry.Contract(contract.Address)
	if ok && known.GetType() == accountType && known.GetOracle() == oracle {
		return nil
	}

	err := t.params.Registry.AddContract(&spxpb.Contract{
		Address:      slices.Clone(contract.Address),
		Type:         accountType,
		CreatedBlock: createdBlock,
		Oracle:       oracle,
	})
	if err != nil {
		return err
	}

	t.registryChanged = true

	return nil
}

// Token returns the metadata of a token. On a registry miss it reads
// symbol() and decimals() and adds the token to the registry.
//
// This is saveToken of the subgraph's helpers.ts: a token is created once
// and never updated; a call that reverts leaves its field unset and the
// token is stored all the same. The subgraph read at the block of the event,
// this reads at the latest block. A failing RPC call is an error and stores
// nothing, so that the batch is retried.
func (t *Txn) Token(ctx context.Context, address []byte) (*spxpb.Token, error) {
	if t.finished {
		return nil, errTxnFinished
	}

	if token, ok := t.params.Registry.Token(address); ok {
		return token, nil
	}

	if err := checkAddress(address); err != nil {
		return nil, err
	}

	token := &spxpb.Token{Address: slices.Clone(address)}

	symbol, ok, err := erc20Symbol(ctx, t.params.Caller, address)
	if err != nil {
		return nil, fmt.Errorf("engine: symbol() of token 0x%x: %w", address, err)
	}

	if ok {
		token.Symbol = &symbol
	} else {
		t.log.WithField("token", "0x"+hex.EncodeToString(address)).Warn("symbol() reverted")
	}

	decimals, ok, err := erc20Decimals(ctx, t.params.Caller, address)
	if err != nil {
		return nil, fmt.Errorf("engine: decimals() of token 0x%x: %w", address, err)
	}

	if ok {
		token.Decimals = &decimals
	} else {
		t.log.WithField("token", "0x"+hex.EncodeToString(address)).Warn("decimals() reverted")
	}

	if err := t.params.Registry.AddToken(token); err != nil {
		return nil, err
	}

	t.registryChanged = true

	return token, nil
}

// Tx returns the scratch space shared by the handlers of one transaction.
func (t *Txn) Tx(hash []byte) *protocol.TxScratch {
	scratch, ok := t.scratch[string(hash)]
	if !ok {
		scratch = &protocol.TxScratch{}
		t.scratch[string(hash)] = scratch
	}

	return scratch
}

// Call runs eth_call against the latest block.
func (t *Txn) Call(ctx context.Context, to, data []byte) ([]byte, error) {
	return t.params.Caller.Call(ctx, to, data)
}

// TransactionLogs returns all logs of a transaction's receipt. It makes the
// Txn a protocol.TransactionLogReader.
func (t *Txn) TransactionLogs(ctx context.Context, txHash []byte) ([]chain.Log, error) {
	if t.params.Receipts == nil {
		return nil, protocol.ErrNoTransactionLogs
	}

	return t.params.Receipts.TransactionLogs(ctx, txHash)
}

// TransactionInput returns sender, target and input of a transaction. It
// makes the Txn a protocol.TransactionInputReader.
func (t *Txn) TransactionInput(ctx context.Context, txHash []byte) (*chain.Transaction, error) {
	if t.params.Inputs == nil {
		return nil, protocol.ErrNoTransactionInput
	}

	return t.params.Inputs.Transaction(ctx, txHash)
}

// collectFeed notes the feed entries of the events a contract account emitted
// in this batch.
func (t *Txn) collectFeed(address []byte, file *account.File) error {
	accountType := file.State().Type()
	if !feed.Listed(accountType) {
		return nil
	}

	for _, encoded := range file.PendingEvents() {
		event := &spxpb.Event{}
		if err := proto.Unmarshal(encoded, event); err != nil {
			return fmt.Errorf("engine: account 0x%x: event: %w", address, err)
		}

		if entry := feed.EntryOf(address, accountType, event); entry != nil {
			t.feedEntries = append(t.feedEntries, entry)
		}
	}

	return nil
}

// FeedEntries returns the entries this batch adds to the chain's activity
// feed, in feed order. It is valid after Batch.
func (t *Txn) FeedEntries() []*spxpb.FeedEntry {
	feed.Sort(t.feedEntries)

	return t.feedEntries
}

// Accounts returns the number of account files the batch loaded and, after
// Batch, the number of them it changed.
func (t *Txn) Accounts() (loaded, written int) { return len(t.files), t.written }

// RegistryChanged reports whether the batch added contracts or tokens to the
// registry it was given.
func (t *Txn) RegistryChanged() bool { return t.registryChanged }

// Batch ends the view and returns its changes as a journal batch: the
// mutations of every changed account, in the order of their addresses, then
// those of the registry. The result has no mutations if nothing changed.
//
// Before the files are committed, the copies that other accounts carry of
// what the batch changed are brought up to date (copies.Finish); that loads
// the files of the related addresses.
//
// The view cannot be used afterwards.
func (t *Txn) Batch(ctx context.Context, number, fromBlock, toBlock uint64) (*journal.Batch, error) {
	if t.finished {
		return nil, errTxnFinished
	}

	if err := copies.Finish(ctx, t); err != nil {
		return nil, fmt.Errorf("engine: %w", err)
	}

	t.finished = true

	batch := &journal.Batch{
		ChainID:   t.params.Contracts.ChainID(),
		Number:    number,
		FromBlock: fromBlock,
		ToBlock:   toBlock,
		Mutations: make([]journal.Mutation, 0, len(t.files)+2),
	}

	// Map order is random; the journal must not be.
	addresses := make([]string, 0, len(t.files))

	for address, file := range t.files {
		if file.Dirty() {
			addresses = append(addresses, address)
		}
	}

	slices.Sort(addresses)
	t.written = len(addresses)

	for _, address := range addresses {
		if err := t.collectFeed([]byte(address), t.files[address]); err != nil {
			return nil, err
		}

		result, err := t.files[address].Commit(number)
		if err != nil {
			return nil, fmt.Errorf("engine: account 0x%x: %w", address, err)
		}

		batch.Mutations = append(batch.Mutations, result.Mutations...)

		if result.OverHardCap || result.Tombstones > 0 {
			t.log.WithFields(logrus.Fields{
				"account":    "0x" + hex.EncodeToString([]byte(address)),
				"head_bytes": result.HeadBytes,
				"over_cap":   result.OverHardCap,
				"tombstones": result.Tombstones,
			}).Warn("account head needs attention")
		}
	}

	if t.registryChanged {
		mutations, err := t.params.Registry.Commit(number)
		if err != nil {
			return nil, fmt.Errorf("engine: registry: %w", err)
		}

		batch.Mutations = append(batch.Mutations, mutations...)
	}

	return batch, nil
}
