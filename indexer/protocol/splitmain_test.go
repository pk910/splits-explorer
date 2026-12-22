package protocol

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

const (
	roleRecipient = splitspb.Role_ROLE_RECIPIENT
	roleControl   = splitspb.Role_ROLE_CONTROLLER
	rolePending   = splitspb.Role_ROLE_PENDING_CONTROLLER
)

// Test addresses of the v1 scenario.
var (
	v1Split      = a(0x51)
	v1Controller = a(0xc1)
	v1Alice      = a(0xa1)
	v1Bob        = a(0xb1)
	v1Carol      = a(0xca)
	v1Dave       = a(0xda)
	v1Token      = a(0xee)
)

// createSplitStep creates the scenario's split in block 100, transaction 1,
// log 5.
func createSplitStep() step {
	return step{
		log:   testLog(testSplitMain, 100, 1, 5),
		apply: handleCreateSplit,
		args: args(
			"split", v1Split,
			"accounts", addresses(v1Alice, v1Bob, v1Carol),
			"percentAllocations", numbers(500000, 300000, 200000),
			"distributorFee", big10("10000"),
			"controller", v1Controller,
		),
	}
}

func TestCreateSplit(t *testing.T) {
	env := newTestEnv(t)
	env.run(createSplitStep())

	split := hexAddress(v1Split)
	sse := "sse-" + txHex(1) + "-5"

	account := env.account(v1Split)
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, account.Type())
	assert.Equal(t, uint64(100), account.Info().GetCreatedBlock())
	assert.Equal(t, splitspb.ParentKind_PARENT_KIND_UNSPECIFIED, account.Info().GetParent())

	got := account.Split()
	require.NotNil(t, got)
	assert.Equal(t, v1Controller, got.GetController())
	assert.Equal(t, zeroAddress, got.GetPendingController())
	assert.Equal(t, zeroAddress, got.GetCreator())
	assert.Equal(t, "10000", amountOf(got.GetDistributorFee()).String())
	assert.Equal(t, splitspb.Direction_DIRECTION_PULL, got.GetDirection())
	assert.False(t, got.GetPaused())
	assert.False(t, got.GetRecipientsUnknown())
	assert.Empty(t, got.GetLiquidSplit())
	assert.Equal(t, "1000000", amountOf(got.GetTotalAllocation()).String(), "the sum of the shares")

	// The recipients are the members, the largest share first.
	assert.Equal(t, []member{
		{Address: hexAddress(v1Alice), Type: typeUser, Share: "500000", Index: 0},
		{Address: hexAddress(v1Bob), Type: typeUser, Share: "300000", Index: 1},
		{Address: hexAddress(v1Carol), Type: typeUser, Share: "200000", Index: 2},
	}, env.members(v1Split))
	assert.Equal(t, uint32(3), account.MemberCount())

	// The roles the split gives.
	assert.Equal(t, []relation{{roleControl, split, 100, 0, "0"}}, env.relations(v1Controller))
	assert.Equal(t, []relation{{roleRecipient, split, 100, 0, "500000"}}, env.relations(v1Alice))
	assert.Equal(t, []relation{{roleRecipient, split, 100, 2, "200000"}}, env.relations(v1Carol))

	stored := env.storedRelations(v1Alice)[0]
	assert.Equal(t, "1000000", amountOf(stored.GetShareTotal()).String())
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, stored.GetContractType())

	// Accounts.
	for _, user := range [][]byte{v1Controller, v1Alice, v1Bob, v1Carol} {
		assert.Equal(t, typeUser, env.typeOf(user))
	}

	// The set-split event and its recipient events.
	assert.Equal(t, []string{sse}, env.eventIDs(v1Split))

	event := env.event(v1Split, sse)
	assert.Equal(t, activity.SetSplit, event.Type)
	assert.Equal(t, "type=create", dataOf(event))
	assert.Equal(t, uint64(100), event.Block)
	assert.Equal(t, uint64(1_700_000_100), event.Timestamp)
	assert.Equal(t, uint32(5), event.LogIndex)
	assert.Empty(t, event.UpstreamAccount)
	assert.Equal(t, txHex(1), hexAddress(event.TxHash))

	assert.Equal(t, []string{
		"add-" + sse + "-" + hexAddress(v1Alice) + "-0",
		"add-" + sse + "-" + hexAddress(v1Bob) + "-1",
		"add-" + sse + "-" + hexAddress(v1Carol) + "-2",
	}, env.childIDs(sse))
	require.Len(t, event.Children, 3)
	assert.Equal(t, v1Alice, event.Children[0].Account)

	// The split's line counts the members; the detail lists them.
	line := env.storedLine(event.Event)
	assert.Equal(t, splitspb.Variant_VARIANT_CREATED, line.GetVariant())
	assert.Equal(t, uint32(3), line.GetCount())
	assert.True(t, line.GetDetail())

	added := env.event(v1Bob, "add-"+sse+"-"+hexAddress(v1Bob)+"-1")
	assert.Equal(t, activity.RecipientAdded, added.Type)
	assert.Equal(t, "idx=1 ownership=300000 totalAllocation=1000000", dataOf(added))
	assert.Equal(t, v1Split, added.UpstreamAccount)
	assert.Equal(t, sse, added.upstreamID)
	assert.Same(t, event.Event, added.Upstream)

	bobs := env.storedLine(added.Event)
	assert.Equal(t, v1Split, bobs.GetContract())
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, bobs.GetContractType())
	assert.Equal(t, uint32(1), bobs.GetIndex())

	// A v1 split is not followed, but it is in the catalog.
	assert.Empty(t, env.tracked)
	require.Len(t, env.catalog, 1)
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, env.catalog[string(v1Split)].GetType())
	assert.Equal(t, uint64(100), env.catalog[string(v1Split)].GetCreatedBlock())
}

