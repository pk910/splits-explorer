package engine

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

var (
	wallet   = addr(0x300)
	swapper  = addr(0x900) // in the seeded registry
	oracle   = addr(0x400)
	goodCoin = addr(0x71) // tokenCaller knows it
	badCoin  = addr(0x72) // its calls revert
)

// scenarioLogs is a history of blocks 101..200 that makes the loop do
// everything it can do: appends, new accounts, sealed chunks, registry
// changes, token lookups, empty ranges, ranges without handled logs, and a
// range that has to be split.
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
	// 6), all from account 1, which seals a chunk on the way.
	for i := range uint64(4) {
		logs = append(logs, toyLog(131, i, uint32(i), opTransfer, addr(1), addr(0x202)))
	}

	for i := range uint64(4) {
		logs = append(logs, toyLog(133, i, 0, opTransfer, addr(1), addr(0x203)))
	}

	logs = append(logs,
		toyLog(135, 0, 0, opTransfer, addr(1), addr(0x200)),
		toyLog(135, 1, 0, opTransfer, addr(1), addr(0x201)),
		// Tokens, known and unknown; contracts followed from the registry.
		toyLog(150, 0, 0, opToken, addr(3), goodCoin),
		toyLog(150, 1, 0, opToken, addr(3), badCoin),
		toyLog(160, 0, 0, opFollowed, wallet, nil),
		toyLog(160, 1, 0, opFollowed, swapper, nil),
		toyLog(161, 0, 0, opToken, addr(4), goodCoin),
		// An oracle: followed from the registry, like the wallet.
		toyLog(170, 0, 0, opOracle, addr(2), oracle),
		toyLog(170, 1, 0, opFollowed, oracle, nil),
		toyLog(185, 0, 0, opFollowed, oracle, nil),
		toyLog(199, 0, 0, opTransfer, addr(4), addr(0x204)),
	)

	return logs
}

func scenarioConfig() Config {
	return Config{
		MaxBatchBlocks: 10,
		MaxBatchLogs:   6,
		UntilBlock:     map[string]uint64{"base": 200},
	}
}

// reference runs the scenario without interruption.
func reference(t *testing.T) (map[string][]byte, []*journal.Batch) {
	t.Helper()

	st := newStore(t)
	seed(t, st)

	h := newHarness(t, st, scenarioConfig(), scenarioLogs(), 250)
	require.NoError(t, h.run(t))

	return dump(t, st), journals(t, st)
}

