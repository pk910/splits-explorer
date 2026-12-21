package protocol

import (
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

const (
	roleTranche      = spxpb.Role_ROLE_TRANCHE_RECIPIENT
	roleNonWaterfall = spxpb.Role_ROLE_NON_WATERFALL_RECIPIENT
)

// Test addresses of the waterfall scenario.
var (
	wfFactory = a(0x81)
	wfModule  = a(0x82)
	wfToken   = a(0x83)
	wfOther   = a(0x84)
	wfFirst   = a(0x85)
	wfSecond  = a(0x86)
	wfLast    = a(0x87)
	wfRescue  = a(0x88)
	wfRecoup  = a(0x89)
)

// createWaterfallStep creates the scenario's module in block 300,
// transaction 1, log 4.
func createWaterfallStep(nonWaterfallRecipient []byte, recipients []any, thresholds ...int64) step {
	return step{
		log:   testLog(wfFactory, 300, 1, 4),
		apply: handleCreateWaterfallModule,
		args: args("waterfallModule", wfModule, "token", wfToken,
			"nonWaterfallRecipient", nonWaterfallRecipient,
			"recipients", recipients, "thresholds", numbers(thresholds...)),
	}
}

// threeTranches is a waterfall of 100 for wfFirst, 200 more for wfSecond and
// the rest for wfLast.
func threeTranches() step {
	return createWaterfallStep(wfRescue, addresses(wfFirst, wfSecond, wfLast), 100, 300)
}

// waterfallFundsStep is a WaterfallFunds log at log index 7. The handler
// reads only the payouts.
func waterfallFundsStep(block uint64, tx byte, payouts ...int64) step {
	return step{
		log:   testLog(wfModule, block, tx, 7),
		apply: handleWaterfallFunds,
		args: args("recipients", addresses(), "payouts", numbers(payouts...),
			"pullFlowFlag", big10("0")),
	}
}

func claimed(t *testing.T, env *testEnv) []string {
	t.Helper()

	waterfall := env.snapshot(wfModule).State.Waterfall()
	require.NotNil(t, waterfall)

	out := make([]string, 0, len(waterfall.GetTranches()))
	for _, tranche := range waterfall.GetTranches() {
		out = append(out, amountOf(tranche.GetClaimedAmount()).String())
	}

	return out
}

func TestUpdateWaterfallTrancheAmount(t *testing.T) {
	size := func(n int64) []byte { return append([]byte{}, account.AmountBytes(big10("0").SetInt64(n))...) }

	tests := []struct {
		name        string
		size        []byte
		claimed     int64
		remaining   int64
		wantTaken   string
		wantClaimed string
	}{
		{"residual takes everything", nil, 40, 1000, "1000", "1040"},
		{"tranche takes the rest of the payout", size(100), 30, 50, "50", "80"},
		{"tranche is filled exactly", size(100), 30, 70, "70", "100"},
		{"tranche is filled and the payout goes on", size(100), 30, 500, "70", "100"},
		{"full tranche takes nothing", size(100), 100, 500, "0", "100"},
		{"tranche of size zero takes nothing", size(0), 0, 500, "0", "0"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			tranche := &spxpb.Tranche{
				Size:          test.size,
				ClaimedAmount: account.AmountBytes(big10("0").SetInt64(test.claimed)),
			}
			remaining := big10("0").SetInt64(test.remaining)

			taken := updateWaterfallTrancheAmount(tranche, remaining)
			assert.Equal(t, test.wantTaken, taken.String())
			assert.Equal(t, test.wantClaimed, amountOf(tranche.GetClaimedAmount()).String())
			assert.Equal(t, test.remaining, remaining.Int64(), "the argument is not changed")
		})
	}
}

