package chain

import (
	"context"
	"net/http"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/pk910/splits-explorer/indexer/rpc"
	"github.com/pk910/splits-explorer/indexer/rpc/rpctest"
)

var (
	splitUpdated = topicOf("SplitUpdated((address[],uint256[],uint256,uint16))")
	setPaused    = topicOf("SetPaused(bool)")
	otherTopic   = topicOf("SomethingElse(uint256)")
)

func TestFetchOrderAndTimestamps(t *testing.T) {
	for _, withTimestamps := range []bool{false, true} {
		name := "timestamps from block headers"
		if withTimestamps {
			name = "timestamps in the logs"
		}

		t.Run(name, func(t *testing.T) {
			fix := newFixture(t)
			fix.chain.withTimestamps = withTimestamps

			splitMain, factory := addr(1001), addr(1002)
			wallet, swapper, stranger := addr(1), addr(2), addr(3)
			tracked := fakeTracked{string(wallet): KindSplitWalletV2, string(swapper): KindSwapper}

			// Added out of order, spread over queries of both passes.
			fix.chain.emit(520, 3, wallet, []byte{1}, splitUpdated)
			fix.chain.emit(510, 0, splitMain, []byte{2}, otherTopic)
			fix.chain.emit(520, 1, swapper, []byte{3}, setPaused)
			fix.chain.emit(520, 2, factory, []byte{4}, otherTopic)
			fix.chain.emit(530, 7, stranger, []byte{5}, splitUpdated) // not followed
			fix.chain.emit(530, 9, wallet, []byte{6}, setPaused)
			fix.chain.emit(510, 4, splitMain, nil, otherTopic)
			fix.chain.emit(499, 0, splitMain, nil, otherTopic) // before the range
			fix.chain.emit(601, 0, splitMain, nil, otherTopic) // after the range
			fix.chain.emit(600, 250, wallet, nil, splitUpdated, pad32([]byte{9}))

			logs, _, err := fix.fetcher(t, FetcherConfig{}).Fetch(context.Background(), 500, 600, 0, tracked)
			require.NoError(t, err)

			assert.Equal(t, []uint64{510_000, 510_004, 520_001, 520_002, 520_003, 530_009, 600_250}, positions(logs))

			for i := range logs {
				assert.Equal(t, timestampOf(logs[i].Block), logs[i].Timestamp)
				assert.Equal(t, txHashOf(logs[i].Block, logs[i].LogIndex), logs[i].TxHash)
				assert.Equal(t, uint32(logs[i].LogIndex/2), logs[i].TxIndex)
			}

			assert.Equal(t, Log{
				Address: wallet, Topics: [][]byte{splitUpdated, pad32([]byte{9})}, Data: []byte{},
				Block: 600, Timestamp: timestampOf(600), TxHash: txHashOf(600, 250), TxIndex: 125, LogIndex: 250,
			}, logs[6])
			assert.Equal(t, []byte{3}, logs[2].Data)

			if withTimestamps {
				assert.Empty(t, fix.chain.blocksAsked())

				return
			}

			// One lookup per distinct block, all in one batch.
			assert.Equal(t, []uint64{510, 520, 530, 600}, sorted(fix.chain.blocksAsked()))
			assert.Equal(t, 1, countBatches(fix.server, 4))
		})
	}
}

func sorted(values []uint64) []uint64 {
	out := append([]uint64(nil), values...)

	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}

	return out
}

func countBatches(server *rpctest.Server, size int) int {
	count := 0

	for _, batch := range server.Batches() {
		if batch == size {
			count++
		}
	}

	return count
}

