package protocol

import (
	"context"
	"errors"
	"fmt"

	"github.com/pk910/splits-explorer/indexer/chain"
)

// TransactionInputReader is implemented by a Txn that can return the sender,
// the target and the input of a transaction. The handlers of Ethereum
// mainnet's SplitMain need them (ethereum.go): the subgraph's handlers there
// read event.transaction.from and the inputs of calls, and the indexer
// recovers the latter from the transaction's input.
//
// It is not part of Txn, whose definition is frozen. A Txn that does not
// implement it makes those handlers fail with ErrNoTransactionInput.
type TransactionInputReader interface {
	// TransactionInput returns the transaction with the given hash. The
	// fields of a mined transaction never change, so reading them later
	// than the subgraph did gives the same result.
	TransactionInput(ctx context.Context, txHash []byte) (*chain.Transaction, error)
}

// ErrNoTransactionInput is returned by a handler that needs the input of a
// transaction when the Txn cannot provide it.
var ErrNoTransactionInput = errors.New("protocol: the batch view cannot read transaction inputs")

// scratchTransaction is the scratch key under which the transaction of the
// log's hash is kept once it has been read. The value is a
// *chain.Transaction.
const scratchTransaction = "transaction"

// transaction is event.transaction: sender, target and input of the log's
// transaction. It is read once per transaction and batch.
func (r *logRun) transaction(ctx context.Context) (*chain.Transaction, error) {
	scratch := r.txn.Tx(r.log.TxHash)

	if scratch != nil {
		if stored, ok := scratch.Get(scratchTransaction); ok {
			if transaction, ok := stored.(*chain.Transaction); ok {
				return transaction, nil
			}
		}
	}

	reader, ok := r.txn.(TransactionInputReader)
	if !ok {
		return nil, fmt.Errorf("%w (transaction %s)", ErrNoTransactionInput, r.txHash)
	}

	transaction, err := reader.TransactionInput(ctx, r.log.TxHash)
	if err != nil {
		return nil, fmt.Errorf("protocol: transaction %s: %w", r.txHash, err)
	}

	if transaction == nil || len(transaction.From) != 20 {
		return nil, fmt.Errorf("protocol: transaction %s: no sender", r.txHash)
	}

	if scratch != nil {
		scratch.Set(scratchTransaction, transaction)
	}

	return transaction, nil
}
