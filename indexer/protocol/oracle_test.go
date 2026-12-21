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
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

const (
	kindUniswap   = splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP
	kindChainlink = splitspb.OracleKind_ORACLE_KIND_CHAINLINK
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

// tail is the last byte of an address in hex.
func tail(address []byte) string { return hexAddress(address)[40:] }

// uniPairsOf lists the pairs of a stored oracle as "base quote pool fee
// period" with the last bytes of the addresses.
func uniPairsOf(account *ledger.Account) []string {
	pairs := account.Oracle().GetPairs()
	out := make([]string, 0, len(pairs))

	for _, detail := range pairs {
		out = append(out, tail(account.TokenAddress(detail.GetBase()))+" "+
			tail(account.TokenAddress(detail.GetQuote()))+" "+tail(detail.GetPool())+" "+
			big.NewInt(int64(detail.GetFee())).String()+" "+amountOf(detail.GetPeriod()).String())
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

	account := env.account(oracleA)
	oracle := account.Oracle()
	require.NotNil(t, oracle)

	assert.Equal(t, kindUniswap, oracle.GetKind())
	assert.Equal(t, ownerA, oracle.GetOwner())
	require.NotNil(t, oracle.Paused)
	assert.True(t, oracle.GetPaused())
	assert.Equal(t, "1800", amountOf(oracle.GetDefaultPeriod()).String())
	assert.Nil(t, oracle.SequencerFeed)

	// Both directions of every pair, ordered by base and quote.
	assert.Equal(t, []string{
		"e1 e2 71 500 60", "e1 e3 72 0 0", "e2 e1 71 500 60", "e2 e3 71 500 7",
		"e3 e1 72 0 0", "e3 e2 71 500 7",
	}, uniPairsOf(account))

	// One read per pool.
	assert.Len(t, env.made, 3)

	// An oracle is no account of the protocol: its head says that it is an
	// oracle and when it was created. It has no events. Its owner is a
	// user and holds no role.
	assert.Equal(t, typeOracle, account.Type())
	assert.Equal(t, uint64(10), account.Info().GetCreatedBlock())
	assert.Empty(t, env.eventIDs(oracleA))
	assert.Equal(t, typeUser, env.typeOf(ownerA))
	assert.Empty(t, env.relations(ownerA))

	assert.Equal(t, chain.KindUniV3Oracle, env.tracked[string(oracleA)])
	assert.Equal(t, uint64(10), env.catalog[string(oracleA)].GetCreatedBlock())
	assert.Equal(t, typeOracle, env.catalog[string(oracleA)].GetType())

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

	oracle := env.account(oracleA).Oracle()

	// Zero, not absent: the dump's column is not null.
	require.NotNil(t, oracle.DefaultPeriod)
	assert.Empty(t, oracle.GetDefaultPeriod())
	assert.Equal(t, zeroAddress, oracle.GetOwner())
	assert.Empty(t, oracle.GetPairs())
}

func TestUniV3OracleUpdates(t *testing.T) {
	tests := []struct {
		name  string
		block uint64
		apply applyFunc
		args  abi.Args
		check func(t *testing.T, env *areaEnv, account *ledger.Account)
	}{
		{
			name: "SetDefaultPeriod", block: 20, apply: handleUniV3SetDefaultPeriod,
			args: args("defaultPeriod", big.NewInt(3600)),
			check: func(t *testing.T, _ *areaEnv, account *ledger.Account) {
				assert.Equal(t, "3600", amountOf(account.Oracle().GetDefaultPeriod()).String())
			},
		},
		{
			name: "SetDefaultPeriod to zero", block: 20, apply: handleUniV3SetDefaultPeriod,
			args: args("defaultPeriod", big.NewInt(0)),
			check: func(t *testing.T, _ *areaEnv, account *ledger.Account) {
				require.NotNil(t, account.Oracle().DefaultPeriod)
				assert.Empty(t, account.Oracle().GetDefaultPeriod())
			},
		},
		{
			name: "SetPairDetails", block: 20, apply: handleUniV3SetPairDetails,
			args: args("params", list(
				uniPairArg(tokenB, tokenA, poolB, 120), // both directions change
				uniPairArg(tokenC, tokenB, poolA, 30),  // a new pair
			)),
			check: func(t *testing.T, _ *areaEnv, account *ledger.Account) {
				assert.Equal(t, []string{
					"e1 e2 72 0 120", "e1 e3 72 0 0", "e2 e1 72 0 120", "e2 e3 71 500 30",
					"e3 e1 72 0 0", "e3 e2 71 500 30",
				}, uniPairsOf(account))
			},
		},
		{
			name: "SetPaused", block: 20, apply: handleUniV3SetPaused, args: args("paused", true),
			check: func(t *testing.T, _ *areaEnv, account *ledger.Account) {
				assert.True(t, account.Oracle().GetPaused())
			},
		},
		{
			name: "SetPaused in the block of the creation", block: 10, apply: handleUniV3SetPaused,
			args: args("paused", true),
			check: func(t *testing.T, _ *areaEnv, account *ledger.Account) {
				assert.True(t, account.Oracle().GetPaused())
			},
		},
		{
			name: "OwnershipTransferred", block: 20, apply: handleUniV3OwnershipTransferred,
			args: args("oldOwner", ownerA, "newOwner", ownerB),
			check: func(t *testing.T, env *areaEnv, account *ledger.Account) {
				assert.Equal(t, ownerB, account.Oracle().GetOwner())
				assert.Equal(t, typeUser, env.typeOf(ownerB))
				assert.Equal(t, uint64(20), env.account(ownerB).Info().GetCreatedBlock())
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := newUniOracle(t)
			env.run(step{log: testLog(oracleA, test.block, 2, 4), apply: test.apply, args: test.args})

			account := env.account(oracleA)
			test.check(t, env, account)

			// What the head says about the oracle stays.
			assert.Equal(t, kindUniswap, account.Oracle().GetKind())
			assert.Equal(t, typeOracle, account.Type())
			assert.Equal(t, uint64(10), account.Info().GetCreatedBlock())
			assert.Empty(t, env.lineKinds(oracleA))
		})

		t.Run(test.name+" of an oracle nobody created", func(t *testing.T) {
			env := newAreaEnv(t)
			env.read(poolA, poolFeeFunction, word(500))
			env.read(poolB, poolFeeFunction, nil)

			err := env.apply(step{log: testLog(oracleA, 20, 2, 4), apply: test.apply, args: test.args})
			require.ErrorIs(t, err, ErrNoOracle)
		})
	}

	t.Run("two updates in one batch", func(t *testing.T) {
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

		oracle := env.account(oracleA).Oracle()
		assert.True(t, oracle.GetPaused())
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
func feedsOf(feeds []*splitspb.ChainlinkFeed) []string {
	out := make([]string, 0, len(feeds))

	for _, feed := range feeds {
		mul := "div"
		if feed.GetMul() {
			mul = "mul"
		}

		out = append(out, hex.EncodeToString(feed.GetAggregator())+" "+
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

// chainlinkPairsOf lists the pairs of a stored oracle as "base quote
// inverted: feeds".
func chainlinkPairsOf(account *ledger.Account) []string {
	pairs := account.Oracle().GetPairs()
	out := make([]string, 0, len(pairs))

	for _, detail := range pairs {
		line := tail(account.TokenAddress(detail.GetBase())) + " " + tail(account.TokenAddress(detail.GetQuote()))
		if detail.GetInverted() {
			line += " inverted"
		}

		for _, feed := range detail.GetFeeds() {
			line += " " + hex.EncodeToString(feed.GetAggregator()[:2])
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

	account := env.account(oracleA)
	oracle := account.Oracle()
	require.NotNil(t, oracle)

	assert.Equal(t, kindChainlink, oracle.GetKind())
	assert.Equal(t, ownerA, oracle.GetOwner())
	require.NotNil(t, oracle.Paused)
	assert.False(t, oracle.GetPaused())
	assert.Equal(t, a(0x5e), oracle.GetSequencerFeed())
	assert.Nil(t, oracle.DefaultPeriod)

	// The reverse of a pair is saved as its inverse. The feeds of a pair
	// are ordered by aggregator: the second feed of the path, whose
	// aggregator starts with the first one's operation byte (01), comes
	// before the first (22).
	assert.Equal(t, []string{
		"e1 e2 0111 2222", "e1 e3 inverted 3333", "e2 e1 inverted 0111 2222", "e3 e1 3333",
	}, chainlinkPairsOf(account))

	assert.Equal(t, typeOracle, account.Type())
	assert.Equal(t, uint64(10), account.Info().GetCreatedBlock())
	assert.Empty(t, env.eventIDs(oracleA))
	assert.Equal(t, typeUser, env.typeOf(ownerA))
	assert.Equal(t, chain.KindChainlinkOracle, env.tracked[string(oracleA)])
	assert.Equal(t, uint64(10), env.catalog[string(oracleA)].GetCreatedBlock())
	assert.Equal(t, typeOracle, env.catalog[string(oracleA)].GetType())
	assert.Len(t, env.made, 1)

	t.Run("an oracle without a sequencer feed", func(t *testing.T) {
		env := newChainlinkOracle(t, nil)
		assert.Nil(t, env.account(oracleA).Oracle().SequencerFeed)
	})

	t.Run("a sequencer feed that is no address", func(t *testing.T) {
		env := newAreaEnv(t)
		env.read(oracleA, sequencerFeedFunction, bytes.Repeat([]byte{0xff}, 32))
		env.run(step{
			log: testLog(a(0xfd), 10, 1, 3), apply: handleCreateChainlinkOracle,
			args: args("oracle", oracleA, "params", []any{ownerA, true, list()}),
		})

		oracle := env.account(oracleA).Oracle()
		assert.Nil(t, oracle.SequencerFeed)
		assert.True(t, oracle.GetPaused())
	})
}

func TestChainlinkOracleUpdates(t *testing.T) {
	tests := []struct {
		name  string
		apply applyFunc
		args  abi.Args
		check func(t *testing.T, env *areaEnv, account *ledger.Account)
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
			check: func(t *testing.T, _ *areaEnv, account *ledger.Account) {
				assert.Equal(t, []string{
					"e1 e2 inverted 0111 0144 2222", "e1 e3 inverted 3333",
					"e2 e1 inverted 0111 0144 2222", "e2 e3 5555", "e3 e1 3333", "e3 e2 5555",
				}, chainlinkPairsOf(account))

				feeds := account.Oracle().GetPairs()[0].GetFeeds()
				assert.Equal(t, "99", amountOf(feeds[2].GetStaleAfter()).String())
				assert.Equal(t, "1200", amountOf(feeds[0].GetStaleAfter()).String())
			},
		},
		{
			name: "SetPaused", apply: handleChainlinkSetPaused, args: args("paused", true),
			check: func(t *testing.T, _ *areaEnv, account *ledger.Account) {
				assert.True(t, account.Oracle().GetPaused())
			},
		},
		{
			name: "OwnershipTransferred", apply: handleChainlinkOwnershipTransferred,
			args: args("oldOwner", ownerA, "newOwner", ownerB),
			check: func(t *testing.T, env *areaEnv, account *ledger.Account) {
				assert.Equal(t, ownerB, account.Oracle().GetOwner())
				assert.Equal(t, typeUser, env.typeOf(ownerB))
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := newChainlinkOracle(t, a(0x5e))
			env.run(step{log: testLog(oracleA, 20, 2, 4), apply: test.apply, args: test.args})

			account := env.account(oracleA)
			test.check(t, env, account)

			assert.Equal(t, kindChainlink, account.Oracle().GetKind())
			assert.Equal(t, uint64(10), account.Info().GetCreatedBlock())
			assert.Equal(t, a(0x5e), account.Oracle().GetSequencerFeed())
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

// An oracle a swapper names that no factory has created is stored with
// nothing but its kind. Nothing says when it was created, and it is not
// followed. If a factory creates it later, it becomes that oracle.
func TestOracleOnlyNamedBySwapper(t *testing.T) {
	env := newSwapper(t)

	account := env.account(oracleA)
	assert.Equal(t, typeOracle, account.Type())
	assert.Zero(t, account.Info().GetCreatedBlock())
	assert.Equal(t, splitspb.OracleKind_ORACLE_KIND_UNKNOWN, account.Oracle().GetKind())
	assert.Nil(t, account.Oracle().Owner)
	assert.Nil(t, account.Oracle().Paused)
	assert.Empty(t, account.Oracle().GetPairs())
	assert.NotContains(t, env.tracked, string(oracleA))
	assert.NotContains(t, env.catalog, string(oracleA))
	assert.Empty(t, env.lineKinds(oracleA))

	// The updates of either mapping do not take it for one of theirs.
	err := env.apply(step{
		log: testLog(oracleA, 15, 2, 0), apply: handleUniV3SetPaused, args: args("paused", true),
	})
	require.ErrorIs(t, err, ErrNoOracle)

	env.run(step{
		log: testLog(oracleA, 15, 2, 0), apply: handleChainlinkSetPaused, args: args("paused", true),
	})
	assert.Nil(t, env.account(oracleA).Oracle().Paused)

	env.read(poolA, poolFeeFunction, word(500))
	env.run(step{
		log:   testLog(a(0xfb), 20, 3, 3),
		apply: handleCreateUniV3Oracle,
		args:  createUniArgs(oracleA, ownerA, false, 1800, uniPairArg(tokenA, tokenB, poolA, 60)),
	})

	account = env.account(oracleA)
	assert.Equal(t, typeOracle, account.Type())
	assert.Equal(t, uint64(20), account.Info().GetCreatedBlock())
	assert.Equal(t, kindUniswap, account.Oracle().GetKind())
	assert.Equal(t, []string{"e1 e2 71 500 60", "e2 e1 71 500 60"}, uniPairsOf(account))
	assert.Equal(t, chain.KindUniV3Oracle, env.tracked[string(oracleA)])
}

// An address that is an account of the protocol keeps its account type
// when an oracle is created at it.
func TestOracleAtAnAccount(t *testing.T) {
	env := newAreaEnv(t)

	// ownerA becomes a user as the owner of a first oracle, then an oracle
	// is created at its address.
	env.run(step{
		log: testLog(a(0xfb), 10, 1, 3), apply: handleCreateUniV3Oracle,
		args: createUniArgs(oracleA, ownerA, false, 0),
	})
	env.run(step{
		log: testLog(a(0xfb), 20, 2, 3), apply: handleCreateUniV3Oracle,
		args: createUniArgs(ownerA, ownerB, false, 0),
	})

	account := env.account(ownerA)
	assert.Equal(t, typeUser, account.Type())
	assert.Equal(t, uint64(10), account.Info().GetCreatedBlock())
	assert.Equal(t, kindUniswap, account.Oracle().GetKind())
	assert.Equal(t, typeOracle, env.catalog[string(ownerA)].GetType())
}
