package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/catalog"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
)

var (
	wallet   = addr(0x300)
	swapper  = addr(0x900) // in the seeded catalog
	oracle   = addr(0x400)
	goodCoin = addr(0x71) // the harness's caller knows it
	badCoin  = addr(0x72) // its calls revert
)

// scenarioLogs is a history of blocks 101..200 that makes the loop do
// everything it can do: logs that grow, new accounts, catalog changes,
// token lookups, lines of the feed, empty ranges, ranges without handled
// logs, and a range that has to be split.
func scenarioLogs() []chain.Log {
	logs := make([]chain.Log, 0, 32)
	logs = append(logs,
		// 101..110: transfers, a wallet that is created and used at once.
		toyLog(101, 0, 0, opTransfer, addr(1), addr(0x200)),
		toyLog(101, 1, 0, opTransfer, addr(1), addr(0x201)),
		toyLog(105, 0, 0, opCreate, addr(2), wallet),
		toyLog(105, 1, 0, opFollowed, wallet, nil),
		toyLog(105, 2, 1, opTransfer, addr(2), addr(0x200)),
		// 111..120: nothing. 121..130: only logs nobody handles.
		toyLog(124, 0, 0, opIgnored, addr(3), nil),
		toyLog(124, 1, 0, opFollowed, addr(0x999), nil),
	)

	// 131..140: more logs than a batch may hold (the tests set the limit to
	// 6), all from account 1.
	for i := range uint64(4) {
		logs = append(logs, toyLog(131, i, uint32(i), opTransfer, addr(1), addr(0x202)))
	}

	for i := range uint64(4) {
		logs = append(logs, toyLog(133, i, 0, opTransfer, addr(1), addr(0x203)))
	}

	logs = append(logs,
		toyLog(135, 0, 0, opTransfer, addr(1), addr(0x200)),
		toyLog(135, 1, 0, opTransfer, addr(1), addr(0x201)),
		// Tokens, known and unknown; contracts followed from the catalog.
		toyLog(150, 0, 0, opToken, addr(3), goodCoin),
		toyLog(150, 1, 0, opToken, addr(3), badCoin),
		toyLog(160, 0, 0, opFollowed, wallet, nil),
		toyLog(160, 1, 0, opFollowed, swapper, nil),
		toyLog(161, 0, 0, opToken, addr(4), goodCoin),
		// An oracle: followed from the catalog, like the wallet.
		toyLog(170, 0, 0, opOracle, addr(2), oracle),
		toyLog(170, 1, 0, opFollowed, oracle, nil),
		toyLog(185, 0, 0, opFollowed, oracle, nil),
		toyLog(199, 0, 0, opTransfer, addr(4), addr(0x204)),
	)

	return logs
}

func scenarioConfig() Config {
	return Config{
		MaxBatchBlocks:   10,
		MaxBatchLogs:     6,
		CatchUpBatchLogs: 6,
		UntilBlock:       map[string]uint64{"base": 200},
	}
}

// reference runs the scenario without interruption.
func reference(t *testing.T) (map[string][]byte, []*journal.Batch) {
	t.Helper()

	st := newStore(t)
	seed(t, st)

	recording := &crashStore{Store: st}
	h := newHarness(t, recording, scenarioConfig(), scenarioLogs(), 250)
	require.NoError(t, h.run(t))

	return dump(t, st), recording.journals()
}

