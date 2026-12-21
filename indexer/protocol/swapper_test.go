package protocol

import (
	"math/big"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// tokenOf returns the token a position of an account's table stands for.
func tokenOf(account *ledger.Account, position uint32) []byte {
	return account.TokenAddress(position)
}

func TestCreateSwapper(t *testing.T) {
	env := newSwapper(t,
		pairOverrideArg(tokenC, tokenA, 5),
		pairOverrideArg(tokenB, tokenA, 7),
		pairOverrideArg(tokenB, tokenC, 0), // a zero factor is no override
		pairOverrideArg(tokenC, tokenA, 9), // the pair again: the last one counts
	)

	account := env.account(swapperA)
	swapper := account.Swapper()
	require.NotNil(t, swapper)

	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SWAPPER, account.Type())
	assert.Equal(t, uint64(10), account.Info().GetCreatedBlock())
	assert.Zero(t, account.Info().GetParent())
	assert.Equal(t, ownerA, swapper.GetOwner())
	assert.False(t, swapper.GetPaused())
	assert.Equal(t, beneficiary, swapper.GetBeneficiary())
	assert.Equal(t, tokenA, tokenOf(account, swapper.GetOutputToken()))
	assert.Equal(t, oracleA, swapper.GetOracle())
	assert.Equal(t, "990000", amountOf(swapper.GetDefaultOfferFactor()).String())

	// Ordered by base and quote token.
	require.Len(t, swapper.GetOverrides(), 2)
	assert.Equal(t, tokenB, tokenOf(account, swapper.GetOverrides()[0].GetBase()))
	assert.Equal(t, "7", amountOf(swapper.GetOverrides()[0].GetOfferFactor()).String())
	assert.Equal(t, tokenC, tokenOf(account, swapper.GetOverrides()[1].GetBase()))
	assert.Equal(t, "9", amountOf(swapper.GetOverrides()[1].GetOfferFactor()).String())

	assert.Equal(t, typeUser, env.typeOf(ownerA))
	assert.Equal(t, typeUser, env.typeOf(beneficiary))

	// The oracle nobody created is an unknown oracle: its head says that
	// it is an oracle, and not when it was created.
	oracle := env.account(oracleA)
	require.NotNil(t, oracle.Oracle())
	assert.Equal(t, splitspb.OracleKind_ORACLE_KIND_UNKNOWN, oracle.Oracle().GetKind())
	assert.Equal(t, typeOracle, oracle.Type())
	assert.Zero(t, oracle.Info().GetCreatedBlock())
	assert.NotContains(t, env.catalog, string(oracleA))

	assert.Equal(t, []string{"01 ROLE_OWNER 10", "0b ROLE_BENEFICIARY 10"},
		env.relationsTo(swapperA, ownerA, beneficiary))

	assert.Equal(t, chain.KindSwapper, env.tracked[string(swapperA)])
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SWAPPER, env.catalog[string(swapperA)].GetType())
	assert.Equal(t, uint64(10), env.catalog[string(swapperA)].GetCreatedBlock())

	createID := "cswe-" + txHex(1) + "-3"
	assert.Equal(t, []string{createID}, env.eventIDs(swapperA))

	created := env.event(swapperA, createID)
	assert.Equal(t, activity.CreateSwapper, created.Type)
	assert.Equal(t, "token="+hexAddress(tokenA), dataOf(created))
	assert.Equal(t, []string{"add-" + createID}, env.childIDs(createID))

	// The swapper's line names the token it pays out and the beneficiary.
	line := env.storedLine(created.Event)
	assert.Equal(t, beneficiary, line.GetParty())
	require.Len(t, line.GetAmounts(), 1)
	assert.Equal(t, tokenA, tokenOf(account, line.GetAmounts()[0].GetToken()))

	added := env.event(beneficiary, "add-"+createID)
	assert.Equal(t, activity.SwapperBeneficiaryAdded, added.Type)
	assert.Equal(t, swapperA, added.UpstreamAccount)
	assert.Equal(t, createID, added.upstreamID)
	assert.Empty(t, added.Data)
	assert.Equal(t, swapperA, env.storedLine(added.Event).GetContract())
}

