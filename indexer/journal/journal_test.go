package journal_test

import (
	"context"
	"encoding/binary"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/catalog"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
)

const testChain = 8453

func addr(n uint32) []byte {
	out := make([]byte, 20)
	binary.BigEndian.PutUint32(out[16:], n)

	return out
}

func newStore(t *testing.T) store.Store {
	t.Helper()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	return st
}

// reader reads the files of a store for package ledger.
type reader struct{ store store.Store }

func (r reader) Read(ctx context.Context, key string) ([]byte, bool, error) {
	file, _, err := r.store.Get(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return nil, false, nil
	}

	return file, err == nil, err
}

// noTokens knows nothing about any token.
type noTokens struct{}

func (noTokens) Token(context.Context, []byte) (*splitspb.Token, error) { return nil, nil }

// buildBatch computes a batch against the current content of the store, the
// way the indexer does: it loads the accounts it touches, changes them and
// collects their files. Sums accumulate and logs grow, so a batch computed
// over a half-applied one would give different bytes.
func buildBatch(t *testing.T, st store.Store, number uint64) *journal.Batch {
	t.Helper()

	ctx := context.Background()
	block := 100 + number*10
	token := addr(0x70)

	batch := &journal.Batch{
		Chain: testChain, Number: number, FromBlock: block - 9, ToBlock: block,
		BlockTime: 1_800_000_000 + block,
	}

	// Accounts 1..6 get one line per batch; account 1 gets thirty, so that
	// its head hands lines on to a chunk, and a detail. One account is new
	// in every batch.
	for _, n := range []uint32{1, 2, 3, 4, 5, 6, 100 + uint32(number)} {
		account, err := ledger.Load(ctx, reader{st}, testChain, addr(n))
		require.NoError(t, err)

		account.SetInfo(&splitspb.Account{Type: splitspb.AccountType_ACCOUNT_TYPE_USER, CreatedBlock: 1})
		require.NoError(t, account.UpdateTotal(ctx, token, block, func(total *splitspb.Total) {
			total.Earned, _ = ledger.Add(total.GetEarned(), false, bigInt(int64(n)*1000+int64(number)))
		}))

		lines := 1
		if n == 1 {
			lines = 30
		}

		for i := range lines {
			line := &splitspb.Line{
				Kind: splitspb.EventKind_EVENT_KIND_WITHDRAWAL, Block: block, LogIndex: uint32(i),
				Timestamp: batch.BlockTime,
				Amounts:   []*splitspb.TokenAmount{{Token: account.Token(token), Amount: []byte{byte(i + 1)}}},
			}

			var detail *splitspb.Detail
			if n == 1 && i == 0 {
				detail = &splitspb.Detail{Body: &splitspb.Detail_Amounts{Amounts: &splitspb.Amounts{
					Amounts: []*splitspb.TokenAmount{{Token: account.Token(token), Amount: []byte{9}}},
				}}}
			}

			_, err := account.Append(ctx, line, detail)
			require.NoError(t, err)
		}

		out, err := account.Files(ctx, noTokens{}, nil)
		require.NoError(t, err)

		batch.Files = append(batch.Files, out...)
	}

	previous, err := journal.ReadCursor(ctx, st, testChain)
	require.NoError(t, err)

	contracts := catalog.New(testChain)
	if previous != nil {
		contracts, err = catalog.Load(ctx, reader{st}, testChain, previous.Catalog)
		require.NoError(t, err)
	}

	contracts.AddContract(&splitspb.Contract{
		Address: addr(100 + uint32(number)), Type: splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
		CreatedBlock: block,
	})

	out, err := contracts.Files()
	require.NoError(t, err)

	batch.Files = append(batch.Files, out...)
	batch.Cursor = &status.Cursor{
		Block: block, BlockTime: batch.BlockTime, Batch: number, Time: 1_900_000_000 + number,
		Catalog: contracts.Size(),
	}

	return batch
}

// seed writes the cursor an import leaves behind.
func seed(t *testing.T, st store.Store) {
	t.Helper()

	require.NoError(t, journal.WriteCursor(context.Background(), st, testChain,
		&status.Cursor{Block: 100, BlockTime: 1_800_000_100, Time: 1_900_000_000}))
}

// dump reads every object of a store.
func dump(t *testing.T, st store.Store) map[string][]byte {
	t.Helper()

	ctx := context.Background()
	out := make(map[string][]byte, 64)

	require.NoError(t, st.List(ctx, "", func(key string) error {
		data, _, err := st.Get(ctx, key)
		out[key] = data

		return err
	}))

	return out
}