func TestServiceIndexesTheScenario(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	seed(t, st)

	recording := &crashStore{Store: st}
	h := newHarness(t, recording, scenarioConfig(), scenarioLogs(), 250)
	require.NoError(t, h.run(t))

	cursor := readCursor(t, st)
	assert.Equal(t, &status.Cursor{
		Block: 200, BlockTime: blockTime(200), Batch: 8, Time: fixedUnix,
		Catalog: catalog.Size{ContractChunks: 1, TokenChunks: 1},
	}, cursor)

	// Batch ranges: empty ranges and ranges whose logs change nothing
	// (111..130, 173..182) leave no journal, and the range 131..140 is split
	// at a block boundary, which shifts the ranges after it.
	type span struct{ number, from, to uint64 }

	got := make([]span, 0, 8)
	for _, batch := range recording.journals() {
		got = append(got, span{batch.Number, batch.FromBlock, batch.ToBlock})
		assert.Equal(t, blockTime(batch.ToBlock), batch.BlockTime)
	}

	assert.Equal(t, []span{
		{1, 101, 110}, {2, 131, 132}, {3, 133, 142}, {4, 143, 152}, {5, 153, 162},
		{6, 163, 172}, {7, 183, 192}, {8, 193, 200},
	}, got)

	// What browsers read is public and has the cache lifetime of its kind;
	// the indexer's own state has neither. No journal stays.
	for _, w := range recording.all() {
		if w.remove {
			assert.True(t, isJournalKey(w.key), w.key)

			continue
		}

		switch {
		case files.IsPrivate(w.key):
			assert.Equal(t, store.PutOptions{}, w.opts, w.key)
		case w.key == files.StatusKey:
			assert.Equal(t, store.PutOptions{Public: true, CacheControl: store.CacheStatus}, w.opts)
		case w.key == files.TokenListKey(testChainID):
			assert.Equal(t, store.PutOptions{Public: true, CacheControl: store.CacheList}, w.opts)
		default:
			assert.Equal(t, store.PutOptions{Public: true, CacheControl: store.CacheFile}, w.opts, w.key)
		}
	}

	for key := range dump(t, st) {
		assert.False(t, isJournalKey(key), key)
	}

	// The fetcher was never asked beyond the until-block, and it was told
	// about the wallet once the batch that created it was committed.
	calls := h.fetcher.recorded()
	require.NotEmpty(t, calls)
	assert.Equal(t, fetchCall{from: 101, to: 110, followed: [][]byte{}}, normalise(calls[0]))

	for _, call := range calls {
		assert.LessOrEqual(t, call.to, uint64(200))

		if call.from > 110 {
			assert.Equal(t, [][]byte{wallet}, call.followed, "range from %d", call.from)
		}
	}

	// Accumulated state: account 1 sent 12 transfers.
	one := readHead(t, st, addr(1))
	assert.Equal(t, uint64(12), one.GetActivity().GetNext())
	require.Len(t, one.GetTotals().GetRows(), 1)
	assert.Equal(t, []byte{1 + 2 + (1 + 2 + 3 + 4) + (1 + 2 + 3 + 4) + 1 + 2},
		one.GetTotals().GetRows()[0].GetWithdrawn())
	assert.Equal(t, uint32(2), one.GetActivity().GetLines()[0].GetCount(),
		"the second log of its transaction")

	// The wallet was followed in the batch that created it and later from
	// the catalog, and so was the oracle.
	walletHead := readHead(t, st, wallet)
	lines := walletHead.GetActivity().GetLines()
	require.Len(t, lines, 3)
	assert.Equal(t, uint64(160), lines[0].GetBlock())
	assert.Equal(t, uint64(105), lines[1].GetBlock())
	assert.Equal(t, chain.KindSplitWalletV2.String(), string(lines[0].GetNewValue()))

	oracleLines := readHead(t, st, oracle).GetActivity().GetLines()
	require.Len(t, oracleLines, 2, "the log of block 185 finds the oracle in the catalog")
	assert.Equal(t, uint64(185), oracleLines[0].GetBlock())
	assert.Equal(t, uint64(170), oracleLines[1].GetBlock())

	assert.Len(t, readHead(t, st, swapper).GetActivity().GetLines(), 1)

	// What the handlers did when the logs were through is part of the
	// batch: the creator of the wallet has its role.
	creator := readHead(t, st, addr(2))
	require.Len(t, creator.GetRelations().GetRows(), 1)
	assert.Equal(t, wallet, creator.GetRelations().GetRows()[0].GetContract())

	// The chain's feed holds the lines of the contract accounts, the newest
	// first; the oracle is not one of them.
	feed := readFeed(t, st, files.FeedKey(testChainID))

	type feedLine struct {
		contract []byte
		block    uint64
		seq      uint64
	}

	feedLines := make([]feedLine, 0, 4)
	for _, line := range feed.GetLines() {
		feedLines = append(feedLines,
			feedLine{line.GetContract(), line.GetLine().GetBlock(), line.GetLine().GetSeq()})
	}

	assert.Equal(t, []feedLine{{swapper, 160, 0}, {wallet, 160, 2}, {wallet, 105, 1}, {wallet, 105, 0}},
		feedLines)
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2, feed.GetLines()[1].GetContractType())

	// Tokens were looked up once each and recorded, reverts included.
	contracts, err := catalog.Load(ctx, NewReader(st), testChainID, cursor.Catalog)
	require.NoError(t, err)
	assert.Len(t, contracts.Contracts(), 3, "the seeded swapper, the wallet and the oracle")

	entry, ok := contracts.Contract(oracle)
	require.True(t, ok)
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_ORACLE, entry.GetType())
	assert.Equal(t, splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP, entry.GetOracle())

	good, ok := contracts.Token(goodCoin)
	require.True(t, ok)
	assert.Equal(t, "TOY", good.GetSymbol())
	assert.Equal(t, int32(18), good.GetDecimals())

	bad, ok := contracts.Token(badCoin)
	require.True(t, ok)
	assert.Nil(t, bad.Symbol)
	assert.Nil(t, bad.Decimals)

	assert.Equal(t, 4, h.caller.called(), "two calls per token, none for the second use")

	// The token tables of the files say what the catalog knows: a token
	// that was looked up has its symbol, one that never was only its
	// address.
	three := readHead(t, st, addr(3))
	require.Len(t, three.GetTokens(), 2)

	symbols := map[string]string{}
	for _, token := range three.GetTokens() {
		symbols[string(token.GetAddress())] = token.GetSymbol()
	}

	assert.Equal(t, map[string]string{string(goodCoin): "TOY", string(badCoin): ""}, symbols)
	require.Len(t, one.GetTokens(), 1)
	assert.Equal(t, toyToken, one.GetTokens()[0].GetAddress())
	assert.Nil(t, one.GetTokens()[0].Symbol)

	// The status and the feed over all chains follow the commits.
	assert.Equal(t, []status.Chain{{
		ID: testChainID, Name: "base", Block: 200, BlockTime: blockTime(200), CommitTime: fixedUnix,
	}}, readStatus(t, st))

	global := readFeed(t, st, files.GlobalFeedKey)
	require.Len(t, global.GetLines(), 4)
	assert.Equal(t, uint64(testChainID), global.GetLines()[0].GetChain())
	assert.Equal(t, swapper, global.GetLines()[0].GetContract())

	// Running again finds nothing to do and changes nothing.
	before := dump(t, st)
	again := newHarness(t, st, scenarioConfig(), scenarioLogs(), 250)
	require.NoError(t, again.run(t))
	assert.Empty(t, again.fetcher.recorded())
	requireSameStore(t, before, dump(t, st))
}

func normalise(call fetchCall) fetchCall {
	if call.followed == nil {
		call.followed = [][]byte{}
	}

	return call
}

