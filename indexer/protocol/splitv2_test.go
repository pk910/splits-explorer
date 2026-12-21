package protocol

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

var (
	v2Factory = a(0xf2)
	v2Wallet  = a(0x52)
	v2Owner   = a(0x01)
	v2Creator = a(0x02)
)

func splitParamsArg(recipients []any, allocations []any, total, incentive int64) []any {
	return []any{recipients, allocations, big10("0").SetInt64(total), big10("0").SetInt64(incentive)}
}

func splitCreatedStep(variant splitCreatedVariant, block uint64, extra ...any) step {
	pairs := make([]any, 0, 8+len(extra))
	pairs = append(pairs,
		"split", v2Wallet,
		"splitParams", splitParamsArg(addresses(v1Alice, v1Bob), numbers(60, 40), 100, 5),
		"owner", v2Owner,
		"creator", v2Creator,
	)
	pairs = append(pairs, extra...)

	return step{
		log:   testLog(v2Factory, block, 1, 41),
		apply: handleSplitCreated(variant),
		args:  args(pairs...),
	}
}

func walletStep(block uint64, tx byte, logIndex uint64, apply applyFunc, a abi.Args) step {
	return step{log: testLog(v2Wallet, block, tx, logIndex), apply: apply, args: a}
}

func TestSplitCreatedVariants(t *testing.T) {
	salt := bytes.Repeat([]byte{0xab}, 32)

	tests := []struct {
		name      string
		variant   splitCreatedVariant
		extra     []any
		direction spxpb.DistributeDirection
		salt      []byte
	}{
		{
			name:      "v2 pull",
			variant:   splitCreatedVariant{accountType: spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2},
			direction: spxpb.DistributeDirection_DISTRIBUTE_DIRECTION_PULL,
		},
		{
			name: "v2 push",
			variant: splitCreatedVariant{
				accountType: spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2, push: true,
			},
			direction: spxpb.DistributeDirection_DISTRIBUTE_DIRECTION_PUSH,
		},
		{
			name: "v2.1 pull with salt",
			variant: splitCreatedVariant{
				accountType: spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1, salted: true,
			},
			extra:     []any{"salt", salt},
			direction: spxpb.DistributeDirection_DISTRIBUTE_DIRECTION_PULL,
			salt:      salt,
		},
		{
			name: "v2.2 push with nonce",
			variant: splitCreatedVariant{
				accountType: spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2, push: true,
			},
			extra:     []any{"nonce", big10("7")},
			direction: spxpb.DistributeDirection_DISTRIBUTE_DIRECTION_PUSH,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := newTestEnv(t)
			env.run(splitCreatedStep(test.variant, 100, test.extra...))

			wallet := hexAddress(v2Wallet)
			state := env.snapshot(v2Wallet).State
			assert.Equal(t, test.variant.accountType, state.Type())

			split := state.Split()
			require.NotNil(t, split)
			assert.Equal(t, v2Owner, split.GetController())
			assert.Equal(t, v2Owner, split.GetCreator(), "the mapping takes the creator from owner")
			assert.Equal(t, zeroAddress, split.GetPendingController())
			assert.Equal(t, "5", amountOf(split.GetDistributorFee()).String())
			assert.Equal(t, test.direction, split.GetDirection())
			assert.Equal(t, test.salt, split.GetSalt())
			assert.Equal(t, test.salt != nil, split.Salt != nil)
			assert.Empty(t, split.GetTotalAllocation())
			require.Len(t, split.GetRecipients(), 2)

			assert.Equal(t, chain.KindSplitWalletV2, env.tracked[string(v2Wallet)])
			assert.Equal(t, test.variant.accountType, env.registry[string(v2Wallet)].GetType())
			assert.Equal(t, uint64(100), env.registry[string(v2Wallet)].GetCreatedBlock())

			assert.Equal(t, []relation{{roleControl, wallet, 100, 0, "0"}}, env.relations(v2Owner))
			assert.Equal(t, []relation{{roleRecipient, wallet, 100, 1, "40"}}, env.relations(v1Bob))
			assert.False(t, env.exists(v2Creator))

			sse := "sse-" + txHex(1) + "-41"
			assert.Equal(t, `{"type":"create"}`, dataOf(env.event(v2Wallet, sse)))
			assert.Equal(t, `{"ownership":"60","totalAllocation":"100","idx":"0"}`,
				dataOf(env.event(v1Alice, "add-"+sse+"-"+hexAddress(v1Alice)+"-0")))
		})
	}
}