func TestCreateSwapperTokensAndOracles(t *testing.T) {
	t.Run("tokens are saved in the order of the original", func(t *testing.T) {
		env := newAreaEnv(t)
		batch := env.begin()
		require.NoError(t, applyStep(batch, step{
			log:   testLog(a(0xfa), 10, 1, 3),
			apply: handleCreateSwapper,
			args: createSwapperArgs(swapperA, ownerA, true, beneficiary, tokenA, oracleA, 1,
				pairOverrideArg(tokenB, tokenC, 5)),
		}))

		assert.Equal(t, []string{hexAddress(tokenA), hexAddress(tokenB), hexAddress(tokenC)},
			batch.tokenReads)
	})

	t.Run("an oracle a factory created stays what it is", func(t *testing.T) {
		env := newAreaEnv(t)
		env.run(step{
			log:   testLog(a(0xfb), 5, 1, 1),
			apply: handleCreateUniV3Oracle,
			args:  args("oracle", oracleA, "params", []any{ownerA, false, big.NewInt(1800), list()}),
		}, step{
			log:   testLog(a(0xfa), 10, 2, 3),
			apply: handleCreateSwapper,
			args:  createSwapperArgs(swapperA, ownerA, true, beneficiary, tokenA, oracleA, 1),
		})

		oracle := env.account(oracleA)
		assert.Equal(t, splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP, oracle.Oracle().GetKind())
		assert.Equal(t, uint64(5), oracle.Info().GetCreatedBlock())
		assert.True(t, env.account(swapperA).Swapper().GetPaused())
	})

	t.Run("zero owner and zero beneficiary", func(t *testing.T) {
		env := newAreaEnv(t)
		env.run(step{
			log:   testLog(a(0xfa), 10, 1, 3),
			apply: handleCreateSwapper,
			args:  createSwapperArgs(swapperA, zeroAddress, false, zeroAddress, tokenA, oracleA, 1),
		})

		// Every swapper has a beneficiary; an owner at the zero address is
		// none.
		assert.Equal(t, []string{"00 ROLE_BENEFICIARY 10"}, env.relationsTo(swapperA, zeroAddress))
	})

	t.Run("an address that is another contract already", func(t *testing.T) {
		env := newAreaEnv(t)
		env.run(step{
			log:   testLog(a(0xfc), 5, 1, 1),
			apply: handleCreatePassThroughWallet,
			args:  args("passThroughWallet", swapperA, "params", []any{ownerA, false, beneficiary}),
		})

		err := env.apply(step{
			log:   testLog(a(0xfa), 10, 2, 3),
			apply: handleCreateSwapper,
			args:  createSwapperArgs(swapperA, ownerA, false, beneficiary, tokenA, oracleA, 1),
		})
		require.ErrorIs(t, err, ErrContractToContract)
	})
}

