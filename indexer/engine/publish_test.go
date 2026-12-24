package engine

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
)

// seedFeed gives a chain a contract with one line and the feed that holds
// it.
func seedFeed(t *testing.T, st store.Store, chainID uint64, contract []byte, block uint64) {
	t.Helper()

	ctx := context.Background()

	account := ledger.New(chainID, contract, NewReader(st))
	account.SetInfo(&splitspb.Account{Type: splitspb.AccountType_ACCOUNT_TYPE_VESTING, CreatedBlock: block})

	line := &splitspb.Line{
		Kind: splitspb.EventKind_EVENT_KIND_VESTING_MODULE_CREATED, Block: block, Timestamp: blockTime(block),
		Amounts: []*splitspb.TokenAmount{{Token: account.Token(toyToken), Amount: []byte{1}}},
	}

	_, err := account.Append(ctx, line, nil)
	require.NoError(t, err)

	feed, err := ledger.LoadFeed(ctx, NewReader(st), chainID)
	require.NoError(t, err)
	require.NoError(t, feed.Append(ctx, account, line))

	named := tokenSource{string(toyToken): "OLD"}

	out, err := account.Files(ctx, named, nil)
	require.NoError(t, err)
	apply(t, st, out)

	out, err = feed.Files(ctx, named)
	require.NoError(t, err)
	apply(t, st, out)
}

// tokenSource names tokens by a table of symbols.
type tokenSource map[string]string

func (s tokenSource) Token(_ context.Context, address []byte) (*splitspb.Token, error) {
	symbol, ok := s[string(address)]
	if !ok {
		return nil, nil
	}

	return &splitspb.Token{Address: address, Symbol: &symbol}, nil
}

// TestStatusAndFeedOverAllChains runs one chain next to a frozen one and to
// one this process does not index at all.
func TestStatusAndFeedOverAllChains(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	seed(t, st)

	// xdai is indexed by this process, and frozen: its cursor says so.
	frozen := seedChain(t, st, 100)
	frozen.Frozen = true
	require.NoError(t, journal.WriteCursor(ctx, st, 100, frozen))
	seedFeed(t, st, 100, addr(0x700), 90)

	// Chain 10 is in the store and in its status, with an old line of its
	// own, but not one of this process's chains. The status entry of the
	// test chain is behind, and xdai has none.
	seedFeed(t, st, 10, addr(0x800), 400)

	other := status.Chain{ID: 10, Name: "optimism", Block: 400, BlockTime: 77, CommitTime: 88, Frozen: true}

	// A testnet with the newest line of all: it has its status and its own
	// feed, and no line in the feed over all chains.
	seedFeed(t, st, 11155111, addr(0x900), 900)

	testnet := status.Chain{ID: 11155111, Name: "sepolia", Block: 900, BlockTime: 99, CommitTime: 99}

	body, err := status.Encode([]status.Chain{
		other, {ID: testChainID, Name: "base", Block: 50, BlockTime: 1, CommitTime: 2}, testnet,
	})
	require.NoError(t, err)

	_, err = st.Put(ctx, files.StatusKey, body, store.PutOptions{})
	require.NoError(t, err)

	h := newHarness(t, st, scenarioConfig(), scenarioLogs(), 250)
	h.svc.chains = append(h.svc.chains, Chain{
		Info: chain.Info{Name: "xdai", ID: 100}, Contracts: fakeContracts{id: 100},
		Fetcher: &fakeFetcher{}, Head: &fakeHead{block: 500}, Caller: &fakeCaller{},
	})
	h.svc.cfg.UntilBlock = map[string]uint64{"base": 200}

	require.NoError(t, h.run(t))

	// One entry per chain, ordered by id: what the stored status said of
	// the chain that is not indexed here, what the cursors say of the rest.
	assert.Equal(t, []status.Chain{
		other,
		{
			ID: 100, Name: "xdai", Block: 100, BlockTime: blockTime(100), CommitTime: fixedUnix,
			Frozen: true,
		},
		{ID: testChainID, Name: "base", Block: 200, BlockTime: blockTime(200), CommitTime: fixedUnix},
		testnet,
	}, readStatus(t, st))
	require.Len(t, readFeed(t, st, files.FeedKey(11155111)).GetLines(), 1)

	// The lines of the three mainnets, the newest first.
	global := readFeed(t, st, files.GlobalFeedKey)
	assert.Zero(t, global.GetChunks())

	type line struct {
		chain uint64
		block uint64
	}

	got := make([]line, 0, 6)
	for _, entry := range global.GetLines() {
		got = append(got, line{entry.GetChain(), entry.GetLine().GetBlock()})
	}

	assert.Equal(t, []line{
		{10, 400}, {testChainID, 160}, {testChainID, 160}, {testChainID, 105}, {testChainID, 105},
		{100, 90},
	}, got)

	// The tokens of a line are named as in the feed of its chain.
	first := global.GetLines()[0].GetLine()
	require.Len(t, first.GetAmounts(), 1)
	assert.Equal(t, "OLD", global.GetTokens()[first.GetAmounts()[0].GetToken()].GetSymbol())

	// The frozen chain was not touched.
	assert.Equal(t, frozen, func() *status.Cursor {
		cursor, err := journal.ReadCursor(ctx, st, 100)
		require.NoError(t, err)

		return cursor
	}())
}