// A contract that is created and used in the same range: pass 1 finds the
// creation, pass 2 of the same range already asks for the new contract.
func TestFetchTwoPasses(t *testing.T) {
	tests := []struct {
		name     string
		maxRange uint64
	}{
		{"one range", 0},
		// The creation and the later use fall into different sub-ranges:
		// what a range found must still be followed in the next ones.
		{"split into ranges of 2 blocks", 2},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fix := newFixture(t)

			factory, swapperFactory := addr(1002), addr(1003)
			wallet, swapper, stranger, old := addr(1), addr(2), addr(3), addr(4)

			// A wallet created at log 5 of block 510 and updated at log 6 of
			// the same block (the factory configures it in the same
			// transaction), and again later.
			fix.chain.created(510, 5, factory, wallet, KindSplitWalletV2)
			fix.chain.emit(510, 6, wallet, []byte{1}, splitUpdated)
			fix.chain.emit(515, 0, wallet, []byte{2}, splitUpdated)
			// A swapper created and paused in the same block.
			fix.chain.created(512, 1, swapperFactory, swapper, KindSwapper)
			fix.chain.emit(512, 2, swapper, []byte{3}, setPaused)
			// An event the handlers do not know is not asked for.
			fix.chain.emit(516, 0, swapper, []byte{4}, otherTopic)
			// The same events from contracts nobody follows.
			fix.chain.emit(510, 7, stranger, nil, splitUpdated)
			fix.chain.emit(512, 3, stranger, nil, setPaused)
			// A wallet followed since before the range.
			fix.chain.emit(511, 0, old, nil, splitUpdated)

			tracked := fakeTracked{string(old): KindSplitWalletV2}

			logs, _, err := fix.fetcher(t, FetcherConfig{MaxLogRange: test.maxRange}).
				Fetch(context.Background(), 505, 520, 0, tracked)
			require.NoError(t, err)

			assert.Equal(t,
				[]uint64{510_005, 510_006, 511_000, 512_001, 512_002, 515_000}, positions(logs))

			// The discoverer saw the logs of pass 1 only, in order.
			assert.Equal(t, []uint64{510_005, 512_001}, fix.discoverer.seen)

			// The caller's set is not changed.
			assert.Len(t, tracked, 1)
		})
	}
}

// Without the second pass the logs of a contract created in the range are
// lost: that is why there is one, shown with a query plan that has none.
func TestFetchSinglePassMissesNewContracts(t *testing.T) {
	fix := newFixture(t)

	wallet := addr(1)
	fix.chain.created(510, 5, addr(1002), wallet, KindSplitWalletV2)
	fix.chain.emit(510, 6, wallet, nil, splitUpdated)

	plan := DefaultQueries(fix.contracts)
	for i := range plan {
		plan[i].Pass = 1
	}

	logs, _, err := fix.fetcher(t, FetcherConfig{Queries: plan}).Fetch(context.Background(), 505, 520, 0, fakeTracked{})
	require.NoError(t, err)
	assert.Equal(t, []uint64{510_005}, positions(logs))
}

func TestFetchNarrowsOnRangeLimit(t *testing.T) {
	fix := newFixture(t)
	fix.chain.maxRange = 1000
	fix.chain.withTimestamps = true

	splitMain := addr(1001)
	want := make([]uint64, 0, 64)

	for block := uint64(2000); block < 22_000; block += 333 {
		fix.chain.emit(block, 1, splitMain, nil, otherTopic)
		want = append(want, block*1000+1)
	}

	fetcher := fix.fetcher(t, FetcherConfig{MaxLogRange: 16_000})

	logs, _, err := fetcher.Fetch(context.Background(), 2000, 21_999, 0, fakeTracked{})
	require.NoError(t, err)
	assert.Equal(t, want, positions(logs))

	refused, widest := 0, uint64(0)

	for _, query := range fix.chain.seen() {
		if query.refused {
			refused++

			continue
		}

		widest = max(widest, query.width())
	}

	// 16000, 8000, 4000 and 2000 are refused, 1000 works; then the fetcher
	// closes in on the limit instead of doubling into it again.
	assert.LessOrEqual(t, refused, 6)
	assert.LessOrEqual(t, widest, uint64(1000))
	assert.GreaterOrEqual(t, widest, uint64(800))
	assert.LessOrEqual(t, len(fix.chain.seen()), 40)

	// The width is remembered: the next call is not refused at all.
	fix.chain.reset()

	logs, _, err = fetcher.Fetch(context.Background(), 2000, 21_999, 0, fakeTracked{})
	require.NoError(t, err)
	assert.Equal(t, want, positions(logs))

	for _, query := range fix.chain.seen() {
		assert.False(t, query.refused, "blocks %d..%d", query.from, query.to)
	}
}

func TestFetchNarrowsOnResultLimit(t *testing.T) {
	for _, suggest := range []bool{false, true} {
		name := "halving"
		if suggest {
			name = "range proposed by the provider"
		}

		t.Run(name, func(t *testing.T) {
			fix := newFixture(t)
			fix.chain.maxResults = 5
			fix.chain.suggest = suggest
			fix.chain.withTimestamps = true

			splitMain := addr(1001)
			want := make([]uint64, 0, 64)

			// Quiet blocks, then a burst of 40 logs in 20 blocks, then quiet.
			fix.chain.emit(1100, 0, splitMain, nil, otherTopic)
			want = append(want, 1100_000)

			for block := uint64(5000); block < 5020; block++ {
				fix.chain.emit(block, 0, splitMain, nil, otherTopic)
				fix.chain.emit(block, 1, splitMain, nil, otherTopic)
				want = append(want, block*1000, block*1000+1)
			}

			fix.chain.emit(8999, 3, splitMain, nil, otherTopic)
			want = append(want, 8999_003)

			fetcher := fix.fetcher(t, FetcherConfig{MaxLogRange: 4096})

			logs, _, err := fetcher.Fetch(context.Background(), 1000, 9000, 0, fakeTracked{})
			require.NoError(t, err)
			assert.Equal(t, want, positions(logs))

			// After the burst the range grows again.
			seen := fix.chain.seen()
			assert.Greater(t, seen[len(seen)-1].width(), uint64(100))
			assert.Less(t, len(seen), 120)
		})
	}
}