func TestUpdateSplit(t *testing.T) {
	env := newTestEnv(t)
	env.run(createSplitStep())
	env.run(step{
		log:   testLog(testSplitMain, 200, 2, 9),
		apply: handleUpdateSplit,
		args: args(
			"split", v1Split,
			// Alice keeps place and share, Bob's share changes, Carol goes,
			// Dave takes her place.
			"accounts", addresses(v1Alice, v1Bob, v1Dave),
			"percentAllocations", numbers(500000, 400000, 100000),
			"distributorFee", big10("0"),
		),
	})

	split := hexAddress(v1Split)
	sse := "sse-" + txHex(2) + "-9"

	account := env.account(v1Split)
	assert.Empty(t, account.Split().GetDistributorFee())
	assert.Equal(t, []member{
		{Address: hexAddress(v1Alice), Type: typeUser, Share: "500000", Index: 0},
		{Address: hexAddress(v1Bob), Type: typeUser, Share: "400000", Index: 1},
		{Address: hexAddress(v1Dave), Type: typeUser, Share: "100000", Index: 2},
	}, env.members(v1Split), "Carol earned nothing and is gone")

	// A role keeps the block it began in: the controller's and Alice's
	// did not change, Bob's has another share, Carol's ended, Dave's began.
	assert.Equal(t, []relation{{roleControl, split, 100, 0, "0"}}, env.relations(v1Controller))
	assert.Equal(t, []relation{{roleRecipient, split, 100, 0, "500000"}}, env.relations(v1Alice))
	assert.Equal(t, []relation{{roleRecipient, split, 100, 1, "400000"}}, env.relations(v1Bob))
	assert.Empty(t, env.relations(v1Carol))
	assert.Equal(t, []relation{{roleRecipient, split, 200, 2, "100000"}}, env.relations(v1Dave))

	carols := env.storedRelations(v1Carol)
	require.Len(t, carols, 1, "the role that ended stays in the list")
	assert.True(t, carols[0].GetEnded())
	assert.Equal(t, uint64(100), carols[0].GetSinceBlock())

	// Bob's id did not change: no event for him.
	assert.Len(t, env.eventIDs(v1Alice), 1)
	assert.Len(t, env.eventIDs(v1Bob), 1)

	removed := env.event(v1Carol, "rem-"+sse+"-"+hexAddress(v1Carol)+"-2")
	assert.Equal(t, activity.RecipientRemoved, removed.Type)
	assert.Equal(t, "idx=2", dataOf(removed))
	assert.Equal(t, v1Split, removed.UpstreamAccount)
	assert.Equal(t, sse, removed.upstreamID)

	added := env.event(v1Dave, "add-"+sse+"-"+hexAddress(v1Dave)+"-2")
	assert.Equal(t, "idx=2 ownership=100000 totalAllocation=1000000", dataOf(added))

	update := env.event(v1Split, sse)
	assert.Equal(t, "type=update", dataOf(update))
	assert.Equal(t, []string{added.id, removed.id}, env.childIDs(sse))

	// The detail of the split's line: who was added, who removed.
	line := env.storedLine(update.Event)
	assert.Equal(t, uint32(1), line.GetCount())

	detail, err := account.Detail(t.Context(), line.GetSeq())
	require.NoError(t, err)

	change := detail.GetSplitChange()
	require.Len(t, change.GetAdded(), 1)
	assert.Equal(t, v1Dave, change.GetAdded()[0].GetAddress())
	require.Len(t, change.GetRemoved(), 1)
	assert.Equal(t, v1Carol, change.GetRemoved()[0].GetAddress())
}

