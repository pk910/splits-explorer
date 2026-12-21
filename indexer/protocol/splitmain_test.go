package protocol

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/spxpb"
)

const (
	roleRecipient = spxpb.Role_ROLE_RECIPIENT
	roleControl   = spxpb.Role_ROLE_CONTROLLER
	rolePending   = spxpb.Role_ROLE_PENDING_CONTROLLER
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

	state := env.snapshot(v1Split).State
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, state.Type())
	assert.Equal(t, uint64(100), state.Account().GetCreatedBlock())

	got := state.Split()
	require.NotNil(t, got)
	assert.Equal(t, v1Controller, got.GetController())
	assert.Equal(t, zeroAddress, got.GetPendingController())
	assert.Equal(t, zeroAddress, got.GetCreator())
	assert.Equal(t, "10000", amountOf(got.GetDistributorFee()).String())
	assert.Equal(t, spxpb.DistributeDirection_DISTRIBUTE_DIRECTION_PULL, got.GetDirection())
	assert.False(t, got.GetPaused())
	assert.Nil(t, got.Salt)
	assert.Empty(t, got.GetTotalAllocation(), "the dump has no total allocation")
	assert.Equal(t, spxpb.ParentEntityType_PARENT_ENTITY_TYPE_UNSPECIFIED, got.GetParent())

	require.Len(t, got.GetRecipients(), 3)
	assert.Equal(t, v1Bob, got.GetRecipients()[1].GetAccount())
	assert.Equal(t, uint32(1), got.GetRecipients()[1].GetIdx())
	assert.Equal(t, "300000", amountOf(got.GetRecipients()[1].GetOwnership()).String())

	// Reverse lookups.
	assert.Equal(t, []relation{{roleControl, split, 100, 0, "0"}}, env.relations(v1Controller))
	assert.Equal(t, []relation{{roleRecipient, split, 100, 0, "500000"}}, env.relations(v1Alice))
	assert.Equal(t, []relation{{roleRecipient, split, 100, 2, "200000"}}, env.relations(v1Carol))

	// Accounts.
	for _, user := range [][]byte{v1Controller, v1Alice, v1Bob, v1Carol} {
		assert.Equal(t, typeUser, env.snapshot(user).State.Type())
	}

	// The set-split event carries its recipient events, ordered by id.
	assert.Equal(t, []string{sse}, env.eventIDs(v1Split))

	event := env.event(v1Split, sse)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_SET_SPLIT, event.GetType())
	assert.Equal(t, `{"type":"create"}`, dataOf(event))
	assert.Equal(t, uint64(100), event.GetBlock())
	assert.Equal(t, uint64(1_700_000_100), event.GetTimestamp())
	assert.Equal(t, uint64(5), event.GetLogIndex())
	assert.Empty(t, event.GetUpstreamAccount())
	assert.False(t, event.GetNoTransaction())

	hash, ok := event.Transaction()
	require.True(t, ok)
	assert.Equal(t, txHex(1), hexAddress(hash))

	children := make([]string, 0, 3)
	for _, child := range event.GetChildren() {
		children = append(children, child.ID())
	}

	assert.Equal(t, []string{
		"add-" + sse + "-" + hexAddress(v1Alice) + "-0",
		"add-" + sse + "-" + hexAddress(v1Bob) + "-1",
		"add-" + sse + "-" + hexAddress(v1Carol) + "-2",
	}, children)
	assert.Equal(t, v1Alice, event.GetChildren()[0].GetAccount())

	added := env.event(v1Bob, "add-"+sse+"-"+hexAddress(v1Bob)+"-1")
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECIPIENT_ADDED, added.GetType())
	assert.Equal(t, `{"ownership":"300000","totalAllocation":"1000000","idx":"1"}`, dataOf(added))
	assert.Equal(t, v1Split, added.GetUpstreamAccount())
	require.NotNil(t, added.GetUpstreamEvent())
	assert.Equal(t, sse, added.UpstreamID())
	assert.Equal(t, v1Split, added.GetUpstreamEvent().GetAccount())
	assert.Equal(t, `{"type":"create"}`, dataOf(added.GetUpstreamEvent()))
	assert.Empty(t, added.GetUpstreamEvent().GetChildren())
	assert.Empty(t, added.GetAccount())

	// A v1 split is not followed, but it is in the contract registry.
	assert.Empty(t, env.tracked)
	require.Len(t, env.registry, 1)
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, env.registry[string(v1Split)].GetType())
	assert.Equal(t, uint64(100), env.registry[string(v1Split)].GetCreatedBlock())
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

	state := env.snapshot(v1Split).State
	assert.Equal(t, uint64(200), state.Account().GetLatestBlock())
	assert.Empty(t, state.Split().GetDistributorFee())
	require.Len(t, state.Split().GetRecipients(), 3)
	assert.Equal(t, v1Dave, state.Split().GetRecipients()[2].GetAccount())

	// The split's own row changed (fee), so the controller's relation
	// carries the new block. Unchanged recipients keep theirs.
	assert.Equal(t, []relation{{roleControl, split, 200, 0, "0"}}, env.relations(v1Controller))
	assert.Equal(t, []relation{{roleRecipient, split, 100, 0, "500000"}}, env.relations(v1Alice))
	assert.Equal(t, []relation{{roleRecipient, split, 200, 1, "400000"}}, env.relations(v1Bob))
	assert.Empty(t, env.relations(v1Carol))
	assert.Equal(t, []relation{{roleRecipient, split, 200, 2, "100000"}}, env.relations(v1Dave))

	// Bob's id did not change: no event for him.
	assert.Len(t, env.eventIDs(v1Alice), 1)
	assert.Len(t, env.eventIDs(v1Bob), 1)

	removed := env.event(v1Carol, "rem-"+sse+"-"+hexAddress(v1Carol)+"-2")
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECIPIENT_REMOVED, removed.GetType())
	assert.Equal(t, `{"idx":"2"}`, dataOf(removed))
	assert.Equal(t, v1Split, removed.GetUpstreamAccount())
	assert.Equal(t, sse, removed.UpstreamID())

	added := env.event(v1Dave, "add-"+sse+"-"+hexAddress(v1Dave)+"-2")
	assert.Equal(t, `{"ownership":"100000","totalAllocation":"1000000","idx":"2"}`, dataOf(added))

	update := env.event(v1Split, sse)
	assert.Equal(t, `{"type":"update"}`, dataOf(update))
	require.Len(t, update.GetChildren(), 2)
	assert.Equal(t, added.ID(), update.GetChildren()[0].ID())
	assert.Equal(t, removed.ID(), update.GetChildren()[1].ID())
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

	assert.Equal(t, "1", env.amount(v1Split, kindBalance, testSplitMain, v1Token))
	assert.Equal(t, "1000003", env.amount(v1Split, kindWithdrawn, testSplitMain, v1Token))
	assert.Equal(t, "1000003", env.amount(v1Split, kindDistributed, nil, v1Token))
	assert.Equal(t, uint64(300), env.snapshot(v1Split).State.Account().GetLatestBlock())

	assert.Equal(t, "10000", env.amount(v1Dave, kindBalance, testSplitMain, v1Token))
	assert.Equal(t, "", env.amount(v1Dave, kindEarnings, v1Split, v1Token),
		"the distributor's incentive is no earning")
	assert.Equal(t, typeUser, env.snapshot(v1Dave).State.Type())

	assert.Equal(t, "495001", env.amount(v1Alice, kindBalance, testSplitMain, v1Token))
	assert.Equal(t, "495001", env.amount(v1Alice, kindEarnings, v1Split, v1Token))
	assert.Equal(t, "297000", env.amount(v1Bob, kindBalance, testSplitMain, v1Token))
	assert.Equal(t, "198000", env.amount(v1Carol, kindEarnings, v1Split, v1Token))

	// SplitMain becomes a basic contract with a user account.
	main := env.snapshot(testSplitMain).State
	require.NotNil(t, main.BasicContract())
	assert.Equal(t, typeUser, main.Type())

	event := env.event(v1Split, de)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTION, event.GetType())
	assert.Equal(t, v1Split, event.GetUpstreamAccount())
	assert.Equal(t, `{"token":"`+hexAddress(v1Token)+`","amount":"1000003","distributor":"`+
		hexAddress(v1Dave)+`"}`, dataOf(event))

	children := make([]string, 0, 4)
	for _, child := range event.GetChildren() {
		children = append(children, child.ID())
	}

	assert.Equal(t, []string{
		"d-" + de + "-" + hexAddress(v1Dave),
		"rec-" + de + "-" + hexAddress(v1Alice),
		"rec-" + de + "-" + hexAddress(v1Bob),
		"rec-" + de + "-" + hexAddress(v1Carol),
	}, children)

	fee := env.event(v1Dave, "d-"+de+"-"+hexAddress(v1Dave))
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTE_DISTRIBUTION, fee.GetType())
	assert.Equal(t, `{"token":"`+hexAddress(v1Token)+`","amount":"10000"}`, dataOf(fee))
	assert.Equal(t, de, fee.UpstreamID())

	received := env.event(v1Alice, "rec-"+de+"-"+hexAddress(v1Alice))
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_DISTRIBUTION, received.GetType())
	assert.Equal(t, `{"token":"`+hexAddress(v1Token)+`","amount":"495001"}`, dataOf(received))
	assert.Equal(t, v1Split, received.GetUpstreamAccount())
	assert.Equal(t, v1Split, received.GetUpstreamEvent().GetAccount())

	// A second distribution, of ETH, by an unknown sender: the fee is taken
	// but credited to nobody.
	env.run(distributeStep(400, 4, nil, "2000000", zeroAddress))

	assert.Equal(t, "1", env.amount(v1Split, kindBalance, testSplitMain, zeroAddress))
	assert.Equal(t, "2000000", env.amount(v1Split, kindDistributed, nil, zeroAddress))
	assert.Equal(t, "990000", env.amount(v1Alice, kindEarnings, v1Split, zeroAddress))
	assert.False(t, env.exists(zeroAddress))
	assert.Len(t, env.event(v1Split, "de-"+txHex(4)+"-3").GetChildren(), 3)
	// SplitMain's account is written once, with the BasicContract entity.
	assert.Equal(t, uint64(300), env.snapshot(testSplitMain).State.Account().GetLatestBlock())
}

