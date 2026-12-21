package protocol

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

var (
	walletA  = a(0x61)
	splitA   = a(0x62)
	swapperB = a(0x52)
	payeeA   = a(0x0d) // beneficiary of swapperA in the diversifier tests
	payeeB   = a(0x0e) // beneficiary of swapperB
	plain    = a(0x0f) // a recipient that is no swapper
)

const typeDiversifier = spxpb.ParentEntityType_PARENT_ENTITY_TYPE_DIVERSIFIER

func createWalletStep(owner, passThrough []byte) step {
	return step{
		log:   testLog(a(0xfc), 10, 1, 3),
		apply: handleCreatePassThroughWallet,
		args:  args("passThroughWallet", walletA, "params", []any{owner, false, passThrough}),
	}
}

func TestCreatePassThroughWallet(t *testing.T) {
	env := newAreaEnv(t)
	env.run(createWalletStep(ownerA, zeroAddress))

	snap := env.snapshot(walletA)
	wallet := snap.State.PassThroughWallet()
	require.NotNil(t, wallet)

	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET, snap.State.Account().GetType())
	assert.Equal(t, ownerA, wallet.GetOwner())
	assert.False(t, wallet.GetPaused())
	assert.Equal(t, zeroAddress, wallet.GetPassThroughAccount())
	assert.Zero(t, wallet.GetParent())

	// The zero address becomes a user account like any other pass-through
	// account, and holds the relation.
	assert.Equal(t, typeUser, env.snapshot(zeroAddress).State.Type())
	assert.Equal(t, typeUser, env.snapshot(ownerA).State.Type())
	assert.Equal(t, []string{"01 ROLE_OWNER 10", "00 ROLE_PASS_THROUGH 10"},
		env.relationsTo(walletA, ownerA, zeroAddress))

	assert.Equal(t, chain.KindPassThroughWallet, env.tracked[string(walletA)])
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET,
		env.registry[string(walletA)].GetType())
	assert.Equal(t, uint64(10), env.registry[string(walletA)].GetCreatedBlock())

	id := "cptwe-" + txHex(1) + "-3"
	assert.Equal(t, []string{id}, env.eventIDs(walletA))
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_CREATE_PASS_THROUGH_WALLET,
		env.event(walletA, id).GetType())
	assert.Equal(t, `{"passThroughAccount":"`+hexAddress(zeroAddress)+`"}`,
		dataOf(env.event(walletA, id)))
}

func TestCreateDiversifier(t *testing.T) {
	env := newAreaEnv(t)
	env.run(createWalletStep(ownerA, splitA))
	env.run(step{
		log: testLog(a(0xfe), 12, 2, 9), apply: handleCreateDiversifier,
		args: args("diversifier", walletA),
	})

	snap := env.snapshot(walletA)
	assert.Equal(t, typeDiversifier, snap.State.PassThroughWallet().GetParent())

	// The wallet's row changed in block 12; its account was not touched and
	// there is no event.
	assert.Equal(t, []string{"01 ROLE_OWNER 12", "62 ROLE_PASS_THROUGH 12"},
		env.relationsTo(walletA, ownerA, splitA))
	assert.Equal(t, uint64(10), snap.State.Account().GetLatestBlock())
	assert.Len(t, env.eventIDs(walletA), 1)

	t.Run("a wallet nobody created", func(t *testing.T) {
		err := newAreaEnv(t).apply(step{
			log: testLog(a(0xfe), 12, 2, 9), apply: handleCreateDiversifier,
			args: args("diversifier", walletA),
		})
		require.ErrorIs(t, err, ErrNoPassThroughWallet)
	})
}