func TestCreateWaterfallModule(t *testing.T) {
	env := newTestEnv(t)

	txn := env.begin()
	require.NoError(t, applyStep(txn, threeTranches()))
	assert.Equal(t, []string{hexAddress(wfToken)}, txn.tokenReads)
	env.commit(txn)

	module := hexAddress(wfModule)

	state := env.snapshot(wfModule).State
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_WATERFALL, state.Type())
	assert.Equal(t, uint64(300), state.Account().GetCreatedBlock())

	waterfall := state.Waterfall()
	require.NotNil(t, waterfall)
	assert.Equal(t, wfToken, waterfall.GetToken())
	assert.Equal(t, wfRescue, waterfall.GetNonWaterfallRecipient())
	assert.Equal(t, "0", amountOf(waterfall.GetTotalClaimed()).String())
	assert.Equal(t, spxpb.ParentEntityType_PARENT_ENTITY_TYPE_UNSPECIFIED, waterfall.GetParent())

	type tranche struct {
		idx          uint32
		start, size  string
		claimed      string
		recipient    []byte
		hasThreshold bool
	}

	got := make([]tranche, 0, 3)
	for _, tr := range waterfall.GetTranches() {
		got = append(got, tranche{
			tr.GetIdx(), amountOf(tr.GetStartAmount()).String(), amountOf(tr.GetSize()).String(),
			amountOf(tr.GetClaimedAmount()).String(), tr.GetRecipient(), tr.Size != nil,
		})
	}

	assert.Equal(t, []tranche{
		{0, "0", "100", "0", wfFirst, true},
		{1, "100", "200", "0", wfSecond, true},
		{2, "300", "0", "0", wfLast, false},
	}, got)

	// Reverse lookups, and an account for everybody.
	assert.Equal(t, []relation{{roleNonWaterfall, module, 0, 0, "0"}}, env.relations(wfRescue))
	assert.Equal(t, uint64(300), env.snapshot(wfModule).State.Waterfall().GetChangedBlock())
	assert.Equal(t, []relation{{roleTranche, module, 0, 0, "0"}}, env.relations(wfFirst))
	assert.Equal(t, uint64(300),
		env.snapshot(wfModule).State.Waterfall().GetTranches()[0].GetSinceBlock())
	assert.Equal(t, []relation{{roleTranche, module, 0, 1, "0"}}, env.relations(wfSecond))
	assert.Equal(t, uint64(300),
		env.snapshot(wfModule).State.Waterfall().GetTranches()[1].GetSinceBlock())
	assert.Equal(t, []relation{{roleTranche, module, 0, 2, "0"}}, env.relations(wfLast))
	assert.Equal(t, uint64(300),
		env.snapshot(wfModule).State.Waterfall().GetTranches()[2].GetSinceBlock())

	for _, user := range [][]byte{wfRescue, wfFirst, wfSecond, wfLast} {
		assert.Equal(t, typeUser, env.snapshot(user).State.Type())
	}

	assert.Equal(t, chain.KindWaterfallModule, env.tracked[string(wfModule)])
	require.NotNil(t, env.registry[string(wfModule)])
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_WATERFALL,
		env.registry[string(wfModule)].GetType())

	// Events: one on the module, one per recipient with a copy of it.
	createID := "cwme-" + txHex(1) + "-4"
	addedID := "add-" + createID + "-" + hexAddress(wfSecond)

	create := env.event(wfModule, createID)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_CREATE_WATERFALL_MODULE,
		create.GetType())
	assert.Equal(t, "<none>", dataOf(create))
	assert.Len(t, create.GetChildren(), 3)
	assert.Equal(t, []string{createID}, env.eventIDs(wfModule))

	added := env.event(wfSecond, addedID)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WATERFALL_RECIPIENT_ADDED,
		added.GetType())
	assert.Equal(t, "<none>", dataOf(added))
	assert.Equal(t, wfModule, added.GetUpstreamAccount())
	assert.Equal(t, createID, added.UpstreamID())
	assert.Equal(t, wfModule, added.GetUpstreamEvent().GetAccount())
	assert.Empty(t, env.eventIDs(wfRescue), "the non-waterfall recipient gets no event")
}

// Without a non-waterfall recipient, and with one address in two tranches.
func TestCreateWaterfallModuleSharedRecipient(t *testing.T) {
	env := newTestEnv(t)
	env.run(createWaterfallStep(zeroAddress, addresses(wfFirst, wfSecond, wfFirst), 100, 300))

	module := hexAddress(wfModule)

	// The zero address gets an account, as in the dump, but no relation.
	assert.Equal(t, typeUser, env.snapshot(zeroAddress).State.Type())
	assert.Empty(t, env.relations(zeroAddress))
	assert.Equal(t, zeroAddress,
		env.snapshot(wfModule).State.Waterfall().GetNonWaterfallRecipient())

	assert.Equal(t, []relation{
		{roleTranche, module, 0, 0, "0"},
		{roleTranche, module, 0, 2, "0"},
	}, env.relations(wfFirst))

	// The added event's id has no position: one event for both tranches.
	createID := "cwme-" + txHex(1) + "-4"
	assert.Equal(t, []string{"add-" + createID + "-" + hexAddress(wfFirst)}, env.eventIDs(wfFirst))
	assert.Len(t, env.event(wfModule, createID).GetChildren(), 2)
}

