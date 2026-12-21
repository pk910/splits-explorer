package chain

import (
	"context"
	"errors"
	"fmt"

	"github.com/pk910/splits-explorer/indexer/rpc"
)

// Transaction is what the handlers read of a transaction besides its logs.
type Transaction struct {
	// From is the 20-byte address of the sender.
	From []byte
	// To is the 20-byte address the transaction was sent to, nil for a
	// contract creation.
	To []byte
	// Input is the transaction's calldata.
	Input []byte
}

// TransactionReader returns the sender, the target and the input of a
// transaction. The handlers of Ethereum mainnet's SplitMain need them: its
// CreateSplit and UpdateSplit events carry no recipients, which the subgraph
// took from call traces and the indexer recovers from the transaction's
// input (indexer-v1.md 7.8).
type TransactionReader interface {
	// Transaction returns a mined transaction. Its fields never change.
	Transaction(ctx context.Context, txHash []byte) (*Transaction, error)
}

// TransactionSource is the part of rpc.Client the transaction reader uses.
type TransactionSource interface {
	TransactionByHash(ctx context.Context, hash []byte) (*rpc.Transaction, error)
}

// ErrTransactionNotMined is returned for a transaction the node knows but
// has in no block. The handlers ask for transactions of finalized blocks, so
// this is a node that is behind.
var ErrTransactionNotMined = errors.New("chain: transaction is not mined")

type transactionReader struct {
	source TransactionSource
}

var _ TransactionReader = (*transactionReader)(nil)

// NewTransactionReader returns a TransactionReader on top of an RPC client.
func NewTransactionReader(source TransactionSource) TransactionReader {
	return &transactionReader{source: source}
}

func (r *transactionReader) Transaction(ctx context.Context, txHash []byte) (*Transaction, error) {
	transaction, err := r.source.TransactionByHash(ctx, txHash)
	if err != nil {
		return nil, fmt.Errorf("chain: transaction 0x%x: %w", txHash, err)
	}

	if !transaction.Mined {
		return nil, fmt.Errorf("%w: 0x%x", ErrTransactionNotMined, txHash)
	}

	return &Transaction{From: transaction.From, To: transaction.To, Input: transaction.Input}, nil
}
