package engine

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"

	"github.com/sirupsen/logrus"

	"github.com/pk910/splits-explorer/indexer/catalog"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// addressSize is the length of an address in bytes.
const addressSize = 20

// TxnParams is what a batch view works on.
type TxnParams struct {
	// Reader is where the files of accounts are read from. A Txn never
	// writes.
	Reader ledger.Reader
	// Contracts describes the chain.
	Contracts chain.Contracts
	// Caller performs the contract reads.
	Caller chain.Caller
	// Receipts returns the logs of a transaction. It may be nil; the
	// handlers that need it then fail.
	Receipts chain.ReceiptReader
	// Inputs returns sender, target and input of a transaction. It may be
	// nil; the handlers that need it then fail.
	Inputs chain.TransactionReader
	// Catalog is the chain's catalog as loaded from the store. The Txn adds
	// new contracts and tokens to it; whoever owns it must load it again
	// when the batch is given up.
	Catalog *catalog.Catalog
	// Tracked is the set of followed contracts built from Catalog. If nil
	// it is built here.
	Tracked chain.Tracked
	// Batch is the number the batch gets; the packs of its details are
	// named after it.
	Batch uint64
}

// Txn is the batch view: what handlers see of the store while the logs of
// one batch are processed. Everything a handler changes stays in memory
// until Files turns it into the files of the batch.
//
// A Txn is used by one goroutine and for one batch.
type Txn struct {
	log    logrus.FieldLogger
	params TxnParams

	accounts map[string]*ledger.Account
	// added holds the contracts that Track made followed in this batch.
	added map[string]chain.Kind

	finished bool
	// rereads is the number of known tokens the batch read again.
	rereads int
	// written is the number of accounts the batch changed.
	written int
}

// Errors of the batch view.
var (
	// ErrNoTransactionLogs: the chain was set up without a reader of
	// receipts.
	ErrNoTransactionLogs = errors.New("engine: the chain cannot read transaction logs")
	// ErrNoTransactionInput: the chain was set up without a reader of
	// transactions.
	ErrNoTransactionInput = errors.New("engine: the chain cannot read transaction inputs")

	errTxnFinished = errors.New("engine: batch view used after Files")
)

// NewTxn starts the view of one batch.
func NewTxn(log logrus.FieldLogger, params TxnParams) *Txn {
	if params.Tracked == nil {
		params.Tracked = NewTracked(params.Catalog)
	}

	return &Txn{
		log:      log,
		params:   params,
		accounts: make(map[string]*ledger.Account, 64),
		added:    make(map[string]chain.Kind, 4),
	}
}

func checkAddress(address []byte) error {
	if len(address) != addressSize {
		return fmt.Errorf("engine: address of %d bytes (0x%x)", len(address), address)
	}

	return nil
}

// Chain returns the fixed contracts and feature switches of the chain.
func (t *Txn) Chain() chain.Contracts { return t.params.Contracts }

// Account returns the batch's account of an address, loading its head on
// first use. Within a batch the same address always gives the same account,
// so changes made for an earlier log are visible to later ones.
func (t *Txn) Account(ctx context.Context, address []byte) (*ledger.Account, error) {
	if t.finished {
		return nil, errTxnFinished
	}

	if account, ok := t.accounts[string(address)]; ok {
		return account, nil
	}

	if err := checkAddress(address); err != nil {
		return nil, err
	}

	account, err := ledger.Load(ctx, t.params.Reader, t.params.Contracts.ChainID(), address)
	if err != nil {
		return nil, err
	}

	t.accounts[string(address)] = account

	return account, nil
}

// Tracked returns the kind of a followed contract: one from the catalog or
// one that Track made followed earlier in this batch.
func (t *Txn) Tracked(address []byte) (chain.Kind, bool) {
	if kind, ok := t.added[string(address)]; ok {
		return kind, true
	}

	return t.params.Tracked.Kind(address)
}