func TestWaterfallFunds(t *testing.T) {
	env := newTestEnv(t)
	env.run(threeTranches())

	module := hexAddress(wfModule)

	// A payout of zero: an event and a distribution row of zero, nothing
	// else. No row changed.
	env.run(waterfallFundsStep(310, 2))

	state := env.snapshot(wfModule).State
	assert.Equal(t, uint64(310), state.Account().GetLatestBlock())
	assert.Equal(t, "0", amountOf(state.Waterfall().GetTotalClaimed()).String())
	assert.Equal(t, []string{"0", "0", "0"}, claimed(t, env))
	assert.Equal(t, "0", env.amount(wfModule, kindDistributed, nil, wfToken))
	assert.Equal(t, `{"amount":"0"}`, dataOf(env.event(wfModule, "wfe-"+txHex(2)+"-7")))
	assert.Empty(t, env.event(wfModule, "wfe-"+txHex(2)+"-7").GetChildren())
	assert.Equal(t, []relation{{roleNonWaterfall, module, 0, 0, "0"}}, env.relations(wfRescue))
	assert.Equal(t, uint64(300), env.snapshot(wfModule).State.Waterfall().GetChangedBlock())
	assert.Equal(t, []relation{{roleTranche, module, 0, 0, "0"}}, env.relations(wfFirst))
	assert.Equal(t, uint64(300),
		env.snapshot(wfModule).State.Waterfall().GetTranches()[0].GetSinceBlock())

	// 60 stays inside the first tranche. The module's row and the first
	// tranche's row change, and with them the blocks on the record; the
	// relations stay as they are.
	env.run(waterfallFundsStep(320, 3, 60))

	assert.Equal(t, []string{"60", "0", "0"}, claimed(t, env))
	assert.Equal(t, "60", amountOf(env.snapshot(wfModule).State.Waterfall().GetTotalClaimed()).String())
	assert.Equal(t, "60", env.amount(wfModule, kindDistributed, nil, wfToken))
	assert.Equal(t, "60", env.amount(wfFirst, kindEarnings, wfModule, wfToken))
	assert.Equal(t, "60", env.amount(wfFirst, kindWithdrawn, wfModule, wfToken))
	assert.Equal(t, "", env.amount(wfSecond, kindEarnings, wfModule, wfToken))
	assert.Equal(t, []relation{{roleNonWaterfall, module, 0, 0, "0"}}, env.relations(wfRescue))
	assert.Equal(t, uint64(320), env.snapshot(wfModule).State.Waterfall().GetChangedBlock())
	assert.Equal(t, []relation{{roleTranche, module, 0, 0, "0"}}, env.relations(wfFirst))
	assert.Equal(t, uint64(320),
		env.snapshot(wfModule).State.Waterfall().GetTranches()[0].GetSinceBlock())
	assert.Equal(t, []relation{{roleTranche, module, 0, 1, "0"}}, env.relations(wfSecond))
	assert.Equal(t, uint64(300),
		env.snapshot(wfModule).State.Waterfall().GetTranches()[1].GetSinceBlock())
	assert.Equal(t, []relation{{roleTranche, module, 0, 2, "0"}}, env.relations(wfLast))
	assert.Equal(t, uint64(300),
		env.snapshot(wfModule).State.Waterfall().GetTranches()[2].GetSinceBlock())

	// Payouts of 100 and 250 in one log: 40 fill the first tranche, 200 the
	// second, 110 reach the residual.
	env.run(waterfallFundsStep(330, 4, 100, 250))

	assert.Equal(t, []string{"100", "200", "110"}, claimed(t, env))
	assert.Equal(t, "410", amountOf(env.snapshot(wfModule).State.Waterfall().GetTotalClaimed()).String())
	assert.Equal(t, "410", env.amount(wfModule, kindDistributed, nil, wfToken))
	assert.Equal(t, "100", env.amount(wfFirst, kindEarnings, wfModule, wfToken))
	assert.Equal(t, "200", env.amount(wfSecond, kindEarnings, wfModule, wfToken))
	assert.Equal(t, "110", env.amount(wfLast, kindWithdrawn, wfModule, wfToken))

	fundsID := "wfe-" + txHex(4) + "-7"
	receiveID := "rec-" + fundsID + "-" + hexAddress(wfSecond)

	funds := env.event(wfModule, fundsID)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WATERFALL_FUNDS, funds.GetType())
	assert.Equal(t, `{"amount":"350"}`, dataOf(funds))
	assert.Len(t, funds.GetChildren(), 3)

	receive := env.event(wfSecond, receiveID)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_WATERFALL_FUNDS,
		receive.GetType())
	assert.Equal(t, `{"token":"`+hexAddress(wfToken)+`","amount":"200"}`, dataOf(receive))
	assert.Equal(t, wfModule, receive.GetUpstreamAccount())
	assert.Equal(t, fundsID, receive.UpstreamID())
	assert.Equal(t, `{"token":"`+hexAddress(wfToken)+`","amount":"40"}`,
		dataOf(env.event(wfFirst, "rec-"+fundsID+"-"+hexAddress(wfFirst))))

	// Full tranches are passed over and keep the block of their last change.
	env.run(waterfallFundsStep(340, 5, 5))

	assert.Equal(t, []string{"100", "200", "115"}, claimed(t, env))
	assert.Equal(t, []relation{{roleNonWaterfall, module, 0, 0, "0"}}, env.relations(wfRescue))
	assert.Equal(t, uint64(340), env.snapshot(wfModule).State.Waterfall().GetChangedBlock())
	assert.Equal(t, []relation{{roleTranche, module, 0, 0, "0"}}, env.relations(wfFirst))
	assert.Equal(t, uint64(330),
		env.snapshot(wfModule).State.Waterfall().GetTranches()[0].GetSinceBlock())
	assert.Equal(t, []relation{{roleTranche, module, 0, 1, "0"}}, env.relations(wfSecond))
	assert.Equal(t, uint64(330),
		env.snapshot(wfModule).State.Waterfall().GetTranches()[1].GetSinceBlock())
	assert.Equal(t, []relation{{roleTranche, module, 0, 2, "0"}}, env.relations(wfLast))
	assert.Equal(t, uint64(340),
		env.snapshot(wfModule).State.Waterfall().GetTranches()[2].GetSinceBlock())
	assert.Len(t, env.event(wfModule, "wfe-"+txHex(5)+"-7").GetChildren(), 1)
	assert.Len(t, env.eventIDs(wfFirst), 3, "added, and received twice")
}