// diversifierSteps are the logs of a diversifier's creation, as the factory
// emits them: wallet, two swappers, the split over the swappers and a plain
// recipient, the wallet pointed at the split and handed to its owner.
func diversifierSteps(factory []byte) []step {
	return []step{
		createWalletStep(factory, zeroAddress),
		{
			log: testLog(a(0xfa), 10, 1, 4), apply: handleCreateSwapper,
			args: createSwapperArgs(swapperA, ownerA, false, payeeA, tokenA, oracleA, 1),
		},
		{
			log: testLog(a(0xfa), 10, 1, 5), apply: handleCreateSwapper,
			args: createSwapperArgs(swapperB, ownerA, false, payeeB, tokenB, oracleA, 1),
		},
		{
			log: testLog(testSplitMain, 10, 1, 6), apply: handleCreateSplit,
			args: args("split", splitA, "accounts", addresses(plain, swapperA, swapperB),
				"percentAllocations", numbers(200000, 300000, 500000),
				"distributorFee", big10("0"), "controller", zeroAddress),
		},
		{
			log: testLog(walletA, 10, 1, 7), apply: handleWalletSetPassThrough,
			args: args("passThrough", splitA),
		},
		{
			log: testLog(walletA, 10, 1, 8), apply: handleWalletOwnershipTransferred,
			args: args("oldOwner", factory, "newOwner", ownerA),
		},
		{
			log: testLog(a(0xfe), 10, 1, 9), apply: handleCreateDiversifier,
			args: args("diversifier", walletA),
		},
	}
}

func TestWalletSetPassThrough(t *testing.T) {
	t.Run("a wallet pointed somewhere else", func(t *testing.T) {
		env := newAreaEnv(t)
		env.run(createWalletStep(ownerA, otherPayee))
		env.run(step{
			log: testLog(walletA, 20, 2, 4), apply: handleWalletSetPassThrough,
			args: args("passThrough", plain),
		})

		snap := env.snapshot(walletA)
		assert.Equal(t, plain, snap.State.PassThroughWallet().GetPassThroughAccount())
		assert.Equal(t, uint64(20), snap.State.Account().GetLatestBlock())
		assert.Equal(t, typeUser, env.snapshot(plain).State.Type())
		assert.Equal(t, []string{"01 ROLE_OWNER 20", "0f ROLE_PASS_THROUGH 20"},
			env.relationsTo(walletA, ownerA, otherPayee, plain))

		id := "uptae-" + txHex(2) + "-4"
		assert.Equal(t, `{"oldPassThroughAccount":"`+hexAddress(otherPayee)+
			`","newPassThroughAccount":"`+hexAddress(plain)+`"}`, dataOf(env.event(walletA, id)))
		assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_UPDATE_PASS_THROUGH_ACCOUNT,
			env.event(walletA, id).GetType())
	})

	t.Run("the mainnet diversifier factory points its wallet at the split", func(t *testing.T) {
		env := newAreaEnv(t)
		env.run(diversifierSteps(diversifierFactoryAddress)...)

		assert.Equal(t, typeDiversifier, env.snapshot(walletA).State.PassThroughWallet().GetParent())
		assert.Equal(t, typeDiversifier, env.snapshot(splitA).State.Split().GetParent())
		assert.Equal(t, typeDiversifier, env.snapshot(swapperA).State.Swapper().GetParent())
		assert.Equal(t, typeDiversifier, env.snapshot(swapperB).State.Swapper().GetParent())
		assert.Nil(t, env.snapshot(plain).State.Swapper())

		assert.Equal(t, ownerA, env.snapshot(walletA).State.PassThroughWallet().GetOwner())
		assert.Equal(t, []string{"01 ROLE_OWNER 10", "62 ROLE_PASS_THROUGH 10"},
			env.relationsTo(walletA, ownerA, diversifierFactoryAddress, zeroAddress, splitA))
	})

	t.Run("the factory of another chain: nothing but the wallet is marked", func(t *testing.T) {
		// The original compares the owner with mainnet's factory address
		// on every chain.
		env := newAreaEnv(t)
		env.run(diversifierSteps(a(0xfe))...)

		assert.Equal(t, typeDiversifier, env.snapshot(walletA).State.PassThroughWallet().GetParent())
		assert.Zero(t, env.snapshot(splitA).State.Split().GetParent())
		assert.Zero(t, env.snapshot(swapperA).State.Swapper().GetParent())
	})

	t.Run("the mainnet factory, but the pass-through account was set before", func(t *testing.T) {
		env := newAreaEnv(t)
		steps := diversifierSteps(diversifierFactoryAddress)
		steps[0] = createWalletStep(diversifierFactoryAddress, otherPayee)
		env.run(steps...)

		assert.Zero(t, env.snapshot(splitA).State.Split().GetParent())
	})

	t.Run("the mainnet factory points its wallet at something that is no split", func(t *testing.T) {
		env := newAreaEnv(t)
		env.run(createWalletStep(diversifierFactoryAddress, zeroAddress))

		err := env.apply(step{
			log: testLog(walletA, 20, 2, 4), apply: handleWalletSetPassThrough,
			args: args("passThrough", plain),
		})
		require.ErrorIs(t, err, ErrNoSplit)
	})
}