func requireSameStore(t *testing.T, want, got map[string][]byte) {
	t.Helper()

	keys := func(objects map[string][]byte) []string {
		out := make([]string, 0, len(objects))
		for key := range objects {
			out = append(out, key)
		}

		slices.Sort(out)

		return out
	}

	require.Equal(t, keys(want), keys(got), "the stores hold different keys")

	for key, data := range want {
		require.Equal(t, data, got[key], "object %s differs", key)
	}
}

type write struct {
	key    string
	opts   store.PutOptions
	remove bool
}

var errCrash = errors.New("injected crash")

// crashStore wraps a store. It records every write and removal and, once
// crashBefore says so for one of them, fails it and every operation after
// it, like a process that died at that point.
type crashStore struct {
	store.Store

	mu sync.Mutex
	// crashBefore is asked before each write with the writes done so far.
	crashBefore func(next write, done []write) bool
	writes      []write
	crashed     bool
}

func (c *crashStore) step(next write) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.crashed && c.crashBefore != nil && c.crashBefore(next, c.writes) {
		c.crashed = true
	}

	if c.crashed {
		return errCrash
	}

	c.writes = append(c.writes, next)

	return nil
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
	if err := c.step(write{key: key, opts: opts}); err != nil {
		return "", err
	}

	return c.Store.Put(ctx, key, data, opts)
}

func (c *crashStore) Delete(ctx context.Context, key string) error {
	if err := c.step(write{key: key, remove: true}); err != nil {
		return err
	}

	return c.Store.Delete(ctx, key)
}

func (c *crashStore) recorded() []write {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.writes)
}

func TestBatchRoundTrip(t *testing.T) {
	st := newStore(t)
	seed(t, st)

	batch := buildBatch(t, st, 1)
	batch.Files = append(batch.Files, ledger.Output{
		Key: files.MembersPageKey(testChain, addr(9), 2), Remove: true,
	})

	encoded, err := batch.Encode()
	require.NoError(t, err)

	again, err := batch.Encode()
	require.NoError(t, err)
	assert.Equal(t, encoded, again, "the same batch gives the same journal")

	// The journal is a file of the format, with keys below its prefix and
	// the cursor as its last entry.
	var stored splitspb.Journal
	require.NoError(t, files.Decode(files.KindJournal, encoded, &stored))
	require.Len(t, stored.GetPuts(), len(batch.Files)+1)
	assert.Equal(t, uint64(testChain), stored.GetChain())
	assert.Equal(t, uint64(1), stored.GetBatch())
	assert.Equal(t, batch.BlockTime, stored.GetBlockTime())

	var sealed, private, removed int

	for i, put := range stored.GetPuts() {
		assert.True(t, strings.HasPrefix(put.GetKey(), "8453/"), put.GetKey())
		assert.Equal(t, files.IsPrivate("v1/"+put.GetKey()), put.GetPrivate(), put.GetKey())

		if i < len(batch.Files) {
			assert.Equal(t, batch.Files[i].Key, "v1/"+put.GetKey())
		}

		if put.GetSealed() {
			sealed++
		}

		if put.GetPrivate() {
			private++
		}

		if put.GetRemove() {
			removed++

			assert.Empty(t, put.GetBody())
		}
	}

	assert.Equal(t, 1, sealed, "the detail")
	assert.Equal(t, 2, private, "the catalog chunk and the cursor")
	assert.Equal(t, 1, removed)
	assert.Equal(t, "8453/x/cursor", stored.GetPuts()[len(batch.Files)].GetKey())

	decoded, err := journal.Decode(encoded)
	require.NoError(t, err)
	assert.Equal(t, batch, decoded)
}

