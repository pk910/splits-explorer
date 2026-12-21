package main

import (
	"context"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/engine"
	"github.com/pk910/splits-explorer/indexer/protocol"
)

// batchView is what the handlers of package protocol work on while one
// batch is processed: the engine's view of the batch, together with the
// handlers' own memory of the batch and of its transactions. It is also
// the handlers' side of the batch as the engine drives it.
type batchView struct {
	*engine.Txn

	batch   *protocol.Batch
	scratch map[string]*protocol.TxScratch
}

var (
	_ protocol.Txn                    = (*batchView)(nil)
	_ protocol.TransactionLogReader   = (*batchView)(nil)
	_ protocol.TransactionInputReader = (*batchView)(nil)
	_ engine.Batch                    = (*batchView)(nil)
)

// newHandlers starts the handlers' side of a batch.
func newHandlers(txn *engine.Txn) engine.Batch {
	return &batchView{
		Txn:     txn,
		batch:   protocol.NewBatch(),
		scratch: make(map[string]*protocol.TxScratch, 16),
	}
}

// Tx returns the scratch space shared by the handlers of one transaction.
func (v *batchView) Tx(hash []byte) *protocol.TxScratch {
	scratch, ok := v.scratch[string(hash)]
	if !ok {
		scratch = &protocol.TxScratch{}
		v.scratch[string(hash)] = scratch
	}

	return scratch
}

// Batch returns the handlers' memory of the batch.
func (v *batchView) Batch() *protocol.Batch { return v.batch }

// Dispatch routes one log to its handler.
func (v *batchView) Dispatch(ctx context.Context, log *chain.Log) (bool, error) {
	return protocol.Dispatch(ctx, v, log)
}

// Finish lets the handlers complete the batch once its logs are through.
func (v *batchView) Finish(ctx context.Context) error {
	return protocol.Finish(ctx, v)
}

// FeedLines returns the lines the batch appended to the logs of contract
// accounts.
func (v *batchView) FeedLines() []engine.FeedLine {
	lines := v.batch.FeedLines()
	out := make([]engine.FeedLine, 0, len(lines))

	for _, line := range lines {
		out = append(out, engine.FeedLine{Account: line.Account, Line: line.Line})
	}

	return out
}

// newDiscoverer returns what tells the log fetcher which contracts a log of
// a fixed contract creates.
func newDiscoverer(contracts chain.Contracts) chain.Discoverer {
	return protocol.NewDiscoverer(contracts)
}