func TestSplitCreatedTouchesExistingAccounts(t *testing.T) {
	env := newTestEnv(t)

	// Alice exists since block 50; a v2 creation moves her account forward
	// (createAndUpdateAccount), unlike a v1 creation (createAccount).
	txn := env.begin()
	log := testLog(testSplitMain, 50, 9, 0)
	require.NoError(t, newLogRun(txn, &log).createAccount(t.Context(), v1Alice, typeUser))
	env.commit(txn)

	env.run(splitCreatedStep(splitCreatedVariant{
		accountType: spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
	}, 100))

	got := env.snapshot(v1Alice).State.Account()
	assert.Equal(t, uint64(50), got.GetCreatedBlock())
	assert.Equal(t, uint64(100), got.GetLatestBlock())
}

func v2Env(t *testing.T, push bool) *testEnv {
	t.Helper()

	env := newTestEnv(t)
	env.run(splitCreatedStep(splitCreatedVariant{
		accountType: spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1, push: push,
	}, 100))

	return env
}

func TestSplitUpdated(t *testing.T) {
	env := v2Env(t, false)
	wallet := hexAddress(v2Wallet)

	// Same recipients and fee: no recipient events and no change of the
	// split, but the fee event is written all the same.
	env.run(walletStep(100, 1, 39, handleSplitUpdated, args(
		"_split", splitParamsArg(addresses(v1Alice, v1Bob), numbers(60, 40), 100, 5))))

	sse := "sse-" + txHex(1) + "-39"
	dfe := "dfe-" + txHex(1) + "-39"

	assert.Equal(t, []string{"sse-" + txHex(1) + "-41", dfe, sse}, env.eventIDs(v2Wallet))
	assert.Empty(t, env.event(v2Wallet, sse).GetChildren())
	assert.Equal(t, `{"type":"update"}`, dataOf(env.event(v2Wallet, sse)))

	fee := env.event(v2Wallet, dfe)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTION_FEE_UPDATED, fee.GetType())
	assert.Equal(t, `{"distributorFee":"5"}`, dataOf(fee))
	assert.Equal(t, v2Wallet, fee.GetUpstreamAccount())
	assert.Nil(t, fee.GetUpstreamEvent())
	assert.Len(t, env.eventIDs(v1Alice), 1)

	// A real update.
	env.run(walletStep(200, 2, 7, handleSplitUpdated, args(
		"_split", splitParamsArg(addresses(v1Bob, v1Carol), numbers(1, 3), 4, 0))))

	sse = "sse-" + txHex(2) + "-7"
	split := env.snapshot(v2Wallet).State.Split()
	assert.Empty(t, split.GetDistributorFee())
	require.Len(t, split.GetRecipients(), 2)
	assert.Equal(t, uint64(200), env.snapshot(v2Wallet).State.Account().GetLatestBlock())

	assert.Empty(t, env.relations(v1Alice))
	assert.Equal(t, []relation{{roleRecipient, wallet, 200, 0, "1"}}, env.relations(v1Bob))
	assert.Equal(t, []relation{{roleRecipient, wallet, 200, 1, "3"}}, env.relations(v1Carol))
	assert.Equal(t, []relation{{roleControl, wallet, 200, 0, "0"}}, env.relations(v2Owner))

	children := make([]string, 0, 4)
	for _, child := range env.event(v2Wallet, sse).GetChildren() {
		children = append(children, child.ID())
	}

	assert.Equal(t, []string{
		"add-" + sse + "-" + hexAddress(v1Bob) + "-0",
		"add-" + sse + "-" + hexAddress(v1Carol) + "-1",
		"rem-" + sse + "-" + hexAddress(v1Alice) + "-0",
		"rem-" + sse + "-" + hexAddress(v1Bob) + "-1",
	}, children)
	assert.Equal(t, `{"ownership":"3","totalAllocation":"4","idx":"1"}`,
		dataOf(env.event(v1Carol, "add-"+sse+"-"+hexAddress(v1Carol)+"-1")))
	assert.Equal(t, `{"distributorFee":"0"}`, dataOf(env.event(v2Wallet, "dfe-"+txHex(2)+"-7")))
}