func TestWalletSetters(t *testing.T) {
	tests := []struct {
		name      string
		apply     applyFunc
		args      abi.Args
		check     func(t *testing.T, wallet *spxpb.PassThroughWallet)
		relations []string
	}{
		{
			name: "SetPaused", apply: handleWalletSetPaused, args: args("paused", true),
			check: func(t *testing.T, wallet *spxpb.PassThroughWallet) {
				assert.True(t, wallet.GetPaused())
			},
			relations: []string{"01 ROLE_OWNER 20", "0c ROLE_PASS_THROUGH 20"},
		},
		{
			name: "SetPaused to what it is", apply: handleWalletSetPaused, args: args("paused", false),
			check: func(t *testing.T, wallet *spxpb.PassThroughWallet) {
				assert.False(t, wallet.GetPaused())
			},
			relations: []string{"01 ROLE_OWNER 10", "0c ROLE_PASS_THROUGH 10"},
		},
		{
			name: "OwnershipTransferred", apply: handleWalletOwnershipTransferred,
			args: args("oldOwner", ownerA, "newOwner", ownerB),
			check: func(t *testing.T, wallet *spxpb.PassThroughWallet) {
				assert.Equal(t, ownerB, wallet.GetOwner())
			},
			relations: []string{"02 ROLE_OWNER 20", "0c ROLE_PASS_THROUGH 20"},
		},
		{
			name: "SetPassThrough to the same account", apply: handleWalletSetPassThrough,
			args: args("passThrough", otherPayee),
			check: func(t *testing.T, wallet *spxpb.PassThroughWallet) {
				assert.Equal(t, otherPayee, wallet.GetPassThroughAccount())
			},
			relations: []string{"01 ROLE_OWNER 10", "0c ROLE_PASS_THROUGH 10"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := newAreaEnv(t)
			env.run(createWalletStep(ownerA, otherPayee))
			env.run(step{log: testLog(walletA, 20, 2, 4), apply: test.apply, args: test.args})

			snap := env.snapshot(walletA)
			test.check(t, snap.State.PassThroughWallet())
			assert.Equal(t, uint64(20), snap.State.Account().GetLatestBlock())
			assert.Equal(t, test.relations, env.relationsTo(walletA, ownerA, ownerB, otherPayee))
		})

		t.Run(test.name+" of a wallet nobody created", func(t *testing.T) {
			err := newAreaEnv(t).apply(step{
				log: testLog(walletA, 20, 2, 4), apply: test.apply, args: test.args,
			})
			require.ErrorIs(t, err, ErrNoPassThroughWallet)
		})
	}
}

func TestWalletPassThrough(t *testing.T) {
	env := newAreaEnv(t)
	env.run(createWalletStep(ownerA, otherPayee))
	env.run(step{
		log:   testLog(walletA, 20, 2, 4),
		apply: handleWalletPassThrough,
		// tokenC is named twice: both amounts are distributed, the event
		// keeps the last.
		args: args("passThrough", otherPayee,
			"tokens", addresses(tokenC, zeroAddress, tokenA, tokenC),
			"amounts", numbers(7, 100, 0, 9)),
	})

	assert.Equal(t, "16", env.amount(walletA, kindDistributed, nil, tokenC))
	assert.Equal(t, "100", env.amount(walletA, kindDistributed, nil, zeroAddress))
	assert.Equal(t, "0", env.amount(walletA, kindDistributed, nil, tokenA))
	assert.Equal(t, uint64(20), env.snapshot(walletA).State.Account().GetLatestBlock())

	id := "ptfe-" + txHex(2) + "-4"
	funds := env.event(walletA, id)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_PASS_THROUGH_FUNDS, funds.GetType())
	assert.Equal(t, "<none>", dataOf(funds))

	// Ordered by token.
	require.Len(t, funds.GetBalances(), 3)
	assert.Equal(t, zeroAddress, funds.GetBalances()[0].GetToken())
	assert.Equal(t, "100", amountOf(funds.GetBalances()[0].GetAmount()).String())
	assert.Equal(t, tokenA, funds.GetBalances()[1].GetToken())
	assert.Empty(t, funds.GetBalances()[1].GetAmount())
	assert.Equal(t, tokenC, funds.GetBalances()[2].GetToken())
	assert.Equal(t, "9", amountOf(funds.GetBalances()[2].GetAmount()).String())

	received := env.event(otherPayee, "rec-"+id)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_PASS_THROUGH_FUNDS,
		received.GetType())
	assert.Equal(t, walletA, received.GetUpstreamAccount())
	assert.Equal(t, id, received.UpstreamID())
	// The copy of the upstream event carries the amounts.
	assert.Len(t, received.GetUpstreamEvent().GetBalances(), 3)
	assert.Empty(t, received.GetBalances())

	// The wallet's row did not change.
	assert.Equal(t, []string{"01 ROLE_OWNER 10", "0c ROLE_PASS_THROUGH 10"},
		env.relationsTo(walletA, ownerA, otherPayee))

	t.Run("fewer amounts than tokens", func(t *testing.T) {
		err := env.apply(step{
			log: testLog(walletA, 21, 3, 4), apply: handleWalletPassThrough,
			args: args("passThrough", otherPayee, "tokens", addresses(tokenA), "amounts", numbers()),
		})
		require.Error(t, err)
	})

	t.Run("a wallet nobody created", func(t *testing.T) {
		err := newAreaEnv(t).apply(step{
			log: testLog(walletA, 21, 3, 4), apply: handleWalletPassThrough,
			args: args("passThrough", otherPayee, "tokens", addresses(), "amounts", numbers()),
		})
		require.ErrorIs(t, err, ErrNoPassThroughWallet)
	})
}