// TestServiceMovesLinesToChunks follows a wallet through more lines than
// its head and the chain's feed hold.
func TestServiceMovesLinesToChunks(t *testing.T) {
	st := newStore(t)
	seed(t, st)

	logs := make([]chain.Log, 0, 200)
	logs = append(logs, toyLog(101, 0, 0, opCreate, addr(2), wallet))

	for block := uint64(102); block <= 290; block++ {
		logs = append(logs, toyLog(block, 0, 0, opFollowed, wallet, nil))
	}

	cfg := Config{MaxBatchBlocks: 40, UntilBlock: map[string]uint64{"base": 300}}
	recording := &crashStore{Store: st}
	h := newHarness(t, recording, cfg, logs, 300)
	require.NoError(t, h.run(t))

	head := readHead(t, st, wallet)
	assert.Equal(t, uint64(190), head.GetActivity().GetNext())
	assert.Equal(t, uint32(1), head.GetActivity().GetChunks())

	feed := readFeed(t, st, files.FeedKey(testChainID))
	assert.Equal(t, uint32(1), feed.GetChunks())

	stored := dump(t, st)
	assert.Contains(t, stored, files.ActivityChunkKey(testChainID, wallet, 0))
	assert.Contains(t, stored, files.ActivityIndexKey(testChainID, wallet))
	assert.Contains(t, stored, files.FeedChunkKey(testChainID, 0))

	// A head is written after the numbered files it counts.
	for _, batch := range recording.journals() {
		writes, _ := writesSince(recording.recorded(), batch.Number)
		position := make(map[string]int, len(writes))

		for i, w := range writes[:len(batch.Files)] {
			position[w.key] = i
		}

		headAt, ok := position[files.HeadKey(testChainID, wallet)]
		require.True(t, ok)

		if at, ok := position[files.ActivityChunkKey(testChainID, wallet, 0)]; ok {
			assert.Less(t, at, headAt)
		}
	}

	// The same history in one life and in two gives the same files.
	twice := newStore(t)
	seed(t, twice)

	first := cfg
	first.UntilBlock = map[string]uint64{"base": 180}
	require.NoError(t, newHarness(t, twice, first, logs, 300).run(t))
	require.NoError(t, newHarness(t, twice, cfg, logs, 300).run(t))
	requireSameStore(t, stored, dump(t, twice))
}

// TestCrashRecovery kills the indexer at each point of a commit, in every
// batch of the scenario, restarts it and compares the store with that of an
// uninterrupted run, byte for byte.
func TestCrashRecovery(t *testing.T) {
	want, batches := reference(t)
	require.GreaterOrEqual(t, len(batches), 5)

	type crashPoint struct {
		name string
		// committed: the journal was written before the crash.
		committed   bool
		crashBefore func(batch *journal.Batch) func(next write, done []write) bool
	}

	points := []crashPoint{
		{
			name: "before the journal",
			crashBefore: func(batch *journal.Batch) func(write, []write) bool {
				return func(next write, _ []write) bool {
					return next.key == files.JournalKey(testChainID, batch.Number)
				}
			},
		},
		{
			name: "between the journal and the files", committed: true,
			crashBefore: func(batch *journal.Batch) func(write, []write) bool {
				return func(_ write, done []write) bool {
					_, committed := writesSince(done, batch.Number)

					return committed
				}
			},
		},
		{
			name: "after half the files", committed: true,
			crashBefore: func(batch *journal.Batch) func(write, []write) bool {
				return func(_ write, done []write) bool {
					applied, committed := writesSince(done, batch.Number)

					return committed && len(applied) >= len(batch.Files)/2
				}
			},
		},
		{
			name: "between the files and the cursor", committed: true,
			crashBefore: func(batch *journal.Batch) func(write, []write) bool {
				return func(next write, done []write) bool {
					_, committed := writesSince(done, batch.Number)

					return committed && isCursorKey(next.key)
				}
			},
		},
	}

	for _, point := range points {
		for _, batch := range batches {
			t.Run(fmt.Sprintf("%s/batch %d", point.name, batch.Number), func(t *testing.T) {
				t.Parallel()

				ctx := context.Background()
				backing := newStore(t)
				seed(t, backing)

				// First life: the store "dies" and the loop keeps failing
				// until the service is stopped.
				crashing := &crashStore{Store: backing, crashBefore: point.crashBefore(batch)}
				first := newHarness(t, crashing, scenarioConfig(), scenarioLogs(), 250)
				first.runUntil(t, crashing.hasCrashed)

				// The cursor still names the batch before; if the batch was
				// committed its journal is there.
				_, _, err := backing.Get(ctx, files.JournalKey(testChainID, batch.Number))
				if point.committed {
					require.NoError(t, err)
				} else {
					require.ErrorIs(t, err, store.ErrNotFound)
				}

				assert.Equal(t, batch.Number-1, readCursor(t, backing).Batch)

				// Second life.
				second := newHarness(t, backing, scenarioConfig(), scenarioLogs(), 250)
				require.NoError(t, second.run(t))

				requireSameStore(t, want, dump(t, backing))

				// A committed batch was applied from its journal, not
				// computed again: its range was not fetched a second time.
				if point.committed {
					for _, call := range second.fetcher.recorded() {
						assert.Greater(t, call.from, batch.ToBlock)
					}
				}
			})
		}
	}
}

// flakyStore fails one chosen write and works again afterwards.
type flakyStore struct {
	store.Store

	mu     sync.Mutex
	fail   func(next write, done []write) bool
	writes []write
	failed bool
}

func (f *flakyStore) step(next write) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if !f.failed && f.fail(next, f.writes) {
		f.failed = true

		return errors.New("injected write error")
	}

	f.writes = append(f.writes, next)

	return nil
}

func (f *flakyStore) Put(ctx context.Context, key string, data []byte, opts store.PutOptions) (string, error) {
	if err := f.step(write{key: key, opts: opts}); err != nil {
		return "", err
	}

	return f.Store.Put(ctx, key, data, opts)
}

func (f *flakyStore) Delete(ctx context.Context, key string) error {
	if err := f.step(write{key: key, remove: true}); err != nil {
		return err
	}

	return f.Store.Delete(ctx, key)
}

func (f *flakyStore) hasFailed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.failed
}