// TestStatusAndFeedIntervals: however many batches are committed, the two
// objects are written when they first differ and then not before their
// interval has passed; what is outstanding is written at the stop.
func TestStatusAndFeedIntervals(t *testing.T) {
	want, _ := reference(t)

	st := newStore(t)
	seed(t, st)

	recording := &crashStore{Store: st}
	h := newHarness(t, recording, scenarioConfig(), scenarioLogs(), 250)
	h.svc.statusEvery, h.svc.feedEvery = time.Hour, time.Hour
	require.NoError(t, h.run(t))

	counts := map[string]int{}
	for _, w := range recording.all() {
		counts[w.key]++
	}

	assert.Equal(t, 2, counts[files.StatusKey], "after the first commit and at the stop")
	assert.Equal(t, 2, counts[files.GlobalFeedKey])
	requireSameStore(t, want, dump(t, st))
}

// TestStatusAndFeedAreRestored: the two objects are derived. A store that
// lost them, or holds others, gets them back from a process that has
// nothing else to do.
func TestStatusAndFeedAreRestored(t *testing.T) {
	ctx := context.Background()
	want, _ := reference(t)

	tests := []struct {
		name   string
		damage func(t *testing.T, st store.Store)
	}{
		{"missing", func(t *testing.T, st store.Store) {
			t.Helper()
			require.NoError(t, st.Delete(ctx, files.StatusKey))
			require.NoError(t, st.Delete(ctx, files.GlobalFeedKey))
		}},
		{"behind", func(t *testing.T, st store.Store) {
			t.Helper()

			body, err := status.Encode([]status.Chain{{ID: testChainID, Name: "base", Block: 192}})
			require.NoError(t, err)

			_, err = st.Put(ctx, files.StatusKey, body, store.PutOptions{})
			require.NoError(t, err)

			feed, err := ledger.GlobalFeed(ctx, nil, nil)
			require.NoError(t, err)

			_, err = st.Put(ctx, feed.Key, feed.Body, store.PutOptions{})
			require.NoError(t, err)
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			st := newStore(t)
			seed(t, st)
			require.NoError(t, newHarness(t, st, scenarioConfig(), scenarioLogs(), 250).run(t))

			test.damage(t, st)

			h := newHarness(t, st, scenarioConfig(), scenarioLogs(), 250)
			require.NoError(t, h.run(t))
			assert.Empty(t, h.fetcher.recorded())
			requireSameStore(t, want, dump(t, st))
		})
	}
}

// countingStore records the reads and writes that reach it.
type countingStore struct {
	store.Store

	mu  sync.Mutex
	ops []storeOp
}

type storeOp struct {
	key   string
	write bool
	found bool
}

func (c *countingStore) Get(ctx context.Context, key string) ([]byte, string, error) {
	data, version, err := c.Store.Get(ctx, key)

	c.mu.Lock()
	c.ops = append(c.ops, storeOp{key: key, found: err == nil})
	c.mu.Unlock()

	return data, version, err
}

func (c *countingStore) Put(ctx context.Context, key string, data []byte, opts store.PutOptions) (string, error) {
	c.mu.Lock()
	c.ops = append(c.ops, storeOp{key: key, write: true})
	c.mu.Unlock()

	return c.Store.Put(ctx, key, data, opts)
}

func (c *countingStore) recorded() []storeOp {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.ops)
}