func TestUpdateSplitMissing(t *testing.T) {
	env := newTestEnv(t)
	txn := env.begin()

	err := applyStep(txn, step{
		log:   testLog(testSplitMain, 200, 2, 9),
		apply: handleUpdateSplit,
		args: args("split", v1Split, "accounts", addresses(), "percentAllocations", numbers(),
			"distributorFee", big10("0")),
	})
	require.ErrorIs(t, err, ErrNoSplit)
}

func distributeStep(block uint64, tx byte, token []byte, amount string, distributor []byte) step {
	if token == nil {
		return step{
			log:   testLog(testSplitMain, block, tx, 3),
			apply: handleDistributeETH,
			args: args("split", v1Split, "amount", big10(amount),
				"distributorAddress", distributor),
		}
	}

	return step{
		log:   testLog(testSplitMain, block, tx, 3),
		apply: handleDistributeERC20,
		args: args("split", v1Split, "token", token, "amount", big10(amount),
			"distributorAddress", distributor),
	}
}

func TestDistribute(t *testing.T) {
	env := newTestEnv(t)
	env.run(createSplitStep())

	txn := env.begin()
	require.NoError(t, applyStep(txn, distributeStep(300, 3, v1Token, "1000003", v1Dave)))
	assert.Equal(t, []string{hexAddress(v1Token)}, txn.tokenReads)
	env.commit(txn)

	// fee 1 %: 10000 (truncated), rest 990003; shares truncated per recipient.
	de := "de-" + txHex(3) + "-3"

	// The split: 1 stays inside SplitMain, the rest is withdrawn and
	// distributed.
	assert.Equal(t, &total{
		Earned: "0", Withdrawn: "1000003", SplitMain: "1", Warehouse: "0", Distributed: "1000003",
		Changed: 300,
	}, env.total(v1Split, v1Token))

	// The distributor's incentive is a balance and no earning.
	assert.Equal(t, "0 0 10000 0 0", env.sums(v1Dave, v1Token))
	assert.Equal(t, "", env.earnedFrom(v1Split, v1Dave, v1Token))
	assert.Equal(t, typeUser, env.typeOf(v1Dave))

	// A recipient's share is a balance and an earning, on its own total
	// and in the split's member list.
	assert.Equal(t, "495001 0 495001 0 0", env.sums(v1Alice, v1Token))
	assert.Equal(t, "297000 0 297000 0 0", env.sums(v1Bob, v1Token))
	assert.Equal(t, "198000 0 198000 0 0", env.sums(v1Carol, v1Token))
	assert.Equal(t, "495001", env.earnedFrom(v1Split, v1Alice, v1Token))
	assert.Equal(t, "198000", env.earnedFrom(v1Split, v1Carol, v1Token))

	// SplitMain gets a user account.
	assert.Equal(t, typeUser, env.typeOf(testSplitMain))
	assert.Equal(t, uint64(300), env.account(testSplitMain).Info().GetCreatedBlock())

	event := env.event(v1Split, de)
	assert.Equal(t, activity.Distribution, event.Type)
	assert.Equal(t, v1Split, event.UpstreamAccount)
	assert.Equal(t, "amount=1000003 distributor="+hexAddress(v1Dave)+" token="+hexAddress(v1Token),
		dataOf(event))

	assert.Equal(t, []string{
		"d-" + de + "-" + hexAddress(v1Dave),
		"rec-" + de + "-" + hexAddress(v1Alice),
		"rec-" + de + "-" + hexAddress(v1Bob),
		"rec-" + de + "-" + hexAddress(v1Carol),
	}, env.childIDs(de))

	// The split's line: amount and the distributor's fee, the recipients
	// in the detail.
	line := env.storedLine(event.Event)
	assert.Equal(t, v1Dave, line.GetParty())
	assert.Equal(t, typeUser, line.GetPartyType())
	assert.Equal(t, uint32(3), line.GetCount())
	require.Len(t, line.GetAmounts(), 2)
	assert.Equal(t, "1000003", amountOf(line.GetAmounts()[0].GetAmount()).String())
	assert.Equal(t, "10000", amountOf(line.GetAmounts()[1].GetAmount()).String())

	detail, err := env.account(v1Split).Detail(t.Context(), line.GetSeq())
	require.NoError(t, err)
	require.Len(t, detail.GetDistribution().GetPayments(), 3)
	assert.Equal(t, v1Alice, detail.GetDistribution().GetPayments()[0].GetRecipient())
	assert.Equal(t, "495001", amountOf(detail.GetDistribution().GetPayments()[0].GetAmount()).String())

	fee := env.event(v1Dave, "d-"+de+"-"+hexAddress(v1Dave))
	assert.Equal(t, activity.DistributeDistribution, fee.Type)
	assert.Equal(t, "amount=10000 token="+hexAddress(v1Token), dataOf(fee))
	assert.Equal(t, de, fee.upstreamID)

	received := env.event(v1Alice, "rec-"+de+"-"+hexAddress(v1Alice))
	assert.Equal(t, activity.ReceiveDistribution, received.Type)
	assert.Equal(t, "amount=495001 token="+hexAddress(v1Token), dataOf(received))
	assert.Equal(t, v1Split, received.UpstreamAccount)
	assert.Equal(t, v1Split, env.storedLine(received.Event).GetContract())

	// A second distribution, of ETH, by an unknown sender: the fee is taken
	// but credited to nobody.
	env.run(distributeStep(400, 4, nil, "2000000", zeroAddress))

	assert.Equal(t, "0 2000000 1 0 2000000", env.sums(v1Split, zeroAddress))
	assert.Equal(t, "990000", env.earnedFrom(v1Split, v1Alice, zeroAddress))
	assert.False(t, env.exists(zeroAddress))
	assert.Len(t, env.childIDs("de-"+txHex(4)+"-3"), 3)
	// SplitMain's account is written once.
	assert.Equal(t, uint64(300), env.account(testSplitMain).Info().GetCreatedBlock())
	assert.NotContains(t, env.writes[len(env.writes)-1].afterFinish, hexAddress(testSplitMain))
}