func TestServiceIndexesTheScenario(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	seed(t, st)

	recording := &crashStore{Store: st}
	h := newHarness(t, recording, scenarioConfig(), scenarioLogs(), 250)
	require.NoError(t, h.run(t))

	assert.Equal(t, &registry.Cursor{Block: 200, Batch: 8, Time: fixedTime}, readCursor(t, st))

	// Batch ranges: empty ranges and ranges whose logs change nothing
	// (111..130, 173..182) leave no journal, and the range 131..140 is split
	// at a block boundary, which shifts the ranges after it.
	type span struct{ number, from, to uint64 }

	got := make([]span, 0, 8)
	appends, replaces := 0, 0

	for _, batch := range journals(t, st) {
		got = append(got, span{batch.Number, batch.FromBlock, batch.ToBlock})

		for _, m := range batch.Mutations {
			if m.Op == journal.OpAppend {
				appends++
			} else {
				replaces++
			}
		}
	}

	assert.Equal(t, []span{
		{1, 101, 110}, {2, 131, 132}, {3, 133, 142}, {4, 143, 152}, {5, 153, 162},
		{6, 163, 172}, {7, 183, 192}, {8, 193, 200},
	}, got)
	assert.Positive(t, appends)
	assert.Positive(t, replaces)

	// Journals are private, everything else is public.
	for _, p := range recording.recorded() {
		assert.Equal(t, !isJournalKey(p.key), p.opts.Public, p.key)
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
	one, err := account.Read(ctx, st, testChainID, addr(1))
	require.NoError(t, err)
	assert.Equal(t, uint64(12), one.EventCount())
	assert.Equal(t, uint32(1), one.EventChunks(), "8 events per chunk")

	sent, ok := one.State.Amount(spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_WITHDRAWN, toyContract, toyToken)
	require.True(t, ok)
	assert.Equal(t, int64(1+2+(1+2+3+4)+(1+2+3+4)+1+2), sent.Int64())

	// The wallet was followed in the batch that created it and later from
	// the registry, and so was the oracle.
	events := func(address []byte) []*spxpb.Event {
		snap, err := account.Read(ctx, st, testChainID, address)
		require.NoError(t, err)

		out, err := snap.LatestEvents(ctx, 100)
		require.NoError(t, err)

		return out
	}

	walletEvents := events(wallet)
	require.Len(t, walletEvents, 2)
	assert.Equal(t, uint64(160), walletEvents[0].GetBlock())
	assert.Equal(t, uint64(105), walletEvents[1].GetBlock())
	assert.Equal(t, "SplitWalletV2", walletEvents[0].GetData()[0].GetValue())

	oracleEvents := events(oracle)
	require.Len(t, oracleEvents, 2, "the log of block 185 finds the oracle in the registry")
	assert.Equal(t, uint64(185), oracleEvents[0].GetBlock())
	assert.Equal(t, uint64(170), oracleEvents[1].GetBlock())

	assert.Len(t, events(swapper), 1)

	// Tokens were looked up once each and stored, reverts included.
	reg, err := registry.Load(ctx, st, testChainID, 0)
	require.NoError(t, err)
	assert.Equal(t, 3, reg.ContractCount(), "the seeded swapper, the wallet and the oracle")
	assert.Equal(t, 2, reg.TokenCount())

	good, ok := reg.Token(goodCoin)
	require.True(t, ok)
	assert.Equal(t, "TOY", good.GetSymbol())
	assert.Equal(t, int32(18), good.GetDecimals())

	bad, ok := reg.Token(badCoin)
	require.True(t, ok)
	assert.Nil(t, bad.Symbol)
	assert.Nil(t, bad.Decimals)

	assert.Equal(t, 4, h.caller.calls, "two calls per token, none for the second use")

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

// TestCrashRecovery kills the indexer at each of the three points of a
// commit, in every batch of the scenario, restarts it and compares the store
// with that of an uninterrupted run, byte for byte.
func TestCrashRecovery(t *testing.T) {
	want, batches := reference(t)
	require.GreaterOrEqual(t, len(batches), 5)

	type crashPoint struct {
		name        string
		crashBefore func(batch *journal.Batch) func(key string, done []put) bool
	}

	points := []crashPoint{
		{
			name: "after the journal PUT",
			crashBefore: func(batch *journal.Batch) func(string, []put) bool {
				return func(_ string, done []put) bool {
					_, committed := putsSince(done, batch.Number)

					return committed
				}
			},
		},
		{
			name: "after half the mutations",
			crashBefore: func(batch *journal.Batch) func(string, []put) bool {
				return func(_ string, done []put) bool {
					applied, committed := putsSince(done, batch.Number)

					return committed && len(applied) >= len(batch.Mutations)/2
				}
			},
		},
		{
			name: "before the cursor",
			crashBefore: func(batch *journal.Batch) func(string, []put) bool {
				return func(key string, done []put) bool {
					_, committed := putsSince(done, batch.Number)

					return committed && isCursorKey(key)
				}
			},
		},
	}

	for _, point := range points {
		for _, batch := range batches {
			t.Run(point.name+"/batch "+string(rune('0'+batch.Number)), func(t *testing.T) {
				t.Parallel()

				backing := newStore(t)
				seed(t, backing)

				// First life: ends when the store "dies". The loop keeps
				// failing and gives up after the stall timeout.
				crashing := &crashStore{Store: backing, crashBefore: point.crashBefore(batch)}
				cfg := scenarioConfig()
				cfg.StallTimeout = 300 * time.Millisecond

				first := newHarness(t, crashing, cfg, scenarioLogs(), 250)
				require.ErrorIs(t, first.run(t), ErrStalled)
				require.True(t, crashing.hasCrashed())

				// The batch is committed (its journal is there) but the
				// cursor still names the batch before it.
				_, _, err := backing.Get(context.Background(), spx.JournalKey(testChainID, batch.Number))
				require.NoError(t, err)
				assert.Equal(t, batch.Number-1, readCursor(t, backing).Batch)

				// Second life.
				second := newHarness(t, backing, scenarioConfig(), scenarioLogs(), 250)
				require.NoError(t, second.run(t))

				requireSameStore(t, want, dump(t, backing))

				// The committed batch was applied from its journal, not
				// computed again: its range was not fetched a second time.
				for _, call := range second.fetcher.recorded() {
					assert.Greater(t, call.from, batch.ToBlock)
				}
			})
		}
	}
}

// flakyStore fails one chosen write and works again afterwards.
type flakyStore struct {
	store.Store

	mu     sync.Mutex
	fail   func(key string, done []put) bool
	puts   []put
	failed bool
}

func (f *flakyStore) Put(ctx context.Context, key string, data []byte, opts store.PutOptions) (string, error) {
	f.mu.Lock()

	if !f.failed && f.fail(key, f.puts) {
		f.failed = true
		f.mu.Unlock()

		return "", errors.New("injected write error")
	}

	f.puts = append(f.puts, put{key: key, opts: opts})
	f.mu.Unlock()

	return f.Store.Put(ctx, key, data, opts)
}

// TestServiceRecoversWithoutRestart lets single writes fail. The loop must
// complete the committed batch from its journal and carry on, in the same
// process, and end with the same store.
func TestServiceRecoversWithoutRestart(t *testing.T) {
	want, batches := reference(t)

	tests := []struct {
		name string
		fail func(key string, done []put) bool
	}{
		{
			name: "the journal PUT of batch 2",
			fail: func(key string, _ []put) bool { return key == spx.JournalKey(testChainID, 2) },
		},
		{
			name: "a mutation of batch 3",
			fail: func(key string, done []put) bool {
				applied, committed := putsSince(done, 3)

				return committed && len(applied) == len(batches[2].Mutations)/2 && !isCursorKey(key)
			},
		},
		{
			name: "the cursor of batch 4",
			fail: func(key string, done []put) bool {
				_, committed := putsSince(done, 4)

				return committed && isCursorKey(key)
			},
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
			require.True(t, flaky.failed)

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
		toyLog(102, 0, 0, opFail, addr(1), nil),
	}

	cfg := Config{StallTimeout: 100 * time.Millisecond}
	h := newHarness(t, st, cfg, logs, 150)

	err := h.run(t)
	require.ErrorIs(t, err, ErrStalled)
	assert.ErrorContains(t, err, "toy handler failed")
	assert.Greater(t, len(h.fetcher.recorded()), 1, "the batch is retried")
	requireSameStore(t, before, dump(t, st))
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
		assert.Empty(t, journals(t, st))

		// Ranges end at 110 (written: first write), 120 (30 s later: not
		// written), 130 (60 s: written), 140 (not written), 150 (written).
		writes := recording.recorded()
		assert.Len(t, writes, 3)

		for _, write := range writes {
			assert.True(t, isCursorKey(write.key), "an empty range writes the cursor only, not %s", write.key)
		}

		assert.Equal(t, &registry.Cursor{Block: 150, Batch: 0, Time: fixedTime.Add(150 * time.Second)},
			readCursor(t, st))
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

		assert.Equal(t, fixedTime.Add(120*time.Second), readCursor(t, st).Time)
		assert.Len(t, h.fetcher.recorded(), 2)
	})

	t.Run("a stop stores the cursor", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		h := newHarness(t, st, Config{MaxBatchBlocks: 10}, nil, 130)
		require.NoError(t, h.svc.Start(context.Background()))

		// Wait until the loop is idle: it has asked for the head more often
		// than there are ranges.
		require.Eventually(t, func() bool {
			h.head.mu.Lock()
			defer h.head.mu.Unlock()

			return h.head.calls > 4
		}, 10*time.Second, 2*time.Millisecond)

		assert.Equal(t, uint64(110), readCursor(t, st).Block, "the clock stands still")
		require.NoError(t, h.svc.Stop())
		assert.Equal(t, uint64(130), readCursor(t, st).Block)
		assert.Empty(t, journals(t, st))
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
	h := newHarness(t, st, cfg, logs, 300)
	require.NoError(t, h.run(t))

	type span struct{ from, to uint64 }

	got := make([]span, 0, 5)
	for _, batch := range journals(t, st) {
		got = append(got, span{batch.FromBlock, batch.ToBlock})
	}

	// 101 alone (102 would exceed the limit), 102 alone, 103 with the empty
	// 104, the oversized 105 whole, then the rest of the range.
	assert.Equal(t, []span{{101, 101}, {102, 102}, {103, 104}, {105, 105}, {106, 300}}, got)

	snap, err := account.Read(context.Background(), st, testChainID, addr(0x200))
	require.NoError(t, err)
	assert.Equal(t, uint64(16), snap.EventCount())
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
		assert.Equal(t, &registry.Cursor{Block: 120, Batch: 2, Time: fixedTime}, readCursor(t, st))

		snap, err := account.Read(context.Background(), st, testChainID, addr(0x200))
		require.NoError(t, err)
		assert.Equal(t, uint64(2), snap.EventCount(), "block 121 is not indexed")
	})

	t.Run("a chain that is already there does nothing", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		before := dump(t, st)

		for _, until := range []uint64{100, 60} {
			h := newHarness(t, st, Config{UntilBlock: map[string]uint64{"base": until}}, logs, 1000)
			require.NoError(t, h.run(t))
			assert.Empty(t, h.fetcher.recorded())
			assert.Zero(t, h.head.calls)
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
	require.NoError(t, registry.WriteCursor(context.Background(), st, testChainID,
		&registry.Cursor{Block: 100, Batch: 0, Time: fixedTime, Frozen: true}))

	before := dump(t, st)

	h := newHarness(t, st, Config{}, scenarioLogs(), 1000)
	require.NoError(t, h.run(t))

	assert.Empty(t, h.fetcher.recorded())
	assert.Zero(t, h.head.calls)
	requireSameStore(t, before, dump(t, st))
}

func TestServiceStartsWithoutCursor(t *testing.T) {
	st := newStore(t)

	logs := []chain.Log{toyLog(52, 0, 0, opTransfer, addr(1), addr(0x200))}
	cfg := Config{MaxBatchBlocks: 10, UntilBlock: map[string]uint64{"base": 65}}
	h := newHarness(t, st, cfg, logs, 1000)
	h.svc.chains[0].StartBlock = 50

	require.NoError(t, h.run(t))

	assert.Equal(t, []fetchCall{{from: 50, to: 59}, {from: 60, to: 65}},
		stripFollowed(h.fetcher.recorded()))
	assert.Equal(t, &registry.Cursor{Block: 65, Batch: 1, Time: fixedTime}, readCursor(t, st))

	batches := journals(t, st)
	require.Len(t, batches, 1)
	assert.Equal(t, uint64(50), batches[0].FromBlock)
}

// hangingFetcher blocks until its context ends.
type hangingFetcher struct {
	entered chan struct{}
	once    sync.Once
}

func (f *hangingFetcher) Fetch(ctx context.Context, _, _ uint64, _ chain.Tracked) ([]chain.Log, error) {
	f.once.Do(func() { close(f.entered) })
	<-ctx.Done()

	return nil, ctx.Err()
}

func TestServiceStallTimeout(t *testing.T) {
	t.Run("a chain that keeps failing ends the service", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		before := dump(t, st)

		h := newHarness(t, st, Config{StallTimeout: 80 * time.Millisecond}, nil, 200)
		h.fetcher.err = errors.New("rpc is down")

		started := time.Now()
		err := h.run(t)

		require.ErrorIs(t, err, ErrStalled)
		assert.ErrorContains(t, err, "rpc is down")
		assert.ErrorContains(t, err, "base")
		assert.GreaterOrEqual(t, time.Since(started), 80*time.Millisecond)
		assert.Greater(t, len(h.fetcher.recorded()), 1, "it retried before giving up")
		requireSameStore(t, before, dump(t, st))

		// Stop after the end reports the same.
		require.ErrorIs(t, h.svc.Stop(), ErrStalled)
	})

	t.Run("a failing head reader counts as well", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		h := newHarness(t, st, Config{StallTimeout: 50 * time.Millisecond}, nil, 200)
		h.head.err = errors.New("no finalized block")

		require.ErrorIs(t, h.run(t), ErrStalled)
	})

	t.Run("a call that hangs is cut off", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		h := newHarness(t, st, Config{StallTimeout: 80 * time.Millisecond}, nil, 200)
		h.svc.chains[0].Fetcher = &hangingFetcher{entered: make(chan struct{})}

		err := h.run(t)
		require.ErrorIs(t, err, ErrStalled)
		require.ErrorIs(t, err, context.DeadlineExceeded)
	})

	t.Run("an idle chain is not stalled", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		h := newHarness(t, st, Config{StallTimeout: 40 * time.Millisecond}, nil, 100)
		require.NoError(t, h.svc.Start(context.Background()))

		time.Sleep(150 * time.Millisecond)

		require.NoError(t, h.svc.Stop())
		assert.Greater(t, h.head.calls, 2)
	})

	t.Run("one stalled chain stops the others", func(t *testing.T) {
		st := newStore(t)
		seed(t, st)

		healthy := &fakeFetcher{}
		broken := &fakeFetcher{err: errors.New("rpc is down")}
		cfg := Config{
			StallTimeout: 80 * time.Millisecond, PollInterval: 2 * time.Millisecond,
			RetryInterval: 2 * time.Millisecond,
		}

		svc := NewService(quietLog(), cfg, st, []Chain{
			{
				Info: testInfo, Contracts: fakeContracts{id: testChainID},
				Fetcher: healthy, Head: &fakeHead{block: 100}, Caller: &fakeCaller{},
			},
			{
				Info: chain.Info{Name: "xdai", ID: 100}, Contracts: fakeContracts{id: 100},
				Fetcher: broken, Head: &fakeHead{block: 10}, Caller: &fakeCaller{},
			},
		}, testLimits, account.DefaultEventPolicy(), toyDispatch)

		require.NoError(t, svc.Start(context.Background()))

		err := waitFor(t, svc)
		require.ErrorIs(t, err, ErrStalled)
		assert.ErrorContains(t, err, "xdai")
	})
}