func TestSwapperSetters(t *testing.T) {
	const (
		// Relations after the creation in block 10. A role keeps the block
		// it began in whatever else changes about the swapper.
		ownerAt10       = "01 ROLE_OWNER 10"
		beneficiaryAt10 = "0b ROLE_BENEFICIARY 10"
	)

	updateID := func(prefix string) string { return prefix + "-" + txHex(2) + "-4" }

	tests := []struct {
		name  string
		apply applyFunc
		args  abi.Args
		check func(t *testing.T, env *areaEnv, account *ledger.Account, swapper *splitspb.Swapper)
		// relations of ownerA, ownerB, beneficiary and otherPayee.
		relations []string
		events    []string
		data      string
	}{
		{
			name:  "SetBeneficiary",
			apply: handleSwapperSetBeneficiary,
			args:  args("beneficiary", otherPayee),
			check: func(t *testing.T, env *areaEnv, _ *ledger.Account, swapper *splitspb.Swapper) {
				assert.Equal(t, otherPayee, swapper.GetBeneficiary())
				assert.Equal(t, typeUser, env.typeOf(otherPayee))

				added := env.event(otherPayee, "add-"+updateID("usbe"))
				assert.Equal(t, updateID("usbe"), added.upstreamID)
				assert.Equal(t, swapperA, added.UpstreamAccount)

				removed := env.event(beneficiary, "rem-"+updateID("usbe"))
				assert.Equal(t, activity.SwapperBeneficiaryRemoved, removed.Type)
				assert.Equal(t, updateID("usbe"), removed.upstreamID)

				assert.Len(t, env.childIDs(updateID("usbe")), 2)

				line := env.storedLine(env.event(swapperA, updateID("usbe")).Event)
				assert.Equal(t, beneficiary, line.GetOldValue())
				assert.Equal(t, otherPayee, line.GetNewValue())

				// The role of the beneficiary before ended where it stands.
				ended := env.storedRelations(beneficiary)
				require.Len(t, ended, 1)
				assert.True(t, ended[0].GetEnded())
			},
			relations: []string{ownerAt10, "0c ROLE_BENEFICIARY 20"},
			events:    []string{updateID("usbe")},
		},
		{
			name:  "SetBeneficiary to the same address",
			apply: handleSwapperSetBeneficiary,
			args:  args("beneficiary", beneficiary),
			check: func(t *testing.T, env *areaEnv, _ *ledger.Account, _ *splitspb.Swapper) {
				assert.Equal(t, []string{
					"add-cswe-" + txHex(1) + "-3", "add-" + updateID("usbe"), "rem-" + updateID("usbe"),
				}, env.eventIDs(beneficiary))
			},
			// Nothing changed: the settings are not written again.
			relations: []string{ownerAt10, beneficiaryAt10},
			events:    []string{updateID("usbe")},
		},
		{
			name:  "SetTokenToBeneficiary",
			apply: handleSwapperSetTokenToBeneficiary,
			args:  args("tokenToBeneficiary", tokenB),
			check: func(t *testing.T, _ *areaEnv, account *ledger.Account, swapper *splitspb.Swapper) {
				assert.Equal(t, tokenB, tokenOf(account, swapper.GetOutputToken()))
			},
			relations: []string{ownerAt10, beneficiaryAt10},
			events:    []string{updateID("uste")},
			data:      "newToken=" + hexAddress(tokenB) + " oldToken=" + hexAddress(tokenA),
		},
		{
			name:  "SetOracle",
			apply: handleSwapperSetOracle,
			args:  args("oracle", oracleB),
			check: func(t *testing.T, env *areaEnv, _ *ledger.Account, swapper *splitspb.Swapper) {
				assert.Equal(t, oracleB, swapper.GetOracle())
				assert.Equal(t, splitspb.OracleKind_ORACLE_KIND_UNKNOWN,
					env.account(oracleB).Oracle().GetKind())
			},
			relations: []string{ownerAt10, beneficiaryAt10},
			events:    []string{updateID("usoe")},
			data:      "newOracle=" + hexAddress(oracleB) + " oldOracle=" + hexAddress(oracleA),
		},
		{
			name:  "SetDefaultScaledOfferFactor",
			apply: handleSwapperSetDefaultScaledOfferFactor,
			args:  args("defaultScaledOfferFactor", big.NewInt(975000)),
			check: func(t *testing.T, _ *areaEnv, _ *ledger.Account, swapper *splitspb.Swapper) {
				assert.Equal(t, "975000", amountOf(swapper.GetDefaultOfferFactor()).String())
			},
			relations: []string{ownerAt10, beneficiaryAt10},
			events:    []string{updateID("usdsofe")},
			data:      "newScaledOfferFactor=975000 oldScaledOfferFactor=990000",
		},
		{
			name:  "SetDefaultScaledOfferFactor to zero",
			apply: handleSwapperSetDefaultScaledOfferFactor,
			args:  args("defaultScaledOfferFactor", big.NewInt(0)),
			check: func(t *testing.T, _ *areaEnv, _ *ledger.Account, swapper *splitspb.Swapper) {
				assert.Empty(t, swapper.GetDefaultOfferFactor())
			},
			relations: []string{ownerAt10, beneficiaryAt10},
			events:    []string{updateID("usdsofe")},
			data:      "newScaledOfferFactor=0 oldScaledOfferFactor=990000",
		},
		{
			name:  "SetPairScaledOfferFactors",
			apply: handleSwapperSetPairScaledOfferFactors,
			args: args("params", list(
				pairOverrideArg(tokenC, tokenB, 11), // new
				pairOverrideArg(tokenB, tokenA, 0),  // removed
				pairOverrideArg(tokenC, tokenA, 12), // replaced
				pairOverrideArg(tokenA, tokenC, 0),  // removing what is not there
			)),
			check: func(t *testing.T, _ *areaEnv, account *ledger.Account, swapper *splitspb.Swapper) {
				require.Len(t, swapper.GetOverrides(), 2)
				assert.Equal(t, tokenA, tokenOf(account, swapper.GetOverrides()[0].GetQuote()))
				assert.Equal(t, "12", amountOf(swapper.GetOverrides()[0].GetOfferFactor()).String())
				assert.Equal(t, tokenB, tokenOf(account, swapper.GetOverrides()[1].GetQuote()))
				assert.Equal(t, "11", amountOf(swapper.GetOverrides()[1].GetOfferFactor()).String())
			},
			relations: []string{ownerAt10, beneficiaryAt10},
			events:    []string{updateID("ussofoe")},
		},
		{
			name:  "SetPaused",
			apply: handleSwapperSetPaused,
			args:  args("paused", true),
			check: func(t *testing.T, _ *areaEnv, _ *ledger.Account, swapper *splitspb.Swapper) {
				assert.True(t, swapper.GetPaused())
			},
			relations: []string{ownerAt10, beneficiaryAt10},
		},
		{
			name:  "SetPaused to what it is",
			apply: handleSwapperSetPaused,
			args:  args("paused", false),
			check: func(t *testing.T, env *areaEnv, _ *ledger.Account, swapper *splitspb.Swapper) {
				assert.False(t, swapper.GetPaused())
				assert.Empty(t, env.writes[len(env.writes)-1].keys, "nothing changed, nothing is written")
			},
			relations: []string{ownerAt10, beneficiaryAt10},
		},
		{
			name:  "OwnershipTransferred",
			apply: handleSwapperOwnershipTransferred,
			args:  args("oldOwner", ownerA, "newOwner", ownerB),
			check: func(t *testing.T, env *areaEnv, _ *ledger.Account, swapper *splitspb.Swapper) {
				assert.Equal(t, ownerB, swapper.GetOwner())
				assert.Equal(t, typeUser, env.typeOf(ownerB))
			},
			relations: []string{"02 ROLE_OWNER 20", beneficiaryAt10},
		},
		{
			name:  "OwnershipTransferred to nobody",
			apply: handleSwapperOwnershipTransferred,
			args:  args("oldOwner", ownerA, "newOwner", zeroAddress),
			check: func(t *testing.T, _ *areaEnv, _ *ledger.Account, swapper *splitspb.Swapper) {
				assert.Equal(t, zeroAddress, swapper.GetOwner())
			},
			relations: []string{beneficiaryAt10},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := newSwapper(t, pairOverrideArg(tokenC, tokenA, 5), pairOverrideArg(tokenB, tokenA, 7))
			env.run(step{log: testLog(swapperA, 20, 2, 4), apply: test.apply, args: test.args})

			account := env.account(swapperA)
			test.check(t, env, account, account.Swapper())

			assert.Equal(t, test.relations,
				env.relationsTo(swapperA, ownerA, ownerB, beneficiary, otherPayee))
			assert.Equal(t, append([]string{"cswe-" + txHex(1) + "-3"}, test.events...),
				env.eventIDs(swapperA))

			if len(test.events) == 1 {
				assert.Equal(t, test.data, dataOf(env.event(swapperA, test.events[0])))
			}
		})

		t.Run(test.name+" of a swapper nobody created", func(t *testing.T) {
			env := newAreaEnv(t)
			err := env.apply(step{log: testLog(swapperA, 20, 2, 4), apply: test.apply, args: test.args})
			require.ErrorIs(t, err, ErrNoSwapper)
		})
	}
}

