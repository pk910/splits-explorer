package engine

import (
	"context"
	"fmt"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// Hint is a visitor's report that a contract holds a token, after it was
// checked on chain.
type Hint struct {
	Contract []byte
	Token    []byte
	// Block is the finalized block at which the contract held the token.
	Block uint64
	// Known is what the token says of itself, for a token the chain's
	// registry may not know yet.
	Known *splitspb.Token
}

// HintSource hands a chain the checked reports that wait for its next
// batch. The files of a chain have one writer, the chain's loop, so a
// report becomes a file with a batch and not when it was checked.
type HintSource interface {
	// Verified returns the checked reports of a chain, the oldest first.
	// They stay until Settled names them.
	Verified(chain uint64) []Hint
	// Settled is called once a batch that took reports was committed:
	// listed are those that listed their token, refused those that did
	// not, because the token was listed already, the contract has as many
	// hinted tokens as it may or the address is no contract.
	Settled(chain uint64, listed, refused []Hint)
}

// HoldsFunds reports whether an account of this type is a contract whose
// page lists tokens.
func HoldsFunds(kind splitspb.AccountType) bool {
	switch kind {
	case splitspb.AccountType_ACCOUNT_TYPE_UNSPECIFIED, splitspb.AccountType_ACCOUNT_TYPE_USER,
		splitspb.AccountType_ACCOUNT_TYPE_ORACLE:
		return false
	default:
		return true
	}
}

// Hint lists the token of a checked report for its contract and makes the
// token known to the registry if it is not. It reports false if the report
// does not list anything.
func (t *Txn) Hint(ctx context.Context, hint Hint) (bool, error) {
	if t.finished {
		return false, errTxnFinished
	}

	if len(hint.Contract) != addressSize || len(hint.Token) != addressSize {
		return false, nil
	}

	// An address that stands for the native currency is no token to list.
	if chain.IsNativeAlias(t.params.Contracts.ChainID(), hint.Token) {
		return false, nil
	}

	account, err := t.Account(ctx, hint.Contract)
	if err != nil {
		return false, err
	}

	if !HoldsFunds(account.Type()) {
		return false, nil
	}

	_, registered := t.params.Catalog.Token(hint.Token)
	if !registered && hint.Known == nil {
		return false, nil
	}

	listed, err := account.HintToken(ctx, hint.Token, hint.Block)
	if err != nil {
		return false, fmt.Errorf("engine: hint of token 0x%x for 0x%x: %w", hint.Token, hint.Contract, err)
	}

	if listed && !registered {
		t.params.Catalog.SetToken(&splitspb.Token{
			Address: hint.Token, Symbol: hint.Known.Symbol, Decimals: hint.Known.Decimals,
		})
	}

	return listed, nil
}

// ReadToken reads symbol() and decimals() of a token through caller, as the
// indexer does for a token it meets in an event. complete is false if
// either call reverts or returns nothing usable; an error is a failing
// endpoint.
func ReadToken(ctx context.Context, caller chain.Caller, address []byte) (token *splitspb.Token, complete bool, err error) {
	symbol, hasSymbol, err := erc20Symbol(ctx, caller, address)
	if err != nil {
		return nil, false, err
	}

	decimals, hasDecimals, err := erc20Decimals(ctx, caller, address)
	if err != nil {
		return nil, false, err
	}

	if !hasSymbol || !hasDecimals {
		return nil, false, nil
	}

	return &splitspb.Token{Address: address, Symbol: &symbol, Decimals: &decimals}, true, nil
}
