package protocol

import (
	"math/big"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/abi"
	"github.com/pk910/splits-explorer/chain"
	"github.com/pk910/splits-explorer/spxpb"
)

// areaEnv is a testEnv whose batches can answer contract reads and return
// the logs of transactions (chainTxn).
type areaEnv struct {
	*testEnv

	reads    map[string][]byte
	receipts map[string][]chain.Log
	made     []string
}

func newAreaEnv(t *testing.T) *areaEnv {
	t.Helper()

	return &areaEnv{
		testEnv:  newTestEnv(t),
		reads:    make(map[string][]byte, 4),
		receipts: make(map[string][]chain.Log, 4),
	}
}

// apply runs steps in one batch. It commits the batch, or returns the first
// error and commits nothing.
func (e *areaEnv) apply(steps ...step) error {
	batch := e.begin()
	txn := &chainTxn{testTxn: batch, reads: e.reads, receipts: e.receipts, made: &e.made}

	for _, s := range steps {
		if err := applyStep(txn, s); err != nil {
			return err
		}
	}

	e.commit(batch)

	return nil
}

func (e *areaEnv) run(steps ...step) {
	e.t.Helper()
	require.NoError(e.t, e.apply(steps...))
}

// receipt sets the logs of test transaction 2, the one the ExecCalls tests
// put their log in.
func (e *areaEnv) receipt(logs ...chain.Log) {
	hash := make([]byte, 32)
	hash[31] = 2
	e.receipts[string(hash)] = logs
}

// relationsTo returns the relations of some addresses that point at a
// contract, as "holder role since" lines.
func (e *areaEnv) relationsTo(contract []byte, holders ...[]byte) []string {
	e.t.Helper()

	out := make([]string, 0, len(holders))

	for _, holder := range holders {
		for _, rel := range e.relations(holder) {
			if rel.Contract == hexAddress(contract) {
				out = append(out, hexAddress(holder)[40:]+" "+rel.Role.String()+" "+
					big.NewInt(int64(rel.Since)).String())
			}
		}
	}

	return out
}

func topicOf(address []byte) []byte {
	topic := make([]byte, 32)
	copy(topic[12:], address)

	return topic
}

func word(amount int64) []byte {
	return big.NewInt(amount).FillBytes(make([]byte, 32))
}

func transferLog(token, from, to []byte, amount int64) chain.Log {
	return chain.Log{
		Address: token, Topics: [][]byte{topicTransfer, topicOf(from), topicOf(to)},
		Data: word(amount),
	}
}

func depositLog(weth, depositor []byte, amount int64) chain.Log {
	return chain.Log{
		Address: weth, Topics: [][]byte{topicWethDeposit, topicOf(depositor)}, Data: word(amount),
	}
}

func withdrawalLog(weth, recipient []byte, amount int64) chain.Log {
	return chain.Log{
		Address: weth, Topics: [][]byte{topicWethWithdrawal, topicOf(recipient)}, Data: word(amount),
	}
}

func list(items ...any) []any { return items }

func pairOverrideArg(base, quote []byte, factor int64) any {
	return []any{[]any{base, quote}, big.NewInt(factor)}
}

func createSwapperArgs(
	swapper, owner []byte,
	paused bool,
	beneficiary, token, oracle []byte,
	factor int64,
	overrides ...any,
) abi.Args {
	return args("swapper", swapper, "params", []any{
		owner, paused, beneficiary, token, oracle, big.NewInt(factor), list(overrides...),
	})
}

func callArg(to []byte, value int64) any {
	return []any{to, big.NewInt(value), []byte{}}
}

func quoteArg(base, quote []byte, amount int64) any {
	return []any{[]any{base, quote}, big.NewInt(amount), []byte{}}
}

func flashArgs(token []byte, excess int64, amounts []any, quotes ...any) abi.Args {
	return args("beneficiary", a(0), "trader", a(0), "quoteParams", list(quotes...),
		"tokenToBeneficiary", token, "amountsToBeneficiary", amounts,
		"excessToBeneficiary", big.NewInt(excess))
}

var (
	swapperA    = a(0x51)
	ownerA      = a(0x01)
	ownerB      = a(0x02)
	beneficiary = a(0x0b)
	otherPayee  = a(0x0c)
	oracleA     = a(0xa1)
	oracleB     = a(0xa2)
	tokenA      = a(0xe1)
	tokenB      = a(0xe2)
	tokenC      = a(0xe3)
	weth        = a(0xee)
	pool        = a(0x77)
)

