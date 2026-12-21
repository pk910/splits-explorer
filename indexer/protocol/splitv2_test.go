package protocol

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/splitspb"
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
		direction splitspb.Direction
	}{
		{
			name:      "v2 pull",
			variant:   splitCreatedVariant{accountType: splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2},
			direction: splitspb.Direction_DIRECTION_PULL,
		},
		{
			name: "v2 push",
			variant: splitCreatedVariant{
				accountType: splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2, push: true,
			},
			direction: splitspb.Direction_DIRECTION_PUSH,
		},
		{
			name:      "v2.1 pull with salt",
			variant:   splitCreatedVariant{accountType: splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1},
			extra:     []any{"salt", salt},
			direction: splitspb.Direction_DIRECTION_PULL,
		},
		{
			name: "v2.2 push with nonce",
			variant: splitCreatedVariant{
				accountType: splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2, push: true,
			},
			extra:     []any{"nonce", big10("7")},
			direction: splitspb.Direction_DIRECTION_PUSH,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := newTestEnv(t)
			env.run(splitCreatedStep(test.variant, 100, test.extra...))

			wallet := hexAddress(v2Wallet)
			account := env.account(v2Wallet)
			assert.Equal(t, test.variant.accountType, account.Type())
			assert.Equal(t, uint64(100), account.Info().GetCreatedBlock())

			split := account.Split()
			require.NotNil(t, split)
			assert.Equal(t, v2Owner, split.GetController())
			assert.Equal(t, v2Owner, split.GetCreator(), "the mapping takes the creator from owner")
			assert.Equal(t, zeroAddress, split.GetPendingController())
			assert.Equal(t, "5", amountOf(split.GetDistributorFee()).String())
			assert.Equal(t, test.direction, split.GetDirection())
			assert.Equal(t, "100", amountOf(split.GetTotalAllocation()).String())
			assert.Equal(t, []member{
				{Address: hexAddress(v1Alice), Type: typeUser, Share: "60", Index: 0},
				{Address: hexAddress(v1Bob), Type: typeUser, Share: "40", Index: 1},
			}, env.members(v2Wallet))

			assert.Equal(t, chain.KindSplitWalletV2, env.tracked[string(v2Wallet)])
			assert.Equal(t, test.variant.accountType, env.catalog[string(v2Wallet)].GetType())
			assert.Equal(t, uint64(100), env.catalog[string(v2Wallet)].GetCreatedBlock())

			assert.Equal(t, []relation{{roleControl, wallet, 100, 0, "0"}}, env.relations(v2Owner))
			assert.Equal(t, []relation{{roleRecipient, wallet, 100, 1, "40"}}, env.relations(v1Bob))
			assert.False(t, env.exists(v2Creator))

			stored := env.storedRelations(v1Bob)[0]
			assert.Equal(t, test.variant.accountType, stored.GetContractType())
			assert.Equal(t, "100", amountOf(stored.GetShareTotal()).String())

			sse := "sse-" + txHex(1) + "-41"
			assert.Equal(t, "type=create", dataOf(env.event(v2Wallet, sse)))
			assert.Equal(t, "idx=0 ownership=60 totalAllocation=100",
				dataOf(env.event(v1Alice, "add-"+sse+"-"+hexAddress(v1Alice)+"-0")))
		})
	}
}

func TestSplitCreatedLeavesExistingAccounts(t *testing.T) {
	env := newTestEnv(t)

	// Alice exists since block 50; a creation that names her as a recipient
	// leaves her account as it is.
	txn := env.begin()
	log := testLog(testSplitMain, 50, 9, 0)
	require.NoError(t, newLogRun(txn, &log).createAccount(t.Context(), v1Alice, typeUser))
	env.commit(txn)

	env.run(splitCreatedStep(splitCreatedVariant{
		accountType: splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
	}, 100))

	got := env.account(v1Alice).Info()
	assert.Equal(t, typeUser, got.GetType())
	assert.Equal(t, uint64(50), got.GetCreatedBlock())
}

