package journal_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
)

const batches = 4

// reference commits the test batches without interruption.
func reference(t *testing.T) map[string][]byte {
	t.Helper()

	st := newStore(t)
	seed(t, st)

	for number := uint64(1); number <= batches; number++ {
		require.NoError(t, journal.Commit(context.Background(), st, buildBatch(t, st, number),
			journal.Options{}))
	}

	return dump(t, st)
}

func isJournal(key string) bool {
	return strings.HasPrefix(key, files.PrivatePrefix(testChain)+"j/")
}

func TestCommit(t *testing.T) {
	ctx := context.Background()
	backing := newStore(t)
	seed(t, backing)

	st := &crashStore{Store: backing}

	batch := buildBatch(t, st, 1)
	require.NoError(t, journal.Commit(ctx, st, batch, journal.Options{Concurrency: 3}))

	writes := st.recorded()
	require.Len(t, writes, len(batch.Files)+3)

	// The journal first, the cursor after every file, then the journal goes.
	journalKey := files.JournalKey(testChain, 1)
	assert.Equal(t, write{key: journalKey}, writes[0])
	assert.Equal(t, write{key: files.CursorKey(testChain)}, writes[len(writes)-2])
	assert.Equal(t, write{key: journalKey, remove: true}, writes[len(writes)-1])

	position := make(map[string]int, len(writes))
	for i, w := range writes[1 : len(writes)-2] {
		position[w.key] = i

		switch {
		case strings.Contains(w.key, "/x/"):
			assert.Equal(t, store.PutOptions{}, w.opts, "%s is the indexer's own", w.key)
		case strings.Contains(w.key, "/d/"):
			assert.Equal(t, store.PutOptions{Public: true, CacheControl: store.CacheSealed}, w.opts, w.key)
		default:
			assert.Equal(t, store.PutOptions{Public: true, CacheControl: store.CacheFile}, w.opts, w.key)
		}
	}

	// A head is written after the files it counts.
	head := files.HeadKey(testChain, addr(1))
	assert.Less(t, position[files.DetailKey(testChain, addr(1), 0)], position[head])

	cursor, err := journal.ReadCursor(ctx, backing, testChain)
	require.NoError(t, err)
	assert.Equal(t, batch.Cursor, cursor)

	_, _, err = backing.Get(ctx, journalKey)
	require.ErrorIs(t, err, store.ErrNotFound)

	// Recover finds nothing to do.
	before := dump(t, backing)

	recovery, err := journal.Recover(ctx, backing, testChain, journal.Options{})
	require.NoError(t, err)
	assert.Nil(t, recovery.Applied)
	assert.Equal(t, batch.Cursor, recovery.Cursor)
	requireSameStore(t, before, dump(t, backing))
}

// TestApplyTwice: every entry of a batch replaces or removes a whole file,
// so a second application changes nothing.
func TestApplyTwice(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	seed(t, st)

	batch := buildBatch(t, st, 1)
	stale := files.MembersPageKey(testChain, addr(1), 0)

	_, err := st.Put(ctx, stale, []byte("page"), store.PutOptions{})
	require.NoError(t, err)

	batch.Files = append(batch.Files, ledger.Output{Key: stale, Remove: true})

	for i := range batch.Files {
		require.NoError(t, journal.Apply(ctx, st, &batch.Files[i]))
	}

	once := dump(t, st)
	assert.NotContains(t, once, stale)

	for i := range batch.Files {
		require.NoError(t, journal.Apply(ctx, st, &batch.Files[i]))
	}

	requireSameStore(t, once, dump(t, st))
}