func TestDistributeLiquidSplit(t *testing.T) {
	env := newTestEnv(t)

	// The controller is a liquid split: the split's events go to it.
	txn := env.begin()
	file, err := txn.Account(t.Context(), v1Controller)
	require.NoError(t, err)
	file.SetAccount(&spxpb.Account{Type: spxpb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT, CreatedBlock: 1})
	file.Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_LiquidSplit{
		LiquidSplit: &spxpb.LiquidSplit{Split: v1Split},
	}})
	env.commit(txn)

	env.run(createSplitStep())
	assert.Equal(t, spxpb.ParentEntityType_PARENT_ENTITY_TYPE_LIQUID_SPLIT,
		env.snapshot(v1Split).State.Split().GetParent())

	env.run(distributeStep(300, 3, v1Token, "1000000", zeroAddress))

	de := "de-" + txHex(3) + "-3"
	assert.Equal(t, []string{"sse-" + txHex(1) + "-5"}, env.eventIDs(v1Split))
	assert.Equal(t, []string{de}, env.eventIDs(v1Controller))
	assert.Equal(t, v1Split, env.event(v1Controller, de).GetUpstreamAccount())
	assert.Equal(t, v1Controller,
		env.event(v1Alice, "rec-"+de+"-"+hexAddress(v1Alice)).GetUpstreamEvent().GetAccount())

	// No recipient events on update either; the recipients still change.
	env.run(step{
		log:   testLog(testSplitMain, 500, 5, 1),
		apply: handleUpdateSplit,
		args: args("split", v1Split, "accounts", addresses(v1Dave),
			"percentAllocations", numbers(1000000), "distributorFee", big10("10000")),
	})

	assert.Empty(t, env.event(v1Split, "sse-"+txHex(5)+"-1").GetChildren())
	assert.Empty(t, env.eventIDs(v1Dave))
	assert.Empty(t, env.relations(v1Alice))
	assert.Len(t, env.relations(v1Dave), 1)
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

	assert.Equal(t, "1", env.amount(v1Alice, kindBalance, testSplitMain, v1Token))
	assert.Equal(t, "494999", env.amount(v1Alice, kindWithdrawn, testSplitMain, v1Token))
	// The ETH entry is written even for a zero amount.
	assert.Equal(t, "1", env.amount(v1Alice, kindBalance, testSplitMain, zeroAddress))
	assert.Equal(t, "0", env.amount(v1Alice, kindWithdrawn, testSplitMain, zeroAddress))
	assert.Equal(t, uint64(400), env.snapshot(v1Alice).State.Account().GetLatestBlock())

	ids := env.eventIDs(v1Alice)
	assert.Equal(t, we, ids[len(ids)-1])
	assert.Len(t, ids, 3, "token withdrawals are not entries of their own")

	event := env.event(v1Alice, we)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WITHDRAWAL, event.GetType())
	assert.Equal(t, "<none>", dataOf(event))
	assert.Empty(t, event.GetUpstreamAccount())
	require.Len(t, event.GetChildren(), 2)

	eth, token := event.GetChildren()[0], event.GetChildren()[1]
	assert.Equal(t, "t-"+we+"-"+hexAddress(zeroAddress), eth.ID())
	assert.Equal(t, `{"token":"`+hexAddress(zeroAddress)+`","amount":"0"}`, dataOf(eth))
	assert.Equal(t, "t-"+we+"-"+hexAddress(v1Token), token.ID())
	assert.Equal(t, `{"token":"`+hexAddress(v1Token)+`","amount":"494999"}`, dataOf(token))
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_TOKEN_WITHDRAWAL, token.GetType())
	assert.Equal(t, v1Alice, token.GetAccount())
	assert.Empty(t, token.GetUpstreamAccount())

	// A split withdrawing for itself is not a user: its account stays.
	env.run(step{
		log:   testLog(testSplitMain, 600, 6, 1),
		apply: handleWithdrawal,
		args: args("account", v1Split, "ethAmount", big10("5"), "tokens", addresses(),
			"tokenAmounts", numbers()),
	})
	assert.Equal(t, uint64(300), env.snapshot(v1Split).State.Account().GetLatestBlock())

	// An address without an account gets amounts and the event, no account.
	env.run(step{
		log:   testLog(testSplitMain, 700, 7, 1),
		apply: handleWithdrawal,
		args: args("account", a(0x77), "ethAmount", big10("5"), "tokens", addresses(),
			"tokenAmounts", numbers()),
	})
	assert.Nil(t, env.snapshot(a(0x77)).State.Account())
	assert.Equal(t, "5", env.amount(a(0x77), kindWithdrawn, testSplitMain, zeroAddress))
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

	assert.Equal(t, v1Dave, env.snapshot(v1Split).State.Split().GetPendingController())
	assert.Equal(t, []relation{{rolePending, split, 200, 0, "0"}}, env.relations(v1Dave))
	assert.Equal(t, []relation{{roleControl, split, 200, 0, "0"}}, env.relations(v1Controller))
	assert.Equal(t, typeUser, env.snapshot(v1Dave).State.Type())

	ct := "ct-" + txHex(2) + "-2"
	event := env.event(v1Split, ct)
	assert.Equal(t, `{"type":"initiate"}`, dataOf(event))
	assert.Empty(t, event.GetUpstreamAccount())
	require.Len(t, event.GetChildren(), 2)
	assert.Equal(t, "fu-"+ct+"-"+hexAddress(v1Controller), event.GetChildren()[0].ID())
	assert.Equal(t, "tu-"+ct+"-"+hexAddress(v1Dave), event.GetChildren()[1].ID())

	from := env.event(v1Controller, "fu-"+ct+"-"+hexAddress(v1Controller))
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_FROM_USER_CONTROL_TRANSFER, from.GetType())
	assert.Equal(t, "<none>", dataOf(from))
	assert.Equal(t, v1Split, from.GetUpstreamAccount())
	assert.Equal(t, ct, from.UpstreamID())

	to := env.event(v1Dave, "tu-"+ct+"-"+hexAddress(v1Dave))
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_TO_USER_CONTROL_TRANSFER, to.GetType())

	// Cancel.
	env.run(control(300, 3, handleCancelControlTransfer, "split", v1Split))

	assert.Equal(t, zeroAddress, env.snapshot(v1Split).State.Split().GetPendingController())
	assert.Empty(t, env.relations(v1Dave))
	assert.Equal(t, []relation{{roleControl, split, 300, 0, "0"}}, env.relations(v1Controller))
	assert.Equal(t, `{"type":"cancel"}`, dataOf(env.event(v1Split, "ct-"+txHex(3)+"-2")))
	assert.NotNil(t, env.event(v1Dave, "tu-ct-"+txHex(3)+"-2-"+hexAddress(v1Dave)))

	// Cancel again: nothing is pending, so the split does not change and
	// nobody is told but the controller.
	env.run(control(350, 9, handleCancelControlTransfer, "split", v1Split))

	assert.Equal(t, []relation{{roleControl, split, 300, 0, "0"}}, env.relations(v1Controller))
	assert.Len(t, env.event(v1Split, "ct-"+txHex(9)+"-2").GetChildren(), 1)
	assert.False(t, env.exists(zeroAddress))

	// Initiate and accept.
	env.run(control(400, 4, handleInitiateControlTransfer,
		"split", v1Split, "newPotentialController", v1Dave))
	env.run(control(500, 5, handleControlTransfer,
		"split", v1Split, "previousController", v1Controller, "newController", v1Dave))

	got := env.snapshot(v1Split).State.Split()
	assert.Equal(t, v1Dave, got.GetController())
	assert.Equal(t, zeroAddress, got.GetPendingController())
	assert.Empty(t, env.relations(v1Controller))
	assert.Equal(t, []relation{{roleControl, split, 500, 0, "0"}}, env.relations(v1Dave))
	assert.Equal(t, `{"type":"transfer"}`, dataOf(env.event(v1Split, "ct-"+txHex(5)+"-2")))
	assert.NotNil(t, env.event(v1Controller, "fu-ct-"+txHex(5)+"-2-"+hexAddress(v1Controller)))

	// Giving control up: the zero address gets no relation and no event.
	env.run(control(600, 6, handleControlTransfer,
		"split", v1Split, "previousController", v1Dave, "newController", zeroAddress))

	assert.Equal(t, zeroAddress, env.snapshot(v1Split).State.Split().GetController())
	assert.Empty(t, env.relations(v1Dave))
	assert.False(t, env.exists(zeroAddress))
	assert.Len(t, env.event(v1Split, "ct-"+txHex(6)+"-2").GetChildren(), 1)
}