// A recipient paid from two tranches by one log has one event, with the
// amount of the last tranche; the books hold the sum.
func TestWaterfallFundsSharedRecipient(t *testing.T) {
	env := newTestEnv(t)
	env.run(
		createWaterfallStep(zeroAddress, addresses(wfFirst, wfSecond, wfFirst), 100, 300),
		waterfallFundsStep(310, 2, 1000),
	)

	fundsID := "wfe-" + txHex(2) + "-7"
	receiveID := "rec-" + fundsID + "-" + hexAddress(wfFirst)

	assert.Equal(t, []string{"100", "200", "700"}, claimed(t, env))
	assert.Equal(t, "800", env.amount(wfFirst, kindEarnings, wfModule, wfToken))
	assert.Equal(t, "800", env.amount(wfFirst, kindWithdrawn, wfModule, wfToken))
	assert.Equal(t, `{"token":"`+hexAddress(wfToken)+`","amount":"700"}`,
		dataOf(env.event(wfFirst, receiveID)))
	assert.Len(t, env.event(wfModule, fundsID).GetChildren(), 2)
	assert.Len(t, env.eventIDs(wfFirst), 2, "added and received")
}

func TestRecoverNonWaterfallFunds(t *testing.T) {
	recoverStep := func(block uint64, tx byte, recipient []byte, amount string) step {
		return step{
			log:   testLog(wfModule, block, tx, 9),
			apply: handleRecoverNonWaterfallFunds,
			args: args("nonWaterfallToken", wfOther, "recipient", recipient,
				"amount", big10(amount)),
		}
	}

	env := newTestEnv(t)
	env.run(threeTranches())

	txn := env.begin()
	require.NoError(t, applyStep(txn, recoverStep(310, 2, wfRescue, "70")))
	require.NoError(t, applyStep(txn, recoverStep(320, 3, wfRescue, "5")))
	assert.Equal(t, []string{hexAddress(wfOther), hexAddress(wfOther)}, txn.tokenReads)
	env.commit(txn)

	module := hexAddress(wfModule)

	state := env.snapshot(wfModule).State
	assert.Equal(t, uint64(320), state.Account().GetLatestBlock())
	assert.Equal(t, "0", amountOf(state.Waterfall().GetTotalClaimed()).String())
	assert.Equal(t, []string{"0", "0", "0"}, claimed(t, env))

	assert.Equal(t, "75", env.amount(wfModule, kindDistributed, nil, wfOther))
	assert.Equal(t, "", env.amount(wfModule, kindDistributed, nil, wfToken))
	assert.Equal(t, "75", env.amount(wfRescue, kindEarnings, wfModule, wfOther))
	assert.Equal(t, "75", env.amount(wfRescue, kindWithdrawn, wfModule, wfOther))

	// The module's row did not change.
	assert.Equal(t, []relation{{roleNonWaterfall, module, 0, 0, "0"}}, env.relations(wfRescue))
	assert.Equal(t, uint64(300), env.snapshot(wfModule).State.Waterfall().GetChangedBlock())

	// The two events name each other as upstream event.
	recoverID := "rnwfe-" + txHex(2) + "-9"
	receiveID := "rec-" + recoverID + "-" + hexAddress(wfRescue)

	recovered := env.event(wfModule, recoverID)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECOVER_NON_WATERFALL_FUNDS,
		recovered.GetType())
	assert.Equal(t, `{"amount":"70","nonWaterfallToken":"`+hexAddress(wfOther)+`"}`,
		dataOf(recovered))
	assert.Equal(t, wfRescue, recovered.GetUpstreamAccount())
	assert.Equal(t, receiveID, recovered.UpstreamID())
	require.NotNil(t, recovered.GetUpstreamEvent())
	assert.Equal(t, wfRescue, recovered.GetUpstreamEvent().GetAccount())
	assert.Equal(t, recoverID, recovered.GetUpstreamEvent().GetUpstreamRawId())
	require.Len(t, recovered.GetChildren(), 1)
	assert.Equal(t, receiveID, recovered.GetChildren()[0].ID())

	received := env.event(wfRescue, receiveID)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_NON_WATERFALL_FUNDS,
		received.GetType())
	assert.Equal(t, "<none>", dataOf(received))
	assert.Equal(t, wfModule, received.GetUpstreamAccount())
	assert.Equal(t, recoverID, received.UpstreamID())
	require.NotNil(t, received.GetUpstreamEvent())
	assert.Equal(t, dataOf(recovered), dataOf(received.GetUpstreamEvent()))
	assert.Equal(t, receiveID, received.GetUpstreamEvent().GetUpstreamRawId())
	require.Len(t, received.GetChildren(), 1)
	assert.Equal(t, recoverID, received.GetChildren()[0].ID())

	// A recipient the handlers have not seen gets events and amounts but no
	// account: the mapping creates none here.
	env.run(recoverStep(330, 4, wfOther, "1"))
	assert.Nil(t, env.snapshot(wfOther).State.Account())
	assert.Equal(t, "1", env.amount(wfOther, kindEarnings, wfModule, wfOther))
	assert.Len(t, env.eventIDs(wfOther), 1)
}