// gateStore holds the first mutation write of a commit until it is released.
type gateStore struct {
	store.Store

	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (g *gateStore) Put(ctx context.Context, key string, data []byte, opts store.PutOptions) (string, error) {
	if !isJournalKey(key) && !isCursorKey(key) {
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

		// The batch is complete and nothing after it was started.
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
		assert.Equal(t, &registry.Cursor{Block: 110, Batch: 1, Time: fixedTime}, readCursor(t, st))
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

			h := newHarness(t, st, Config{StallTimeout: 50 * time.Millisecond}, test.logs, 200)
			require.ErrorIs(t, h.run(t), ErrStalled)
			requireSameStore(t, before, dump(t, st))
		})
	}

	assert.Error(t, checkLogs([]chain.Log{{Block: 99}}, 100, 200))
	assert.Error(t, checkLogs([]chain.Log{{Block: 201}}, 100, 200))
	assert.NoError(t, checkLogs([]chain.Log{{Block: 100}, {Block: 100, LogIndex: 1}, {Block: 200}}, 100, 200))
}

func TestServiceValidation(t *testing.T) {
	good := Chain{
		Info: testInfo, Contracts: fakeContracts{id: testChainID},
		Fetcher: &fakeFetcher{}, Head: &fakeHead{}, Caller: &fakeCaller{},
	}

	tests := []struct {
		name   string
		cfg    Config
		chains []Chain
		store  bool
	}{
		{name: "no chains", chains: nil, store: true},
		{name: "no store", chains: []Chain{good}},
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

			svc := NewService(quietLog(), test.cfg, st, test.chains, testLimits,
				account.DefaultEventPolicy(), nil)
			require.Error(t, svc.Start(context.Background()))
		})
	}
}