func TestDistributeLiquidSplit(t *testing.T) {
	env := newTestEnv(t)

	// The controller is a liquid split that names the split as the one
	// behind it: the split's events go to it.
	txn := env.begin()
	liquid, err := txn.Account(t.Context(), v1Controller)
	require.NoError(t, err)
	liquid.SetInfo(&splitspb.Account{
		Type: splitspb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT, CreatedBlock: 1,
	})
	liquid.SetContract(&splitspb.LiquidSplit{Split: v1Split})
	env.commit(txn)

	env.run(createSplitStep())
	assert.Equal(t, splitspb.ParentKind_PARENT_KIND_LIQUID_SPLIT, env.account(v1Split).Info().GetParent())
	assert.Equal(t, v1Controller, env.account(v1Split).Split().GetLiquidSplit(),
		"a split that is new is linked with the liquid split that waits for it")

	env.run(distributeStep(300, 3, v1Token, "1000000", zeroAddress))

	de := "de-" + txHex(3) + "-3"
	assert.Equal(t, []string{"sse-" + txHex(1) + "-5"}, env.eventIDs(v1Split))
	// The distribution is recorded for the liquid split, whose log does not
	// list distributions.
	assert.Empty(t, env.eventIDs(v1Controller))
	assert.Equal(t, v1Split, env.event(v1Controller, de).UpstreamAccount)
	assert.Nil(t, env.storedLine(env.event(v1Controller, de).Event))
	assert.Equal(t, v1Controller, env.event(v1Alice, "rec-"+de+"-"+hexAddress(v1Alice)).Upstream.Account)

	// The liquid split carries what the split distributed and what each
	// address earned from the split.
	assert.Equal(t, "0 1000000 1 0 1000000", env.sums(v1Split, v1Token))
	assert.Equal(t, "0 0 0 0 1000000", env.sums(v1Controller, v1Token))
	assert.Equal(t, "495000", env.earnedFrom(v1Split, v1Alice, v1Token))
	assert.Equal(t, "495000", env.earnedFrom(v1Controller, v1Alice, v1Token))
	assert.True(t, env.members(v1Controller)[0].Former, "Alice holds nothing of the liquid split")

	// No recipient events on update either; the recipients still change.
	env.run(step{
		log:   testLog(testSplitMain, 500, 5, 1),
		apply: handleUpdateSplit,
		args: args("split", v1Split, "accounts", addresses(v1Dave),
			"percentAllocations", numbers(1000000), "distributorFee", big10("10000")),
	})

	assert.Empty(t, env.childIDs("sse-"+txHex(5)+"-1"))
	assert.Empty(t, env.eventIDs(v1Dave))
	assert.Empty(t, env.relations(v1Alice))
	assert.Len(t, env.relations(v1Dave), 1)

	// Alice left the split and earned from it: she stays as a former
	// member.
	members := env.members(v1Split)
	require.Len(t, members, 4)
	assert.Equal(t, hexAddress(v1Dave), members[0].Address)
	assert.True(t, members[1].Former)
	assert.Equal(t, uint32(1), env.account(v1Split).MemberCount())
}