// TestCrashRecovery kills a commit at each of its points, in every batch,
// recovers and commits the remaining batches. The store must end up as that
// of an uninterrupted run, byte for byte.
func TestCrashRecovery(t *testing.T) {
	want := reference(t)

	type crashPoint struct {
		name string
		// committed: the journal was written, so the batch must be applied
		// from it and not computed again.
		committed   bool
		crashBefore func(batch *journal.Batch) func(next write, done []write) bool
	}

	since := func(done []write, batch *journal.Batch) ([]write, bool) {
		key := files.JournalKey(batch.Chain, batch.Number)

		for i, w := range done {
			if w.key == key && !w.remove {
				return done[i+1:], true
			}
		}

		return nil, false
	}

	points := []crashPoint{
		{
			name: "before the journal",
			crashBefore: func(batch *journal.Batch) func(write, []write) bool {
				return func(next write, _ []write) bool {
					return next.key == files.JournalKey(batch.Chain, batch.Number)
				}
			},
		},
		{
			name: "between the journal and the files", committed: true,
			crashBefore: func(batch *journal.Batch) func(write, []write) bool {
				return func(_ write, done []write) bool {
					_, committed := since(done, batch)

					return committed
				}
			},
		},
		{
			name: "after half the files", committed: true,
			crashBefore: func(batch *journal.Batch) func(write, []write) bool {
				return func(_ write, done []write) bool {
					applied, committed := since(done, batch)

					return committed && len(applied) >= len(batch.Files)/2
				}
			},
		},
		{
			name: "between the files and the cursor", committed: true,
			crashBefore: func(batch *journal.Batch) func(write, []write) bool {
				return func(next write, done []write) bool {
					_, committed := since(done, batch)

					return committed && next.key == files.CursorKey(batch.Chain)
				}
			},
		},
		{
			name: "between the cursor and the removal of the journal",
			crashBefore: func(batch *journal.Batch) func(write, []write) bool {
				return func(next write, done []write) bool {
					_, committed := since(done, batch)

					return committed && next.remove && isJournal(next.key)
				}
			},
		},
	}

	for _, point := range points {
		for crashAt := uint64(1); crashAt <= batches; crashAt++ {
			t.Run(fmt.Sprintf("%s/batch %d", point.name, crashAt), func(t *testing.T) {
				t.Parallel()

				ctx := context.Background()
				backing := newStore(t)
				seed(t, backing)

				// First life.
				for number := uint64(1); number < crashAt; number++ {
					require.NoError(t, journal.Commit(ctx, backing, buildBatch(t, backing, number),
						journal.Options{}))
				}

				batch := buildBatch(t, backing, crashAt)
				dying := &crashStore{Store: backing, crashBefore: point.crashBefore(batch)}
				require.ErrorIs(t, journal.Commit(ctx, dying, batch, journal.Options{Concurrency: 2}),
					errCrash)

				// Second life.
				recovery, err := journal.Recover(ctx, backing, testChain, journal.Options{})
				require.NoError(t, err)
				require.NotNil(t, recovery.Cursor)

				if point.committed {
					require.NotNil(t, recovery.Applied)
					assert.Equal(t, batch, recovery.Applied)
				} else {
					assert.Nil(t, recovery.Applied)
				}

				for number := recovery.Cursor.Batch + 1; number <= batches; number++ {
					require.NoError(t, journal.Commit(ctx, backing, buildBatch(t, backing, number),
						journal.Options{}))
				}

				requireSameStore(t, want, dump(t, backing))
			})
		}
	}
}

func TestRecover(t *testing.T) {
	ctx := context.Background()

	writeJournal := func(t *testing.T, st store.Store, batch *journal.Batch, as uint64) {
		t.Helper()

		encoded, err := batch.Encode()
		require.NoError(t, err)

		_, err = st.Put(ctx, files.JournalKey(testChain, as), encoded, store.PutOptions{})
		require.NoError(t, err)
	}

	t.Run("a chain of which nothing was committed", func(t *testing.T) {
		recovery, err := journal.Recover(ctx, newStore(t), testChain, journal.Options{})
		require.NoError(t, err)
		assert.Equal(t, journal.Recovery{}, recovery)
	})

	t.Run("the first batch of a chain without a cursor", func(t *testing.T) {
		st := newStore(t)

		batch := buildBatch(t, st, 1)
		writeJournal(t, st, batch, 1)

		recovery, err := journal.Recover(ctx, st, testChain, journal.Options{})
		require.NoError(t, err)
		assert.Equal(t, batch.Cursor, recovery.Cursor)
		assert.NotNil(t, recovery.Applied)

		_, _, err = st.Get(ctx, files.HeadKey(testChain, addr(1)))
		require.NoError(t, err)
	})

	t.Run("a frozen chain is left alone", func(t *testing.T) {
		st := newStore(t)
		frozen := &status.Cursor{Block: 100, Batch: 3, Frozen: true}
		require.NoError(t, journal.WriteCursor(ctx, st, testChain, frozen))

		_, err := st.Put(ctx, files.JournalKey(testChain, 4), []byte("not read"), store.PutOptions{})
		require.NoError(t, err)

		before := dump(t, st)

		recovery, err := journal.Recover(ctx, st, testChain, journal.Options{})
		require.NoError(t, err)
		assert.Equal(t, journal.Recovery{Cursor: frozen}, recovery)
		requireSameStore(t, before, dump(t, st))
	})

	t.Run("a journal that does not continue the cursor", func(t *testing.T) {
		tests := []struct {
			name   string
			change func(*journal.Batch)
			as     uint64
			want   string
		}{
			{"another chain", func(b *journal.Batch) {
				b.Chain = 1
				b.Files = nil
			}, 1, "it belongs to chain 1"},
			{"another batch", func(b *journal.Batch) { b.Number, b.Cursor.Batch = 2, 2 }, 1, "it holds batch 2"},
			{"blocks the cursor has passed", func(b *journal.Batch) { b.FromBlock = 100 }, 1,
				"it starts at block 100, the cursor is at 100"},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				st := newStore(t)
				seed(t, st)

				batch := buildBatch(t, st, 1)
				test.change(batch)
				writeJournal(t, st, batch, test.as)

				before := dump(t, st)

				_, err := journal.Recover(ctx, st, testChain, journal.Options{})
				require.ErrorContains(t, err, test.want)
				requireSameStore(t, before, dump(t, st))
			})
		}
	})

	t.Run("a journal that cannot be read", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		_, err := st.Put(ctx, files.JournalKey(testChain, 1), []byte("damaged"), store.PutOptions{})
		require.NoError(t, err)

		_, err = journal.Recover(ctx, st, testChain, journal.Options{})
		require.ErrorIs(t, err, journal.ErrMalformed)
	})

	t.Run("a store that fails", func(t *testing.T) {
		st := &crashStore{Store: newStore(t), crashed: true}

		_, err := journal.Recover(ctx, st, testChain, journal.Options{})
		require.ErrorIs(t, err, errCrash)
	})
}