func distributedStep(block uint64, tx byte, token []byte, amount string, distributor []byte) step {
	return walletStep(block, tx, 50, handleSplitDistributed, args(
		"token", token, "distributor", distributor, "amount", big10(amount)))
}

func TestSplitDistributedPull(t *testing.T) {
	env := v2Env(t, false)

	txn := env.begin()
	require.NoError(t, applyStep(txn, distributedStep(300, 3, v1Token, "1001", v1Dave)))
	assert.Equal(t, []string{hexAddress(v1Token)}, txn.tokenReads)
	env.commit(txn)

	// Incentive 5 of a total allocation of 100: 1001*5/100 = 50; rest 951;
	// 951*60/100 = 570, 951*40/100 = 380.
	de := "de-" + txHex(3) + "-50"

	assert.Equal(t, "1001", env.amount(v2Wallet, kindDistributed, nil, v1Token))
	assert.Equal(t, uint64(300), env.snapshot(v2Wallet).State.Account().GetLatestBlock())
	assert.Equal(t, typeUser, env.snapshot(v1Dave).State.Type())

	event := env.event(v2Wallet, de)
	assert.Equal(t, v2Wallet, event.GetUpstreamAccount())
	assert.Equal(t, `{"token":"`+hexAddress(v1Token)+`","amount":"1001","distributor":"`+
		hexAddress(v1Dave)+`"}`, dataOf(event))
	require.Len(t, event.GetChildren(), 3)

	// The distributor's share is a receive event in v2.
	share := env.event(v1Dave, "rec-"+de+"-"+hexAddress(v1Dave))
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_DISTRIBUTION, share.GetType())
	assert.Equal(t, `{"token":"`+hexAddress(v1Token)+`","amount":"50"}`, dataOf(share))
	assert.Equal(t, `{"token":"`+hexAddress(v1Token)+`","amount":"570"}`,
		dataOf(env.event(v1Alice, "rec-"+de+"-"+hexAddress(v1Alice))))
	assert.Equal(t, `{"token":"`+hexAddress(v1Token)+`","amount":"380"}`,
		dataOf(env.event(v1Bob, "rec-"+de+"-"+hexAddress(v1Bob))))

	// The pull flow books nothing but the distributed total here; balances
	// and earnings follow from the warehouse's Transfer events.
	for _, user := range [][]byte{v1Alice, v1Bob, v1Dave} {
		assert.Empty(t, env.snapshot(user).State.Amounts())
	}
}

func TestSplitDistributedPush(t *testing.T) {
	env := v2Env(t, true)

	// The distributor is a recipient as well: both events have the id
	// "rec-{de}-{alice}", and the recipient's replaces the distributor's.
	env.run(distributedStep(300, 3, v1Token, "1001", v1Alice))
	env.run(distributedStep(400, 4, v1Token, "100", zeroAddress))

	de := "de-" + txHex(3) + "-50"

	require.Len(t, env.event(v2Wallet, de).GetChildren(), 2)
	assert.Equal(t, `{"token":"`+hexAddress(v1Token)+`","amount":"570"}`,
		dataOf(env.event(v1Alice, "rec-"+de+"-"+hexAddress(v1Alice))))

	// The earnings and withdrawals the mapping files under the recipient
	// entity's id are not stored.
	for _, user := range [][]byte{v1Alice, v1Bob} {
		assert.Empty(t, env.snapshot(user).State.Amounts())
	}

	assert.Equal(t, "1101", env.amount(v2Wallet, kindDistributed, nil, v1Token))
	assert.False(t, env.exists(zeroAddress))
}

