package journal_test

import (
	"context"
	"encoding/binary"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

const testChain = 8453

// testLimits make accounts seal after a handful of events, so that a small
// batch holds every kind of mutation.
var testLimits = account.Limits{EventsPerChunk: 8}

func addr(n uint32) []byte {
	out := make([]byte, 20)
	binary.BigEndian.PutUint32(out[16:], n)

	return out
}

func event(block uint64, n int) *spxpb.Event {
	return &spxpb.Event{
		Type:     spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTION,
		Block:    block,
		LogIndex: uint64(n),
		IdPrefix: "de",
		Data:     []*spxpb.KeyValue{{Key: "amount", Value: fmt.Sprint(n * 1_000_003)}},
	}
}

// buildBatch computes a batch against the current content of the store, the
// way the indexer does: it loads the accounts it touches, changes them and
// collects their mutations. The amounts accumulate, so a batch computed over
// half-applied state would give different bytes.
func buildBatch(t *testing.T, st store.Store, number uint64) *journal.Batch {
	t.Helper()

	ctx := context.Background()
	block := 100 + number*10
	batch := &journal.Batch{ChainID: testChain, Number: number, FromBlock: block - 9, ToBlock: block}
	token := addr(0x70)

	// Accounts 1..6 exist from the start and get one event per batch; account
	// 1 gets six, so it seals a chunk in the second batch. One account is
	// new in every batch.
	touched := []uint32{1, 2, 3, 4, 5, 6, 100 + uint32(number)}

	for _, n := range touched {
		file, err := account.Load(ctx, st, testLimits, testChain, addr(n))
		require.NoError(t, err)

		file.AddAmount(spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_BALANCE, addr(0x50), token,
			big.NewInt(int64(n)*1000+int64(number)))

		events := 1
		if n == 1 {
			events = 6
		}

		for i := range events {
			require.NoError(t, file.Emit(event(block, i)))
		}

		result, err := file.Commit(number)
		require.NoError(t, err)

		batch.Mutations = append(batch.Mutations, result.Mutations...)
	}

	reg, err := registry.Load(ctx, st, testChain, 0)
	require.NoError(t, err)
	require.NoError(t, reg.AddContract(&spxpb.Contract{
		Address: addr(100 + uint32(number)), Type: spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
		CreatedBlock: block,
	}))

	mutations, err := reg.Commit(number)
	require.NoError(t, err)

	batch.Mutations = append(batch.Mutations, mutations...)

	return batch
}

// seed writes what an import leaves behind: six accounts and the cursor of
// batch 0.
func seed(t *testing.T, st store.Store) {
	t.Helper()

	ctx := context.Background()

	for n := uint32(1); n <= 6; n++ {
		file := account.New(testChain, addr(n), testLimits)
		file.SetAccount(&spxpb.Account{Type: spxpb.AccountType_ACCOUNT_TYPE_USER, CreatedBlock: 1})

		result, err := file.Commit(0)
		require.NoError(t, err)

		for _, m := range result.Mutations {
			require.NoError(t, journal.Apply(ctx, st, m, 0))
		}
	}

	require.NoError(t, registry.WriteCursor(ctx, st, testChain,
		&registry.Cursor{Block: 100, Batch: 0, Time: fixedTime}))
}

func kinds(batch *journal.Batch) (appends, replaces int) {
	for _, m := range batch.Mutations {
		if m.Op == journal.OpAppend {
			appends++
		} else {
			replaces++
		}
	}

	return appends, replaces
}

func TestCommit(t *testing.T) {
	ctx := context.Background()
	backing := newStore(t)
	seed(t, backing)

	st := &crashStore{Store: backing}

	for number := uint64(1); number <= 2; number++ {
		batch := buildBatch(t, st, number)
		require.NoError(t, journal.Commit(ctx, st, batch, options()))
	}

	puts := st.recorded()
	require.NotEmpty(t, puts)

	// The journal is the first write of a batch and stays private.
	assert.Equal(t, spx.JournalKey(testChain, 1), puts[0].key)

	chunkAt, headAt, journals, cursorWrites := -1, -1, 0, 0
	chunkKey := spx.EventChunkKey(testChain, addr(1), 0)

	for i, p := range puts {
		switch {
		case strings.HasPrefix(p.key, fmt.Sprintf("v1/%d/j/", testChain)):
			journals++

			assert.False(t, p.opts.Public, "journals stay private")
			assert.Equal(t, store.CacheImmutable, p.opts.CacheControl)
		case p.key == spx.CursorKey(testChain):
			cursorWrites++

			assert.True(t, p.opts.Public)
			assert.Equal(t, store.CacheCursor, p.opts.CacheControl)
		default:
			assert.True(t, p.opts.Public, p.key)
		}

		if p.key == chunkKey {
			chunkAt = i
		}

		if p.key == spx.HeadKey(testChain, addr(1)) {
			headAt = i
		}
	}

	assert.Equal(t, 2, journals)
	assert.Equal(t, 2, cursorWrites)
	assert.Equal(t, spx.CursorKey(testChain), puts[len(puts)-1].key, "the cursor is written last")

	require.GreaterOrEqual(t, chunkAt, 0, "the second batch seals a chunk")
	assert.Less(t, chunkAt, headAt, "a sealed chunk is written before the head that names it")

	cursor, err := registry.ReadCursor(ctx, backing, testChain)
	require.NoError(t, err)
	assert.Equal(t, &registry.Cursor{Block: 120, Batch: 2, Time: fixedTime}, cursor)

	snap, err := account.Read(ctx, backing, testChain, addr(1))
	require.NoError(t, err)
	assert.Equal(t, uint64(12), snap.EventCount())
	assert.Equal(t, uint32(1), snap.EventChunks())

	amount, ok := snap.State.Amount(spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_BALANCE, addr(0x50), addr(0x70))
	require.True(t, ok)
	assert.Equal(t, int64(2003), amount.Int64())

	reg, err := registry.Load(ctx, backing, testChain, 0)
	require.NoError(t, err)
	assert.Equal(t, 2, reg.ContractCount())
}

func TestCommitRejectsUnsafeBatches(t *testing.T) {
	head := journal.Mutation{Op: journal.OpReplace, Key: "v1/1/a/aa", CacheControl: store.CacheHead}

	tests := []struct {
		name  string
		batch journal.Batch
	}{
		{name: "batch number 0", batch: journal.Batch{ChainID: 1, FromBlock: 1, ToBlock: 2}},
		{name: "reversed range", batch: journal.Batch{ChainID: 1, Number: 1, FromBlock: 3, ToBlock: 2}},
		{
			name: "a key written twice",
			batch: journal.Batch{
				ChainID: 1, Number: 1, FromBlock: 1, ToBlock: 2,
				Mutations: []journal.Mutation{head, {Op: journal.OpAppend, Key: head.Key}},
			},
		},
		{
			name: "unknown kind",
			batch: journal.Batch{
				ChainID: 1, Number: 1, FromBlock: 1, ToBlock: 2,
				Mutations: []journal.Mutation{{Op: 5, Key: "k"}},
			},
		},
		{
			name: "no key",
			batch: journal.Batch{
				ChainID: 1, Number: 1, FromBlock: 1, ToBlock: 2,
				Mutations: []journal.Mutation{{Op: journal.OpReplace}},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			st := newStore(t)

			err := journal.Commit(context.Background(), st, &test.batch, options())
			require.ErrorIs(t, err, journal.ErrInvalidBatch)
			assert.Empty(t, dump(t, st), "nothing is written")
		})
	}
}

func TestCommitNeedsCursors(t *testing.T) {
	batch := &journal.Batch{ChainID: 1, Number: 1, FromBlock: 1, ToBlock: 2}

	require.Error(t, journal.Commit(context.Background(), newStore(t), batch, journal.Options{}))

	_, err := journal.Recover(context.Background(), newStore(t), 1, journal.Options{})
	require.Error(t, err)
}

// TestCrashRecovery kills a commit at different points and checks that
// Recover leaves the store exactly as an uninterrupted commit does.
func TestCrashRecovery(t *testing.T) {
	ctx := context.Background()

	isMutation := func(key string) bool {
		return key != spx.CursorKey(testChain) && !strings.Contains(key, "/j/")
	}

	countMutations := func(done []put) int {
		count := 0

		for _, p := range done {
			if isMutation(p.key) {
				count++
			}
		}

		return count
	}

	type crashPoint struct {
		name string
		// crashBefore gets the number of mutations of the batch.
		crashBefore func(total int) func(key string, done []put) bool
		// committed is false if the crash hits before the commit point.
		committed bool
	}

	points := []crashPoint{
		{
			name: "before the journal PUT",
			crashBefore: func(int) func(string, []put) bool {
				return func(string, []put) bool { return true }
			},
		},
		{
			name: "after the journal PUT",
			crashBefore: func(int) func(string, []put) bool {
				return func(_ string, done []put) bool { return len(done) >= 1 }
			},
			committed: true,
		},
		{
			name: "after half the mutations",
			crashBefore: func(total int) func(string, []put) bool {
				return func(_ string, done []put) bool { return countMutations(done) >= total/2 }
			},
			committed: true,
		},
		{
			name: "before the cursor",
			crashBefore: func(int) func(string, []put) bool {
				return func(key string, _ []put) bool { return key == spx.CursorKey(testChain) }
			},
			committed: true,
		},
	}

	for _, concurrency := range []int{1, 4, 32} {
		// The reference: two batches, no crash.
		reference := newStore(t)
		seed(t, reference)

		opts := options()
		opts.Concurrency = concurrency

		for number := uint64(1); number <= 2; number++ {
			require.NoError(t, journal.Commit(ctx, reference, buildBatch(t, reference, number), opts))
		}

		want := dump(t, reference)

		for _, point := range points {
			// The crash hits the first batch (appends only) or the second
			// (which also seals a chunk and rewrites a head).
			for crashAt := uint64(1); crashAt <= 2; crashAt++ {
				name := fmt.Sprintf("%s/batch %d/concurrency %d", point.name, crashAt, concurrency)

				t.Run(name, func(t *testing.T) {
					backing := newStore(t)
					seed(t, backing)

					for number := uint64(1); number < crashAt; number++ {
						require.NoError(t, journal.Commit(ctx, backing, buildBatch(t, backing, number), opts))
					}

					before := dump(t, backing)
					batch := buildBatch(t, backing, crashAt)
					appends, replaces := kinds(batch)
					require.Positive(t, appends)
					require.Positive(t, replaces)

					crashing := &crashStore{Store: backing, crashBefore: point.crashBefore(len(batch.Mutations))}
					require.ErrorIs(t, journal.Commit(ctx, crashing, batch, opts), errCrash)

					if point.committed {
						assert.NotEqual(t, before, dump(t, backing))
					}

					// Restart: recover, then go on computing.
					recovery, err := journal.Recover(ctx, backing, testChain, opts)
					require.NoError(t, err)
					assert.Equal(t, point.committed, recovery.Applied)
					assert.True(t, recovery.HasCursor)

					if !point.committed {
						assert.Equal(t, before, dump(t, backing), "an uncommitted batch leaves no trace")
						assert.Equal(t, crashAt-1, recovery.Cursor.Batch)
					} else {
						assert.Equal(t, journal.Position{Block: 100 + crashAt*10, Batch: crashAt}, recovery.Cursor)
					}

					// A second recovery finds nothing to do.
					again, err := journal.Recover(ctx, backing, testChain, opts)
					require.NoError(t, err)
					assert.False(t, again.Applied)
					assert.Equal(t, recovery.Cursor, again.Cursor)

					for number := recovery.Cursor.Batch + 1; number <= 2; number++ {
						require.NoError(t, journal.Commit(ctx, backing, buildBatch(t, backing, number), opts))
					}

					got := dump(t, backing)
					require.Equal(t, sortedKeys(want), sortedKeys(got))

					for key, data := range want {
						assert.Equal(t, data, got[key], "object %s differs", key)
					}
				})
			}
		}
	}
}

func sortedKeys(objects map[string][]byte) []string {
	keys := make([]string, 0, len(objects))
	for key := range objects {
		keys = append(keys, key)
	}

	slices.Sort(keys)

	return keys
}

func TestRecover(t *testing.T) {
	ctx := context.Background()

	t.Run("nothing was ever committed", func(t *testing.T) {
		recovery, err := journal.Recover(ctx, newStore(t), testChain, options())
		require.NoError(t, err)
		assert.Equal(t, journal.Recovery{}, recovery)
	})

	t.Run("first batch of a chain without a cursor", func(t *testing.T) {
		st := newStore(t)
		batch := &journal.Batch{
			ChainID: testChain, Number: 1, FromBlock: 5, ToBlock: 9,
			Mutations: []journal.Mutation{{
				Op: journal.OpReplace, Key: "v1/8453/a/aa", Data: []byte("x"),
				CacheControl: store.CacheHead, Public: true,
			}},
		}

		crashing := &crashStore{Store: st, crashBefore: func(_ string, done []put) bool {
			return len(done) >= 1
		}}
		require.ErrorIs(t, journal.Commit(ctx, crashing, batch, options()), errCrash)

		recovery, err := journal.Recover(ctx, st, testChain, options())
		require.NoError(t, err)
		assert.Equal(t, journal.Recovery{
			Cursor: journal.Position{Block: 9, Batch: 1}, HasCursor: true, Applied: true,
		}, recovery)

		data, _, err := st.Get(ctx, "v1/8453/a/aa")
		require.NoError(t, err)
		assert.Equal(t, []byte("x"), data)
	})

	t.Run("frozen chain is left alone", func(t *testing.T) {
		st := newStore(t)
		require.NoError(t, registry.WriteCursor(ctx, st, testChain,
			&registry.Cursor{Block: 7, Batch: 0, Time: fixedTime, Frozen: true}))

		// Even a journal that would continue the cursor is not applied.
		object, err := (&journal.Batch{ChainID: testChain, Number: 1, FromBlock: 8, ToBlock: 9}).Encode()
		require.NoError(t, err)

		_, err = st.Put(ctx, spx.JournalKey(testChain, 1), object, store.PutOptions{})
		require.NoError(t, err)

		recovery, err := journal.Recover(ctx, st, testChain, options())
		require.NoError(t, err)
		assert.Equal(t, journal.Recovery{
			Cursor: journal.Position{Block: 7, Frozen: true}, HasCursor: true,
		}, recovery)

		cursor, err := registry.ReadCursor(ctx, st, testChain)
		require.NoError(t, err)
		assert.True(t, cursor.Frozen)
	})

	mismatches := []struct {
		name  string
		batch journal.Batch
	}{
		{name: "another chain", batch: journal.Batch{ChainID: 1, Number: 4, FromBlock: 51, ToBlock: 60}},
		{name: "another batch", batch: journal.Batch{ChainID: testChain, Number: 5, FromBlock: 51, ToBlock: 60}},
		{
			name:  "blocks the cursor already covers",
			batch: journal.Batch{ChainID: testChain, Number: 4, FromBlock: 50, ToBlock: 60},
		},
	}

	for _, test := range mismatches {
		t.Run("journal of "+test.name+" is refused", func(t *testing.T) {
			st := newStore(t)
			require.NoError(t, registry.WriteCursor(ctx, st, testChain,
				&registry.Cursor{Block: 50, Batch: 3, Time: fixedTime}))

			object, err := test.batch.Encode()
			require.NoError(t, err)

			_, err = st.Put(ctx, spx.JournalKey(testChain, 4), object, store.PutOptions{})
			require.NoError(t, err)

			before := dump(t, st)

			_, err = journal.Recover(ctx, st, testChain, options())
			require.Error(t, err)
			assert.Equal(t, before, dump(t, st))
		})
	}

	t.Run("corrupt journal is an error", func(t *testing.T) {
		st := newStore(t)
		require.NoError(t, registry.WriteCursor(ctx, st, testChain,
			&registry.Cursor{Block: 50, Batch: 3, Time: fixedTime}))

		_, err := st.Put(ctx, spx.JournalKey(testChain, 4), []byte("garbage"), store.PutOptions{})
		require.NoError(t, err)

		_, err = journal.Recover(ctx, st, testChain, options())
		require.ErrorIs(t, err, journal.ErrBadJournal)
	})
}