func TestWaterfallErrors(t *testing.T) {
	residualLess := func(t *testing.T, env *testEnv) {
		t.Helper()

		// A waterfall whose residual tranche is missing cannot come from the
		// factory; it is written directly.
		txn := env.begin()
		file, err := txn.Account(t.Context(), wfModule)
		require.NoError(t, err)

		file.SetAccount(&spxpb.Account{
			Type: spxpb.AccountType_ACCOUNT_TYPE_WATERFALL, CreatedBlock: 300, LatestBlock: 300,
		})
		file.Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_Waterfall{
			Waterfall: &spxpb.Waterfall{
				Token: wfToken, NonWaterfallRecipient: zeroAddress,
				Tranches: []*spxpb.Tranche{{Idx: 0, Size: []byte{10}, Recipient: wfFirst}},
			},
		}})
		env.commit(txn)
	}

	recoup := step{
		log: testLog(wfRecoup, 300, 1, 5), apply: handleCreateRecoup,
		args: args("waterfallModule", wfModule),
	}

	tests := []struct {
		name  string
		setup func(t *testing.T, env *testEnv)
		step  step
		want  error
	}{
		{
			name: "payout of an address that is no waterfall",
			step: waterfallFundsStep(310, 2, 5),
			want: ErrNoWaterfall,
		},
		{
			name:  "payout beyond the last tranche",
			setup: residualLess,
			step:  waterfallFundsStep(310, 2, 11),
			want:  ErrNoTranche,
		},
		{
			name: "recovery from an address without an account",
			step: step{
				log: testLog(wfModule, 310, 2, 9), apply: handleRecoverNonWaterfallFunds,
				args: args("nonWaterfallToken", wfOther, "recipient", wfRescue,
					"amount", big10("1")),
			},
			want: ErrNoAccount,
		},
		{
			name: "recoup of an address that is no waterfall",
			step: recoup,
			want: ErrNoWaterfall,
		},
		{
			name:  "recoup of a waterfall without a residual tranche",
			setup: residualLess,
			step:  recoup,
			want:  ErrNoTranche,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := newTestEnv(t)
			if test.setup != nil {
				test.setup(t, env)
			}

			require.ErrorIs(t, applyStep(env.begin(), test.step), test.want)
		})
	}

	t.Run("recipients and thresholds that do not match", func(t *testing.T) {
		env := newTestEnv(t)

		create := createWaterfallStep(zeroAddress, addresses(wfFirst, wfSecond), 100, 300)
		require.Error(t, applyStep(env.begin(), create))

		create = createWaterfallStep(zeroAddress, addresses(), 100)
		require.Error(t, applyStep(env.begin(), create))
	})

	t.Run("thresholds out of order", func(t *testing.T) {
		env := newTestEnv(t)

		create := createWaterfallStep(zeroAddress, addresses(wfFirst, wfSecond, wfLast), 300, 100)
		require.Error(t, applyStep(env.begin(), create))
	})
}