// TestServiceRecoversWithoutRestart lets single writes fail. The loop must
// complete the committed batch from its journal and carry on, in the same
// process, and end with the same store.
func TestServiceRecoversWithoutRestart(t *testing.T) {
	want, batches := reference(t)

	tests := []struct {
		name string
		fail func(next write, done []write) bool
	}{
		{
			name: "the journal of batch 2",
			fail: func(next write, _ []write) bool { return next.key == files.JournalKey(testChainID, 2) },
		},
		{
			name: "a file of batch 3",
			fail: func(next write, done []write) bool {
				applied, committed := writesSince(done, 3)

				return committed && len(applied) == len(batches[2].Files)/2 && isFile(next)
			},
		},
		{
			name: "the cursor of batch 4",
			fail: func(next write, done []write) bool {
				_, committed := writesSince(done, 4)

				return committed && isCursorKey(next.key)
			},
		},
		{
			name: "the removal of the journal of batch 5",
			fail: func(next write, _ []write) bool {
				return next.remove && next.key == files.JournalKey(testChainID, 5)
			},
		},
		{
			name: "the status",
			fail: func(next write, _ []write) bool { return next.key == files.StatusKey },
		},
		{
			name: "the feed over all chains",
			fail: func(next write, _ []write) bool { return next.key == files.GlobalFeedKey },
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			backing := newStore(t)
			seed(t, backing)

			flaky := &flakyStore{Store: backing, fail: test.fail}
			h := newHarness(t, flaky, scenarioConfig(), scenarioLogs(), 250)
			require.NoError(t, h.run(t))
			require.True(t, flaky.hasFailed())

			requireSameStore(t, want, dump(t, backing))
		})
	}
}

func TestServiceHandlerErrorWritesNothing(t *testing.T) {
	st := newStore(t)
	seed(t, st)

	before := dump(t, st)

	logs := []chain.Log{
		toyLog(101, 0, 0, opTransfer, addr(1), addr(0x200)),
		toyLog(101, 1, 0, opCreate, addr(1), wallet),
		toyLog(101, 2, 0, opToken, addr(1), goodCoin),
		toyLog(102, 0, 0, opFail, addr(1), nil),
	}

	h := newHarness(t, st, Config{}, logs, 150)
	h.runUntil(t, func() bool { return len(h.fetcher.recorded()) > 1 })

	calls := h.fetcher.recorded()
	require.Greater(t, len(calls), 1, "the batch is tried again")
	assert.Empty(t, calls[len(calls)-1].followed, "what a dropped batch tracked is forgotten")
	requireSameStore(t, before, dump(t, st))
}

func TestServiceTakesWhatTheFetcherReached(t *testing.T) {
	st := newStore(t)
	seed(t, st)

	cfg := Config{UntilBlock: map[string]uint64{"base": 160}}
	h := newHarness(t, st, cfg, nil, 500)
	h.fetcher.blocks = 20

	require.NoError(t, h.run(t))

	// Every pass goes on behind the block the one before reached.
	calls := h.fetcher.recorded()
	require.NotEmpty(t, calls)

	for i := 1; i < len(calls); i++ {
		assert.Equal(t, calls[i-1].from+20, calls[i].from)
	}

	assert.Equal(t, uint64(160), readCursor(t, st).Block)
}

func TestServiceEmptyRanges(t *testing.T) {
	// The clock moves 30 seconds with every fetch.
	t.Run("cursor at most once a minute, no journal", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		recording := &crashStore{Store: st}
		cfg := Config{MaxBatchBlocks: 10, UntilBlock: map[string]uint64{"base": 150}}
		h := newHarness(t, recording, cfg, nil, 500)

		var clock sync.Mutex

		now := fixedTime

		h.svc.now = func() time.Time {
			clock.Lock()
			defer clock.Unlock()

			return now
		}
		h.fetcher.onCall = func() {
			clock.Lock()
			defer clock.Unlock()

			now = now.Add(30 * time.Second)
		}

		require.NoError(t, h.run(t))

		assert.Len(t, h.fetcher.recorded(), 5)
		assert.Empty(t, recording.journals())

		// Ranges end at 110 (written: first write), 120 (30 s later: not
		// written), 130 (60 s: written), 140 (not written), 150 (written).
		writes := recording.recorded()
		assert.Len(t, writes, 3)

		for _, w := range writes {
			assert.True(t, isCursorKey(w.key), "an empty range writes the cursor only, not %s", w.key)
		}

		assert.Equal(t, &status.Cursor{
			Block: 150, BlockTime: blockTime(150), Time: fixedUnix + 150,
			Catalog: catalog.Size{ContractChunks: 1},
		}, readCursor(t, st))

		// The status says the same.
		assert.Equal(t, []status.Chain{{
			ID: testChainID, Name: "base", Block: 150, BlockTime: blockTime(150),
			CommitTime: fixedUnix + 150,
		}}, readStatus(t, st))
	})

	t.Run("the until-block is stored even if the minute is not over", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		recording := &crashStore{Store: st}
		cfg := Config{MaxBatchBlocks: 10, UntilBlock: map[string]uint64{"base": 145}}
		h := newHarness(t, recording, cfg, nil, 500)
		require.NoError(t, h.run(t))

		// The clock stands still: one write for the first range, one when
		// the chain is done.
		assert.Len(t, recording.recorded(), 2)
		assert.Equal(t, uint64(145), readCursor(t, st).Block)
		assert.Equal(t, uint64(145), h.fetcher.recorded()[4].to)
	})

	t.Run("an idle chain stores a cursor that is due", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		h := newHarness(t, st, Config{MaxBatchBlocks: 10}, nil, 120)

		var clock sync.Mutex

		now := fixedTime

		h.svc.now = func() time.Time {
			clock.Lock()
			defer clock.Unlock()

			return now
		}
		// 40 seconds per look at the chain head: the range ending at 110 is
		// written, the one ending at 120 is not, and the first idle pass,
		// 80 seconds after the write, catches up.
		h.head.onCall = func() {
			clock.Lock()
			defer clock.Unlock()

			now = now.Add(40 * time.Second)
		}

		require.NoError(t, h.svc.Start(context.Background()))
		require.Eventually(t, func() bool { return readCursor(t, st).Block == 120 },
			10*time.Second, 2*time.Millisecond)
		require.NoError(t, h.svc.Stop())

		assert.Equal(t, fixedUnix+120, readCursor(t, st).Time)
		assert.Len(t, h.fetcher.recorded(), 2)
	})

	t.Run("a stop stores the cursor", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		recording := &crashStore{Store: st}
		h := newHarness(t, recording, Config{MaxBatchBlocks: 10}, nil, 130)
		require.NoError(t, h.svc.Start(context.Background()))

		// Wait until the loop is idle: it has asked for the head more often
		// than there are ranges.
		require.Eventually(t, func() bool { return h.head.called() > 4 },
			10*time.Second, 2*time.Millisecond)

		assert.Equal(t, uint64(110), readCursor(t, st).Block, "the clock stands still")
		require.NoError(t, h.svc.Stop())
		assert.Equal(t, uint64(130), readCursor(t, st).Block)
		assert.Empty(t, recording.journals())
		assert.Equal(t, uint64(130), readStatus(t, st)[0].Block, "the status is brought up at the stop")
	})
}