func TestFetchGivesUpOnOneBlock(t *testing.T) {
	fix := newFixture(t)
	fix.chain.maxResults = 2
	fix.chain.suggest = true

	for index := uint64(0); index < 3; index++ {
		fix.chain.emit(700, index, addr(1001), nil, otherTopic)
	}

	_, _, err := fix.fetcher(t, FetcherConfig{}).Fetch(context.Background(), 600, 800, 0, fakeTracked{})
	require.ErrorIs(t, err, rpc.ErrTooManyResults)
	require.ErrorContains(t, err, "blocks 700..700")
}

func TestFetchAddressGroups(t *testing.T) {
	fix := newFixture(t)
	fix.chain.withTimestamps = true

	tracked := make(fakeTracked, 1300)
	for i := 1; i <= 1202; i++ {
		tracked[string(addr(i))] = KindLiquidSplit
	}

	fix.chain.emit(510, 0, addr(1), nil, otherTopic)
	fix.chain.emit(511, 0, addr(700), nil, otherTopic)
	fix.chain.emit(512, 0, addr(1201), nil, otherTopic)
	fix.chain.emit(513, 0, addr(1202), nil, otherTopic)

	logs, _, err := fix.fetcher(t, FetcherConfig{}).Fetch(context.Background(), 500, 600, 0, tracked)
	require.NoError(t, err)
	assert.Equal(t, []uint64{510_000, 511_000, 512_000, 513_000}, positions(logs))

	sizes := make([]int, 0, 4)
	for _, query := range fix.chain.seen() {
		sizes = append(sizes, query.addresses)
	}

	// Pass 1: the three fixed contracts. Pass 2: 1202 liquid splits in
	// groups of at most 500. No other contract is followed, so nothing is
	// asked by signature.
	assert.Equal(t, []int{3, 500, 500, 202}, sizes)

	fix.chain.reset()

	_, _, err = fix.fetcher(t, FetcherConfig{MaxAddressesPerQuery: 100}).Fetch(context.Background(), 500, 600, 0, tracked)
	require.NoError(t, err)
	assert.Len(t, fix.chain.seen(), 1+13)
}

func TestFetchRespectsStartBlocks(t *testing.T) {
	fix := newFixture(t)
	fix.chain.withTimestamps = true

	fetcher := fix.fetcher(t, FetcherConfig{})

	// Before the first contract exists nothing is asked.
	logs, _, err := fetcher.Fetch(context.Background(), 0, 99, 0, fakeTracked{})
	require.NoError(t, err)
	assert.Empty(t, logs)
	assert.Empty(t, fix.chain.seen())

	// SplitMain starts at 100, the factories at 200 and 300.
	for _, test := range []struct {
		from, to  uint64
		addresses int
	}{{50, 150, 1}, {150, 250, 2}, {250, 300, 3}, {301, 400, 3}} {
		fix.chain.reset()

		_, _, err = fetcher.Fetch(context.Background(), test.from, test.to, 0, fakeTracked{})
		require.NoError(t, err)
		require.Len(t, fix.chain.seen(), 1)
		assert.Equal(t, test.addresses, fix.chain.seen()[0].addresses)
	}
}

func TestFetchFailover(t *testing.T) {
	fix := newFixture(t)
	fix.chain.emit(510, 0, addr(1001), nil, otherTopic)

	// A second endpoint for the same chain, preferred, that is down.
	broken := rpctest.NewServer(t, fix.chain.handle)
	broken.FailNext(-1, http.StatusBadGateway, nil, "")

	logger := logrus.New()
	logger.SetLevel(logrus.PanicLevel)

	client, err := rpc.NewClient(logger, &rpc.Config{
		Endpoints: []rpc.EndpointConfig{
			{URL: rpc.Endpoint(broken.URL())}, {URL: rpc.Endpoint(fix.server.URL()), Priority: 2},
		},
		RequestsPerSecond: -1,
	})
	require.NoError(t, err)

	fetcher, err := NewLogFetcher(logger, client, fix.contracts, fix.discoverer, &FetcherConfig{})
	require.NoError(t, err)

	logs, _, err := fetcher.Fetch(context.Background(), 500, 600, 0, fakeTracked{})
	require.NoError(t, err)
	assert.Equal(t, []uint64{510_000}, positions(logs))
	assert.Equal(t, timestampOf(510), logs[0].Timestamp)
	assert.Equal(t, 1, broken.Requests())
}