func TestCreateRecoup(t *testing.T) {
	recoup := step{
		log: testLog(wfRecoup, 300, 1, 5), apply: handleCreateRecoup,
		args: args("waterfallModule", wfModule),
	}

	env := newTestEnv(t)

	// As the Recoup contract does it: the split, then the waterfall over
	// the split and a user, then CreateRecoup. Carol is a recipient of the
	// split and of the residual tranche.
	create := createSplitStep()
	create.log = testLog(testSplitMain, 300, 1, 3)
	env.run(
		create,
		createWaterfallStep(wfRescue, addresses(v1Split, v1Carol), 100),
		recoup,
	)

	module := hexAddress(wfModule)

	waterfall := env.snapshot(wfModule).State.Waterfall()
	require.NotNil(t, waterfall)
	assert.Equal(t, spxpb.ParentEntityType_PARENT_ENTITY_TYPE_RECOUP, waterfall.GetParent())
	assert.Len(t, waterfall.GetTranches(), 2)

	split := env.snapshot(v1Split).State.Split()
	require.NotNil(t, split)
	assert.Equal(t, spxpb.ParentEntityType_PARENT_ENTITY_TYPE_RECOUP, split.GetParent())
	assert.Len(t, split.GetRecipients(), 3)
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, env.snapshot(v1Split).State.Type())

	assert.Nil(t, env.snapshot(v1Carol).State.Split())
	assert.Equal(t, []relation{
		{roleRecipient, hexAddress(v1Split), 300, 2, "200000"},
		{roleTranche, module, 0, 1, "0"},
	}, env.relations(v1Carol))

	// CreateRecoup saves no event and touches no account.
	assert.False(t, env.exists(wfRecoup))
	assert.Equal(t, []string{"cwme-" + txHex(1) + "-4"}, env.eventIDs(wfModule))

	// A second CreateRecoup in a later block changes nothing: no row gets a
	// new version, so no relation moves.
	again := recoup
	again.log = testLog(wfRecoup, 400, 2, 5)
	env.run(again)

	assert.Equal(t, []relation{{roleNonWaterfall, module, 0, 0, "0"}}, env.relations(wfRescue))
	assert.Equal(t, uint64(300), env.snapshot(wfModule).State.Waterfall().GetChangedBlock())
	assert.Equal(t, []relation{{roleControl, hexAddress(v1Split), 300, 0, "0"}},
		env.relations(v1Controller))
	assert.Equal(t, uint64(300), env.snapshot(wfModule).State.Account().GetLatestBlock())
}