func TestWithdrawal(t *testing.T) {
	env := newTestEnv(t)
	env.run(createSplitStep())
	env.run(distributeStep(300, 3, v1Token, "1000000", zeroAddress))
	env.run(step{
		log:   testLog(testSplitMain, 400, 4, 8),
		apply: handleWithdrawal,
		args: args("account", v1Alice, "ethAmount", big10("0"),
			"tokens", addresses(v1Token), "tokenAmounts", numbers(494999)),
	})

	we := "we-" + txHex(4) + "-8-" + hexAddress(v1Alice)

	// SplitMain keeps 1 of the token as the balance.
	assert.Equal(t, "495000 494999 1 0 0", env.sums(v1Alice, v1Token))
	// The ETH entry is written even for a zero amount.
	assert.Equal(t, "0 0 1 0 0", env.sums(v1Alice, zeroAddress))

	ids := env.eventIDs(v1Alice)
	assert.Equal(t, we, ids[len(ids)-1])
	assert.Len(t, ids, 3, "token withdrawals have no line of their own")

	event := env.event(v1Alice, we)
	assert.Equal(t, activity.Withdrawal, event.Type)
	assert.Empty(t, event.Data)
	assert.Empty(t, event.UpstreamAccount)

	children := env.childIDs(we)
	assert.Equal(t, []string{"t-" + we + "-" + hexAddress(zeroAddress), "t-" + we + "-" + hexAddress(v1Token)},
		children)

	eth, token := env.event(v1Alice, children[0]), env.event(v1Alice, children[1])
	assert.Equal(t, "amount=0 token="+hexAddress(zeroAddress), dataOf(eth))
	assert.Equal(t, "amount=494999 token="+hexAddress(v1Token), dataOf(token))
	assert.Equal(t, activity.TokenWithdrawal, token.Type)
	assert.Empty(t, token.UpstreamAccount)

	// The tokens are a part of the withdrawal's line.
	line := env.storedLine(event.Event)
	assert.Equal(t, uint32(2), line.GetCount())
	require.Len(t, line.GetAmounts(), 2)
	assert.Equal(t, "494999", amountOf(line.GetAmounts()[1].GetAmount()).String())
	assert.False(t, line.GetDetail())

	// A split withdrawing for itself.
	env.run(step{
		log:   testLog(testSplitMain, 600, 6, 1),
		apply: handleWithdrawal,
		args: args("account", v1Split, "ethAmount", big10("5"), "tokens", addresses(),
			"tokenAmounts", numbers()),
	})
	assert.Equal(t, "0 5 1 0 0", env.sums(v1Split, zeroAddress))

	// An address without an account gets amounts and the event, no account.
	env.run(step{
		log:   testLog(testSplitMain, 700, 7, 1),
		apply: handleWithdrawal,
		args: args("account", a(0x77), "ethAmount", big10("5"), "tokens", addresses(),
			"tokenAmounts", numbers()),
	})
	assert.Nil(t, env.account(a(0x77)).Info())
	assert.Equal(t, "0 5 1 0 0", env.sums(a(0x77), zeroAddress))
}