// Track records a contract created by the log being handled in the catalog.
//
// contract.Kind is the kind under which its logs are followed from now on,
// or chain.KindUnknown for a contract that is catalogued but not followed.
// accountType is the type the catalog records; for an oracle it is the
// oracle type, and the oracle kind of the entry follows from contract.Kind.
func (t *Txn) Track(contract chain.NewContract, accountType splitspb.AccountType, createdBlock uint64) error {
	if t.finished {
		return errTxnFinished
	}

	if err := checkAddress(contract.Address); err != nil {
		return err
	}

	if accountType == splitspb.AccountType_ACCOUNT_TYPE_USER {
		return fmt.Errorf("engine: track 0x%x: a user is not a contract", contract.Address)
	}

	entry := &splitspb.Contract{
		Address:      slices.Clone(contract.Address),
		Type:         accountType,
		CreatedBlock: createdBlock,
	}

	if accountType == splitspb.AccountType_ACCOUNT_TYPE_ORACLE ||
		accountType == splitspb.AccountType_ACCOUNT_TYPE_UNSPECIFIED {
		entry.Oracle = oracleOfKind(contract.Kind)

		if entry.Oracle == splitspb.OracleKind_ORACLE_KIND_UNSPECIFIED {
			if contract.Kind != chain.KindUnknown {
				return fmt.Errorf("engine: track 0x%x: a %s is not an oracle", contract.Address, contract.Kind)
			}

			entry.Oracle = splitspb.OracleKind_ORACLE_KIND_UNKNOWN
		}
	}

	// After the batch the contract is followed by what the catalog says of
	// it; that must be the kind it is followed under now.
	if kind, _ := kindOfContract(entry); contract.Kind != chain.KindUnknown && kind != contract.Kind {
		return fmt.Errorf("engine: track 0x%x: account type %s is not followed as a %s",
			contract.Address, accountType, contract.Kind)
	}

	if contract.Kind != chain.KindUnknown {
		t.added[string(contract.Address)] = contract.Kind
	}

	known, ok := t.params.Catalog.Contract(contract.Address)
	if ok && known.GetType() == entry.GetType() && known.GetOracle() == entry.GetOracle() {
		return nil
	}

	t.params.Catalog.AddContract(entry)

	return nil
}

// Followed reports whether the batch made contracts followed that the set
// it was given does not hold.
func (t *Txn) Followed() bool { return len(t.added) > 0 }

// Token returns symbol and decimals of a token. On a miss in the catalog it
// reads symbol() and decimals() from the chain and records the token.
//
// A call that reverts leaves its field unset and the token is recorded all
// the same. The calls read at the latest block. A failing RPC call is an
// error and records nothing, so that the batch is tried again.
//
// A token the catalog knows is read again now and then (see reread), so
// that a token that was renamed gets its new symbol.
func (t *Txn) Token(ctx context.Context, address []byte) (*splitspb.Token, error) {
	if t.finished {
		return nil, errTxnFinished
	}

	if token, ok := t.params.Catalog.Token(address); ok {
		return t.reread(ctx, token), nil
	}

	if err := checkAddress(address); err != nil {
		return nil, err
	}

	t.params.Catalog.TokenRead(address)

	token := &splitspb.Token{Address: slices.Clone(address)}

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

	t.params.Catalog.SetToken(token)

	return token, nil
}

// maxRereads is the number of known tokens one batch reads again.
const maxRereads = 4

// reread reads symbol() and decimals() of a token the catalog knows once
// more, if the token is due and the batch has not read its share yet, and
// records what changed. The files written from then on carry the new
// values; those written before keep theirs until they are written again.
//
// It is a courtesy, not part of the accounting: a call that fails or
// reverts changes nothing and the token is tried with a later batch.
func (t *Txn) reread(ctx context.Context, known *splitspb.Token) *splitspb.Token {
	address := known.GetAddress()

	if t.rereads >= maxRereads || !t.params.Catalog.TokenDue(address) ||
		chain.IsNativeAlias(t.params.Contracts.ChainID(), address) {
		return known
	}

	t.rereads++

	symbol, hasSymbol, err := erc20Symbol(ctx, t.params.Caller, address)
	if err != nil {
		return known
	}

	decimals, hasDecimals, err := erc20Decimals(ctx, t.params.Caller, address)
	if err != nil {
		return known
	}

	t.params.Catalog.TokenRead(address)

	current := &splitspb.Token{Address: address, Symbol: known.Symbol, Decimals: known.Decimals}

	if hasSymbol {
		current.Symbol = &symbol
	}

	if hasDecimals {
		current.Decimals = &decimals
	}

	t.params.Catalog.SetToken(current)

	token, _ := t.params.Catalog.Token(address)
	if token.GetSymbol() != known.GetSymbol() || token.GetDecimals() != known.GetDecimals() {
		t.log.WithFields(logrus.Fields{
			"token": "0x" + hex.EncodeToString(address), "was": known.GetSymbol(), "is": token.GetSymbol(),
		}).Info("a token says something else of itself than before")
	}

	return token
}

// Call runs eth_call against the latest block.
func (t *Txn) Call(ctx context.Context, to, data []byte) ([]byte, error) {
	return t.params.Caller.Call(ctx, to, data)
}