// swapTotalsOf renders swap totals as "input inputAmount: output=amount ..."
// with the last bytes of the tokens.
func swapTotalsOf(account *ledger.Account, totals []*splitspb.SwapTotal) []string {
	out := make([]string, 0, len(totals))

	for _, total := range totals {
		outputs := make([]string, 0, len(total.GetOutputs()))

		for _, output := range total.GetOutputs() {
			outputs = append(outputs, hexAddress(tokenOf(account, output.GetToken()))[40:]+"="+
				signed(output.GetAmount(), output.GetNegative()))
		}

		out = append(out, hexAddress(tokenOf(account, total.GetInputToken()))[40:]+" "+
			amountOf(total.GetInputAmount()).String()+": "+strings.Join(outputs, " "))
	}

	return out
}

// swapperTotals returns the stored swap totals of swapperA.
func swapperTotals(env *areaEnv) []string {
	env.t.Helper()

	account := env.account(swapperA)

	return swapTotalsOf(account, account.Swapper().GetSwapTotals())
}

func TestSwapperFlash(t *testing.T) {
	env := newSwapper(t)

	// Two quotes of the same input token and an excess, in the token the
	// event names (tokenB), not the one the swapper stores.
	env.run(step{
		log:   testLog(swapperA, 20, 2, 4),
		apply: handleSwapperFlash,
		args: flashArgs(tokenB, 5, numbers(90, 190, 30),
			quoteArg(tokenA, tokenB, 100), quoteArg(tokenA, tokenB, 200), quoteArg(tokenC, tokenB, 40)),
	})

	assert.Equal(t, []string{"e1 300: e2=280", "e2 5: e2=5", "e3 40: e2=30"}, swapperTotals(env))

	assert.Equal(t, "300", env.total(swapperA, tokenA).Distributed)
	assert.Equal(t, "5", env.total(swapperA, tokenB).Distributed)
	assert.Equal(t, "40", env.total(swapperA, tokenC).Distributed)
	// A direct transfer: earned and withdrawn at once.
	assert.Equal(t, "315 315 0 0 0", env.sums(beneficiary, tokenB))
	assert.Empty(t, env.members(swapperA), "only a split lists what was earned from it")

	// One event per input token.
	swapID := func(token []byte) string { return "sfe-" + hexAddress(token) + "-" + txHex(2) + "-4" }

	assert.Equal(t, []string{"cswe-" + txHex(1) + "-3", swapID(tokenA), swapID(tokenB), swapID(tokenC)},
		env.eventIDs(swapperA))
	assert.Equal(t, "inputAmount=300 inputToken="+hexAddress(tokenA)+" outputAmount=280 outputToken="+
		hexAddress(tokenB), dataOf(env.event(swapperA, swapID(tokenA))))
	assert.Equal(t, "inputAmount=5 inputToken="+hexAddress(tokenB)+" outputAmount=5 outputToken="+
		hexAddress(tokenB), dataOf(env.event(swapperA, swapID(tokenB))))

	received := env.event(beneficiary, "rec-"+swapID(tokenA))
	assert.Equal(t, activity.ReceiveSwappedFunds, received.Type)
	assert.Equal(t, swapperA, received.UpstreamAccount)
	assert.Same(t, env.event(swapperA, swapID(tokenA)).Event, received.Upstream)
	assert.Empty(t, received.Data)

	// The beneficiary's line shows the amounts of the swap.
	line := env.storedLine(received.Event)
	require.Len(t, line.GetAmounts(), 2)
	assert.Equal(t, "300", amountOf(line.GetAmounts()[0].GetAmount()).String())
	assert.Equal(t, "280", amountOf(line.GetAmounts()[1].GetAmount()).String())

	// A swap changes no role.
	assert.Equal(t, []string{"01 ROLE_OWNER 10", "0b ROLE_BENEFICIARY 10"},
		env.relationsTo(swapperA, ownerA, beneficiary))

	t.Run("no excess, a second swap adds up", func(t *testing.T) {
		env.run(step{
			log:   testLog(swapperA, 21, 3, 0),
			apply: handleSwapperFlash,
			args:  flashArgs(tokenB, 0, numbers(1), quoteArg(tokenA, tokenB, 2)),
		})

		assert.Equal(t, []string{"e1 302: e2=281", "e2 5: e2=5", "e3 40: e2=30"}, swapperTotals(env))
		assert.Equal(t, "inputAmount=2 inputToken="+hexAddress(tokenA)+" outputAmount=1 outputToken="+
			hexAddress(tokenB),
			dataOf(env.event(swapperA, "sfe-"+hexAddress(tokenA)+"-"+txHex(3)+"-0")))
	})

	t.Run("fewer amounts than quotes", func(t *testing.T) {
		err := env.apply(step{
			log:   testLog(swapperA, 22, 4, 0),
			apply: handleSwapperFlash,
			args:  flashArgs(tokenB, 0, numbers(), quoteArg(tokenA, tokenB, 2)),
		})
		require.Error(t, err)
	})

	t.Run("a swapper nobody created", func(t *testing.T) {
		err := newAreaEnv(t).apply(step{
			log:   testLog(swapperA, 22, 4, 0),
			apply: handleSwapperFlash,
			args:  flashArgs(tokenB, 0, numbers()),
		})
		require.ErrorIs(t, err, ErrNoSwapper)
	})
}