// The default query plan also covers vesting and waterfall modules, and
// liquid splits that announce themselves with
// CreateLiquidSplit whoever created them.
func TestFetchModulesAndLiquidSplits(t *testing.T) {
	fix := newFixture(t)
	fix.chain.withTimestamps = true
	fix.contracts = &Config{
		Name: "base", ID: 8453,
		NativeToken: NativeToken{Symbol: "ETH", Decimals: 18},
		Finality:    Finality{Mode: FinalityFinalized},
		Contracts: []FixedContract{
			{Source: SourceSplitMain, Address: hex0x(addr(1001)), StartBlock: 100},
			{Source: SourceLiquidSplitFactory, Address: hex0x(addr(1004)), StartBlock: 505},
		},
	}
	require.NoError(t, fix.contracts.Validate())

	vesting, waterfall, liquid, stranger := addr(1), addr(2), addr(3), addr(4)
	createLiquidSplit := topicOf("CreateLiquidSplit(address)")

	fix.chain.emit(510, 0, vesting, nil, topicOf("ReleaseFromVestingStream(uint256,uint256)"))
	fix.chain.emit(511, 0, waterfall, nil, topicOf("WaterfallFunds(address[],uint256[],uint256)"))
	// CreateLiquidSplit comes from the new liquid split itself; the
	// discoverer follows the emitter.
	fix.chain.emit(512, 0, liquid, nil, createLiquidSplit)
	fix.chain.emit(512, 1, liquid, nil, otherTopic)
	fix.chain.emit(513, 0, stranger, nil, otherTopic)

	tracked := fakeTracked{string(vesting): KindVestingModule, string(waterfall): KindWaterfallModule}

	fetcher, err := NewLogFetcher(logrus.New(), fix.client, fix.contracts,
		emitterDiscoverer{topic: createLiquidSplit, kind: KindLiquidSplit}, &FetcherConfig{})
	require.NoError(t, err)

	logs, _, err := fetcher.Fetch(context.Background(), 506, 600, 0, tracked)
	require.NoError(t, err)
	assert.Equal(t, []uint64{510_000, 511_000, 512_000, 512_001}, positions(logs))

	// Before the liquid split factory exists nothing is asked by signature.
	fix.chain.reset()

	_, _, err = fetcher.Fetch(context.Background(), 400, 504, 0, fakeTracked{})
	require.NoError(t, err)

	for _, query := range fix.chain.seen() {
		assert.NotZero(t, query.addresses)
	}

	// The query plan is data: a query can be added without touching the fetcher.
	plan := append(DefaultQueries(fix.contracts), Query{
		Name: "an event of any contract", Pass: 2, Mode: QueryBySignature, Events: []string{"SomethingElse(uint256)"},
	})

	extended, err := NewLogFetcher(logrus.New(), fix.client, fix.contracts,
		emitterDiscoverer{topic: createLiquidSplit, kind: KindLiquidSplit}, &FetcherConfig{Queries: plan})
	require.NoError(t, err)

	logs, _, err = extended.Fetch(context.Background(), 506, 600, 0, tracked)
	require.NoError(t, err)
	assert.Equal(t, []uint64{510_000, 511_000, 512_000, 512_001, 513_000}, positions(logs))
}

// emitterDiscoverer follows the contract that emits an event.
type emitterDiscoverer struct {
	topic []byte
	kind  Kind
}

func (d emitterDiscoverer) Discover(log *Log) ([]NewContract, error) {
	if len(log.Topics) == 0 || string(log.Topics[0]) != string(d.topic) {
		return nil, nil
	}

	return []NewContract{{Address: log.Address, Kind: d.kind}}, nil
}