func TestCutAtBlock(t *testing.T) {
	logsAt := func(blocks ...uint64) []chain.Log {
		out := make([]chain.Log, 0, len(blocks))
		for i, block := range blocks {
			out = append(out, chain.Log{Block: block, LogIndex: uint64(i)})
		}

		return out
	}

	tests := []struct {
		name     string
		blocks   []uint64
		limit    int
		wantLogs int
		wantTo   uint64
	}{
		{name: "no logs", blocks: nil, limit: 5, wantLogs: 0, wantTo: 100},
		{name: "under the limit", blocks: []uint64{1, 2, 3}, limit: 5, wantLogs: 3, wantTo: 100},
		{name: "exactly the limit", blocks: []uint64{1, 2, 3}, limit: 3, wantLogs: 3, wantTo: 100},
		{name: "cut between blocks", blocks: []uint64{1, 2, 3, 9}, limit: 3, wantLogs: 3, wantTo: 8},
		{name: "cut moves back to a boundary", blocks: []uint64{1, 2, 2, 2, 5}, limit: 3, wantLogs: 1, wantTo: 1},
		{
			name: "first block is larger than the limit", blocks: []uint64{4, 4, 4, 4, 7, 8},
			limit: 2, wantLogs: 4, wantTo: 6,
		},
		{name: "a single oversized block", blocks: []uint64{4, 4, 4, 4}, limit: 2, wantLogs: 4, wantTo: 100},
		{name: "limit of one", blocks: []uint64{1, 2, 3}, limit: 1, wantLogs: 1, wantTo: 1},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			logs, to := cutAtBlock(logsAt(test.blocks...), 100, test.limit)
			assert.Len(t, logs, test.wantLogs)
			assert.Equal(t, test.wantTo, to)
		})
	}
}

func spans(batches []*journal.Batch) [][2]uint64 {
	out := make([][2]uint64, 0, len(batches))
	for _, batch := range batches {
		out = append(out, [2]uint64{batch.FromBlock, batch.ToBlock})
	}

	return out
}

func TestServiceSplitsLargeRanges(t *testing.T) {
	st := newStore(t)
	seed(t, st)

	perBlock := map[uint64]int{101: 3, 102: 4, 103: 2, 105: 6, 106: 1}
	logs := make([]chain.Log, 0, 16)

	for _, block := range []uint64{101, 102, 103, 105, 106} {
		for i := range perBlock[block] {
			logs = append(logs, toyLog(block, uint64(i), 0, opTransfer, addr(1), addr(0x200)))
		}
	}

	cfg := Config{MaxBatchBlocks: 1000, MaxBatchLogs: 5, UntilBlock: map[string]uint64{"base": 300}}
	recording := &crashStore{Store: st}
	h := newHarness(t, recording, cfg, logs, 300)
	require.NoError(t, h.run(t))

	// 101 alone (102 would exceed the limit), 102 alone, 103 with the empty
	// 104, the oversized 105 whole, then the rest of the range.
	assert.Equal(t, [][2]uint64{{101, 101}, {102, 102}, {103, 104}, {105, 105}, {106, 300}},
		spans(recording.journals()))
	assert.Equal(t, uint64(16), readHead(t, st, addr(0x200)).GetActivity().GetNext())
	assert.Equal(t, blockTime(300), readCursor(t, st).BlockTime, "the time of a block without logs")
}

// A chain that is more than a full range of blocks behind takes the larger
// number of logs into a batch; near the head a batch is as small as
// configured.
func TestServiceTakesLargerBatchesWhileCatchingUp(t *testing.T) {
	st := newStore(t)
	seed(t, st)

	logs := make([]chain.Log, 0, 11)
	for block := uint64(101); block <= 111; block++ {
		logs = append(logs, toyLog(block, 0, 0, opTransfer, addr(1), addr(0x200)))
	}

	cfg := Config{
		MaxBatchBlocks: 4, MaxBatchLogs: 2, CatchUpBatchLogs: 6,
		UntilBlock: map[string]uint64{"base": 111},
	}
	recording := &crashStore{Store: st}
	require.NoError(t, newHarness(t, recording, cfg, logs, 111).run(t))

	assert.Equal(t, [][2]uint64{{101, 104}, {105, 108}, {109, 110}, {111, 111}},
		spans(recording.journals()))
}

// TestServiceShrinksOversizedBatch: a batch whose files do not fit a journal
// is computed again from fewer logs, and the limit is lifted afterwards.
func TestServiceShrinksOversizedBatch(t *testing.T) {
	want := newStore(t)
	seed(t, want)

	logs := make([]chain.Log, 0, 16)
	for block := uint64(101); block <= 116; block++ {
		logs = append(logs, toyLog(block, 0, 0, opTransfer, addr(1), addr(uint32(block)+0x1000)))
	}

	cfg := Config{MaxBatchBlocks: 8, UntilBlock: map[string]uint64{"base": 116}}
	require.NoError(t, newHarness(t, want, cfg, logs, 300).run(t))

	st := newStore(t)
	seed(t, st)

	recording := &crashStore{Store: st}
	h := newHarness(t, recording, cfg, logs, 300)

	// Every transfer writes the head of a new account: more than five of
	// them are too much here.
	h.svc.commit = func(ctx context.Context, st store.Store, batch *journal.Batch, opts journal.Options) error {
		if len(batch.Files) > 6 {
			return fmt.Errorf("%w: %d files", journal.ErrTooLarge, len(batch.Files))
		}

		return journal.Commit(ctx, st, batch, opts)
	}

	require.NoError(t, h.run(t))
	assert.Equal(t, [][2]uint64{{101, 104}, {105, 108}, {109, 112}, {113, 116}}, spans(recording.journals()))

	// The batches differ, the files do not: only the cursor counts batches.
	got := dump(t, st)
	delete(got, files.CursorKey(testChainID))

	wanted := dump(t, want)
	delete(wanted, files.CursorKey(testChainID))
	requireSameStore(t, wanted, got)
}