// TransactionLogs returns all logs of a transaction's receipt.
func (t *Txn) TransactionLogs(ctx context.Context, txHash []byte) ([]chain.Log, error) {
	if t.params.Receipts == nil {
		return nil, ErrNoTransactionLogs
	}

	return t.params.Receipts.TransactionLogs(ctx, txHash)
}

// TransactionInput returns sender, target and input of a transaction.
func (t *Txn) TransactionInput(ctx context.Context, txHash []byte) (*chain.Transaction, error) {
	if t.params.Inputs == nil {
		return nil, ErrNoTransactionInput
	}

	return t.params.Inputs.Transaction(ctx, txHash)
}

// Accounts returns the number of accounts the batch loaded and, after
// Files, the number of them it changed.
func (t *Txn) Accounts() (loaded, written int) { return len(t.accounts), t.written }

// catalogTokens names tokens in the token tables of files by what the
// catalog knows. A token that was never looked up is written with its
// address alone: writing a file never calls the chain.
type catalogTokens struct {
	catalog *catalog.Catalog
}

var _ ledger.TokenSource = catalogTokens{}

func (c catalogTokens) Token(_ context.Context, address []byte) (*splitspb.Token, error) {
	token, _ := c.catalog.Token(address)

	return token, nil
}

// FeedLine is a line that a batch appended to the log of a contract
// account: an entry of the chain's feed.
type FeedLine struct {
	Account *ledger.Account
	Line    *splitspb.Line
}

// Files ends the view and returns the files of the batch: the packs of the
// details of its events, then the files of every changed account in the
// order of their addresses, then those of the chain's feed, to which lines
// are appended, then those of the catalog. lines must be in the order of
// ledger.FeedLess. The result is empty if nothing changed.
//
// The view cannot be used afterwards. The feed and the catalog then stand
// as if they had been loaded from the files returned; if those are not
// committed, both must be loaded again.
func (t *Txn) Files(ctx context.Context, feed *ledger.Feed, lines []FeedLine) ([]ledger.Output, error) {
	if t.finished {
		return nil, errTxnFinished
	}

	t.finished = true
	tokens := catalogTokens{catalog: t.params.Catalog}

	// Map order is random; the journal must not be.
	addresses := make([]string, 0, len(t.accounts))

	for address, account := range t.accounts {
		if account.Dirty() {
			addresses = append(addresses, address)
		}
	}

	slices.Sort(addresses)
	t.written = len(addresses)

	packs := ledger.NewDetailPacks(t.params.Contracts.ChainID(), t.params.Batch)
	out := make([]ledger.Output, 0, 2*len(addresses)+4)

	for _, address := range addresses {
		written, err := t.accounts[address].Files(ctx, tokens, packs)
		if err != nil {
			return nil, fmt.Errorf("engine: account 0x%x: %w", address, err)
		}

		out = append(out, written...)
	}

	// The feed copies the lines, so it takes them once the accounts have
	// noted on them where their details are.
	var previous *splitspb.FeedLine

	for _, entry := range lines {
		line := &splitspb.FeedLine{Contract: entry.Account.Address(), Line: entry.Line}
		if previous != nil && ledger.FeedLess(line, previous) {
			return nil, fmt.Errorf("engine: feed lines out of order at block %d, log %d of 0x%x",
				entry.Line.GetBlock(), entry.Line.GetLogIndex(), entry.Account.Address())
		}

		previous = line

		if err := feed.Append(ctx, entry.Account, entry.Line); err != nil {
			return nil, fmt.Errorf("engine: feed: %w", err)
		}
	}

	written, err := feed.Files(ctx, tokens)
	if err != nil {
		return nil, fmt.Errorf("engine: feed: %w", err)
	}

	out = append(out, written...)

	if written, err = t.params.Catalog.Files(); err != nil {
		return nil, fmt.Errorf("engine: catalog: %w", err)
	}

	return append(packs.Files(), append(out, written...)...), nil
}

// countKinds counts the files of a batch by kind, for the log: one field
// per kind that occurs, and one for the files that are removed.
func countKinds(batch []ledger.Output, fields logrus.Fields) {
	for i := range batch {
		name := "files_removed"
		if !batch[i].Remove {
			name = kindField(batch[i].Kind)
		}

		count, _ := fields[name].(int)
		fields[name] = count + 1
	}
}

func kindField(kind files.Kind) string {
	name := []byte("files_" + kind.String())
	for i, c := range name {
		if c == ' ' {
			name[i] = '_'
		}
	}

	return string(name)
}