func TestEncodeRejects(t *testing.T) {
	head := files.HeadKey(testChain, addr(1))
	cursor := func() *status.Cursor { return &status.Cursor{Block: 110, Batch: 1} }
	valid := func() *journal.Batch {
		return &journal.Batch{
			Chain: testChain, Number: 1, FromBlock: 101, ToBlock: 110, Cursor: cursor(),
			Files: []ledger.Output{{Key: head, Kind: files.KindHead, Body: []byte("SX")}},
		}
	}

	_, err := valid().Encode()
	require.NoError(t, err)

	tests := []struct {
		name   string
		change func(*journal.Batch)
	}{
		{"batch 0", func(b *journal.Batch) { b.Number, b.Cursor.Batch = 0, 0 }},
		{"a range that ends before it starts", func(b *journal.Batch) { b.FromBlock = 111 }},
		{"no cursor", func(b *journal.Batch) { b.Cursor = nil }},
		{"a cursor of another batch", func(b *journal.Batch) { b.Cursor.Batch = 2 }},
		{"a cursor at another block", func(b *journal.Batch) { b.Cursor.Block = 109 }},
		{"no key", func(b *journal.Batch) { b.Files[0].Key = "" }},
		{"a key of another chain", func(b *journal.Batch) { b.Files[0].Key = files.HeadKey(1, addr(1)) }},
		{"the status of all chains", func(b *journal.Batch) { b.Files[0].Key = files.StatusKey }},
		{"the feed over all chains", func(b *journal.Batch) { b.Files[0].Key = files.GlobalFeedKey }},
		{"the cursor as a file", func(b *journal.Batch) { b.Files[0].Key = files.CursorKey(testChain) }},
		{"a journal as a file", func(b *journal.Batch) { b.Files[0].Key = files.JournalKey(testChain, 1) }},
		{"a file without content", func(b *journal.Batch) { b.Files[0].Body = nil }},
		{"a removal with content", func(b *journal.Batch) { b.Files[0].Remove = true }},
		{"a key twice", func(b *journal.Batch) { b.Files = append(b.Files, b.Files[0]) }},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			batch := valid()
			test.change(batch)

			_, err := batch.Encode()
			require.ErrorIs(t, err, journal.ErrInvalidBatch)

			st := &crashStore{Store: newStore(t)}
			require.ErrorIs(t, journal.Commit(context.Background(), st, batch, journal.Options{}),
				journal.ErrInvalidBatch)
			assert.Empty(t, st.recorded(), "nothing is written")
		})
	}

	t.Run("too large", func(t *testing.T) {
		batch := valid()
		batch.Files[0].Body = make([]byte, journal.MaxBytes)

		st := &crashStore{Store: newStore(t)}
		require.ErrorIs(t, journal.Commit(context.Background(), st, batch, journal.Options{}),
			journal.ErrTooLarge)
		assert.Empty(t, st.recorded(), "nothing is written")
	})
}

func TestDecodeRejects(t *testing.T) {
	encode := func(stored *splitspb.Journal) []byte {
		out, err := files.Encode(files.KindJournal, "test", stored)
		require.NoError(t, err)

		return out
	}

	cursor, err := status.EncodeCursor(&status.Cursor{Block: 110, Batch: 1})
	require.NoError(t, err)

	head, err := files.Encode(files.KindHead, "test", &splitspb.Head{})
	require.NoError(t, err)

	valid := func() *splitspb.Journal {
		return &splitspb.Journal{
			Chain: testChain, Batch: 1, FromBlock: 101, ToBlock: 110,
			Puts: []*splitspb.Journal_Put{
				{Key: "8453/a/" + strings.Repeat("0", 40), Body: head},
				{Key: "8453/x/cursor", Body: cursor, Private: true},
			},
		}
	}

	_, err = journal.Decode(encode(valid()))
	require.NoError(t, err)

	tests := []struct {
		name    string
		journal func() []byte
	}{
		{"not a file", func() []byte { return []byte("journal") }},
		{"a file of another kind", func() []byte { return head }},
		{"no entries", func() []byte {
			stored := valid()
			stored.Puts = nil

			return encode(stored)
		}},
		{"no cursor", func() []byte {
			stored := valid()
			stored.Puts = stored.Puts[:1]

			return encode(stored)
		}},
		{"a cursor that is not one", func() []byte {
			stored := valid()
			stored.Puts[1].Body = []byte("{")

			return encode(stored)
		}},
		{"a cursor of another batch", func() []byte {
			stored := valid()
			stored.Batch = 2

			return encode(stored)
		}},
		{"content that is not a file", func() []byte {
			stored := valid()
			stored.Puts[0].Body = []byte("head")

			return encode(stored)
		}},
		{"a key of another chain", func() []byte {
			stored := valid()
			stored.Puts[0].Key = "1/a/" + strings.Repeat("0", 40)

			return encode(stored)
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := journal.Decode(test.journal())
			require.ErrorIs(t, err, journal.ErrMalformed)
		})
	}
}
