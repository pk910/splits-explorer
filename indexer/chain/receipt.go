package chain

import (
	"context"
	"fmt"

	"github.com/pk910/splits-explorer/indexer/rpc"
)

// ReceiptReader returns all logs of a transaction, whoever emitted them. Two
// handlers need them: the subgraph declares the ExecCalls handlers of
// swappers and pass-through wallets with "receipt: true" and walks every
// token transfer of the transaction.
type ReceiptReader interface {
	// TransactionLogs returns the logs of the transaction's receipt in log
	// order. The logs of a mined transaction never change.
	TransactionLogs(ctx context.Context, txHash []byte) ([]Log, error)
}

// ReceiptSource is the part of rpc.Client the receipt reader uses.
type ReceiptSource interface {
	TransactionReceipt(ctx context.Context, hash []byte) (*rpc.Receipt, error)
}

type receiptReader struct {
	source ReceiptSource
}

var _ ReceiptReader = (*receiptReader)(nil)

// NewReceiptReader returns a ReceiptReader on top of an RPC client.
func NewReceiptReader(source ReceiptSource) ReceiptReader {
	return &receiptReader{source: source}
}

func (r *receiptReader) TransactionLogs(ctx context.Context, txHash []byte) ([]Log, error) {
	receipt, err := r.source.TransactionReceipt(ctx, txHash)
	if err != nil {
		return nil, fmt.Errorf("chain: receipt of 0x%x: %w", txHash, err)
	}

	logs := make([]Log, 0, len(receipt.Logs))

	for i := range receipt.Logs {
		logs = append(logs, convertLog(&receipt.Logs[i]))
	}

	return logs, nil
}