func TestOwnershipTransferred(t *testing.T) {
	env := v2Env(t, false)
	wallet := hexAddress(v2Wallet)

	// The log the wallet emits when it is set up, handled after its
	// creation: from the zero address to the owner it already has.
	env.run(walletStep(100, 1, 40, handleOwnershipTransferred,
		args("oldOwner", zeroAddress, "newOwner", v2Owner)))

	ote := "ote-" + txHex(1) + "-40"
	ct := "ct-" + txHex(1) + "-40"

	event := env.event(v2Wallet, ote)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_OWNERSHIP_TRANSFERRED, event.GetType())
	assert.Equal(t, v2Wallet, event.GetUpstreamAccount())
	assert.Equal(t, `{"oldOwner":"`+hexAddress(zeroAddress)+`","newOwner":"`+
		hexAddress(v2Owner)+`"}`, dataOf(event))
	assert.Equal(t, `{"type":"transfer"}`, dataOf(env.event(v2Wallet, ct)))

	// The zero address gets the "from" event, though it has no account.
	assert.Equal(t, []string{"fu-" + ct + "-" + hexAddress(zeroAddress)}, env.eventIDs(zeroAddress))
	assert.Nil(t, env.snapshot(zeroAddress).State.Account())
	assert.NotNil(t, env.event(v2Owner, "tu-"+ct+"-"+hexAddress(v2Owner)))
	assert.Equal(t, []relation{{roleControl, wallet, 100, 0, "0"}}, env.relations(v2Owner))

	// A real transfer.
	env.run(walletStep(200, 2, 3, handleOwnershipTransferred,
		args("oldOwner", v2Owner, "newOwner", v1Dave)))

	assert.Equal(t, v1Dave, env.snapshot(v2Wallet).State.Split().GetController())
	assert.Equal(t, v2Owner, env.snapshot(v2Wallet).State.Split().GetCreator())
	assert.Empty(t, env.relations(v2Owner))
	assert.Equal(t, []relation{{roleControl, wallet, 200, 0, "0"}}, env.relations(v1Dave))
	assert.Equal(t, typeUser, env.snapshot(v1Dave).State.Type())

	// Renouncing: the zero address gets an account (createAndUpdateAccount)
	// but no "to" event and no relation.
	env.run(walletStep(300, 3, 3, handleOwnershipTransferred,
		args("oldOwner", v1Dave, "newOwner", zeroAddress)))

	assert.Equal(t, zeroAddress, env.snapshot(v2Wallet).State.Split().GetController())
	assert.Equal(t, typeUser, env.snapshot(zeroAddress).State.Type())
	assert.Empty(t, env.relations(v1Dave))
	assert.Empty(t, env.relations(zeroAddress))
	assert.Len(t, env.eventIDs(zeroAddress), 1)
}

func TestSetPaused(t *testing.T) {
	env := v2Env(t, false)
	wallet := hexAddress(v2Wallet)

	env.run(walletStep(200, 2, 3, handleSetPaused, args("paused", true)))

	event := env.event(v2Wallet, "dpe-"+txHex(2)+"-3")
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTION_PAUSED, event.GetType())
	assert.Equal(t, `{"paused":"true"}`, dataOf(event))
	assert.Empty(t, event.GetUpstreamAccount())
	assert.True(t, env.snapshot(v2Wallet).State.Split().GetPaused())
	assert.Equal(t, []relation{{roleControl, wallet, 200, 0, "0"}}, env.relations(v2Owner))

	env.run(walletStep(300, 3, 3, handleSetPaused, args("paused", false)))

	assert.Equal(t, `{"paused":"false"}`, dataOf(env.event(v2Wallet, "dpe-"+txHex(3)+"-3")))
	assert.False(t, env.snapshot(v2Wallet).State.Split().GetPaused())
	// The account is not touched by pausing.
	assert.Equal(t, uint64(100), env.snapshot(v2Wallet).State.Account().GetLatestBlock())
}

