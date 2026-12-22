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

// BlockTimeReader returns the time of a block. The engine writes it into the
// cursor, so that readers of the store know how old its data is.
type BlockTimeReader interface {
	// BlockTime returns the Unix time of a block, in seconds.
	BlockTime(ctx context.Context, number uint64) (uint64, error)
}

// BlockTimeSource is the part of rpc.Client the block time reader uses.
type BlockTimeSource interface {
	BlockByNumber(ctx context.Context, number uint64) (*rpc.Block, error)
}

type blockTimeReader struct {
	source BlockTimeSource
	known  KnownBlockTimes
}

var _ BlockTimeReader = (*blockTimeReader)(nil)

// NewBlockTimeReader returns a BlockTimeReader on top of an RPC client.
// known, if not nil, is asked first: the node is asked only for blocks it
// does not know.
func NewBlockTimeReader(source BlockTimeSource, known KnownBlockTimes) BlockTimeReader {
	return &blockTimeReader{source: source, known: known}
}

func (r *blockTimeReader) BlockTime(ctx context.Context, number uint64) (uint64, error) {
	if r.known != nil {
		if timestamp, ok := r.known.KnownBlockTime(number); ok {
			return timestamp, nil
		}
	}

	block, err := r.source.BlockByNumber(ctx, number)
	if err != nil {
		return 0, fmt.Errorf("chain: time of block %d: %w", number, err)
	}

	return block.Timestamp, nil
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