func TestSwapperExecCalls(t *testing.T) {
	eth := zeroAddress

	tests := []struct {
		name  string
		calls []any
		logs  []chain.Log
		// balances are the swapper's swap totals afterwards.
		balances []string
		// data maps the last byte of an input token to the amounts and the
		// output token of its swapFundsEvent: "output inputAmount outputAmount".
		data    map[byte]string
		wantErr error
	}{
		{
			name:     "ETH sent to the beneficiary",
			calls:    list(callArg(beneficiary, 70), callArg(pool, 5), callArg(beneficiary, 30)),
			balances: []string{"00 100: 00=100"},
			data:     map[byte]string{0x00: "00 100 100"},
		},
		{
			name:     "a token sent to the beneficiary",
			logs:     []chain.Log{transferLog(tokenA, swapperA, beneficiary, 40)},
			balances: []string{"e1 40: e1=40"},
			data:     map[byte]string{0xe1: "e1 40 40"},
		},
		{
			name: "a swap, then the proceeds sent on",
			logs: []chain.Log{
				transferLog(tokenA, swapperA, pool, 100),
				transferLog(tokenB, pool, swapperA, 90),
				transferLog(tokenB, swapperA, beneficiary, 90),
			},
			balances: []string{"e1 100: e2=90", "e2 90: e2=90"},
			data:     map[byte]string{0xe1: "e2 100 90", 0xe2: "e2 90 90"},
		},
		{
			name: "the output is paid to the beneficiary before the input leaves",
			logs: []chain.Log{
				transferLog(tokenB, pool, beneficiary, 90),
				transferLog(tokenA, swapperA, pool, 100),
				// With no output pending, a further input is no swap.
				transferLog(tokenC, swapperA, pool, 7),
			},
			balances: []string{"e1 100: e2=90"},
			data:     map[byte]string{0xe1: "e2 100 90"},
		},
		{
			name: "ETH wrapped and sent as WETH",
			logs: []chain.Log{
				depositLog(weth, swapperA, 50),
				transferLog(weth, swapperA, beneficiary, 50),
			},
			// The transfer counts WETH for WETH, the deposit takes it off
			// again: a swap total and an event of zero remain, as in
			// the dump.
			balances: []string{"00 50: ee=50", "ee 0: ee=0"},
			data:     map[byte]string{0x00: "ee 50 50", 0xee: "ee 0 0"},
		},
		{
			name:  "WETH unwrapped and sent as ETH",
			calls: list(callArg(beneficiary, 50)),
			logs:  []chain.Log{withdrawalLog(weth, swapperA, 50)},
			// The swapFundsEvent of ETH names the output of the last booking.
			balances: []string{"00 0: 00=0", "ee 50: 00=50"},
			data:     map[byte]string{0x00: "00 0 0", 0xee: "00 50 50"},
		},
		{
			name: "a swap for ETH: somebody else unwraps",
			logs: []chain.Log{
				transferLog(tokenA, swapperA, pool, 100),
				withdrawalLog(weth, pool, 60),
			},
			balances: []string{"e1 100: 00=60"},
			data:     map[byte]string{0xe1: "00 100 60"},
		},
		{
			name: "a swap of ETH: somebody else wraps after the output was paid",
			logs: []chain.Log{
				transferLog(tokenB, pool, beneficiary, 90),
				depositLog(weth, pool, 60),
				depositLog(weth, pool, 1), // no output pending any more
			},
			balances: []string{"00 60: e2=90"},
			data:     map[byte]string{0x00: "e2 60 90"},
		},
		{
			// The original books the log's whole input of 200 on each of the
			// two pairs; the swap total of the input token holds their sum.
			name: "one input, two outputs: the input counts once per output",
			logs: []chain.Log{
				transferLog(tokenA, swapperA, pool, 100),
				transferLog(tokenB, pool, swapperA, 90),
				transferLog(tokenC, pool, swapperA, 80),
			},
			balances: []string{"e1 400: e2=90 e3=80"},
			// One event for the input token: the amounts of both bookings,
			// the output token of the last.
			data: map[byte]string{0xe1: "e3 400 170"},
		},
		{
			name: "logs that are not about the swapper or have no topics",
			logs: []chain.Log{
				{Address: tokenA},
				transferLog(tokenA, pool, otherPayee, 5),
				transferLog(tokenB, pool, swapperA, 5), // received, nothing sent before
				withdrawalLog(weth, pool, 5),
				{Address: tokenA, Topics: [][]byte{make([]byte, 32)}},
				// An ERC-721 Transfer: same topic, no data, amount zero.
				{Address: tokenC, Topics: [][]byte{
					topicTransfer, topicOf(swapperA), topicOf(beneficiary), make([]byte, 32),
				}},
			},
			balances: []string{"e3 0: e3=0"},
			data:     map[byte]string{0xe3: "e3 0 0"},
		},
		{
			name:    "ETH wrapped and not sent on: the balance would go below zero",
			logs:    []chain.Log{depositLog(weth, swapperA, 50)},
			wantErr: ErrNegativeSwapBalance,
		},
		{
			name:    "a Transfer without indexed arguments",
			logs:    []chain.Log{{Address: tokenA, Topics: [][]byte{topicTransfer}, Data: word(1)}},
			wantErr: ErrMalformedLog,
		},
		{
			name: "a Transfer with one indexed argument",
			logs: []chain.Log{{
				Address: tokenA, Topics: [][]byte{topicTransfer, topicOf(swapperA)}, Data: word(1),
			}},
			wantErr: ErrMalformedLog,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := newSwapper(t)
			env.receipt(test.logs...)

			err := env.apply(step{
				log: testLog(swapperA, 20, 2, 4), apply: handleSwapperExecCalls,
				args: args("calls", test.calls),
			})
			if test.wantErr != nil {
				require.ErrorIs(t, err, test.wantErr)

				return
			}

			require.NoError(t, err)

			assert.Equal(t, test.balances, swapperTotals(env))

			ids := []string{"cswe-" + txHex(1) + "-3"}

			for _, token := range [][]byte{eth, tokenA, tokenB, tokenC, weth} {
				want, ok := test.data[token[19]]
				if !ok {
					continue
				}

				id := "sfe-" + hexAddress(token) + "-" + txHex(2) + "-4"
				ids = append(ids, id)

				event := env.event(swapperA, id)
				assert.Equal(t, want, event.Data["outputToken"][40:]+" "+event.Data["inputAmount"]+" "+
					event.Data["outputAmount"], "event %s", id)

				assert.Equal(t, id, env.event(beneficiary, "rec-"+id).upstreamID)
			}

			assert.Equal(t, ids, env.eventIDs(swapperA))
		})
	}

	t.Run("amounts follow the swaps", func(t *testing.T) {
		env := newSwapper(t)
		env.receipt(
			transferLog(tokenA, swapperA, pool, 100),
			transferLog(tokenB, pool, swapperA, 90),
			transferLog(tokenB, swapperA, beneficiary, 90),
		)
		env.run(step{
			log: testLog(swapperA, 20, 2, 4), apply: handleSwapperExecCalls,
			args: args("calls", list(callArg(beneficiary, 3))),
		})

		assert.Equal(t, "100", env.total(swapperA, tokenA).Distributed)
		assert.Equal(t, "90", env.total(swapperA, tokenB).Distributed)
		assert.Equal(t, "3", env.total(swapperA, eth).Distributed)
		// Earned twice: once as the swap's output, once as the transfer's.
		assert.Equal(t, "180 180 0 0 0", env.sums(beneficiary, tokenB))
		assert.Equal(t, "3 3 0 0 0", env.sums(beneficiary, eth))
	})

	t.Run("a batch view that cannot read transaction logs", func(t *testing.T) {
		env := newSwapper(t)
		err := applyStep(env.begin(), step{
			log: testLog(swapperA, 20, 2, 4), apply: handleSwapperExecCalls,
			args: args("calls", list()),
		})
		require.ErrorIs(t, err, ErrNoTransactionLogs)
	})

	t.Run("a transaction whose logs cannot be read", func(t *testing.T) {
		env := newSwapper(t)
		err := env.apply(step{
			log: testLog(swapperA, 20, 9, 4), apply: handleSwapperExecCalls,
			args: args("calls", list()),
		})
		require.Error(t, err)
		require.NotErrorIs(t, err, ErrNoTransactionLogs)
	})

	t.Run("a swapper nobody created", func(t *testing.T) {
		err := newAreaEnv(t).apply(step{
			log: testLog(swapperA, 20, 2, 4), apply: handleSwapperExecCalls,
			args: args("calls", list()),
		})
		require.ErrorIs(t, err, ErrNoSwapper)
	})
}