// newSwapper creates swapperA in block 10: owner ownerA, beneficiary
// beneficiary, token tokenA, oracle oracleA, factor 990000.
func newSwapper(t *testing.T, overrides ...any) *areaEnv {
	t.Helper()

	env := newAreaEnv(t)
	env.run(step{
		log:   testLog(a(0xfa), 10, 1, 3),
		apply: handleCreateSwapper,
		args: createSwapperArgs(swapperA, ownerA, false, beneficiary, tokenA, oracleA, 990000,
			overrides...),
	})

	return env
}

func TestCreateSwapper(t *testing.T) {
	env := newSwapper(t,
		pairOverrideArg(tokenC, tokenA, 5),
		pairOverrideArg(tokenB, tokenA, 7),
		pairOverrideArg(tokenB, tokenC, 0), // a zero factor is no override
		pairOverrideArg(tokenC, tokenA, 9), // the pair again: the last one counts
	)

	snap := env.snapshot(swapperA)
	swapper := snap.State.Swapper()
	require.NotNil(t, swapper)

	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SWAPPER, snap.State.Account().GetType())
	assert.Equal(t, uint64(10), snap.State.Account().GetCreatedBlock())
	assert.Equal(t, ownerA, swapper.GetOwner())
	assert.False(t, swapper.GetPaused())
	assert.Equal(t, beneficiary, swapper.GetBeneficiary())
	assert.Equal(t, tokenA, swapper.GetTokenToBeneficiary())
	assert.Equal(t, oracleA, swapper.GetOracle())
	assert.Equal(t, "990000", amountOf(swapper.GetDefaultScaledOfferFactor()).String())
	assert.Zero(t, swapper.GetParent())

	// Ordered by base and quote, as the importer orders them.
	require.Len(t, swapper.GetOverrides(), 2)
	assert.Equal(t, tokenB, swapper.GetOverrides()[0].GetBase())
	assert.Equal(t, "7", amountOf(swapper.GetOverrides()[0].GetScaledOfferFactor()).String())
	assert.Equal(t, tokenC, swapper.GetOverrides()[1].GetBase())
	assert.Equal(t, "9", amountOf(swapper.GetOverrides()[1].GetScaledOfferFactor()).String())

	assert.Equal(t, typeUser, env.snapshot(ownerA).State.Type())
	assert.Equal(t, typeUser, env.snapshot(beneficiary).State.Type())

	// The oracle nobody created is an unknown oracle, and not an account.
	oracle := env.snapshot(oracleA).State
	require.NotNil(t, oracle.UnknownOracle())
	assert.Equal(t, spxpb.OracleType_ORACLE_TYPE_UNKNOWN, oracle.UnknownOracle().GetBase().GetType())
	assert.Nil(t, oracle.UnknownOracle().GetBase().CreatedBlock)
	assert.Nil(t, oracle.Account())

	assert.Equal(t, []string{"01 ROLE_OWNER 10", "0b ROLE_BENEFICIARY 10"},
		env.relationsTo(swapperA, ownerA, beneficiary))

	assert.Equal(t, chain.KindSwapper, env.tracked[string(swapperA)])
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SWAPPER, env.registry[string(swapperA)].GetType())
	assert.Equal(t, uint64(10), env.registry[string(swapperA)].GetCreatedBlock())

	createID := "cswe-" + txHex(1) + "-3"
	assert.Equal(t, []string{createID}, env.eventIDs(swapperA))

	created := env.event(swapperA, createID)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_CREATE_SWAPPER, created.GetType())
	assert.Equal(t, `{"token":"`+hexAddress(tokenA)+`"}`, dataOf(created))
	require.Len(t, created.GetChildren(), 1)

	added := env.event(beneficiary, "add-"+createID)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_SWAPPER_BENEFICIARY_ADDED, added.GetType())
	assert.Equal(t, swapperA, added.GetUpstreamAccount())
	assert.Equal(t, createID, added.UpstreamID())
	assert.Equal(t, "<none>", dataOf(added))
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

		assert.Nil(t, env.snapshot(oracleA).State.UnknownOracle())
		assert.NotNil(t, env.snapshot(oracleA).State.UniV3Oracle())
		assert.True(t, env.snapshot(swapperA).State.Swapper().GetPaused())
	})

	t.Run("zero owner and zero beneficiary", func(t *testing.T) {
		env := newAreaEnv(t)
		env.run(step{
			log:   testLog(a(0xfa), 10, 1, 3),
			apply: handleCreateSwapper,
			args:  createSwapperArgs(swapperA, zeroAddress, false, zeroAddress, tokenA, oracleA, 1),
		})

		// The importer writes BENEFICIARY for every swapper row and OWNER
		// only for an owner that is not the zero address.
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
		// Relations after the creation in block 10.
		ownerAt10       = "01 ROLE_OWNER 10"
		beneficiaryAt10 = "0b ROLE_BENEFICIARY 10"
	)

	updateID := func(prefix string) string { return prefix + "-" + txHex(2) + "-4" }

	tests := []struct {
		name  string
		apply applyFunc
		args  abi.Args
		check func(t *testing.T, env *areaEnv, swapper *spxpb.Swapper)
		// relations of ownerA, ownerB, beneficiary and otherPayee.
		relations []string
		events    []string
		data      string
	}{
		{
			name:  "SetBeneficiary",
			apply: handleSwapperSetBeneficiary,
			args:  args("beneficiary", otherPayee),
			check: func(t *testing.T, env *areaEnv, swapper *spxpb.Swapper) {
				assert.Equal(t, otherPayee, swapper.GetBeneficiary())
				assert.Equal(t, typeUser, env.snapshot(otherPayee).State.Type())

				added := env.event(otherPayee, "add-"+updateID("usbe"))
				assert.Equal(t, updateID("usbe"), added.UpstreamID())
				assert.Equal(t, swapperA, added.GetUpstreamAccount())

				removed := env.event(beneficiary, "rem-"+updateID("usbe"))
				assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_SWAPPER_BENEFICIARY_REMOVED,
					removed.GetType())
				assert.Equal(t, updateID("usbe"), removed.UpstreamID())

				assert.Len(t, env.event(swapperA, updateID("usbe")).GetChildren(), 2)
			},
			// The row changed: both of its relations carry the new block.
			relations: []string{"01 ROLE_OWNER 20", "0c ROLE_BENEFICIARY 20"},
			events:    []string{updateID("usbe")},
			data:      "<none>",
		},
		{
			name:  "SetBeneficiary to the same address",
			apply: handleSwapperSetBeneficiary,
			args:  args("beneficiary", beneficiary),
			check: func(t *testing.T, env *areaEnv, _ *spxpb.Swapper) {
				assert.Equal(t, []string{
					"add-cswe-" + txHex(1) + "-3", "add-" + updateID("usbe"), "rem-" + updateID("usbe"),
				}, env.eventIDs(beneficiary))
			},
			// Nothing changed: graph-node writes no new version of the row.
			relations: []string{ownerAt10, beneficiaryAt10},
			events:    []string{updateID("usbe")},
			data:      "<none>",
		},
		{
			name:  "SetTokenToBeneficiary",
			apply: handleSwapperSetTokenToBeneficiary,
			args:  args("tokenToBeneficiary", tokenB),
			check: func(t *testing.T, _ *areaEnv, swapper *spxpb.Swapper) {
				assert.Equal(t, tokenB, swapper.GetTokenToBeneficiary())
			},
			relations: []string{"01 ROLE_OWNER 20", "0b ROLE_BENEFICIARY 20"},
			events:    []string{updateID("uste")},
			data:      `{"newToken":"` + hexAddress(tokenB) + `","oldToken":"` + hexAddress(tokenA) + `"}`,
		},
		{
			name:  "SetOracle",
			apply: handleSwapperSetOracle,
			args:  args("oracle", oracleB),
			check: func(t *testing.T, env *areaEnv, swapper *spxpb.Swapper) {
				assert.Equal(t, oracleB, swapper.GetOracle())
				assert.NotNil(t, env.snapshot(oracleB).State.UnknownOracle())
			},
			relations: []string{"01 ROLE_OWNER 20", "0b ROLE_BENEFICIARY 20"},
			events:    []string{updateID("usoe")},
			data:      `{"newOracle":"` + hexAddress(oracleB) + `","oldOracle":"` + hexAddress(oracleA) + `"}`,
		},
		{
			name:  "SetDefaultScaledOfferFactor",
			apply: handleSwapperSetDefaultScaledOfferFactor,
			args:  args("defaultScaledOfferFactor", big.NewInt(975000)),
			check: func(t *testing.T, _ *areaEnv, swapper *spxpb.Swapper) {
				assert.Equal(t, "975000", amountOf(swapper.GetDefaultScaledOfferFactor()).String())
			},
			relations: []string{"01 ROLE_OWNER 20", "0b ROLE_BENEFICIARY 20"},
			events:    []string{updateID("usdsofe")},
			data:      `{"newScaledOfferFactor":"975000","oldScaledOfferFactor":"990000"}`,
		},
		{
			name:  "SetDefaultScaledOfferFactor to zero",
			apply: handleSwapperSetDefaultScaledOfferFactor,
			args:  args("defaultScaledOfferFactor", big.NewInt(0)),
			check: func(t *testing.T, _ *areaEnv, swapper *spxpb.Swapper) {
				assert.Empty(t, swapper.GetDefaultScaledOfferFactor())
			},
			relations: []string{"01 ROLE_OWNER 20", "0b ROLE_BENEFICIARY 20"},
			events:    []string{updateID("usdsofe")},
			data:      `{"newScaledOfferFactor":"0","oldScaledOfferFactor":"990000"}`,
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
			check: func(t *testing.T, _ *areaEnv, swapper *spxpb.Swapper) {
				require.Len(t, swapper.GetOverrides(), 2)
				assert.Equal(t, tokenA, swapper.GetOverrides()[0].GetQuote())
				assert.Equal(t, "12", amountOf(swapper.GetOverrides()[0].GetScaledOfferFactor()).String())
				assert.Equal(t, tokenB, swapper.GetOverrides()[1].GetQuote())
				assert.Equal(t, "11", amountOf(swapper.GetOverrides()[1].GetScaledOfferFactor()).String())
			},
			// Overrides are rows of their own: the swapper's row is as it was.
			relations: []string{ownerAt10, beneficiaryAt10},
			events:    []string{updateID("ussofoe")},
			data:      "<none>",
		},
		{
			name:  "SetPaused",
			apply: handleSwapperSetPaused,
			args:  args("paused", true),
			check: func(t *testing.T, _ *areaEnv, swapper *spxpb.Swapper) {
				assert.True(t, swapper.GetPaused())
			},
			relations: []string{"01 ROLE_OWNER 20", "0b ROLE_BENEFICIARY 20"},
		},
		{
			name:  "SetPaused to what it is",
			apply: handleSwapperSetPaused,
			args:  args("paused", false),
			check: func(t *testing.T, _ *areaEnv, swapper *spxpb.Swapper) {
				assert.False(t, swapper.GetPaused())
			},
			relations: []string{ownerAt10, beneficiaryAt10},
		},
		{
			name:  "OwnershipTransferred",
			apply: handleSwapperOwnershipTransferred,
			args:  args("oldOwner", ownerA, "newOwner", ownerB),
			check: func(t *testing.T, env *areaEnv, swapper *spxpb.Swapper) {
				assert.Equal(t, ownerB, swapper.GetOwner())
				assert.Equal(t, typeUser, env.snapshot(ownerB).State.Type())
			},
			relations: []string{"02 ROLE_OWNER 20", "0b ROLE_BENEFICIARY 20"},
		},
		{
			name:  "OwnershipTransferred to nobody",
			apply: handleSwapperOwnershipTransferred,
			args:  args("oldOwner", ownerA, "newOwner", zeroAddress),
			check: func(t *testing.T, _ *areaEnv, swapper *spxpb.Swapper) {
				assert.Equal(t, zeroAddress, swapper.GetOwner())
			},
			relations: []string{"0b ROLE_BENEFICIARY 20"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := newSwapper(t, pairOverrideArg(tokenC, tokenA, 5), pairOverrideArg(tokenB, tokenA, 7))
			env.run(step{log: testLog(swapperA, 20, 2, 4), apply: test.apply, args: test.args})

			snap := env.snapshot(swapperA)
			test.check(t, env, snap.State.Swapper())

			assert.Equal(t, uint64(20), snap.State.Account().GetLatestBlock())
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

// swapWant is one expected swap balance: "input output inputAmount
// outputAmount" with the last bytes of the tokens.
func swapBalancesOf(swapper *spxpb.Swapper) []string {
	out := make([]string, 0, len(swapper.GetSwapBalances()))

	for _, balance := range swapper.GetSwapBalances() {
		out = append(out, hexAddress(balance.GetInputToken())[40:]+" "+
			hexAddress(balance.GetOutputToken())[40:]+" "+
			amountOf(balance.GetInputAmount()).String()+" "+
			amountOf(balance.GetOutputAmount()).String())
	}

	return out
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

	swapper := env.snapshot(swapperA).State.Swapper()
	assert.Equal(t, []string{"e1 e2 300 280", "e2 e2 5 5", "e3 e2 40 30"}, swapBalancesOf(swapper))

	assert.Equal(t, "300", env.amount(swapperA, kindDistributed, nil, tokenA))
	assert.Equal(t, "5", env.amount(swapperA, kindDistributed, nil, tokenB))
	assert.Equal(t, "40", env.amount(swapperA, kindDistributed, nil, tokenC))
	assert.Equal(t, "315", env.amount(beneficiary, kindEarnings, swapperA, tokenB))
	assert.Equal(t, "315", env.amount(beneficiary, kindWithdrawn, swapperA, tokenB))

	// One event per input token.
	swapID := func(token []byte) string { return "sfe-" + hexAddress(token) + "-" + txHex(2) + "-4" }

	assert.Equal(t, []string{"cswe-" + txHex(1) + "-3", swapID(tokenA), swapID(tokenB), swapID(tokenC)},
		env.eventIDs(swapperA))
	assert.Equal(t, `{"inputToken":"`+hexAddress(tokenA)+`","outputToken":"`+hexAddress(tokenB)+
		`","inputAmount":"300","outputAmount":"280"}`, dataOf(env.event(swapperA, swapID(tokenA))))
	assert.Equal(t, `{"inputToken":"`+hexAddress(tokenB)+`","outputToken":"`+hexAddress(tokenB)+
		`","inputAmount":"5","outputAmount":"5"}`, dataOf(env.event(swapperA, swapID(tokenB))))

	received := env.event(beneficiary, "rec-"+swapID(tokenA))
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_SWAPPED_FUNDS, received.GetType())
	assert.Equal(t, swapperA, received.GetUpstreamAccount())
	assert.Equal(t, dataOf(env.event(swapperA, swapID(tokenA))), dataOf(received.GetUpstreamEvent()))
	assert.Equal(t, "<none>", dataOf(received))

	// The swapper's own row did not change.
	assert.Equal(t, []string{"01 ROLE_OWNER 10", "0b ROLE_BENEFICIARY 10"},
		env.relationsTo(swapperA, ownerA, beneficiary))
	assert.Equal(t, uint64(20), env.snapshot(swapperA).State.Account().GetLatestBlock())

	t.Run("no excess, a second swap adds up", func(t *testing.T) {
		env.run(step{
			log:   testLog(swapperA, 21, 3, 0),
			apply: handleSwapperFlash,
			args:  flashArgs(tokenB, 0, numbers(1), quoteArg(tokenA, tokenB, 2)),
		})

		assert.Equal(t, []string{"e1 e2 302 281", "e2 e2 5 5", "e3 e2 40 30"},
			swapBalancesOf(env.snapshot(swapperA).State.Swapper()))
		assert.Equal(t, `{"inputToken":"`+hexAddress(tokenA)+`","outputToken":"`+hexAddress(tokenB)+
			`","inputAmount":"2","outputAmount":"1"}`,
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
		// balances are the swapper's swap balances afterwards.
		balances []string
		// data maps the last byte of an input token to the amounts and the
		// output token of its swapFundsEvent: "output inputAmount outputAmount".
		data    map[byte]string
		wantErr error
	}{
		{
			name:     "ETH sent to the beneficiary",
			calls:    list(callArg(beneficiary, 70), callArg(pool, 5), callArg(beneficiary, 30)),
			balances: []string{"00 00 100 100"},
			data:     map[byte]string{0x00: "00 100 100"},
		},
		{
			name:     "a token sent to the beneficiary",
			logs:     []chain.Log{transferLog(tokenA, swapperA, beneficiary, 40)},
			balances: []string{"e1 e1 40 40"},
			data:     map[byte]string{0xe1: "e1 40 40"},
		},
		{
			name: "a swap, then the proceeds sent on",
			logs: []chain.Log{
				transferLog(tokenA, swapperA, pool, 100),
				transferLog(tokenB, pool, swapperA, 90),
				transferLog(tokenB, swapperA, beneficiary, 90),
			},
			balances: []string{"e1 e2 100 90", "e2 e2 90 90"},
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
			balances: []string{"e1 e2 100 90"},
			data:     map[byte]string{0xe1: "e2 100 90"},
		},
		{
			name: "ETH wrapped and sent as WETH",
			logs: []chain.Log{
				depositLog(weth, swapperA, 50),
				transferLog(weth, swapperA, beneficiary, 50),
			},
			// The transfer counts WETH for WETH, the deposit takes it off
			// again: a swap balance and an event of zero remain, as in
			// the dump.
			balances: []string{"00 ee 50 50", "ee ee 0 0"},
			data:     map[byte]string{0x00: "ee 50 50", 0xee: "ee 0 0"},
		},
		{
			name:  "WETH unwrapped and sent as ETH",
			calls: list(callArg(beneficiary, 50)),
			logs:  []chain.Log{withdrawalLog(weth, swapperA, 50)},
			// The swapFundsEvent of ETH names the output of the last booking.
			balances: []string{"00 00 0 0", "ee 00 50 50"},
			data:     map[byte]string{0x00: "00 0 0", 0xee: "00 50 50"},
		},
		{
			name: "a swap for ETH: somebody else unwraps",
			logs: []chain.Log{
				transferLog(tokenA, swapperA, pool, 100),
				withdrawalLog(weth, pool, 60),
			},
			balances: []string{"e1 00 100 60"},
			data:     map[byte]string{0xe1: "00 100 60"},
		},
		{
			name: "a swap of ETH: somebody else wraps after the output was paid",
			logs: []chain.Log{
				transferLog(tokenB, pool, beneficiary, 90),
				depositLog(weth, pool, 60),
				depositLog(weth, pool, 1), // no output pending any more
			},
			balances: []string{"00 e2 60 90"},
			data:     map[byte]string{0x00: "e2 60 90"},
		},
		{
			name: "one input, two outputs: the input counts once per output",
			logs: []chain.Log{
				transferLog(tokenA, swapperA, pool, 100),
				transferLog(tokenB, pool, swapperA, 90),
				transferLog(tokenC, pool, swapperA, 80),
			},
			balances: []string{"e1 e2 200 90", "e1 e3 200 80"},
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
			balances: []string{"e3 e3 0 0"},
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

			swapper := env.snapshot(swapperA).State.Swapper()
			assert.Equal(t, test.balances, swapBalancesOf(swapper))

			ids := []string{"cswe-" + txHex(1) + "-3"}

			for _, token := range [][]byte{eth, tokenA, tokenB, tokenC, weth} {
				want, ok := test.data[token[19]]
				if !ok {
					continue
				}

				id := "sfe-" + hexAddress(token) + "-" + txHex(2) + "-4"
				ids = append(ids, id)

				event := env.event(swapperA, id)
				output, _ := event.DataValue("outputToken")
				inputAmount, _ := event.DataValue("inputAmount")
				outputAmount, _ := event.DataValue("outputAmount")
				assert.Equal(t, want, output[40:]+" "+inputAmount+" "+outputAmount, "event %s", id)

				assert.Equal(t, id, env.event(beneficiary, "rec-"+id).UpstreamID())
			}

			assert.Equal(t, ids, env.eventIDs(swapperA))
			assert.Equal(t, uint64(20), env.snapshot(swapperA).State.Account().GetLatestBlock())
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

		assert.Equal(t, "100", env.amount(swapperA, kindDistributed, nil, tokenA))
		assert.Equal(t, "90", env.amount(swapperA, kindDistributed, nil, tokenB))
		assert.Equal(t, "3", env.amount(swapperA, kindDistributed, nil, eth))
		// Earned twice: once as the swap's output, once as the transfer's.
		assert.Equal(t, "180", env.amount(beneficiary, kindEarnings, swapperA, tokenB))
		assert.Equal(t, "180", env.amount(beneficiary, kindWithdrawn, swapperA, tokenB))
		assert.Equal(t, "3", env.amount(beneficiary, kindEarnings, swapperA, eth))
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
