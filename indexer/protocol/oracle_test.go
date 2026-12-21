package protocol

import (
	"bytes"
	"encoding/hex"
	"math/big"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// read prepares the answer to a contract read without arguments; a nil
// result is a revert.
func (e *areaEnv) read(to []byte, function func() (*abi.Function, error), result []byte) {
	e.t.Helper()

	fn, err := function()
	require.NoError(e.t, err)

	input, err := fn.EncodeInput()
	require.NoError(e.t, err)

	e.reads[readKey(to, input)] = result
}

func uniPairArg(base, quote, pool []byte, period int64) any {
	return []any{[]any{base, quote}, []any{pool, big.NewInt(period)}}
}

func createUniArgs(oracle, owner []byte, paused bool, period int64, pairs ...any) abi.Args {
	return args("oracle", oracle, "params", []any{owner, paused, big.NewInt(period), list(pairs...)})
}

var (
	poolA = a(0x71)
	poolB = a(0x72)
	poolC = a(0x73)
)

// uniPairsOf lists an oracle's pair details as "base quote pool fee period"
// with the last bytes of the addresses.
func uniPairsOf(oracle *spxpb.UniV3Oracle) []string {
	out := make([]string, 0, len(oracle.GetPairDetails()))

	for _, detail := range oracle.GetPairDetails() {
		out = append(out, hexAddress(detail.GetBase())[40:]+" "+hexAddress(detail.GetQuote())[40:]+" "+
			hexAddress(detail.GetPool())[40:]+" "+big.NewInt(int64(detail.GetFee())).String()+" "+
			amountOf(detail.GetPeriod()).String())
	}

	return out
}

// newUniOracle creates oracleA in block 10 with the pairs (tokenA, tokenB)
// on poolA (fee 500) and (tokenA, tokenC) on poolB (not a pool).
func newUniOracle(t *testing.T) *areaEnv {
	t.Helper()

	env := newAreaEnv(t)
	env.read(poolA, poolFeeFunction, word(500))
	env.read(poolB, poolFeeFunction, nil)
	env.run(step{
		log:   testLog(a(0xfb), 10, 1, 3),
		apply: handleCreateUniV3Oracle,
		args: createUniArgs(oracleA, ownerA, false, 1800,
			uniPairArg(tokenA, tokenB, poolA, 60), uniPairArg(tokenA, tokenC, poolB, 0)),
	})

	return env
}

func TestCreateUniV3Oracle(t *testing.T) {
	env := newAreaEnv(t)
	env.read(poolA, poolFeeFunction, word(500))
	env.read(poolB, poolFeeFunction, nil)
	// Return data that is no uint24: taken as a revert.
	env.read(poolC, poolFeeFunction, []byte{1, 2, 3})

	env.run(step{
		log:   testLog(a(0xfb), 10, 1, 3),
		apply: handleCreateUniV3Oracle,
		args: createUniArgs(oracleA, ownerA, true, 1800,
			uniPairArg(tokenC, tokenB, poolC, 5),
			uniPairArg(tokenA, tokenB, poolA, 60),
			uniPairArg(tokenA, tokenC, poolB, 0),
			// The reverse of the first pair, named again on another pool:
			// the later one counts.
			uniPairArg(tokenB, tokenC, poolA, 7),
		),
	})

	snap := env.snapshot(oracleA)
	oracle := snap.State.UniV3Oracle()
	require.NotNil(t, oracle)

	base := oracle.GetBase()
	assert.Equal(t, spxpb.OracleType_ORACLE_TYPE_UNISWAP_V3_TWAP, base.GetType())
	assert.Equal(t, uint64(10), base.GetCreatedBlock())
	assert.Equal(t, uint64(10), base.GetLatestBlock())
	assert.Equal(t, uint64(1_700_000_010), base.GetLatestActivity())
	assert.Equal(t, ownerA, base.GetOwner())
	require.NotNil(t, base.Paused)
	assert.True(t, base.GetPaused())
	assert.Equal(t, "1800", amountOf(oracle.GetDefaultPeriod()).String())

	// Both directions of every pair, ordered by base and quote.
	assert.Equal(t, []string{
		"e1 e2 71 500 60", "e1 e3 72 0 0", "e2 e1 71 500 60", "e2 e3 71 500 7",
		"e3 e1 72 0 0", "e3 e2 71 500 7",
	}, uniPairsOf(oracle))

	// One read per pool.
	assert.Len(t, env.made, 3)

	// An oracle is not an account and has no events. Its owner is a user.
	assert.Nil(t, snap.State.Account())
	assert.Empty(t, env.eventIDs(oracleA))
	assert.Equal(t, typeUser, env.snapshot(ownerA).State.Type())
	assert.Empty(t, env.relations(ownerA))

	assert.Equal(t, chain.KindUniV3Oracle, env.tracked[string(oracleA)])
	assert.Equal(t, uint64(10), env.registry[string(oracleA)].GetCreatedBlock())
	assert.Zero(t, env.registry[string(oracleA)].GetType())

	// The tokens of the pairs are saved.
	assert.Contains(t, env.tokens, string(tokenA))
	assert.Contains(t, env.tokens, string(tokenC))
}

func TestCreateUniV3OracleZeroPeriod(t *testing.T) {
	env := newAreaEnv(t)
	env.run(step{
		log: testLog(a(0xfb), 10, 1, 3), apply: handleCreateUniV3Oracle,
		args: createUniArgs(oracleA, zeroAddress, false, 0),
	})

	oracle := env.snapshot(oracleA).State.UniV3Oracle()

	// Zero, not absent: the dump's column is not null.
	require.NotNil(t, oracle.DefaultPeriod)
	assert.Empty(t, oracle.GetDefaultPeriod())
	assert.Equal(t, zeroAddress, oracle.GetBase().GetOwner())
	assert.Empty(t, oracle.GetPairDetails())
}

func TestUniV3OracleUpdates(t *testing.T) {
	tests := []struct {
		name  string
		block uint64
		apply applyFunc
		args  abi.Args
		check func(t *testing.T, env *areaEnv, oracle *spxpb.UniV3Oracle)
	}{
		{
			name: "SetDefaultPeriod", block: 20, apply: handleUniV3SetDefaultPeriod,
			args: args("defaultPeriod", big.NewInt(3600)),
			check: func(t *testing.T, _ *areaEnv, oracle *spxpb.UniV3Oracle) {
				assert.Equal(t, "3600", amountOf(oracle.GetDefaultPeriod()).String())
			},
		},
		{
			name: "SetDefaultPeriod to zero", block: 20, apply: handleUniV3SetDefaultPeriod,
			args: args("defaultPeriod", big.NewInt(0)),
			check: func(t *testing.T, _ *areaEnv, oracle *spxpb.UniV3Oracle) {
				require.NotNil(t, oracle.DefaultPeriod)
				assert.Empty(t, oracle.GetDefaultPeriod())
			},
		},
		{
			name: "SetPairDetails", block: 20, apply: handleUniV3SetPairDetails,
			args: args("params", list(
				uniPairArg(tokenB, tokenA, poolB, 120), // both directions change
				uniPairArg(tokenC, tokenB, poolA, 30),  // a new pair
			)),
			check: func(t *testing.T, _ *areaEnv, oracle *spxpb.UniV3Oracle) {
				assert.Equal(t, []string{
					"e1 e2 72 0 120", "e1 e3 72 0 0", "e2 e1 72 0 120", "e2 e3 71 500 30",
					"e3 e1 72 0 0", "e3 e2 71 500 30",
				}, uniPairsOf(oracle))
			},
		},
		{
			name: "SetPaused", block: 20, apply: handleUniV3SetPaused, args: args("paused", true),
			check: func(t *testing.T, _ *areaEnv, oracle *spxpb.UniV3Oracle) {
				assert.True(t, oracle.GetBase().GetPaused())
			},
		},
		{
			name: "SetPaused in the block of the creation", block: 10, apply: handleUniV3SetPaused,
			args: args("paused", true),
			check: func(t *testing.T, _ *areaEnv, oracle *spxpb.UniV3Oracle) {
				assert.True(t, oracle.GetBase().GetPaused())
			},
		},
		{
			name: "OwnershipTransferred", block: 20, apply: handleUniV3OwnershipTransferred,
			args: args("oldOwner", ownerA, "newOwner", ownerB),
			check: func(t *testing.T, env *areaEnv, oracle *spxpb.UniV3Oracle) {
				assert.Equal(t, ownerB, oracle.GetBase().GetOwner())
				assert.Equal(t, typeUser, env.snapshot(ownerB).State.Type())
				assert.Equal(t, uint64(20), env.snapshot(ownerB).State.Account().GetCreatedBlock())
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := newUniOracle(t)
			env.run(step{log: testLog(oracleA, test.block, 2, 4), apply: test.apply, args: test.args})

			oracle := env.snapshot(oracleA).State.UniV3Oracle()
			test.check(t, env, oracle)

			// latestBlock and latestActivity only move forward.
			assert.Equal(t, uint64(10), oracle.GetBase().GetCreatedBlock())
			assert.Equal(t, test.block, oracle.GetBase().GetLatestBlock())
			assert.Equal(t, 1_700_000_000+test.block, oracle.GetBase().GetLatestActivity())
			assert.Nil(t, env.snapshot(oracleA).State.Account())
		})

		t.Run(test.name+" of an oracle nobody created", func(t *testing.T) {
			env := newAreaEnv(t)
			env.read(poolA, poolFeeFunction, word(500))
			env.read(poolB, poolFeeFunction, nil)

			err := env.apply(step{log: testLog(oracleA, 20, 2, 4), apply: test.apply, args: test.args})
			require.ErrorIs(t, err, ErrNoOracle)
		})
	}

	t.Run("an older log does not move latestBlock back", func(t *testing.T) {
		env := newUniOracle(t)
		env.run(
			step{
				log: testLog(oracleA, 30, 2, 4), apply: handleUniV3SetPaused,
				args: args("paused", true),
			},
			step{
				log: testLog(oracleA, 20, 3, 4), apply: handleUniV3SetDefaultPeriod,
				args: args("defaultPeriod", big.NewInt(5)),
			},
		)

		oracle := env.snapshot(oracleA).State.UniV3Oracle()
		assert.Equal(t, uint64(30), oracle.GetBase().GetLatestBlock())
		assert.Equal(t, "5", amountOf(oracle.GetDefaultPeriod()).String())
	})

	t.Run("a read that fails is an error, not a revert", func(t *testing.T) {
		env := newUniOracle(t)
		err := env.apply(step{
			log: testLog(oracleA, 20, 2, 4), apply: handleUniV3SetPairDetails,
			args: args("params", list(uniPairArg(tokenA, tokenB, poolC, 1))),
		})
		require.Error(t, err)
	})
}

// feedBytes builds one feed of a Chainlink path.
func feedBytes(aggregator byte, staleAfter uint32, decimals, operation byte) []byte {
	out := bytes.Repeat([]byte{aggregator}, 20)

	return append(out, byte(staleAfter>>16), byte(staleAfter>>8), byte(staleAfter), decimals, operation)
}

func joinFeeds(feeds ...[]byte) []byte { return bytes.Join(feeds, nil) }

// feedsOf lists feeds as "aggregator staleAfter decimals mul".
func feedsOf(feeds []*spxpb.ChainlinkFeed) []string {
	out := make([]string, 0, len(feeds))

	for _, feed := range feeds {
		mul := "div"
		if feed.GetMul() {
			mul = "mul"
		}

		out = append(out, hex.EncodeToString(feed.GetAggregatorV3())+" "+
			amountOf(feed.GetStaleAfter()).String()+" "+amountOf(feed.GetDecimals()).String()+" "+mul)
	}

	return out
}

func TestPathFeeds(t *testing.T) {
	const (
		ones   = "1111111111111111111111111111111111111111"
		twos   = "2222222222222222222222222222222222222222"
		threes = "3333333333333333333333333333333333333333"
	)

	tests := []struct {
		name string
		path []byte
		want []string
	}{
		{name: "no feed", path: nil, want: []string{}},
		{name: "less than a feed", path: bytes.Repeat([]byte{1}, 23), want: []string{}},
		{
			name: "one feed that multiplies",
			path: feedBytes(0x11, 3600, 8, 1),
			want: []string{ones + " 3600 8 mul"},
		},
		{
			name: "one feed that divides",
			path: feedBytes(0x11, 86400, 18, 0),
			want: []string{ones + " 86400 18 div"},
		},
		{
			name: "an operation that is neither",
			path: feedBytes(0x11, 0, 0, 2),
			want: []string{ones + " 0 0 div"},
		},
		{
			// The second feed is cut two digits early: its aggregator
			// starts with the operation byte of the first feed.
			name: "two feeds",
			path: joinFeeds(feedBytes(0x11, 3600, 8, 1), feedBytes(0x22, 1200, 6, 1)),
			want: []string{ones + " 3600 8 mul", "01" + twos + " 1200 6 mul"},
		},
		{
			name: "three feeds",
			path: joinFeeds(feedBytes(0x11, 3600, 8, 0), feedBytes(0x22, 1200, 6, 1),
				feedBytes(0x33, 16777215, 255, 1)),
			want: []string{
				ones + " 3600 8 div", "00" + twos + " 1200 6 mul", "01" + threes + " 16777215 255 mul",
			},
		},
		{
			name: "a feed without its operation byte",
			path: feedBytes(0x11, 3600, 8, 1)[:24],
			want: []string{ones + " 3600 8 div"},
		},
		{
			name: "bytes after the last whole feed are ignored",
			path: append(feedBytes(0x11, 3600, 8, 1), 0xff, 0xff),
			want: []string{ones + " 3600 8 mul"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			feeds, err := pathFeeds(test.path)
			require.NoError(t, err)
			assert.Equal(t, test.want, feedsOf(feeds))
		})
	}
}

func chainlinkPairArg(base, quote, path []byte, inverted bool) any {
	return []any{[]any{base, quote}, []any{path, inverted}}
}

// chainlinkPairsOf lists an oracle's pairs as "base quote inverted: feeds".
func chainlinkPairsOf(oracle *spxpb.ChainlinkOracle) []string {
	out := make([]string, 0, len(oracle.GetPairDetails()))

	for _, detail := range oracle.GetPairDetails() {
		line := hexAddress(detail.GetBase())[40:] + " " + hexAddress(detail.GetQuote())[40:]
		if detail.GetInverted() {
			line += " inverted"
		}

		for _, feed := range detail.GetFeeds() {
			line += " " + hex.EncodeToString(feed.GetAggregatorV3()[:2])
		}

		out = append(out, line)
	}

	return out
}

// newChainlinkOracle creates oracleA in block 10 with the pair
// (tokenA, tokenB) over two feeds.
func newChainlinkOracle(t *testing.T, sequencerFeed []byte) *areaEnv {
	t.Helper()

	env := newAreaEnv(t)

	var result []byte
	if sequencerFeed != nil {
		result = topicOf(sequencerFeed)
	}

	env.read(oracleA, sequencerFeedFunction, result)
	env.run(step{
		log:   testLog(a(0xfd), 10, 1, 3),
		apply: handleCreateChainlinkOracle,
		args: args("oracle", oracleA, "params", []any{ownerA, false, list(
			chainlinkPairArg(tokenA, tokenB,
				joinFeeds(feedBytes(0x22, 3600, 8, 1), feedBytes(0x11, 1200, 6, 0)), false),
			chainlinkPairArg(tokenA, tokenC, feedBytes(0x33, 60, 8, 0), true),
		)}),
	})

	return env
}

func TestCreateChainlinkOracle(t *testing.T) {
	env := newChainlinkOracle(t, a(0x5e))

	snap := env.snapshot(oracleA)
	oracle := snap.State.ChainlinkOracle()
	require.NotNil(t, oracle)

	base := oracle.GetBase()
	assert.Equal(t, spxpb.OracleType_ORACLE_TYPE_CHAINLINK, base.GetType())
	assert.Equal(t, uint64(10), base.GetCreatedBlock())
	assert.Equal(t, uint64(10), base.GetLatestBlock())
	assert.Equal(t, ownerA, base.GetOwner())
	require.NotNil(t, base.Paused)
	assert.False(t, base.GetPaused())
	assert.Equal(t, a(0x5e), oracle.GetSequencerFeed())

	// The reverse of a pair is saved as its inverse. The feeds of a pair
	// are ordered by aggregator: the second feed of the path, whose
	// aggregator starts with the first one's operation byte (01), comes
	// before the first (22).
	assert.Equal(t, []string{
		"e1 e2 0111 2222", "e1 e3 inverted 3333", "e2 e1 inverted 0111 2222", "e3 e1 3333",
	}, chainlinkPairsOf(oracle))

	assert.Nil(t, snap.State.Account())
	assert.Empty(t, env.eventIDs(oracleA))
	assert.Equal(t, typeUser, env.snapshot(ownerA).State.Type())
	assert.Equal(t, chain.KindChainlinkOracle, env.tracked[string(oracleA)])
	assert.Equal(t, uint64(10), env.registry[string(oracleA)].GetCreatedBlock())
	assert.Len(t, env.made, 1)

	t.Run("an oracle without a sequencer feed", func(t *testing.T) {
		env := newChainlinkOracle(t, nil)
		assert.Nil(t, env.snapshot(oracleA).State.ChainlinkOracle().SequencerFeed)
	})

	t.Run("a sequencer feed that is no address", func(t *testing.T) {
		env := newAreaEnv(t)
		env.read(oracleA, sequencerFeedFunction, bytes.Repeat([]byte{0xff}, 32))
		env.run(step{
			log: testLog(a(0xfd), 10, 1, 3), apply: handleCreateChainlinkOracle,
			args: args("oracle", oracleA, "params", []any{ownerA, true, list()}),
		})

		oracle := env.snapshot(oracleA).State.ChainlinkOracle()
		assert.Nil(t, oracle.SequencerFeed)
		assert.True(t, oracle.GetBase().GetPaused())
	})
}

func TestChainlinkOracleUpdates(t *testing.T) {
	tests := []struct {
		name  string
		apply applyFunc
		args  abi.Args
		check func(t *testing.T, env *areaEnv, oracle *spxpb.ChainlinkOracle)
	}{
		{
			name: "SetPairDetails", apply: handleChainlinkSetPairDetails,
			args: args("params", list(
				// A new path for an old pair: the feed of the old path that
				// the new one does not name stays, the one it names again
				// is replaced. Unlike at creation the reverse pair gets the
				// same flag.
				chainlinkPairArg(tokenA, tokenB,
					joinFeeds(feedBytes(0x22, 99, 8, 1), feedBytes(0x44, 1, 1, 1)), true),
				chainlinkPairArg(tokenB, tokenC, feedBytes(0x55, 1, 1, 1), false),
			)),
			check: func(t *testing.T, _ *areaEnv, oracle *spxpb.ChainlinkOracle) {
				assert.Equal(t, []string{
					"e1 e2 inverted 0111 0144 2222", "e1 e3 inverted 3333",
					"e2 e1 inverted 0111 0144 2222", "e2 e3 5555", "e3 e1 3333", "e3 e2 5555",
				}, chainlinkPairsOf(oracle))

				feeds := oracle.GetPairDetails()[0].GetFeeds()
				assert.Equal(t, "99", amountOf(feeds[2].GetStaleAfter()).String())
				assert.Equal(t, "1200", amountOf(feeds[0].GetStaleAfter()).String())
			},
		},
		{
			name: "SetPaused", apply: handleChainlinkSetPaused, args: args("paused", true),
			check: func(t *testing.T, _ *areaEnv, oracle *spxpb.ChainlinkOracle) {
				assert.True(t, oracle.GetBase().GetPaused())
			},
		},
		{
			name: "OwnershipTransferred", apply: handleChainlinkOwnershipTransferred,
			args: args("oldOwner", ownerA, "newOwner", ownerB),
			check: func(t *testing.T, env *areaEnv, oracle *spxpb.ChainlinkOracle) {
				assert.Equal(t, ownerB, oracle.GetBase().GetOwner())
				assert.Equal(t, typeUser, env.snapshot(ownerB).State.Type())
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := newChainlinkOracle(t, a(0x5e))
			env.run(step{log: testLog(oracleA, 20, 2, 4), apply: test.apply, args: test.args})

			oracle := env.snapshot(oracleA).State.ChainlinkOracle()
			test.check(t, env, oracle)

			assert.Equal(t, uint64(10), oracle.GetBase().GetCreatedBlock())
			assert.Equal(t, uint64(20), oracle.GetBase().GetLatestBlock())
			assert.Equal(t, uint64(1_700_000_020), oracle.GetBase().GetLatestActivity())
			assert.Equal(t, a(0x5e), oracle.GetSequencerFeed())
		})

		// Unlike the Uniswap mapping, this one leaves an oracle it does
		// not know alone.
		t.Run(test.name+" of an oracle nobody created", func(t *testing.T) {
			env := newAreaEnv(t)
			env.run(step{log: testLog(oracleA, 20, 2, 4), apply: test.apply, args: test.args})

			assert.False(t, env.exists(oracleA))
			assert.False(t, env.exists(ownerB))
		})
	}
}