func TestAreaArgumentErrors(t *testing.T) {
	tests := []struct {
		name  string
		apply applyFunc
		args  abi.Args
	}{
		{"CreateSwapper without params", handleCreateSwapper, args("swapper", swapperA)},
		{"CreateSwapper with a short tuple", handleCreateSwapper,
			args("swapper", swapperA, "params", list(ownerA))},
		{"CreateSwapper with a bad override", handleCreateSwapper,
			createSwapperArgs(swapperA, ownerA, false, beneficiary, tokenA, oracleA, 1, "x")},
		{"SetPaused without a flag", handleSwapperSetPaused, args()},
		{"SetPaused with a number", handleSwapperSetPaused, args("paused", big.NewInt(1))},
		{"SetPairScaledOfferFactors with a number", handleSwapperSetPairScaledOfferFactors,
			args("params", big.NewInt(1))},
		{"ExecCalls with a short call", handleSwapperExecCalls,
			args("calls", list(list(beneficiary)))},
		{"Flash with a bad quote", handleSwapperFlash, flashArgs(tokenA, 0, numbers(1), "x")},
		{"CreateUniV3Oracle with a bad pair", handleCreateUniV3Oracle,
			args("oracle", oracleA, "params", []any{ownerA, false, big.NewInt(1), list("x")})},
		{"CreateChainlinkOracle with a bad pair", handleCreateChainlinkOracle,
			args("oracle", oracleA, "params", []any{ownerA, false, list(list(list(tokenA, tokenB), "x"))})},
		{"CreatePassThroughWallet with a bad owner", handleCreatePassThroughWallet,
			args("passThroughWallet", swapperA, "params", []any{"x", false, beneficiary})},
		{"PassThrough without amounts", handleWalletPassThrough, args("tokens", addresses(tokenA))},
		{"CreateDiversifier without an address", handleCreateDiversifier, args()},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := newSwapper(t)
			err := env.apply(step{log: testLog(swapperA, 20, 2, 4), apply: test.apply, args: test.args})
			require.Error(t, err)
		})
	}
}