// A node that takes no log query without an address is asked for the
// followed contracts by address, with the same topics, and not asked by
// signature again for a while.
func TestFetchByAddressWhereTheNodeWantsOne(t *testing.T) {
	fix := newFixture(t)
	fix.chain.withTimestamps = true
	fix.chain.needAddress = true

	old, fresh := addr(1), addr(2)
	tracked := fakeTracked{string(old): KindSplitWalletV2}

	fix.chain.emit(510, 0, old, nil, splitUpdated)
	fix.chain.emit(510, 1, old, nil, otherTopic) // not an event the handlers know
	fix.chain.created(511, 0, addr(1002), fresh, KindSplitWalletV2)
	fix.chain.emit(511, 1, fresh, nil, setPaused)

	fetcher := fix.fetcher(t, FetcherConfig{})

	logs, _, err := fetcher.Fetch(context.Background(), 500, 600, 0, tracked)
	require.NoError(t, err)
	assert.Equal(t, []uint64{510_000, 511_000, 511_001}, positions(logs))

	refused := 0

	for _, query := range fix.chain.seen() {
		if query.refused {
			refused++
		}
	}

	assert.Positive(t, refused)

	fix.chain.reset()

	_, _, err = fetcher.Fetch(context.Background(), 601, 700, 0, tracked)
	require.NoError(t, err)

	for _, query := range fix.chain.seen() {
		assert.False(t, query.refused, "no query by signature while the refusal is remembered")
		assert.NotZero(t, query.addresses)
	}
}

// One query by signature covers the created contracts however many there
// are; only liquid splits are asked for by address.
func TestFetchManyContractsWithOneQuery(t *testing.T) {
	fix := newFixture(t)
	fix.chain.withTimestamps = true

	tracked := make(fakeTracked, 3100)
	for i := 1; i <= 3000; i++ {
		tracked[string(addr(i))] = KindSwapper
	}

	tracked[string(addr(5000))] = KindLiquidSplit

	fix.chain.emit(510, 0, addr(1), nil, setPaused)
	fix.chain.emit(511, 0, addr(2999), nil, topicOf("SetOracle(address)"))
	fix.chain.emit(511, 1, addr(9000), nil, setPaused) // not followed
	fix.chain.emit(512, 0, addr(5000), nil, otherTopic)

	logs, _, err := fix.fetcher(t, FetcherConfig{}).Fetch(context.Background(), 500, 600, 0, tracked)
	require.NoError(t, err)
	assert.Equal(t, []uint64{510_000, 511_000, 512_000}, positions(logs))

	sizes := make([]int, 0, 3)
	for _, query := range fix.chain.seen() {
		sizes = append(sizes, query.addresses)
	}

	// The fixed contracts, the liquid split, and everything else at once.
	assert.Equal(t, []int{3, 1, 0}, sizes)
}

// An answer by signature that is too large although the range is narrow is
// asked for by address.
func TestFetchByAddressWhereTheAnswerIsTooLarge(t *testing.T) {
	fix := newFixture(t)
	fix.chain.withTimestamps = true
	fix.chain.maxResults = 3

	wallet := addr(1)
	tracked := fakeTracked{string(wallet): KindSplitWalletV2}

	for i := uint64(0); i < 5; i++ {
		fix.chain.emit(510, i, addr(9000), nil, setPaused)
	}

	fix.chain.emit(510, 5, wallet, nil, setPaused)

	logs, _, err := fix.fetcher(t, FetcherConfig{}).Fetch(context.Background(), 510, 510, 0, tracked)
	require.NoError(t, err)
	assert.Equal(t, []uint64{510_005}, positions(logs))
}

// A Fetch that fails part of the way keeps what it has: the next one from
// the same block asks only for the rest.
func TestFetchTakesUpAFailedFetch(t *testing.T) {
	fix := newFixture(t)
	fix.chain.withTimestamps = true
	fix.chain.maxRange = 100

	wallet := addr(1)
	tracked := fakeTracked{string(wallet): KindSplitWalletV2}

	fix.chain.emit(510, 0, wallet, nil, splitUpdated)
	fix.chain.emit(790, 0, wallet, nil, setPaused)

	fetcher := fix.fetcher(t, FetcherConfig{MaxLogRange: 100})

	fix.chain.failFrom = 700

	_, _, err := fetcher.Fetch(context.Background(), 500, 799, 0, tracked)
	require.Error(t, err)

	fix.chain.failFrom = 0
	fix.chain.reset()

	logs, _, err := fetcher.Fetch(context.Background(), 500, 799, 0, tracked)
	require.NoError(t, err)
	assert.Equal(t, []uint64{510_000, 790_000}, positions(logs))

	for _, query := range fix.chain.seen() {
		assert.GreaterOrEqual(t, query.from, uint64(700), "blocks that were fetched are not asked for again")
	}
}