// TestServiceReadsThroughTheCache: with a local cache in front of the
// store, a file this process wrote or read is not read from the store
// again.
func TestServiceReadsThroughTheCache(t *testing.T) {
	ctx := context.Background()
	want, _ := reference(t)

	backing := newStore(t)
	seed(t, backing)

	counting := &countingStore{Store: backing}
	cacheDir := t.TempDir()

	cached, err := store.NewCached(ctx, counting, cacheDir, 1<<30, Cacheable)
	require.NoError(t, err)

	h := newHarness(t, cached, scenarioConfig(), scenarioLogs(), 250)
	require.NoError(t, h.run(t))
	requireSameStore(t, want, dump(t, backing))

	held := make(map[string]bool, 64)
	reads := 0

	for _, op := range counting.recorded() {
		if !Cacheable(op.key) {
			continue
		}

		if !op.write {
			reads++

			assert.False(t, held[op.key], "%s was read from the store although the cache held it", op.key)
		}

		if op.write || op.found {
			held[op.key] = true
		}
	}

	assert.Positive(t, reads, "what the import left is read once")

	// A second process over the same cache directory reads nothing but the
	// cursor, by which it knows the cache is good.
	counting.mu.Lock()
	counting.ops = nil
	counting.mu.Unlock()

	again, err := store.NewCached(ctx, counting, cacheDir, 1<<30, Cacheable)
	require.NoError(t, err)

	cfg := scenarioConfig()
	cfg.UntilBlock = map[string]uint64{"base": 210}

	logs := append(scenarioLogs(), toyLog(205, 0, 0, opFollowed, wallet, nil))
	require.NoError(t, newHarness(t, again, cfg, logs, 250).run(t))

	for _, op := range counting.recorded() {
		if !op.write && Cacheable(op.key) {
			assert.Equal(t, files.CursorKey(testChainID), op.key)
		}
	}

	// A store that something else wrote in the meantime is noticed by its
	// cursor: the cache gives up the chain and the files are read again.
	theirs := readCursor(t, backing)
	theirs.Time++
	require.NoError(t, journal.WriteCursor(ctx, backing, testChainID, theirs))

	counting.mu.Lock()
	counting.ops = nil
	counting.mu.Unlock()

	third, err := store.NewCached(ctx, counting, cacheDir, 1<<30, Cacheable)
	require.NoError(t, err)

	cfg.UntilBlock = map[string]uint64{"base": 220}
	logs = append(logs, toyLog(215, 0, 0, opFollowed, wallet, nil))
	require.NoError(t, newHarness(t, third, cfg, logs, 250).run(t))

	read := false

	for _, op := range counting.recorded() {
		if !op.write && op.key == files.HeadKey(testChainID, wallet) {
			read = true
		}
	}

	assert.True(t, read, "the wallet's head comes from the store, not from the stale cache")
}

// The status says who writes it and how the loops beside the chains are
// getting on, and is written again as a sign of life when nothing changed.
func TestStatusCarriesItsParts(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)

	recording := &crashStore{Store: st}
	p := newPublisher(quietLog(), recording, nil, time.Millisecond, time.Hour)

	pulled := uint64(111)
	p.parts = func() status.Parts {
		return status.Parts{
			Indexer:   &status.Indexer{Version: "abc1234", Started: 1000},
			Prices:    &status.Prices{Time: 50, DefiLlama: 49},
			Hints:     &status.Hints{Pulled: pulled, Pending: 2},
			Cache:     &status.Cache{WriteFailures: 3},
			Oversized: 4,
		}
	}

	chains := []status.Chain{{ID: 1, Name: "mainnet", Block: 5}}

	statusWrites := func() int {
		count := 0

		for _, w := range recording.all() {
			if w.key == files.StatusKey {
				count++
			}
		}

		return count
	}

	_, err := p.writeStatus(ctx, chains, true)
	require.NoError(t, err)
	require.Equal(t, 1, statusWrites())

	body, _, err := st.Get(ctx, files.StatusKey)
	require.NoError(t, err)

	var stored struct {
		Version int `json:"version"`
		Chains  []status.Chain
		Indexer struct {
			Version       string
			Started, Time uint64
		}
		Prices struct {
			Time, DefiLlama uint64
			CoinGecko       *uint64 `json:"coinGecko"`
		}
		Hints     struct{ Pulled, Checked, Pending, Waiting uint64 }
		Cache     struct{ WriteFailures uint64 }
		Oversized uint64
	}

	require.NoError(t, json.Unmarshal(body, &stored))
	assert.Equal(t, 1, stored.Version)
	assert.Equal(t, chains, stored.Chains)
	assert.Equal(t, "abc1234", stored.Indexer.Version)
	assert.Equal(t, uint64(1000), stored.Indexer.Started)
	assert.NotZero(t, stored.Indexer.Time)
	assert.Equal(t, uint64(49), stored.Prices.DefiLlama)
	assert.Nil(t, stored.Prices.CoinGecko, "a service that has not answered is absent")
	assert.Equal(t, uint64(111), stored.Hints.Pulled)
	assert.Equal(t, uint64(2), stored.Hints.Pending)
	assert.Equal(t, uint64(3), stored.Cache.WriteFailures)
	assert.Equal(t, uint64(4), stored.Oversized)

	// A reader that knows the chains only reads it as before.
	decoded, err := status.Decode(body)
	require.NoError(t, err)
	assert.Equal(t, chains, decoded.Chains)

	// Nothing changed and the last sign of life is recent: not written.
	_, err = p.writeStatus(ctx, chains, true)
	require.NoError(t, err)
	assert.Equal(t, 1, statusWrites())

	// Something changed: written.
	pulled = 222

	_, err = p.writeStatus(ctx, chains, true)
	require.NoError(t, err)
	assert.Equal(t, 2, statusWrites())

	// Nothing changed for a minute: written, as the sign of life.
	p.statusAt = time.Now().Add(-2 * statusHeartbeat)

	_, err = p.writeStatus(ctx, chains, false)
	require.NoError(t, err)
	assert.Equal(t, 3, statusWrites())
}