// TestAreaRoutes checks the dispatch rows of the area against the
// eventHandlers of subgraph.template.yaml: every data source and template
// has exactly the events the manifest lists.
func TestAreaRoutes(t *testing.T) {
	routing, err := newTable(routes())
	require.NoError(t, err)

	tests := []struct {
		from    emitter
		events  []string
		creates chain.Kind
	}{
		{
			from:    emitter{source: chain.SourceUniV3OracleFactory},
			events:  []string{"CreateUniV3Oracle"},
			creates: chain.KindUniV3Oracle,
		},
		{
			from:    emitter{source: chain.SourceChainlinkOracleFactory},
			events:  []string{"CreateChainlinkOracle"},
			creates: chain.KindChainlinkOracle,
		},
		{
			from:    emitter{source: chain.SourceSwapperFactory},
			events:  []string{"CreateSwapper"},
			creates: chain.KindSwapper,
		},
		{
			from:    emitter{source: chain.SourcePassThroughWalletFactory},
			events:  []string{"CreatePassThroughWallet"},
			creates: chain.KindPassThroughWallet,
		},
		{
			// The diversifier's wallet is created by the wallet factory.
			from:   emitter{source: chain.SourceDiversifierFactory},
			events: []string{"CreateDiversifier"},
		},
		{
			from: emitter{kind: chain.KindUniV3Oracle},
			events: []string{
				"OwnershipTransferred", "SetDefaultPeriod", "SetPairDetails", "SetPaused",
			},
		},
		{
			from:   emitter{kind: chain.KindChainlinkOracle},
			events: []string{"OwnershipTransferred", "SetPairDetails", "SetPaused"},
		},
		{
			from: emitter{kind: chain.KindSwapper},
			events: []string{
				"ExecCalls", "Flash", "OwnershipTransferred", "SetBeneficiary",
				"SetDefaultScaledOfferFactor", "SetOracle", "SetPairScaledOfferFactors", "SetPaused",
				"SetTokenToBeneficiary",
			},
		},
		{
			from: emitter{kind: chain.KindPassThroughWallet},
			events: []string{
				"ExecCalls", "OwnershipTransferred", "PassThrough", "SetPassThrough", "SetPaused",
			},
		},
	}

	for _, test := range tests {
		name := string(test.from.source)
		if name == "" {
			name = test.from.kind.String()
		}

		t.Run(name, func(t *testing.T) {
			rows := routing.byEmitter[test.from]
			names := make([]string, 0, len(rows))

			for topic, row := range rows {
				names = append(names, row.event.Name)

				assert.Equal(t, test.creates, row.creates, row.event.Name)
				assert.Equal(t, test.creates != chain.KindUnknown, row.createdArg != "", row.event.Name)

				// Events of followed contracts are kept when they arrive
				// before the log that creates their contract.
				if test.from.kind != chain.KindUnknown {
					assert.Contains(t, routing.followed, topic, row.event.Name)
				}
			}

			assert.ElementsMatch(t, test.events, names)
		})
	}
}