// walletBalancesOf lists a wallet's swap balances as "input inputAmount:
// output amount, ...".
func walletBalancesOf(wallet *spxpb.PassThroughWallet) []string {
	out := make([]string, 0, len(wallet.GetSwapBalances()))

	for _, balance := range wallet.GetSwapBalances() {
		line := hexAddress(balance.GetInputToken())[40:] + " " +
			amountOf(balance.GetInputAmount()).String() + ":"

		for _, output := range balance.GetOutputs() {
			line += " " + hexAddress(output.GetToken())[40:] + " " + amountOf(output.GetAmount()).String()
		}

		out = append(out, line)
	}

	return out
}

// swappedOf lists the swapped amounts of an event as "account input output
// inputAmount outputAmount".
func swappedOf(event *spxpb.Event) []string {
	out := make([]string, 0, len(event.GetSwapBalances()))

	for _, balance := range event.GetSwapBalances() {
		out = append(out, hexAddress(balance.GetAccount())[40:]+" "+
			hexAddress(balance.GetInputToken())[40:]+" "+hexAddress(balance.GetOutputToken())[40:]+" "+
			amountOf(balance.GetInputAmount()).String()+" "+amountOf(balance.GetOutputAmount()).String())
	}

	return out
}

func TestWalletExecCalls(t *testing.T) {
	// The split's recipients in the order of their ids: plain (0x0f),
	// swapperA (beneficiary payeeA, 0x0d), swapperB (beneficiary payeeB,
	// 0x0e).
	tests := []struct {
		name  string
		calls []any
		logs  []chain.Log
		// balances are the wallet's swap balances afterwards, swapped the
		// amounts of the log's event.
		balances []string
		swapped  []string
		wantErr  bool
	}{
		{
			name:  "ETH sent to recipients and to somebody else",
			calls: list(callArg(plain, 10), callArg(pool, 99), callArg(payeeB, 20), callArg(plain, 5)),
			// swapperA itself is no beneficiary, only its beneficiary is.
			logs:     []chain.Log{transferLog(tokenA, walletA, swapperA, 1)},
			balances: []string{"00 35: 00 35"},
			swapped:  []string{"0e 00 00 20 20", "0f 00 00 15 15"},
		},
		{
			name:     "a token sent to a swapper's beneficiary",
			logs:     []chain.Log{transferLog(tokenA, walletA, payeeA, 40)},
			balances: []string{"e1 40: e1 40"},
			swapped:  []string{"0d e1 e1 40 40"},
		},
		{
			name:  "WETH unwrapped and sent as ETH",
			calls: list(callArg(payeeA, 50), callArg(payeeB, 50), callArg(plain, 7)),
			logs: []chain.Log{
				// Claims the newest ETH transfer of that amount: payeeB's.
				withdrawalLog(weth, walletA, 50),
				// No ETH transfer of this amount: nothing.
				withdrawalLog(weth, walletA, 8),
			},
			balances: []string{"00 57: 00 57", "ee 50: 00 50"},
			swapped:  []string{"0d 00 00 50 50", "0e ee 00 50 50", "0f 00 00 7 7"},
		},
		{
			name: "ETH wrapped and sent as WETH",
			logs: []chain.Log{
				depositLog(weth, walletA, 50),
				transferLog(weth, walletA, payeeA, 50),
				// The wrap is used up: a second transfer is WETH for WETH.
				transferLog(weth, walletA, payeeA, 50),
			},
			balances: []string{"00 50: ee 50", "ee 50: ee 50"},
			swapped:  []string{"0d 00 ee 50 50", "0d ee ee 50 50"},
		},
		{
			name: "a swap: the input leaves, the output is paid to the beneficiary",
			logs: []chain.Log{
				transferLog(tokenA, walletA, pool, 100),
				transferLog(tokenB, pool, payeeB, 90),
				// Nothing pending any more: this output waits for an input
				// that never comes.
				transferLog(tokenC, pool, payeeA, 1),
			},
			balances: []string{"e1 100: e2 90"},
			swapped:  []string{"0e e1 e2 100 90"},
		},
		{
			name: "a swap: the output is paid before the input leaves",
			logs: []chain.Log{
				transferLog(tokenB, pool, plain, 90),
				transferLog(tokenA, walletA, pool, 100),
			},
			balances: []string{"e1 100: e2 90"},
			swapped:  []string{"0f e1 e2 100 90"},
		},
		{
			name: "swaps for ETH: the swappers' beneficiaries take turns",
			logs: []chain.Log{
				transferLog(tokenA, walletA, pool, 100),
				withdrawalLog(weth, pool, 60),
				transferLog(tokenA, walletA, pool, 200),
				withdrawalLog(weth, pool, 70),
				transferLog(tokenB, walletA, pool, 300),
				withdrawalLog(weth, pool, 80),
				// No input pending: nothing.
				withdrawalLog(weth, pool, 1),
			},
			balances: []string{"e1 300: 00 130", "e2 300: 00 80"},
			swapped:  []string{"0d e1 00 100 60", "0d e2 00 300 80", "0e e1 00 200 70"},
		},
		{
			name: "a swap of ETH: somebody else wraps",
			logs: []chain.Log{
				// With nothing pending the deposit is the input.
				depositLog(weth, pool, 60),
				// A second one changes nothing.
				depositLog(weth, pool, 1),
				transferLog(tokenB, pool, payeeA, 90),
				// With an output pending it completes a swap.
				transferLog(tokenC, pool, payeeB, 30),
				depositLog(weth, pool, 20),
			},
			balances: []string{"00 80: e2 90 e3 30"},
			swapped:  []string{"0d 00 e2 60 90", "0e 00 e3 20 30"},
		},
		{
			name: "the same swap twice adds up",
			logs: []chain.Log{
				transferLog(tokenA, walletA, payeeA, 40),
				transferLog(tokenA, walletA, payeeA, 2),
				transferLog(tokenA, walletA, payeeB, 3),
			},
			balances: []string{"e1 45: e1 45"},
			swapped:  []string{"0d e1 e1 42 42", "0e e1 e1 3 3"},
		},
		{
			name: "logs that are not about the wallet or its recipients",
			logs: []chain.Log{
				{Address: tokenA},
				transferLog(tokenA, pool, otherPayee, 5),
				{Address: tokenA, Topics: [][]byte{make([]byte, 32)}},
			},
			balances: []string{},
		},
		{
			name:    "a Transfer without indexed arguments",
			logs:    []chain.Log{{Address: tokenA, Topics: [][]byte{topicTransfer}}},
			wantErr: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := newAreaEnv(t)
			env.run(diversifierSteps(a(0xfe))...)
			env.receipt(test.logs...)

			err := env.apply(step{
				log: testLog(walletA, 20, 2, 4), apply: handleWalletExecCalls,
				args: args("calls", test.calls),
			})
			if test.wantErr {
				require.ErrorIs(t, err, ErrMalformedLog)

				return
			}

			require.NoError(t, err)

			snap := env.snapshot(walletA)
			assert.Equal(t, test.balances, walletBalancesOf(snap.State.PassThroughWallet()))
			assert.Equal(t, uint64(20), snap.State.Account().GetLatestBlock())

			eventID := "osdfe-" + txHex(2) + "-4"

			if len(test.swapped) == 0 {
				assert.NotContains(t, env.eventIDs(walletA), eventID)

				return
			}

			event := env.event(walletA, eventID)
			assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_OWNER_SWAP_DIVERSIFIER_FUNDS,
				event.GetType())
			assert.Equal(t, "<none>", dataOf(event))
			assert.Empty(t, event.GetChildren())
			assert.Equal(t, test.swapped, swappedOf(event))

			// Every swapped amount has its receive event on the recipient,
			// with a copy of the amount, no transaction and no upstream event.
			for _, balance := range event.GetSwapBalances() {
				balanceID := jointID(eventID, hexAddress(balance.GetAccount()),
					hexAddress(balance.GetInputToken()), hexAddress(balance.GetOutputToken()))

				received := env.event(balance.GetAccount(), "rec-"+balanceID)
				assert.Equal(t,
					spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_OWNER_SWAPPED_DIVERSIFIER_FUNDS,
					received.GetType())
				assert.Equal(t, `{"swapDiversifierFundsBalance":"`+balanceID+`"}`, dataOf(received))
				assert.Equal(t, walletA, received.GetUpstreamAccount())
				assert.Empty(t, received.UpstreamID())

				_, hasTransaction := received.Transaction()
				assert.False(t, hasTransaction)

				assert.Equal(t, swappedOf(&spxpb.Event{
					SwapBalances: []*spxpb.SwapDiversifierBalance{balance},
				}), swappedOf(received))

				// What the recipient got from the wallet is earned and
				// withdrawn at once.
				earned := env.amount(balance.GetAccount(), kindEarnings, walletA, balance.GetOutputToken())
				assert.NotEmpty(t, earned)
				assert.Equal(t, earned,
					env.amount(balance.GetAccount(), kindWithdrawn, walletA, balance.GetOutputToken()))
			}
		})
	}

	execCalls := func(env *areaEnv) error {
		return env.apply(step{
			log: testLog(walletA, 20, 2, 4), apply: handleWalletExecCalls,
			args: args("calls", list(callArg(plain, 10))),
		})
	}

	t.Run("a swap for ETH without a swapper among the recipients", func(t *testing.T) {
		env := newAreaEnv(t)
		steps := diversifierSteps(a(0xfe))
		steps[3].args = args("split", splitA, "accounts", addresses(plain, otherPayee),
			"percentAllocations", numbers(500000, 500000), "distributorFee", big10("0"),
			"controller", zeroAddress)
		env.run(steps...)
		env.receipt(transferLog(tokenA, walletA, pool, 100), withdrawalLog(weth, pool, 60))

		require.Error(t, execCalls(env))
	})

	t.Run("a wallet that is no diversifier needs no logs", func(t *testing.T) {
		env := newAreaEnv(t)
		steps := diversifierSteps(a(0xfe))
		env.run(steps[:len(steps)-1]...)

		// No receipt prepared: the handler does not ask for one.
		require.NoError(t, execCalls(env))
		assert.Empty(t, env.snapshot(walletA).State.PassThroughWallet().GetSwapBalances())
		assert.Equal(t, uint64(20), env.snapshot(walletA).State.Account().GetLatestBlock())
		assert.Len(t, env.eventIDs(walletA), 2)
	})

	t.Run("a diversifier whose pass-through account is no split needs no logs", func(t *testing.T) {
		env := newAreaEnv(t)
		env.run(createWalletStep(ownerA, plain), step{
			log: testLog(a(0xfe), 10, 1, 9), apply: handleCreateDiversifier,
			args: args("diversifier", walletA),
		})

		require.NoError(t, execCalls(env))
		assert.Len(t, env.eventIDs(walletA), 1)
	})

	t.Run("a batch view that cannot read transaction logs", func(t *testing.T) {
		env := newAreaEnv(t)
		env.run(diversifierSteps(a(0xfe))...)

		err := applyStep(env.begin(), step{
			log: testLog(walletA, 20, 2, 4), apply: handleWalletExecCalls,
			args: args("calls", list()),
		})
		require.ErrorIs(t, err, ErrNoTransactionLogs)
	})

	t.Run("a wallet nobody created", func(t *testing.T) {
		require.ErrorIs(t, execCalls(newAreaEnv(t)), ErrNoPassThroughWallet)
	})
}
