package engine

import (
	"context"
	"errors"
	"time"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/store"
)

// Cursors gives the journal access to the cursor objects of package
// registry (see journal.Cursors for why it is handed in).
type Cursors struct {
	// BlockTimes returns the time of a block. Without it a cursor that moves
	// to a new block has no block time.
	BlockTimes chain.BlockTimeReader
}

var _ journal.Cursors = Cursors{}

// Read returns the cursor of a chain; found is false if it has none.
func (c Cursors) Read(
	ctx context.Context,
	st store.Store,
	chainID uint64,
) (pos journal.Position, found bool, err error) {
	cursor, err := registry.ReadCursor(ctx, st, chainID)
	if errors.Is(err, store.ErrNotFound) {
		return journal.Position{}, false, nil
	}

	if err != nil {
		return journal.Position{}, false, err
	}

	return journal.Position{Block: cursor.Block, Batch: cursor.Batch, Frozen: cursor.Frozen}, true, nil
}

// Write stores the cursor of a chain, with at as its time. The cursor also
// carries the time of its block: read through BlockTimes, or carried over
// from the stored cursor if that stands at the same block.
func (c Cursors) Write(
	ctx context.Context,
	st store.Store,
	chainID uint64,
	pos journal.Position,
	at time.Time,
) error {
	cursor := &registry.Cursor{Block: pos.Block, Batch: pos.Batch, Time: at, Frozen: pos.Frozen}

	previous, err := registry.ReadCursor(ctx, st, chainID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}

	switch {
	case previous != nil && previous.Block == pos.Block && previous.BlockTime != 0:
		cursor.BlockTime = previous.BlockTime
	case c.BlockTimes != nil:
		if cursor.BlockTime, err = c.BlockTimes.BlockTime(ctx, pos.Block); err != nil {
			return err
		}
	}

	return registry.WriteCursor(ctx, st, chainID, cursor)
}