func TestFetchDropsRepeatedLogs(t *testing.T) {
	fix := newFixture(t)
	fix.chain.withTimestamps = true

	fix.chain.emit(510, 0, addr(1001), nil, otherTopic)
	fix.chain.emit(510, 1, addr(1001), nil, otherTopic)

	// Two queries that return the same logs.
	plan := []Query{
		{Name: "a", Pass: 1, Mode: QueryByAddress, Sources: []Source{SourceSplitMain}},
		{Name: "b", Pass: 2, Mode: QueryByAddress, Sources: []Source{SourceSplitMain, SourcePullSplitFactory}},
	}

	logs, _, err := fix.fetcher(t, FetcherConfig{Queries: plan}).Fetch(context.Background(), 500, 600, 0, fakeTracked{})
	require.NoError(t, err)
	assert.Equal(t, []uint64{510_000, 510_001}, positions(logs))
}

func TestFetchErrors(t *testing.T) {
	t.Run("reversed range", func(t *testing.T) {
		fix := newFixture(t)

		_, _, err := fix.fetcher(t, FetcherConfig{}).Fetch(context.Background(), 10, 9, 0, fakeTracked{})
		require.Error(t, err)

		_, _, err = fix.fetcher(t, FetcherConfig{}).Fetch(context.Background(), 1, 2, 0, nil)
		require.Error(t, err)
	})

	t.Run("removed log", func(t *testing.T) {
		fix := newFixture(t)
		fix.chain.removed = true
		fix.chain.emit(510, 0, addr(1001), nil, otherTopic)

		_, _, err := fix.fetcher(t, FetcherConfig{}).Fetch(context.Background(), 500, 600, 0, fakeTracked{})
		require.ErrorContains(t, err, "removed log")
	})

	t.Run("discoverer fails", func(t *testing.T) {
		fix := newFixture(t)
		fix.discoverer.fail = true
		fix.chain.emit(510, 0, addr(1001), nil, otherTopic)

		_, _, err := fix.fetcher(t, FetcherConfig{}).Fetch(context.Background(), 500, 600, 0, fakeTracked{})
		require.ErrorContains(t, err, "cannot decode log")
	})

	t.Run("node down", func(t *testing.T) {
		fix := newFixture(t)
		fix.server.FailNext(-1, http.StatusBadGateway, nil, "")

		_, _, err := fix.fetcher(t, FetcherConfig{}).Fetch(context.Background(), 500, 600, 0, fakeTracked{})
		require.ErrorIs(t, err, rpc.ErrUnavailable)
	})

	t.Run("cancelled", func(t *testing.T) {
		fix := newFixture(t)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, _, err := fix.fetcher(t, FetcherConfig{}).Fetch(ctx, 500, 600, 0, fakeTracked{})
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("configuration", func(t *testing.T) {
		fix := newFixture(t)
		logger := logrus.New()

		bad := []FetcherConfig{
			{MaxAddressesPerQuery: 501},
			{MaxAddressesPerQuery: -1},
			{Queries: []Query{{Name: "", Pass: 1, Mode: QueryByAddress, Sources: []Source{SourceSplitMain}}}},
			{Queries: []Query{{Name: "x", Pass: 3, Mode: QueryByAddress, Sources: []Source{SourceSplitMain}}}},
			{Queries: []Query{{Name: "x", Pass: 1, Mode: QueryByAddress}}},
			{Queries: []Query{{Name: "x", Pass: 1, Mode: QueryBySignature}}},
			{Queries: []Query{{Name: "x", Pass: 1, Mode: QueryBySignature, Events: []string{"E()"},
				Sources: []Source{SourceSplitMain}}}},
			{Queries: []Query{{Name: "x", Pass: 1}}},
		}

		for i := range bad {
			_, err := NewLogFetcher(logger, fix.client, fix.contracts, fix.discoverer, &bad[i])
			require.Error(t, err, "case %d", i)
		}

		_, err := NewLogFetcher(logger, nil, fix.contracts, fix.discoverer, &FetcherConfig{})
		require.Error(t, err)

		_, err = NewLogFetcher(logger, fix.client, fix.contracts, nil, &FetcherConfig{})
		require.Error(t, err)
	})
}

func TestHeadReader(t *testing.T) {
	fix := newFixture(t)
	ctx := context.Background()

	finalized, err := NewHeadReader(fix.client, Finality{Mode: FinalityFinalized})
	require.NoError(t, err)

	block, err := finalized.FinalizedBlock(ctx)
	require.NoError(t, err)
	assert.Equal(t, uint64(99_990), block)

	depth, err := NewHeadReader(fix.client, Finality{Mode: FinalityConfirmations, Confirmations: 64})
	require.NoError(t, err)

	block, err = depth.FinalizedBlock(ctx)
	require.NoError(t, err)
	assert.Equal(t, uint64(99_936), block)

	deep, err := NewHeadReader(fix.client, Finality{Mode: FinalityConfirmations, Confirmations: 200_000})
	require.NoError(t, err)

	block, err = deep.FinalizedBlock(ctx)
	require.NoError(t, err)
	assert.Equal(t, uint64(0), block)

	// A node that does not know the tag: an error, never a guess.
	fix.chain.finalized = 0

	_, err = finalized.FinalizedBlock(ctx)
	require.Error(t, err)

	for _, bad := range []Finality{{}, {Mode: "safe"}, {Mode: FinalityConfirmations}} {
		_, err = NewHeadReader(fix.client, bad)
		require.Error(t, err)
	}

	_, err = NewHeadReader(nil, Finality{Mode: FinalityFinalized})
	require.Error(t, err)
}

func TestCaller(t *testing.T) {
	fix := newFixture(t)
	caller := NewCaller(fix.client)
	ctx := context.Background()

	result, err := caller.Call(ctx, addr(1), []byte{0x31, 0x3c, 0xe5, 0x67})
	require.NoError(t, err)
	assert.Equal(t, pad32([]byte{18}), result)

	_, err = caller.Call(ctx, addr(2), []byte{1})
	require.ErrorIs(t, err, ErrReverted)

	// No code at the address.
	_, err = caller.Call(ctx, addr(3), []byte{1})
	require.ErrorIs(t, err, ErrReverted)

	_, err = caller.Call(ctx, []byte{1, 2}, nil)
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrReverted)

	fix.server.FailNext(-1, http.StatusBadGateway, nil, "")

	_, err = caller.Call(ctx, addr(1), nil)
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrReverted)
}