// The parent arrives in a later block than the creation: the rows that
// change, the module's and the split's, move their relations; tranches and
// split recipients keep theirs.
func TestCreateRecoupLater(t *testing.T) {
	env := newTestEnv(t)
	env.run(
		createSplitStep(),
		createWaterfallStep(wfRescue, addresses(v1Split, wfLast), 100),
	)
	env.run(step{
		log: testLog(wfRecoup, 350, 2, 5), apply: handleCreateRecoup,
		args: args("waterfallModule", wfModule),
	})

	module := hexAddress(wfModule)
	split := hexAddress(v1Split)

	assert.Equal(t, spxpb.ParentEntityType_PARENT_ENTITY_TYPE_RECOUP,
		env.snapshot(wfModule).State.Waterfall().GetParent())
	assert.Equal(t, spxpb.ParentEntityType_PARENT_ENTITY_TYPE_RECOUP,
		env.snapshot(v1Split).State.Split().GetParent())

	assert.Equal(t, []relation{{roleNonWaterfall, module, 0, 0, "0"}}, env.relations(wfRescue))
	assert.Equal(t, uint64(350), env.snapshot(wfModule).State.Waterfall().GetChangedBlock())
	assert.Equal(t, []relation{{roleTranche, module, 0, 0, "0"}}, env.relations(v1Split))
	assert.Equal(t, uint64(300),
		env.snapshot(wfModule).State.Waterfall().GetTranches()[0].GetSinceBlock())
	assert.Equal(t, []relation{{roleTranche, module, 0, 1, "0"}}, env.relations(wfLast))
	assert.Equal(t, uint64(300),
		env.snapshot(wfModule).State.Waterfall().GetTranches()[1].GetSinceBlock())
	assert.Equal(t, []relation{{roleControl, split, 350, 0, "0"}}, env.relations(v1Controller))
	assert.Equal(t, []relation{{roleRecipient, split, 100, 0, "500000"}}, env.relations(v1Alice))
}

// TestWaterfallPayoutWritesOnlyTheInvolved checks that a payout, which moves
// the module's total and the tranches it fills, writes the module and the
// recipients it pays and nobody else: not the non-waterfall recipient, not
// the recipients of the tranches the payout does not reach.
func TestWaterfallPayoutWritesOnlyTheInvolved(t *testing.T) {
	env := newTestEnv(t)
	env.run(threeTranches())

	tests := []struct {
		name    string
		step    step
		written []string
	}{
		{
			name:    "inside the first tranche",
			step:    waterfallFundsStep(320, 3, 60),
			written: []string{hexAddress(wfFirst), hexAddress(wfModule)},
		},
		{
			name:    "into the second tranche",
			step:    waterfallFundsStep(330, 4, 40, 100),
			written: []string{hexAddress(wfFirst), hexAddress(wfSecond), hexAddress(wfModule)},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rescue, last := env.snapshot(wfRescue), env.snapshot(wfLast)

			env.run(test.step)

			batch := env.writes[len(env.writes)-1]

			sort.Strings(test.written)
			assert.Equal(t, test.written, batch.byHandlers)
			assert.Equal(t, batch.byHandlers, batch.byCopies, "accounts written with the copies")

			assert.Equal(t, rescue.Header.LastBatch, env.snapshot(wfRescue).Header.LastBatch)
			assert.Equal(t, last.Header.LastBatch, env.snapshot(wfLast).Header.LastBatch)
		})
	}
}
