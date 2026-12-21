package feed

import (
	"context"
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

const chainID = 100

func entry(n int) *spxpb.FeedEntry {
	hash := make([]byte, 32)
	binary.BigEndian.PutUint64(hash[24:], uint64(n)*0x9e3779b97f4a7c15)

	contract := make([]byte, 20)
	binary.BigEndian.PutUint32(contract[16:], uint32(n%7))

	return &spxpb.FeedEntry{
		Contract: contract, AccountType: spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
		Timestamp: uint64(1_700_000_000 + n), TxHash: hash, LogIndex: uint64(n % 300), IdPrefix: "de",
	}
}

func apply(t *testing.T, st store.Store, f *Feed, batch uint64) []journal.Mutation {
	t.Helper()

	mutations, err := f.Commit(batch)
	require.NoError(t, err)

	for _, m := range mutations {
		assert.True(t, m.Public, "feeds are read by browsers")
		require.NoError(t, journal.Apply(context.Background(), st, m, batch))
	}

	return mutations
}

func requireFeed(t *testing.T, st store.Store, count int) {
	t.Helper()

	got, err := Latest(context.Background(), st, chainID, count+10)
	require.NoError(t, err)
	require.Len(t, got, count)

	for i, e := range got {
		if !proto.Equal(entry(count-1-i), e) {
			require.Failf(t, "entry differs", "position %d", i)
		}
	}
}

// Appended in batches of any size, a feed seals chunks of 1,000, keeps its
// newest entries in the head and reads back newest first.
func TestAppendSealAndRead(t *testing.T) {
	for _, perBatch := range []int{1, 7, 450, 1000, 3210} {
		t.Run(fmt.Sprintf("batches of %d", perBatch), func(t *testing.T) {
			ctx := context.Background()

			st, err := store.NewFS(t.TempDir())
			require.NoError(t, err)

			const total = 3210

			batch := uint64(0)

			for done := 0; done < total; {
				batch++

				f, err := Load(ctx, st, chainID)
				require.NoError(t, err)
				assert.Equal(t, uint64(done), f.Len())

				for i := 0; i < perBatch && done < total; i++ {
					require.NoError(t, f.Append(entry(done)))
					done++
				}

				apply(t, st, f, batch)
			}

			f, err := Load(ctx, st, chainID)
			require.NoError(t, err)
			assert.Equal(t, uint64(total), f.Len())
			assert.Equal(t, uint32(3), f.Chunks())
			assert.GreaterOrEqual(t, len(f.head), headKeep, "the head alone shows something")
			assert.Less(t, len(f.head), EntriesPerChunk+headKeep)
			assert.LessOrEqual(t, f.frames, maxHeadFrames+1)

			requireFeed(t, st, total)

			newest, err := Latest(ctx, st, chainID, 5)
			require.NoError(t, err)
			require.Len(t, newest, 5)
			assert.True(t, proto.Equal(entry(total-1), newest[0]))

			head, _, err := st.Get(ctx, spx.FeedKey(chainID))
			require.NoError(t, err)

			header, err := spx.ParseHeader(head)
			require.NoError(t, err)
			assert.Equal(t, spx.KindHead, header.Kind)

			chunk, _, err := st.Get(ctx, spx.FeedChunkKey(chainID, 0))
			require.NoError(t, err)

			header, err = spx.ParseHeader(chunk)
			require.NoError(t, err)
			assert.Equal(t, spx.KindChunk, header.Kind)
		})
	}
}

func TestCommitShapes(t *testing.T) {
	ctx := context.Background()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	f, err := Load(ctx, st, chainID)
	require.NoError(t, err)

	nothing, err := f.Commit(1)
	require.NoError(t, err)
	assert.Empty(t, nothing)

	// The seed of an import: 5,000 entries at once.
	f = New(chainID)
	for i := range SeedEntries {
		require.NoError(t, f.Append(entry(i)))
	}

	mutations := apply(t, st, f, 0)
	require.Len(t, mutations, 5, "four sealed chunks and the head")
	assert.Equal(t, "v1/100/feed/000000", mutations[0].Key)
	assert.Equal(t, store.CacheImmutable, mutations[0].CacheControl)
	assert.Equal(t, "v1/100/feed", mutations[4].Key)
	assert.Equal(t, store.CacheHead, mutations[4].CacheControl)
	requireFeed(t, st, SeedEntries)

	// One more entry is one appended frame.
	f, err = Load(ctx, st, chainID)
	require.NoError(t, err)
	assert.Equal(t, uint32(4), f.Chunks())
	require.NoError(t, f.Append(entry(SeedEntries)))

	mutations = apply(t, st, f, 1)
	require.Len(t, mutations, 1)
	assert.Equal(t, journal.OpAppend, mutations[0].Op)
	requireFeed(t, st, SeedEntries+1)

	// Applying it again changes nothing.
	require.NoError(t, journal.Apply(ctx, st, mutations[0], 1))
	requireFeed(t, st, SeedEntries+1)
}

func TestListedAndExcluded(t *testing.T) {
	contract := []byte{1}
	event := &spxpb.Event{Type: spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTION,
		Timestamp: 9, LogIndex: 3}
	event.SetID("de-0x" + fmt.Sprintf("%064x", 5) + "-3")

	listed := 0

	for value := range spxpb.AccountType_name {
		accountType := spxpb.AccountType(value)
		got := EntryOf(contract, accountType, event)

		if accountType == spxpb.AccountType_ACCOUNT_TYPE_USER ||
			accountType == spxpb.AccountType_ACCOUNT_TYPE_UNSPECIFIED {
			assert.Nil(t, got, accountType)

			continue
		}

		require.NotNil(t, got, accountType)
		assert.Equal(t, event.ID(), EventID(got))
		assert.Equal(t, accountType, got.GetAccountType())

		listed++
	}

	assert.Equal(t, 9, listed, "the nine contract account types")

	for _, excluded := range []spxpb.AccountEventType{
		spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_TRANSFER,
		spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_RECEIVED_TRANSFER,
		spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_TOKEN_WITHDRAWAL,
	} {
		assert.Nil(t, EntryOf(contract, spxpb.AccountType_ACCOUNT_TYPE_SPLIT,
			&spxpb.Event{Type: excluded}))
	}

	// A verbatim id stays verbatim even if the event knows its transaction.
	legacy := &spxpb.Event{RawId: "legacy-1", TxHash: []byte{1, 2}, LogIndex: 4, Timestamp: 7}
	got := EntryOf(contract, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, legacy)
	assert.Equal(t, "legacy-1", EventID(got))
	assert.Empty(t, got.GetTxHash())
	assert.Equal(t, uint64(4), got.GetLogIndex())

	raw := &spxpb.FeedEntry{RawId: "legacy"}
	assert.Equal(t, "legacy", EventID(raw))
	assert.Empty(t, EventID(&spxpb.FeedEntry{}))
}

func TestOrder(t *testing.T) {
	a := &spxpb.FeedEntry{Timestamp: 5, LogIndex: 9, RawId: "b"}
	b := &spxpb.FeedEntry{Timestamp: 6, LogIndex: 1, RawId: "a"}
	c := &spxpb.FeedEntry{Timestamp: 6, LogIndex: 2, RawId: "a"}
	d := &spxpb.FeedEntry{Timestamp: 6, LogIndex: 2, RawId: "b", Contract: []byte{2}}
	e := &spxpb.FeedEntry{Timestamp: 6, LogIndex: 2, RawId: "b", Contract: []byte{3}}

	entries := []*spxpb.FeedEntry{e, c, a, d, b}
	Sort(entries)
	assert.Equal(t, []*spxpb.FeedEntry{a, b, c, d, e}, entries)
}