func TestCheckChainID(t *testing.T) {
	fix := newFixture(t)

	require.NoError(t, CheckChainID(context.Background(), fix.client, fix.contracts))

	other := &Config{ID: 1}
	require.ErrorContains(t, CheckChainID(context.Background(), fix.client, other), "serves chain 8453")
}

// The chain section of the indexer configuration holds the
// settings of the RPC client and of the fetcher side by side.
func TestChainSectionOfIndexerConfig(t *testing.T) {
	type section struct {
		RPC     rpc.Config    `yaml:",inline"`
		Fetcher FetcherConfig `yaml:",inline"`
	}

	var parsed struct {
		Chains map[string]section `yaml:"chains"`
	}

	require.NoError(t, yaml.Unmarshal([]byte(`
chains:
  mainnet:
    rpc: [{ url: "https://one.example.org/key" }, { url: "https://two.example.org/key", priority: 2 }]
    requestsPerSecond: 10
    maxLogRange: 10000
  base: { rpc: [{ url: "https://base.example.org/key" }] }
`), &parsed))

	mainnet := parsed.Chains["mainnet"]
	require.NoError(t, mainnet.RPC.Validate())
	require.NoError(t, mainnet.Fetcher.Validate())
	assert.Len(t, mainnet.RPC.Endpoints, 2)
	assert.InDelta(t, 10.0, mainnet.RPC.RequestsPerSecond, 0)
	assert.Equal(t, uint64(10000), mainnet.Fetcher.MaxLogRange)

	base := parsed.Chains["base"]
	require.NoError(t, base.RPC.Validate())
	assert.Equal(t, "https://base.example.org/key", base.RPC.Endpoints[0].URL.URL())
	assert.Zero(t, base.Fetcher.MaxLogRange)
}

type fakeReceiptSource struct{ receipt *rpc.Receipt }

func (f *fakeReceiptSource) TransactionReceipt(context.Context, []byte) (*rpc.Receipt, error) {
	if f.receipt == nil {
		return nil, rpc.ErrNotFound
	}

	return f.receipt, nil
}

func TestReceiptReader(t *testing.T) {
	source := &fakeReceiptSource{receipt: &rpc.Receipt{Logs: []rpc.Log{
		{Address: []byte{1}, Topics: [][]byte{{2}}, Data: []byte{3}, BlockNumber: 9, LogIndex: 4},
		{Address: []byte{5}, LogIndex: 5},
	}}}

	logs, err := NewReceiptReader(source).TransactionLogs(context.Background(), []byte{0xaa})
	require.NoError(t, err)
	require.Len(t, logs, 2)
	assert.Equal(t, []byte{1}, logs[0].Address)
	assert.Equal(t, [][]byte{{2}}, logs[0].Topics)
	assert.Equal(t, []byte{3}, logs[0].Data)
	assert.Equal(t, uint64(9), logs[0].Block)
	assert.Equal(t, uint64(5), logs[1].LogIndex)

	_, err = NewReceiptReader(&fakeReceiptSource{}).TransactionLogs(context.Background(), []byte{0xaa})
	require.ErrorIs(t, err, rpc.ErrNotFound)
}

