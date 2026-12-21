package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/registry"
)

type fakeBlockTimes struct {
	calls int
	err   error
}

func (f *fakeBlockTimes) BlockTime(_ context.Context, number uint64) (uint64, error) {
	f.calls++

	return 1_700_000_000 + number, f.err
}

// The cursor carries the time of its block; the time of the commit is a
// different thing.
func TestCursorBlockTime(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	at := time.Unix(1_800_000_000, 0).UTC()
	times := &fakeBlockTimes{}
	cursors := Cursors{BlockTimes: times}

	require.NoError(t, cursors.Write(ctx, st, testChainID, journal.Position{Block: 50, Batch: 1}, at))

	cursor, err := registry.ReadCursor(ctx, st, testChainID)
	require.NoError(t, err)
	assert.Equal(t, uint64(1_700_000_050), cursor.BlockTime)
	assert.Equal(t, at, cursor.Time)

	// Written again at the same block: the stored block time is kept
	// without asking the chain.
	require.NoError(t, cursors.Write(ctx, st, testChainID, journal.Position{Block: 50, Batch: 1},
		at.Add(time.Minute)))
	assert.Equal(t, 1, times.calls)

	cursor, err = registry.ReadCursor(ctx, st, testChainID)
	require.NoError(t, err)
	assert.Equal(t, uint64(1_700_000_050), cursor.BlockTime)
	assert.Equal(t, at.Add(time.Minute), cursor.Time)

	// A cursor of the dump import, which has its block time from the dump.
	require.NoError(t, registry.WriteCursor(ctx, st, testChainID,
		&registry.Cursor{Block: 60, BlockTime: 42}))
	require.NoError(t, (Cursors{}).Write(ctx, st, testChainID, journal.Position{Block: 60}, at))

	cursor, err = registry.ReadCursor(ctx, st, testChainID)
	require.NoError(t, err)
	assert.Equal(t, uint64(42), cursor.BlockTime)

	// A new block whose time cannot be read: the cursor is not written.
	times.err = errors.New("no such block")
	require.Error(t, cursors.Write(ctx, st, testChainID, journal.Position{Block: 70, Batch: 2}, at))

	cursor, err = registry.ReadCursor(ctx, st, testChainID)
	require.NoError(t, err)
	assert.Equal(t, uint64(60), cursor.Block)
}