func TestServiceUntilBlock(t *testing.T) {
	logs := []chain.Log{
		toyLog(105, 0, 0, opTransfer, addr(1), addr(0x200)),
		toyLog(120, 0, 0, opTransfer, addr(1), addr(0x200)),
		toyLog(121, 0, 0, opTransfer, addr(1), addr(0x200)),
	}

	t.Run("stops after the block", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		cfg := Config{MaxBatchBlocks: 15, UntilBlock: map[string]uint64{"base": 120}}
		h := newHarness(t, st, cfg, logs, 1000)
		require.NoError(t, h.run(t))

		assert.Equal(t, []fetchCall{{from: 101, to: 115}, {from: 116, to: 120}},
			stripFollowed(h.fetcher.recorded()))

		cursor := readCursor(t, st)
		assert.Equal(t, uint64(120), cursor.Block)
		assert.Equal(t, uint64(2), cursor.Batch)
		assert.Equal(t, uint64(2), readHead(t, st, addr(0x200)).GetActivity().GetNext(),
			"block 121 is not indexed")
	})

	t.Run("a chain that is already there does nothing", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		before := dump(t, st)

		for _, until := range []uint64{100, 60} {
			h := newHarness(t, st, Config{UntilBlock: map[string]uint64{"base": until}}, logs, 1000)
			require.NoError(t, h.run(t))
			assert.Empty(t, h.fetcher.recorded())
			assert.Zero(t, h.head.called())
		}

		requireSameStore(t, before, dump(t, st))
	})

	t.Run("waits for the chain to get there", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		h := newHarness(t, st, Config{UntilBlock: map[string]uint64{"base": 120}}, logs, 110)
		require.NoError(t, h.svc.Start(context.Background()))

		require.Eventually(t, func() bool { return readCursor(t, st).Block == 110 },
			10*time.Second, 2*time.Millisecond)

		h.head.mu.Lock()
		h.head.block = 500
		h.head.mu.Unlock()

		require.NoError(t, waitFor(t, h.svc))
		assert.Equal(t, uint64(120), readCursor(t, st).Block)
	})
}

func stripFollowed(calls []fetchCall) []fetchCall {
	out := make([]fetchCall, 0, len(calls))
	for _, call := range calls {
		out = append(out, fetchCall{from: call.from, to: call.to})
	}

	return out
}

func TestServiceFrozenChain(t *testing.T) {
	st := newStore(t)
	seed(t, st)

	cursor := readCursor(t, st)
	cursor.Frozen = true
	require.NoError(t, journal.WriteCursor(context.Background(), st, testChainID, cursor))

	before := dump(t, st)

	h := newHarness(t, st, Config{}, scenarioLogs(), 1000)
	require.NoError(t, h.run(t))

	assert.Empty(t, h.fetcher.recorded())
	assert.Zero(t, h.head.called())

	// Nothing of the chain changes; the status says what the cursor says.
	after := dump(t, st)
	assert.Equal(t, []status.Chain{{
		ID: testChainID, Name: "base", Block: 100, BlockTime: blockTime(100), CommitTime: fixedUnix,
		Frozen: true,
	}}, readStatus(t, st))

	delete(before, files.StatusKey)
	delete(after, files.StatusKey)
	requireSameStore(t, before, after)
}

func TestServiceStartsWithoutCursor(t *testing.T) {
	st := newStore(t)

	logs := []chain.Log{toyLog(52, 0, 0, opTransfer, addr(1), addr(0x200))}
	cfg := Config{MaxBatchBlocks: 10, UntilBlock: map[string]uint64{"base": 65}}
	recording := &crashStore{Store: st}
	h := newHarness(t, recording, cfg, logs, 1000)
	h.svc.chains[0].StartBlock = 50

	require.NoError(t, h.run(t))

	assert.Equal(t, []fetchCall{{from: 50, to: 59}, {from: 60, to: 65}},
		stripFollowed(h.fetcher.recorded()))
	assert.Equal(t, &status.Cursor{Block: 65, BlockTime: blockTime(65), Batch: 1, Time: fixedUnix},
		readCursor(t, st))
	assert.Equal(t, [][2]uint64{{50, 59}}, spans(recording.journals()))

	// A store that had nothing gets its status and its feed over all chains.
	assert.Len(t, readStatus(t, st), 1)
	assert.Empty(t, readFeed(t, st, files.GlobalFeedKey).GetLines())
}

// hangingFetcher blocks until its context ends.
type hangingFetcher struct {
	entered chan struct{}
	once    sync.Once
	calls   atomic.Int64
}

func (f *hangingFetcher) Fetch(ctx context.Context, _, _ uint64, _ int, _ chain.Tracked) ([]chain.Log, uint64, error) {
	f.calls.Add(1)
	f.once.Do(func() { close(f.entered) })
	<-ctx.Done()

	return nil, 0, ctx.Err()
}

// panickingFetcher panics at its first call and fetches afterwards.
type panickingFetcher struct {
	chain.LogFetcher
	panicked atomic.Bool
}

func (f *panickingFetcher) Fetch(ctx context.Context, from, to uint64, limit int, tracked chain.Tracked) ([]chain.Log, uint64, error) {
	if f.panicked.CompareAndSwap(false, true) {
		panic("a fault in the handling of a chain's data")
	}

	return f.LogFetcher.Fetch(ctx, from, to, limit, tracked)
}