func TestExecCalls(t *testing.T) {
	env := v2Env(t, false)

	env.run(walletStep(200, 2, 3, handleExecCalls, args("calls", []any{
		[]any{v1Token, big10("0"), []byte{0xf2, 0xfd, 0xe3, 0x8b}},
		[]any{v1Dave, big10("1000000000000000000"), []byte{}},
	})))

	event := env.event(v2Wallet, "wece-"+txHex(2)+"-3")
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WALLET_EXEC_CALL, event.GetType())
	assert.Equal(t, "<none>", dataOf(event))
	assert.Equal(t, v2Wallet, event.GetUpstreamAccount())

	require.Len(t, event.GetCalls(), 2)
	assert.Equal(t, uint32(0), event.GetCalls()[0].GetIdx())
	assert.Equal(t, v1Token, event.GetCalls()[0].GetTo())
	assert.Equal(t, []byte{0xf2, 0xfd, 0xe3, 0x8b}, event.GetCalls()[0].GetData())
	assert.Empty(t, event.GetCalls()[0].GetValue())
	assert.Equal(t, uint32(1), event.GetCalls()[1].GetIdx())
	assert.Equal(t, "1000000000000000000", amountOf(event.GetCalls()[1].GetValue()).String())
	assert.Empty(t, event.GetCalls()[1].GetRawId())
}

func TestWalletEventsNeedTheSplit(t *testing.T) {
	steps := map[string]step{
		"SplitUpdated": walletStep(100, 1, 1, handleSplitUpdated, args(
			"_split", splitParamsArg(addresses(), numbers(), 0, 0))),
		"SplitDistributed": distributedStep(100, 1, v1Token, "1", zeroAddress),
		"OwnershipTransferred": walletStep(100, 1, 1, handleOwnershipTransferred,
			args("oldOwner", zeroAddress, "newOwner", v2Owner)),
		"SetPaused": walletStep(100, 1, 1, handleSetPaused, args("paused", true)),
	}

	for name, s := range steps {
		t.Run(name, func(t *testing.T) {
			env := newTestEnv(t)
			require.ErrorIs(t, applyStep(env.begin(), s), ErrNoSplit)
		})
	}
}

func TestBadArguments(t *testing.T) {
	env := newTestEnv(t)

	bad := []step{
		{log: testLog(testSplitMain, 1, 1, 1), apply: handleCreateSplit, args: args("split", "x")},
		{log: testLog(testSplitMain, 1, 1, 1), apply: handleCreateSplit, args: args(
			"split", v1Split, "accounts", addresses(v1Alice), "percentAllocations", numbers(),
			"distributorFee", big10("0"), "controller", zeroAddress)},
		{log: testLog(v2Factory, 1, 1, 1), apply: handleSplitCreated(splitCreatedVariant{}),
			args: args("split", v2Wallet, "owner", v2Owner, "splitParams", []any{1, 2})},
		{log: testLog(v2Wallet, 1, 1, 1), apply: handleExecCalls, args: args("calls", []any{1})},
		{log: testLog(testWarehouse, 1, 1, 1), apply: handleWarehouseTransfer, args: args(
			"caller", v1Alice, "sender", v1Alice, "receiver", v1Bob,
			"id", big10("1461501637330902918203684832716283019655932542976"),
			"amount", big10("1"))},
	}

	for _, s := range bad {
		require.Error(t, applyStep(env.begin(), s))
	}
}
