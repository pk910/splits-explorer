package journal_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/store"
)

// testDir returns an empty directory for a test. It never sits under /tmp,
// which is RAM-backed on the machines this is developed on: if the default
// temporary directory is there, the directory is made under the module's
// git-ignored .work/ instead.
func testDir(t *testing.T) string {
	t.Helper()

	base := filepath.Clean(os.TempDir())
	if base != "/tmp" && !strings.HasPrefix(base, "/tmp/") {
		return t.TempDir()
	}

	work, err := filepath.Abs(filepath.Join("..", ".work"))
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(work, 0o755))

	dir, err := os.MkdirTemp(work, "journal-test-")
	require.NoError(t, err)

	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	return dir
}

func newStore(t *testing.T) store.Store {
	t.Helper()

	st, err := store.NewFS(testDir(t))
	require.NoError(t, err)

	return st
}

// cursors is the adapter between the journal and the cursor objects of
// package registry.
type cursors struct{}

func (cursors) Read(ctx context.Context, st store.Store, chainID uint64) (journal.Position, bool, error) {
	cursor, err := registry.ReadCursor(ctx, st, chainID)
	if errors.Is(err, store.ErrNotFound) {
		return journal.Position{}, false, nil
	}

	if err != nil {
		return journal.Position{}, false, err
	}

	return journal.Position{Block: cursor.Block, Batch: cursor.Batch, Frozen: cursor.Frozen}, true, nil
}

func (cursors) Write(
	ctx context.Context, st store.Store, chainID uint64, pos journal.Position, at time.Time,
) error {
	return registry.WriteCursor(ctx, st, chainID,
		&registry.Cursor{Block: pos.Block, Batch: pos.Batch, Time: at, Frozen: pos.Frozen})
}

var fixedTime = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

func options() journal.Options {
	return journal.Options{Cursors: cursors{}, Now: func() time.Time { return fixedTime }}
}

// put is one recorded write.
type put struct {
	key  string
	opts store.PutOptions
}

var errCrash = errors.New("injected crash")

// crashStore wraps a store. It records every write and, once crashBefore
// says so for a write, fails that write and every operation after it, like a
// process that died at that point.
type crashStore struct {
	store.Store

	mu sync.Mutex
	// crashBefore is asked before each write with the writes done so far.
	crashBefore func(key string, done []put) bool
	puts        []put
	crashed     bool
}

func (c *crashStore) Get(ctx context.Context, key string) ([]byte, string, error) {
	c.mu.Lock()
	crashed := c.crashed
	c.mu.Unlock()

	if crashed {
		return nil, "", errCrash
	}

	return c.Store.Get(ctx, key)
}

func (c *crashStore) Put(ctx context.Context, key string, data []byte, opts store.PutOptions) (string, error) {
	c.mu.Lock()

	if !c.crashed && c.crashBefore != nil && c.crashBefore(key, c.puts) {
		c.crashed = true
	}

	if c.crashed {
		c.mu.Unlock()

		return "", errCrash
	}

	c.puts = append(c.puts, put{key: key, opts: opts})
	c.mu.Unlock()

	return c.Store.Put(ctx, key, data, opts)
}

func (c *crashStore) recorded() []put {
	c.mu.Lock()
	defer c.mu.Unlock()

	return append([]put(nil), c.puts...)
}

// dump reads every object of a store.
func dump(t *testing.T, st store.Store) map[string][]byte {
	t.Helper()

	ctx := context.Background()
	out := make(map[string][]byte, 64)

	require.NoError(t, st.List(ctx, "", func(key string) error {
		data, _, err := st.Get(ctx, key)
		if err != nil {
			return err
		}

		out[key] = data

		return nil
	}))

	return out
}