// A panic in a pass is a failed pass: the chain tries again and ends with
// the same store as without it, and the process lives.
func TestServiceSurvivesAPanicInAPass(t *testing.T) {
	want, _ := reference(t)

	st := newStore(t)
	seed(t, st)

	h := newHarness(t, st, scenarioConfig(), scenarioLogs(), 250)
	fetcher := &panickingFetcher{LogFetcher: h.fetcher}
	h.svc.chains[0].Fetcher = fetcher

	require.NoError(t, h.run(t))
	require.True(t, fetcher.panicked.Load())
	requireSameStore(t, want, dump(t, st))

	stats := h.svc.ChainStats()
	require.Len(t, stats, 1)
	assert.Equal(t, int64(1), stats[0].PassesFailed)
}

func TestServiceKeepsTrying(t *testing.T) {
	t.Run("a chain that keeps failing is tried again and writes nothing", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		before := dump(t, st)

		h := newHarness(t, st, Config{StallTimeout: 20 * time.Millisecond}, nil, 200)
		h.fetcher.err = errors.New("rpc is down")

		// Longer than the stall timeout: the chain is still at it.
		h.runUntil(t, func() bool { return len(h.fetcher.recorded()) > 5 })
		requireSameStore(t, before, dump(t, st))
	})

	t.Run("a failing head reader as well", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		h := newHarness(t, st, Config{}, nil, 200)
		h.head.err = errors.New("no finalized block")

		h.runUntil(t, func() bool { return h.head.called() > 3 })
	})

	t.Run("a call that hangs is cut off and made again", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		hanging := &hangingFetcher{entered: make(chan struct{})}

		h := newHarness(t, st, Config{StallTimeout: 40 * time.Millisecond}, nil, 200)
		h.svc.chains[0].Fetcher = hanging

		h.runUntil(t, func() bool { return hanging.calls.Load() > 1 })
	})

	t.Run("a pass that takes long says what it waits for", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		hanging := &hangingFetcher{entered: make(chan struct{})}
		log, hook := logtest.NewNullLogger()

		h := newHarness(t, st, Config{StallTimeout: time.Hour}, nil, 200)
		h.svc.chains[0].Fetcher = hanging
		h.svc.log, h.svc.slowPass = log, 5*time.Millisecond

		reported := func() *logrus.Entry {
			for _, entry := range hook.AllEntries() {
				if entry.Message == "pass is still running" {
					return entry
				}
			}

			return nil
		}

		h.runUntil(t, func() bool { return reported() != nil })

		entry := reported()
		assert.Equal(t, "fetching logs", entry.Data["stage"])
		assert.Equal(t, uint64(200), entry.Data["to"])
		assert.NotEmpty(t, entry.Data["running_for"])
	})

	t.Run("an idle chain goes on asking for the head", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		h := newHarness(t, st, Config{StallTimeout: 40 * time.Millisecond}, nil, 100)
		h.runUntil(t, func() bool { return h.head.called() > 2 })
	})

	t.Run("a chain has its own poll interval", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		h := newHarness(t, st, Config{}, nil, 100)
		h.svc.chains[0].PollInterval = time.Hour
		require.NoError(t, h.svc.Start(context.Background()))

		time.Sleep(100 * time.Millisecond)

		require.NoError(t, h.svc.Stop())
		assert.Equal(t, 1, h.head.called())
	})

	t.Run("a chain at the head waits although the head moves on", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		h := newHarness(t, st, Config{}, nil, 200)
		h.svc.chains[0].PollInterval = time.Hour
		// Every answer names a newer finalized block.
		h.head.onCall = func() { h.head.block += 10 }

		require.NoError(t, h.svc.Start(context.Background()))

		time.Sleep(100 * time.Millisecond)

		require.NoError(t, h.svc.Stop())
		assert.Equal(t, 1, h.head.called())
		assert.Len(t, h.fetcher.recorded(), 1)
	})

	t.Run("a chain that is behind does not wait", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		h := newHarness(t, st, Config{MaxBatchBlocks: 10}, nil, 200)
		h.svc.chains[0].PollInterval = time.Hour

		h.runUntil(t, func() bool {
			calls := h.fetcher.recorded()

			return len(calls) > 3 && calls[len(calls)-1].to == 200
		})
	})

	t.Run("a chain whose endpoints are down leaves the others alone", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)
		seedChain(t, st, 100)

		var checks atomic.Int64

		healthy := &fakeFetcher{}
		broken := &fakeFetcher{}
		head := &fakeHead{block: 250}
		cfg := Config{
			StallTimeout: 20 * time.Millisecond, PollInterval: 2 * time.Millisecond,
			RetryInterval: 2 * time.Millisecond,
		}

		svc := NewService(quietLog(), cfg, st, []Chain{
			{
				Info: testInfo, Contracts: fakeContracts{id: testChainID},
				Fetcher: healthy, Head: head, Caller: &fakeCaller{},
			},
			{
				Info: chain.Info{Name: "xdai", ID: 100}, Contracts: fakeContracts{id: 100},
				Fetcher: broken, Head: &fakeHead{block: 110}, Caller: &fakeCaller{},
				Check: func(context.Context) error {
					checks.Add(1)

					return errors.New("no endpoint available")
				},
			},
		}, toyHandlers)

		require.NoError(t, svc.Start(context.Background()))

		require.Eventually(t, func() bool {
			return checks.Load() > 5 && len(healthy.recorded()) > 0 && head.called() > 5
		}, 30*time.Second, time.Millisecond)

		require.NoError(t, svc.Stop())
		assert.Empty(t, broken.recorded(), "no log is asked of endpoints that did not pass the check")
	})
}

