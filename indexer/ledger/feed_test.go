package ledger

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

func feedOf(t *testing.T, store *memory, chain uint64, lines int, group int) *Feed {
	t.Helper()

	ctx := context.Background()

	feed, err := LoadFeed(ctx, store, chain)
	require.NoError(t, err)

	flush := func() {
		outputs, err := feed.Files(ctx, symbols{})
		require.NoError(t, err)

		store.apply(t, outputs)

		feed, err = LoadFeed(ctx, store, chain)
		require.NoError(t, err)
	}

	account := New(chain, addr(1), store)
	account.SetInfo(&splitspb.Account{Type: splitspb.AccountType_ACCOUNT_TYPE_SPLIT})

	for n := 0; n < lines; n++ {
		stored := line(account, uint64(n))
		stored.Seq = uint64(n)

		require.NoError(t, feed.Append(ctx, account, stored))

		if group > 0 && n%group == group-1 {
			flush()
		}
	}

	flush()

	return feed
}

func TestFeedFilesDoNotDependOnGrouping(t *testing.T) {
	once := newMemory()
	feedOf(t, once, testChain, 700, 0)

	for _, group := range []int{1, 13, 250} {
		store := newMemory()
		feedOf(t, store, testChain, 700, group)
		assert.Equal(t, once.objects, store.objects, "groups of %d", group)
	}

	var feed splitspb.Feed
	require.NoError(t, files.Decode(files.KindFeed, once.objects[files.FeedKey(testChain)], &feed))
	assert.GreaterOrEqual(t, len(feed.GetLines()), FeedLinesKept)
	assert.LessOrEqual(t, len(feed.GetLines()), FeedLinesMax)
	assert.Equal(t, uint64(699), feed.GetLines()[0].GetLine().GetSeq(), "the newest first")
	assert.Equal(t, addr(1), feed.GetLines()[0].GetContract())
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, feed.GetLines()[0].GetContractType())
	assert.Zero(t, feed.GetLines()[0].GetChain())
	require.Greater(t, feed.GetChunks(), uint32(1))

	total := len(feed.GetLines())

	for n := uint32(0); n < feed.GetChunks(); n++ {
		key := files.FeedChunkKey(testChain, n)

		var chunk splitspb.FeedChunk
		require.NoError(t, files.Decode(files.KindFeedChunk, once.objects[key], &chunk))
		assert.LessOrEqual(t, len(chunk.GetLines()), ChunkLines)
		assert.Equal(t, n < feed.GetChunks()-1, once.sealed[key])

		total += len(chunk.GetLines())

		token := chunk.GetLines()[0].GetLine().GetAmounts()[0].GetToken()
		assert.Len(t, chunk.GetTokens()[token].GetAddress(), 20)
	}

	assert.Equal(t, 700, total)
}

func TestGlobalFeed(t *testing.T) {
	ctx := context.Background()
	store := newMemory()

	// Chain 20 has the same lines as chain 10: equal times.
	first := feedOf(t, store, 10, 60, 0)
	second := feedOf(t, store, 20, 40, 0)

	output, err := GlobalFeed(ctx, []*Feed{second, first}, func(uint64) TokenSource { return symbols{} })
	require.NoError(t, err)
	assert.Equal(t, files.GlobalFeedKey, output.Key)

	var feed splitspb.Feed
	require.NoError(t, files.Decode(files.KindFeed, output.Body, &feed))
	require.Len(t, feed.GetLines(), GlobalFeedLines)
	assert.Zero(t, feed.GetChunks())

	assert.Equal(t, uint64(10), feed.GetLines()[0].GetChain(), "the newest line is chain 10's sixtieth")
	assert.Equal(t, uint64(59), feed.GetLines()[0].GetLine().GetSeq())
	assert.Equal(t, uint64(10), feed.GetLines()[20].GetChain(), "of two lines of one second, the lower chain first")
	assert.Equal(t, uint64(39), feed.GetLines()[20].GetLine().GetSeq())
	assert.Equal(t, uint64(20), feed.GetLines()[21].GetChain())
	assert.Equal(t, uint64(39), feed.GetLines()[21].GetLine().GetSeq())

	for _, stored := range feed.GetLines() {
		token := feed.GetTokens()[stored.GetLine().GetAmounts()[0].GetToken()]
		assert.Equal(t, addr(uint32(900+stored.GetLine().GetSeq()%40)), token.GetAddress())
	}
}

func TestFeedLess(t *testing.T) {
	a := &splitspb.FeedLine{Contract: addr(2), Line: &splitspb.Line{Block: 5, LogIndex: 1, Seq: 9}}
	b := &splitspb.FeedLine{Contract: addr(3), Line: &splitspb.Line{Block: 5, LogIndex: 1, Seq: 0}}
	c := &splitspb.FeedLine{Contract: addr(1), Line: &splitspb.Line{Block: 5, LogIndex: 2}}

	assert.True(t, FeedLess(a, b))
	assert.True(t, FeedLess(b, c))
	assert.False(t, FeedLess(c, a))
}

func TestHoldings(t *testing.T) {
	members := []*splitspb.Member{
		{Address: addr(2), Share: amount(600), Index: 0},
		{Address: addr(3), Share: amount(400), Index: 1},
		{Address: addr(4), Former: true},
	}

	holdings := Holdings(&splitspb.Split{Controller: addr(9), PendingController: make([]byte, 20)}, members)
	require.Len(t, holdings, 3)
	assert.Equal(t, splitspb.Role_ROLE_CONTROLLER, holdings[0].Role)
	assert.Equal(t, addr(3), holdings[2].Address)
	assert.Equal(t, uint32(1), holdings[2].Index)
	assert.Equal(t, amount(400), holdings[2].Share)
	assert.Equal(t, amount(1000), holdings[2].ShareTotal)

	holdings = Holdings(&splitspb.LiquidSplit{Split: addr(8)}, members[:2])
	require.Len(t, holdings, 2)
	assert.Equal(t, splitspb.Role_ROLE_HOLDER, holdings[0].Role)

	holdings = Holdings(&splitspb.Waterfall{
		NonWaterfallRecipient: make([]byte, 20),
		Tranches:              []*splitspb.Tranche{{Recipient: addr(2)}, {Recipient: addr(2)}},
	}, nil)
	require.Len(t, holdings, 2)
	assert.Equal(t, uint32(1), holdings[1].Index)

	holdings = Holdings(&splitspb.Swapper{Owner: addr(5), Beneficiary: addr(6)}, nil)
	require.Len(t, holdings, 2)
	assert.Equal(t, splitspb.Role_ROLE_BENEFICIARY, holdings[1].Role)

	holdings = Holdings(&splitspb.PassThroughWallet{Owner: make([]byte, 20), PassThroughAccount: addr(6)}, nil)
	require.Len(t, holdings, 1)
	assert.Equal(t, splitspb.Role_ROLE_PASS_THROUGH, holdings[0].Role)

	assert.Len(t, Holdings(&splitspb.Vesting{Beneficiary: addr(7)}, nil), 1)
	assert.Empty(t, Holdings(&splitspb.Oracle{}, nil))
	assert.Empty(t, Holdings(nil, nil))
}
