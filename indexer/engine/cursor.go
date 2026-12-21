package engine

import (
	"context"
	"errors"
	"time"

	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/store"
)

// Cursors gives the journal access to the cursor objects of package
// registry (see journal.Cursors for why it is handed in).
type Cursors struct{}

var _ journal.Cursors = Cursors{}

// Read returns the cursor of a chain; found is false if it has none.
func (Cursors) Read(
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

// Write stores the cursor of a chain, with at as its time.
func (Cursors) Write(
	ctx context.Context,
	st store.Store,
	chainID uint64,
	pos journal.Position,
	at time.Time,
) error {
	return registry.WriteCursor(ctx, st, chainID,
		&registry.Cursor{Block: pos.Block, Batch: pos.Batch, Time: at, Frozen: pos.Frozen})
}