type fakeBlockSource struct{}

func (fakeBlockSource) BlockByNumber(_ context.Context, number uint64) (*rpc.Block, error) {
	if number == 0 {
		return nil, rpc.ErrNotFound
	}

	return &rpc.Block{Number: number, Timestamp: 1000 + number}, nil
}

func TestBlockTimeReader(t *testing.T) {
	reader := NewBlockTimeReader(fakeBlockSource{}, nil)

	at, err := reader.BlockTime(context.Background(), 7)
	require.NoError(t, err)
	assert.Equal(t, uint64(1007), at)

	_, err = reader.BlockTime(context.Background(), 0)
	require.ErrorIs(t, err, rpc.ErrNotFound)
}

type fakeTagSource struct{ block rpc.Block }

func (f fakeTagSource) BlockByTag(context.Context, rpc.BlockTag) (*rpc.Block, error) {
	block := f.block

	return &block, nil
}

// The time of the finalized block the head reader returned is not asked
// for again.
func TestBlockTimeOfTheFinalizedBlockIsKnown(t *testing.T) {
	head, err := NewHeadReader(fakeTagSource{block: rpc.Block{Number: 500, Timestamp: 42}},
		Finality{Mode: FinalityFinalized})
	require.NoError(t, err)

	known, ok := head.(KnownBlockTimes)
	require.True(t, ok)

	_, ok = known.KnownBlockTime(500)
	require.False(t, ok, "nothing is known before the node was asked")

	number, err := head.FinalizedBlock(context.Background())
	require.NoError(t, err)
	require.Equal(t, uint64(500), number)

	reader := NewBlockTimeReader(fakeBlockSource{}, known)

	at, err := reader.BlockTime(context.Background(), 500)
	require.NoError(t, err)
	assert.Equal(t, uint64(42), at, "from the head reader, not from the node")

	at, err = reader.BlockTime(context.Background(), 499)
	require.NoError(t, err)
	assert.Equal(t, uint64(1499), at)
}

func TestFetchStopsWhereTheLimitIsReached(t *testing.T) {
	fix := newFixture(t)
	fix.chain.withTimestamps = true

	wallet := addr(1)
	tracked := fakeTracked{string(wallet): KindSplitWalletV2}

	// One log in every block.
	for block := uint64(500); block < 800; block++ {
		fix.chain.emit(block, 0, wallet, nil, splitUpdated)
	}

	fetcher := fix.fetcher(t, FetcherConfig{MaxLogRange: 100})

	// The first range holds twice the limit: the rest is not asked for.
	logs, reached, err := fetcher.Fetch(context.Background(), 500, 799, 50, tracked)
	require.NoError(t, err)
	assert.Equal(t, uint64(599), reached)
	assert.Len(t, logs, 100)

	for _, query := range fix.chain.seen() {
		assert.LessOrEqual(t, query.to, uint64(599))
	}

	// The caller took the logs up to block 549. What was fetched behind
	// them fills the limit again: no query at all.
	fix.chain.reset()

	logs, reached, err = fetcher.Fetch(context.Background(), 550, 799, 50, tracked)
	require.NoError(t, err)
	assert.Equal(t, uint64(599), reached)
	assert.Len(t, logs, 50)
	assert.Equal(t, uint64(550), logs[0].Block)
	assert.Empty(t, fix.chain.seen())

	// The next range is as wide as the blocks that hold the limit.
	logs, reached, err = fetcher.Fetch(context.Background(), 600, 799, 50, tracked)
	require.NoError(t, err)
	assert.Equal(t, uint64(649), reached)
	assert.Len(t, logs, 50)

	for _, query := range fix.chain.seen() {
		assert.Equal(t, uint64(600), query.from)
		assert.Equal(t, uint64(649), query.to)
	}

	// Without a limit the whole range is fetched, from where the last
	// call stopped.
	fix.chain.reset()

	logs, reached, err = fetcher.Fetch(context.Background(), 600, 799, 0, tracked)
	require.NoError(t, err)
	assert.Equal(t, uint64(799), reached)
	assert.Len(t, logs, 200)

	for _, query := range fix.chain.seen() {
		assert.GreaterOrEqual(t, query.from, uint64(650))
	}
}