func TestControlTransfer(t *testing.T) {
	env := newTestEnv(t)
	env.run(createSplitStep())

	split := hexAddress(v1Split)
	control := func(block uint64, tx byte, apply applyFunc, pairs ...any) step {
		return step{log: testLog(testSplitMain, block, tx, 2), apply: apply, args: args(pairs...)}
	}

	// Initiate towards Dave.
	env.run(control(200, 2, handleInitiateControlTransfer,
		"split", v1Split, "newPotentialController", v1Dave))

	assert.Equal(t, v1Dave, env.account(v1Split).Split().GetPendingController())
	assert.Equal(t, []relation{{rolePending, split, 200, 0, "0"}}, env.relations(v1Dave))
	assert.Equal(t, []relation{{roleControl, split, 100, 0, "0"}}, env.relations(v1Controller))
	assert.Equal(t, typeUser, env.typeOf(v1Dave))

	ct := "ct-" + txHex(2) + "-2"
	event := env.event(v1Split, ct)
	assert.Equal(t, "type=initiate", dataOf(event))
	assert.Empty(t, event.UpstreamAccount)
	assert.Equal(t, []string{
		"fu-" + ct + "-" + hexAddress(v1Controller), "tu-" + ct + "-" + hexAddress(v1Dave),
	}, env.childIDs(ct))

	line := env.storedLine(event.Event)
	assert.Equal(t, splitspb.Variant_VARIANT_INITIATE, line.GetVariant())
	assert.Equal(t, v1Controller, line.GetOldValue())
	assert.Equal(t, v1Dave, line.GetNewValue())

	from := env.event(v1Controller, "fu-"+ct+"-"+hexAddress(v1Controller))
	assert.Equal(t, activity.FromUserControlTransfer, from.Type)
	assert.Empty(t, from.Data)
	assert.Equal(t, v1Split, from.UpstreamAccount)
	assert.Equal(t, ct, from.upstreamID)
	assert.Equal(t, v1Dave, env.storedLine(from.Event).GetParty(), "each of the two names the other")

	to := env.event(v1Dave, "tu-"+ct+"-"+hexAddress(v1Dave))
	assert.Equal(t, activity.ToUserControlTransfer, to.Type)
	assert.Equal(t, v1Controller, env.storedLine(to.Event).GetParty())

	// Cancel.
	env.run(control(300, 3, handleCancelControlTransfer, "split", v1Split))

	assert.Equal(t, zeroAddress, env.account(v1Split).Split().GetPendingController())
	assert.Empty(t, env.relations(v1Dave))
	assert.Equal(t, []relation{{roleControl, split, 100, 0, "0"}}, env.relations(v1Controller))
	assert.Equal(t, "type=cancel", dataOf(env.event(v1Split, "ct-"+txHex(3)+"-2")))
	assert.NotNil(t, env.event(v1Dave, "tu-ct-"+txHex(3)+"-2-"+hexAddress(v1Dave)))

	// Cancel again: nothing is pending, so the split does not change and
	// nobody is told but the controller.
	env.run(control(350, 9, handleCancelControlTransfer, "split", v1Split))

	assert.Equal(t, []relation{{roleControl, split, 100, 0, "0"}}, env.relations(v1Controller))
	assert.Len(t, env.childIDs("ct-"+txHex(9)+"-2"), 1)
	assert.False(t, env.exists(zeroAddress))

	// Initiate and accept.
	env.run(control(400, 4, handleInitiateControlTransfer,
		"split", v1Split, "newPotentialController", v1Dave))
	env.run(control(500, 5, handleControlTransfer,
		"split", v1Split, "previousController", v1Controller, "newController", v1Dave))

	got := env.account(v1Split).Split()
	assert.Equal(t, v1Dave, got.GetController())
	assert.Equal(t, zeroAddress, got.GetPendingController())
	assert.Empty(t, env.relations(v1Controller))
	assert.Equal(t, []relation{{roleControl, split, 500, 0, "0"}}, env.relations(v1Dave))
	assert.Equal(t, "type=transfer", dataOf(env.event(v1Split, "ct-"+txHex(5)+"-2")))
	assert.NotNil(t, env.event(v1Controller, "fu-ct-"+txHex(5)+"-2-"+hexAddress(v1Controller)))

	// Dave was pending twice and controller once: three relations, of
	// which the controller's is the one that has not ended.
	daves := env.storedRelations(v1Dave)
	require.Len(t, daves, 3)
	assert.True(t, daves[0].GetEnded())
	assert.True(t, daves[1].GetEnded())
	assert.False(t, daves[2].GetEnded())

	// Giving control up: the zero address gets no relation and no event.
	env.run(control(600, 6, handleControlTransfer,
		"split", v1Split, "previousController", v1Dave, "newController", zeroAddress))

	assert.Equal(t, zeroAddress, env.account(v1Split).Split().GetController())
	assert.Empty(t, env.relations(v1Dave))
	assert.False(t, env.exists(zeroAddress))
	assert.Len(t, env.childIDs("ct-"+txHex(6)+"-2"), 1)
}