func v2Env(t *testing.T, push bool) *testEnv {
	t.Helper()

	env := newTestEnv(t)
	env.run(splitCreatedStep(splitCreatedVariant{
		accountType: splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1, push: push,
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

	assert.Equal(t, []string{dfe, sse, "sse-" + txHex(1) + "-41"}, env.eventIDs(v2Wallet))
	assert.Empty(t, env.childIDs(sse))
	assert.Equal(t, "type=update", dataOf(env.event(v2Wallet, sse)))
	assert.Zero(t, env.storedLine(env.event(v2Wallet, sse).Event).GetCount())
	assert.False(t, env.storedLine(env.event(v2Wallet, sse).Event).GetDetail(), "nothing to list")

	fee := env.event(v2Wallet, dfe)
	assert.Equal(t, activity.DistributionFeeUpdated, fee.Type)
	assert.Equal(t, "distributorFee=5", dataOf(fee))
	assert.Equal(t, v2Wallet, fee.UpstreamAccount)
	assert.Nil(t, fee.Upstream)
	assert.Equal(t, "5", amountOf(env.storedLine(fee.Event).GetNewValue()).String())
	assert.Empty(t, env.storedLine(fee.Event).GetContract(), "a contract's own line names no contract")
	assert.Len(t, env.eventIDs(v1Alice), 1)

	// Nothing about the roles changed: only the wallet was written.
	assert.Equal(t, []string{wallet}, env.writes[len(env.writes)-1].afterFinish)

	// A real update.
	env.run(walletStep(200, 2, 7, handleSplitUpdated, args(
		"_split", splitParamsArg(addresses(v1Bob, v1Carol), numbers(1, 3), 4, 0))))

	sse = "sse-" + txHex(2) + "-7"
	split := env.account(v2Wallet).Split()
	assert.Empty(t, split.GetDistributorFee())
	assert.Equal(t, "4", amountOf(split.GetTotalAllocation()).String())
	assert.Equal(t, []member{
		{Address: hexAddress(v1Carol), Type: typeUser, Share: "3", Index: 1},
		{Address: hexAddress(v1Bob), Type: typeUser, Share: "1", Index: 0},
	}, env.members(v2Wallet))

	// Bob has another position: the role he held at the old one ended and
	// one at the new position began. The owner's role is as it was.
	assert.Empty(t, env.relations(v1Alice))
	assert.Equal(t, []relation{{roleRecipient, wallet, 200, 0, "1"}}, env.relations(v1Bob))
	assert.Equal(t, []relation{{roleRecipient, wallet, 200, 1, "3"}}, env.relations(v1Carol))
	assert.Equal(t, []relation{{roleControl, wallet, 100, 0, "0"}}, env.relations(v2Owner))

	bobs := env.storedRelations(v1Bob)
	require.Len(t, bobs, 2)
	assert.True(t, bobs[0].GetEnded())
	assert.Equal(t, uint32(1), bobs[0].GetIndex())
	assert.Equal(t, "4", amountOf(bobs[1].GetShareTotal()).String())

	assert.Equal(t, []string{
		"add-" + sse + "-" + hexAddress(v1Bob) + "-0",
		"add-" + sse + "-" + hexAddress(v1Carol) + "-1",
		"rem-" + sse + "-" + hexAddress(v1Alice) + "-0",
		"rem-" + sse + "-" + hexAddress(v1Bob) + "-1",
	}, env.childIDs(sse))
	assert.Equal(t, "idx=1 ownership=3 totalAllocation=4",
		dataOf(env.event(v1Carol, "add-"+sse+"-"+hexAddress(v1Carol)+"-1")))
	assert.Equal(t, "distributorFee=0", dataOf(env.event(v2Wallet, "dfe-"+txHex(2)+"-7")))

	line := env.storedLine(env.event(v2Wallet, sse).Event)
	assert.Equal(t, uint32(2), line.GetCount())

	detail, err := env.account(v2Wallet).Detail(t.Context(), line.GetSeq())
	require.NoError(t, err)
	assert.Len(t, detail.GetSplitChange().GetAdded(), 2)
	assert.Len(t, detail.GetSplitChange().GetRemoved(), 2)
	assert.Equal(t, "4", amountOf(detail.GetSplitChange().GetTotalAllocation()).String())
}

// A change of the total alone changes the share's total on the relation of
// every recipient; the relations stay the same ones.
func TestSplitUpdatedShares(t *testing.T) {
	env := v2Env(t, false)
	wallet := hexAddress(v2Wallet)

	env.run(walletStep(200, 2, 7, handleSplitUpdated, args(
		"_split", splitParamsArg(addresses(v1Alice, v1Bob), numbers(60, 140), 200, 5))))

	assert.Equal(t, []relation{{roleRecipient, wallet, 100, 0, "60"}}, env.relations(v1Alice))
	assert.Equal(t, []relation{{roleRecipient, wallet, 100, 1, "140"}}, env.relations(v1Bob))

	for _, holder := range [][]byte{v1Alice, v1Bob} {
		stored := env.storedRelations(holder)
		require.Len(t, stored, 1)
		assert.Equal(t, "200", amountOf(stored[0].GetShareTotal()).String())
	}

	assert.Empty(t, env.childIDs("sse-"+txHex(2)+"-7"), "nobody was added or removed")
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

	assert.Equal(t, "0 0 0 0 1001", env.sums(v2Wallet, v1Token))
	assert.Equal(t, typeUser, env.typeOf(v1Dave))

	event := env.event(v2Wallet, de)
	assert.Equal(t, v2Wallet, event.UpstreamAccount)
	assert.Equal(t, "amount=1001 distributor="+hexAddress(v1Dave)+" token="+hexAddress(v1Token),
		dataOf(event))
	assert.Len(t, env.childIDs(de), 3)

	// The distributor's share is a receive event in v2: on the split's
	// line it is one of the payments and no fee.
	share := env.event(v1Dave, "rec-"+de+"-"+hexAddress(v1Dave))
	assert.Equal(t, activity.ReceiveDistribution, share.Type)
	assert.Equal(t, "amount=50 token="+hexAddress(v1Token), dataOf(share))
	assert.Equal(t, "amount=570 token="+hexAddress(v1Token),
		dataOf(env.event(v1Alice, "rec-"+de+"-"+hexAddress(v1Alice))))
	assert.Equal(t, "amount=380 token="+hexAddress(v1Token),
		dataOf(env.event(v1Bob, "rec-"+de+"-"+hexAddress(v1Bob))))

	line := env.storedLine(event.Event)
	assert.Equal(t, uint32(3), line.GetCount())
	assert.Len(t, line.GetAmounts(), 1)

	// The pull flow books nothing but the distributed total here; balances
	// and earnings follow from the warehouse's Transfer events.
	for _, user := range [][]byte{v1Alice, v1Bob, v1Dave} {
		assert.Nil(t, env.total(user, v1Token))
	}

	for _, entry := range env.members(v2Wallet) {
		assert.Empty(t, entry.Earned)
	}
}

func TestSplitDistributedPush(t *testing.T) {
	env := v2Env(t, true)

	// The distributor is a recipient as well: both events have the id
	// "rec-{de}-{alice}", and the recipient's replaces the distributor's.
	env.run(distributedStep(300, 3, v1Token, "1001", v1Alice))
	env.run(distributedStep(400, 4, v1Token, "100", zeroAddress))

	de := "de-" + txHex(3) + "-50"

	assert.Len(t, env.childIDs(de), 2)
	assert.Equal(t, "amount=570 token="+hexAddress(v1Token),
		dataOf(env.event(v1Alice, "rec-"+de+"-"+hexAddress(v1Alice))))

	// The earnings and withdrawals the mapping files under the recipient
	// entity's id are not stored.
	for _, user := range [][]byte{v1Alice, v1Bob} {
		assert.Nil(t, env.total(user, v1Token))
	}

	assert.Equal(t, "0 0 0 0 1101", env.sums(v2Wallet, v1Token))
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
	assert.Equal(t, activity.OwnershipTransferred, event.Type)
	assert.Equal(t, v2Wallet, event.UpstreamAccount)
	assert.Equal(t, "newOwner="+hexAddress(v2Owner)+" oldOwner="+hexAddress(zeroAddress), dataOf(event))
	assert.Equal(t, "type=transfer", dataOf(env.event(v2Wallet, ct)))
	assert.Equal(t, v2Owner, env.storedLine(event.Event).GetNewValue())

	// The zero address gets the "from" event, though it has no account.
	assert.Equal(t, []string{"fu-" + ct + "-" + hexAddress(zeroAddress)}, env.eventIDs(zeroAddress))
	assert.Nil(t, env.account(zeroAddress).Info())
	assert.NotNil(t, env.event(v2Owner, "tu-"+ct+"-"+hexAddress(v2Owner)))
	assert.Equal(t, []relation{{roleControl, wallet, 100, 0, "0"}}, env.relations(v2Owner))

	// A real transfer.
	env.run(walletStep(200, 2, 3, handleOwnershipTransferred,
		args("oldOwner", v2Owner, "newOwner", v1Dave)))

	assert.Equal(t, v1Dave, env.account(v2Wallet).Split().GetController())
	assert.Equal(t, v2Owner, env.account(v2Wallet).Split().GetCreator())
	assert.Empty(t, env.relations(v2Owner))
	assert.Equal(t, []relation{{roleControl, wallet, 200, 0, "0"}}, env.relations(v1Dave))
	assert.Equal(t, typeUser, env.typeOf(v1Dave))

	// Renouncing: the zero address gets an account (createAndUpdateAccount)
	// but no "to" event and no relation.
	env.run(walletStep(300, 3, 3, handleOwnershipTransferred,
		args("oldOwner", v1Dave, "newOwner", zeroAddress)))

	assert.Equal(t, zeroAddress, env.account(v2Wallet).Split().GetController())
	assert.Equal(t, typeUser, env.typeOf(zeroAddress))
	assert.Empty(t, env.relations(v1Dave))
	assert.Empty(t, env.relations(zeroAddress))
	assert.Len(t, env.eventIDs(zeroAddress), 1)
}

func TestSetPaused(t *testing.T) {
	env := v2Env(t, false)
	wallet := hexAddress(v2Wallet)

	env.run(walletStep(200, 2, 3, handleSetPaused, args("paused", true)))

	event := env.event(v2Wallet, "dpe-"+txHex(2)+"-3")
	assert.Equal(t, activity.DistributionPaused, event.Type)
	assert.Equal(t, "paused=true", dataOf(event))
	assert.Empty(t, event.UpstreamAccount)
	assert.True(t, env.storedLine(event.Event).GetFlag())
	assert.True(t, env.account(v2Wallet).Split().GetPaused())
	// Pausing changes no role: only the wallet is written.
	assert.Equal(t, []relation{{roleControl, wallet, 100, 0, "0"}}, env.relations(v2Owner))
	assert.Equal(t, []string{wallet}, env.writes[len(env.writes)-1].afterFinish)

	env.run(walletStep(300, 3, 3, handleSetPaused, args("paused", false)))

	assert.Equal(t, "paused=false", dataOf(env.event(v2Wallet, "dpe-"+txHex(3)+"-3")))
	assert.False(t, env.account(v2Wallet).Split().GetPaused())
}

func TestExecCalls(t *testing.T) {
	env := v2Env(t, false)

	env.run(walletStep(200, 2, 3, handleExecCalls, args("calls", []any{
		[]any{v1Token, big10("0"), []byte{0xf2, 0xfd, 0xe3, 0x8b}},
		[]any{v1Dave, big10("1000000000000000000"), []byte{}},
	})))

	event := env.event(v2Wallet, "wece-"+txHex(2)+"-3")
	assert.Equal(t, activity.WalletExecCall, event.Type)
	assert.Empty(t, event.Data)
	assert.Equal(t, v2Wallet, event.UpstreamAccount)

	require.Len(t, event.Calls, 2)
	assert.Equal(t, v1Token, event.Calls[0].To)
	assert.Equal(t, []byte{0xf2, 0xfd, 0xe3, 0x8b}, event.Calls[0].Data)
	assert.Empty(t, event.Calls[0].Value)
	assert.Equal(t, "1000000000000000000", amountOf(event.Calls[1].Value).String())

	// The line counts the calls; the detail holds them in their order.
	line := env.storedLine(event.Event)
	assert.Equal(t, uint32(2), line.GetCount())

	detail, err := env.account(v2Wallet).Detail(t.Context(), line.GetSeq())
	require.NoError(t, err)
	require.Len(t, detail.GetCalls().GetCalls(), 2)
	assert.Equal(t, v1Token, detail.GetCalls().GetCalls()[0].GetTo())
	assert.Equal(t, v1Dave, detail.GetCalls().GetCalls()[1].GetTo())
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