// gateStore holds the first file write of a commit until it is released.
type gateStore struct {
	store.Store

	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (g *gateStore) Put(ctx context.Context, key string, data []byte, opts store.PutOptions) (string, error) {
	if isFile(write{key: key}) {
		g.once.Do(func() {
			close(g.entered)
			<-g.release
		})
	}

	return g.Store.Put(ctx, key, data, opts)
}

func TestServiceStop(t *testing.T) {
	t.Run("finishes the commit it is in", func(t *testing.T) {
		// What the store looks like after the first batch of the scenario.
		wantStore := newStore(t)
		seed(t, wantStore)

		cfg := scenarioConfig()
		cfg.UntilBlock = map[string]uint64{"base": 110}
		require.NoError(t, newHarness(t, wantStore, cfg, scenarioLogs(), 250).run(t))

		st := newStore(t)
		seed(t, st)

		gate := &gateStore{Store: st, entered: make(chan struct{}), release: make(chan struct{})}
		cfg = scenarioConfig()
		cfg.UntilBlock = nil

		h := newHarness(t, gate, cfg, scenarioLogs(), 250)
		require.NoError(t, h.svc.Start(context.Background()))

		<-gate.entered

		stopped := make(chan error, 1)

		go func() { stopped <- h.svc.Stop() }()

		select {
		case err := <-stopped:
			require.FailNow(t, "Stop returned while the commit was still running", "result: %v", err)
		case <-time.After(100 * time.Millisecond):
		}

		assert.Equal(t, uint64(0), readCursor(t, st).Batch)

		close(gate.release)
		require.NoError(t, <-stopped)

		// The batch is complete, the status and the feed over all chains
		// know it, and nothing after it was started.
		requireSameStore(t, dump(t, wantStore), dump(t, st))
		assert.Len(t, h.fetcher.recorded(), 1)
	})

	t.Run("cancelling the context of Start does the same", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		gate := &gateStore{Store: st, entered: make(chan struct{}), release: make(chan struct{})}
		cfg := scenarioConfig()
		cfg.UntilBlock = nil

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		h := newHarness(t, gate, cfg, scenarioLogs(), 250)
		require.NoError(t, h.svc.Start(ctx))

		<-gate.entered
		cancel()
		time.Sleep(20 * time.Millisecond)
		close(gate.release)

		require.NoError(t, waitFor(t, h.svc))

		cursor := readCursor(t, st)
		assert.Equal(t, uint64(110), cursor.Block)
		assert.Equal(t, uint64(1), cursor.Batch)
	})

	t.Run("drops a batch that is not committed yet", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		before := dump(t, st)

		fetcher := &hangingFetcher{entered: make(chan struct{})}
		h := newHarness(t, st, Config{}, nil, 250)
		h.svc.chains[0].Fetcher = fetcher

		require.NoError(t, h.svc.Start(context.Background()))
		<-fetcher.entered
		require.NoError(t, h.svc.Stop())

		requireSameStore(t, before, dump(t, st))
	})

	t.Run("before Start and twice", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		h := newHarness(t, st, Config{}, nil, 100)
		require.NoError(t, h.svc.Stop())
		require.Error(t, h.svc.Wait())

		require.NoError(t, h.svc.Start(context.Background()))
		require.Error(t, h.svc.Start(context.Background()))
		require.NoError(t, h.svc.Stop())
		require.NoError(t, h.svc.Stop())
	})
}

func TestServiceRejectsBadFetcherOutput(t *testing.T) {
	tests := []struct {
		name string
		logs []chain.Log
	}{
		{
			name: "out of order",
			logs: []chain.Log{
				toyLog(105, 0, 0, opTransfer, addr(1), addr(2)),
				toyLog(104, 0, 0, opTransfer, addr(1), addr(2)),
			},
		},
		{
			name: "same log twice",
			logs: []chain.Log{
				toyLog(105, 3, 0, opTransfer, addr(1), addr(2)),
				toyLog(105, 3, 0, opTransfer, addr(1), addr(2)),
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			st := newStore(t)
			seed(t, st)

			before := dump(t, st)

			h := newHarness(t, st, Config{}, test.logs, 200)
			h.runUntil(t, func() bool { return len(h.fetcher.recorded()) > 2 })
			requireSameStore(t, before, dump(t, st))
		})
	}

	require.Error(t, checkLogs([]chain.Log{{Block: 99}}, 100, 200))
	require.Error(t, checkLogs([]chain.Log{{Block: 201}}, 100, 200))
	require.NoError(t, checkLogs([]chain.Log{{Block: 100}, {Block: 100, LogIndex: 1}, {Block: 200}}, 100, 200))
}

func TestServiceValidation(t *testing.T) {
	good := Chain{
		Info: testInfo, Contracts: fakeContracts{id: testChainID},
		Fetcher: &fakeFetcher{}, Head: &fakeHead{}, Caller: &fakeCaller{},
	}

	tests := []struct {
		name       string
		cfg        Config
		chains     []Chain
		store      bool
		noHandlers bool
	}{
		{name: "no chains", chains: nil, store: true},
		{name: "no store", chains: []Chain{good}},
		{name: "no handlers", chains: []Chain{good}, store: true, noHandlers: true},
		{name: "missing collaborator", chains: []Chain{{Info: testInfo, Contracts: good.Contracts}}, store: true},
		{name: "chain listed twice", chains: []Chain{good, good}, store: true},
		{
			name:  "contracts of another chain",
			store: true,
			chains: []Chain{{
				Info: testInfo, Contracts: fakeContracts{id: 1},
				Fetcher: good.Fetcher, Head: good.Head, Caller: good.Caller,
			}},
		},
		{
			name: "until-block for an unknown chain", chains: []Chain{good}, store: true,
			cfg: Config{UntilBlock: map[string]uint64{"mainnet": 5}},
		},
		{name: "negative poll interval", chains: []Chain{good}, store: true, cfg: Config{PollInterval: -1}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var st store.Store
			if test.store {
				st = newStore(t)
			}

			handlers := Handlers(toyHandlers)
			if test.noHandlers {
				handlers = nil
			}

			svc := NewService(quietLog(), test.cfg, st, test.chains, handlers)
			require.Error(t, svc.Start(context.Background()))
		})
	}
}
