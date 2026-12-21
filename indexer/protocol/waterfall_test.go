package protocol

import (
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

const (
	roleTranche      = splitspb.Role_ROLE_TRANCHE_RECIPIENT
	roleNonWaterfall = splitspb.Role_ROLE_NON_WATERFALL_RECIPIENT

	typeWaterfall = splitspb.AccountType_ACCOUNT_TYPE_WATERFALL
	parentRecoup  = splitspb.ParentKind_PARENT_KIND_RECOUP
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

	waterfall := env.account(wfModule).Waterfall()
	require.NotNil(t, waterfall)

	out := make([]string, 0, len(waterfall.GetTranches()))
	for _, tranche := range waterfall.GetTranches() {
		out = append(out, amountOf(tranche.GetClaimed()).String())
	}

	return out
}

// totalClaimed returns the total the scenario's module has paid out of its
// own token.
func totalClaimed(env *testEnv) string {
	return amountOf(env.account(wfModule).Waterfall().GetTotalClaimed()).String()
}

// parents returns the parent kinds the relations of an address name.
func parents(env *testEnv, address []byte) []splitspb.ParentKind {
	stored := env.storedRelations(address)
	out := make([]splitspb.ParentKind, 0, len(stored))

	for _, rel := range stored {
		out = append(out, rel.GetParent())
	}

	return out
}

func TestUpdateWaterfallTrancheAmount(t *testing.T) {
	size := func(n int64) []byte { return append([]byte{}, amountBytes(big10("0").SetInt64(n))...) }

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
			tranche := &splitspb.Tranche{
				Size:    test.size,
				Claimed: amountBytes(big10("0").SetInt64(test.claimed)),
			}
			remaining := big10("0").SetInt64(test.remaining)

			taken := updateWaterfallTrancheAmount(tranche, remaining)
			assert.Equal(t, test.wantTaken, taken.String())
			assert.Equal(t, test.wantClaimed, amountOf(tranche.GetClaimed()).String())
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

	account := env.account(wfModule)
	assert.Equal(t, typeWaterfall, account.Type())
	assert.Equal(t, uint64(300), account.Info().GetCreatedBlock())
	assert.Equal(t, splitspb.ParentKind_PARENT_KIND_UNSPECIFIED, account.Info().GetParent())

	waterfall := account.Waterfall()
	require.NotNil(t, waterfall)
	assert.Equal(t, wfToken, account.TokenAddress(waterfall.GetToken()))
	assert.Equal(t, wfRescue, waterfall.GetNonWaterfallRecipient())
	assert.Equal(t, "0", amountOf(waterfall.GetTotalClaimed()).String())

	type tranche struct {
		start, size   string
		claimed       string
		recipient     []byte
		recipientType splitspb.AccountType
		hasThreshold  bool
	}

	got := make([]tranche, 0, 3)
	for _, tr := range waterfall.GetTranches() {
		got = append(got, tranche{
			amountOf(tr.GetStart()).String(), amountOf(tr.GetSize()).String(),
			amountOf(tr.GetClaimed()).String(), tr.GetRecipient(), tr.GetRecipientType(), tr.Size != nil,
		})
	}

	// In the order of their positions; the last one has no end.
	assert.Equal(t, []tranche{
		{"0", "100", "0", wfFirst, typeUser, true},
		{"100", "200", "0", wfSecond, typeUser, true},
		{"300", "0", "0", wfLast, typeUser, false},
	}, got)

	// The roles the module gives, and an account for everybody.
	assert.Equal(t, []relation{{roleNonWaterfall, module, 300, 0, "0"}}, env.relations(wfRescue))
	assert.Equal(t, []relation{{roleTranche, module, 300, 0, "0"}}, env.relations(wfFirst))
	assert.Equal(t, []relation{{roleTranche, module, 300, 1, "0"}}, env.relations(wfSecond))
	assert.Equal(t, []relation{{roleTranche, module, 300, 2, "0"}}, env.relations(wfLast))
	assert.Equal(t, typeWaterfall, env.storedRelations(wfLast)[0].GetContractType())

	for _, user := range [][]byte{wfRescue, wfFirst, wfSecond, wfLast} {
		assert.Equal(t, typeUser, env.typeOf(user))
	}

	assert.Equal(t, chain.KindWaterfallModule, env.tracked[string(wfModule)])
	require.NotNil(t, env.catalog[string(wfModule)])
	assert.Equal(t, typeWaterfall, env.catalog[string(wfModule)].GetType())

	// Events: one on the module, one per recipient that derives from it.
	createID := "cwme-" + txHex(1) + "-4"
	addedID := "add-" + createID + "-" + hexAddress(wfSecond)

	create := env.event(wfModule, createID)
	assert.Equal(t, activity.CreateWaterfallModule, create.Type)
	assert.Empty(t, create.Data)
	assert.Len(t, env.childIDs(createID), 3)
	assert.Equal(t, []string{createID}, env.eventIDs(wfModule))
	assert.Equal(t, uint32(3), env.storedLine(create.Event).GetCount())

	added := env.event(wfSecond, addedID)
	assert.Equal(t, activity.WaterfallRecipientAdded, added.Type)
	assert.Empty(t, added.Data)
	assert.Equal(t, wfModule, added.UpstreamAccount)
	assert.Equal(t, createID, added.upstreamID)
	assert.Equal(t, wfModule, env.storedLine(added.Event).GetContract())
	assert.Equal(t, typeWaterfall, env.storedLine(added.Event).GetContractType())
	assert.Empty(t, env.eventIDs(wfRescue), "the non-waterfall recipient gets no event")
}

// Without a non-waterfall recipient, and with one address in two tranches.
func TestCreateWaterfallModuleSharedRecipient(t *testing.T) {
	env := newTestEnv(t)
	env.run(createWaterfallStep(zeroAddress, addresses(wfFirst, wfSecond, wfFirst), 100, 300))

	module := hexAddress(wfModule)

	// The zero address gets an account, as in the dump, but no relation.
	assert.Equal(t, typeUser, env.typeOf(zeroAddress))
	assert.Empty(t, env.relations(zeroAddress))
	assert.Equal(t, zeroAddress, env.account(wfModule).Waterfall().GetNonWaterfallRecipient())

	assert.Equal(t, []relation{
		{roleTranche, module, 300, 0, "0"},
		{roleTranche, module, 300, 2, "0"},
	}, env.relations(wfFirst))

	// The added event's id has no position: one event for both tranches.
	createID := "cwme-" + txHex(1) + "-4"
	assert.Equal(t, []string{"add-" + createID + "-" + hexAddress(wfFirst)}, env.eventIDs(wfFirst))
	assert.Len(t, env.childIDs(createID), 2)
	assert.Equal(t, uint32(2), env.storedLine(env.event(wfModule, createID).Event).GetCount())
}

func TestWaterfallFunds(t *testing.T) {
	env := newTestEnv(t)
	env.run(threeTranches())

	module := hexAddress(wfModule)

	// A payout of zero: a line and a distributed sum of zero, nothing else.
	env.run(waterfallFundsStep(310, 2))

	assert.Equal(t, "0", totalClaimed(env))
	assert.Equal(t, []string{"0", "0", "0"}, claimed(t, env))
	assert.Equal(t, "0 0 0 0 0", env.sums(wfModule, wfToken))

	zero := env.event(wfModule, "wfe-"+txHex(2)+"-7")
	assert.Equal(t, "amount=0", dataOf(zero))
	assert.Empty(t, env.childIDs(zero.id))
	assert.Zero(t, env.storedLine(zero.Event).GetCount())
	assert.False(t, env.storedLine(zero.Event).GetDetail())
	assert.Equal(t, []string{module}, env.writes[len(env.writes)-1].afterFinish)

	// 60 stays inside the first tranche. A payout changes no role: the
	// relations stay as they are.
	env.run(waterfallFundsStep(320, 3, 60))

	assert.Equal(t, []string{"60", "0", "0"}, claimed(t, env))
	assert.Equal(t, "60", totalClaimed(env))
	assert.Equal(t, "0 0 0 0 60", env.sums(wfModule, wfToken))
	// The module pays directly: earned and withdrawn at once.
	assert.Equal(t, "60 60 0 0 0", env.sums(wfFirst, wfToken))
	assert.Nil(t, env.total(wfSecond, wfToken))
	// A waterfall is no split: it has no member list.
	assert.Empty(t, env.members(wfModule))
	assert.Equal(t, []relation{{roleNonWaterfall, module, 300, 0, "0"}}, env.relations(wfRescue))
	assert.Equal(t, []relation{{roleTranche, module, 300, 0, "0"}}, env.relations(wfFirst))
	assert.Equal(t, []relation{{roleTranche, module, 300, 1, "0"}}, env.relations(wfSecond))
	assert.Equal(t, []relation{{roleTranche, module, 300, 2, "0"}}, env.relations(wfLast))

	// Payouts of 100 and 250 in one log: 40 fill the first tranche, 200 the
	// second, 110 reach the residual.
	env.run(waterfallFundsStep(330, 4, 100, 250))

	assert.Equal(t, []string{"100", "200", "110"}, claimed(t, env))
	assert.Equal(t, "410", totalClaimed(env))
	assert.Equal(t, "0 0 0 0 410", env.sums(wfModule, wfToken))
	assert.Equal(t, "100 100 0 0 0", env.sums(wfFirst, wfToken))
	assert.Equal(t, "200 200 0 0 0", env.sums(wfSecond, wfToken))
	assert.Equal(t, "110 110 0 0 0", env.sums(wfLast, wfToken))

	fundsID := "wfe-" + txHex(4) + "-7"
	receiveID := "rec-" + fundsID + "-" + hexAddress(wfSecond)

	funds := env.event(wfModule, fundsID)
	assert.Equal(t, activity.WaterfallFunds, funds.Type)
	assert.Equal(t, "amount=350", dataOf(funds))
	assert.Equal(t, wfToken, funds.Token, "the event does not name the token; the line needs it")
	assert.Len(t, env.childIDs(fundsID), 3)

	// The module's line: its token and the amount, the recipients paid in
	// the detail.
	line := env.storedLine(funds.Event)
	assert.Equal(t, uint32(3), line.GetCount())
	require.Len(t, line.GetAmounts(), 1)
	assert.Equal(t, "350", amountOf(line.GetAmounts()[0].GetAmount()).String())

	paid, err := env.account(wfModule).Detail(t.Context(), line.GetSeq())
	require.NoError(t, err)
	require.Len(t, paid.GetDistribution().GetPayments(), 3)
	assert.Equal(t, wfFirst, paid.GetDistribution().GetPayments()[0].GetRecipient())
	assert.Equal(t, "40", amountOf(paid.GetDistribution().GetPayments()[0].GetAmount()).String())

	receive := env.event(wfSecond, receiveID)
	assert.Equal(t, activity.ReceiveWaterfallFunds, receive.Type)
	assert.Equal(t, "amount=200 token="+hexAddress(wfToken), dataOf(receive))
	assert.Equal(t, wfModule, receive.UpstreamAccount)
	assert.Equal(t, fundsID, receive.upstreamID)
	assert.Equal(t, "amount=40 token="+hexAddress(wfToken),
		dataOf(env.event(wfFirst, "rec-"+fundsID+"-"+hexAddress(wfFirst))))

	// Full tranches are passed over.
	env.run(waterfallFundsStep(340, 5, 5))

	assert.Equal(t, []string{"100", "200", "115"}, claimed(t, env))
	assert.Equal(t, []relation{{roleNonWaterfall, module, 300, 0, "0"}}, env.relations(wfRescue))
	assert.Equal(t, []relation{{roleTranche, module, 300, 0, "0"}}, env.relations(wfFirst))
	assert.Equal(t, []relation{{roleTranche, module, 300, 1, "0"}}, env.relations(wfSecond))
	assert.Equal(t, []relation{{roleTranche, module, 300, 2, "0"}}, env.relations(wfLast))
	assert.Len(t, env.childIDs("wfe-"+txHex(5)+"-7"), 1)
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
	assert.Equal(t, "800 800 0 0 0", env.sums(wfFirst, wfToken))
	assert.Equal(t, "amount=700 token="+hexAddress(wfToken), dataOf(env.event(wfFirst, receiveID)))
	assert.Len(t, env.childIDs(fundsID), 2)
	assert.Equal(t, uint32(2), env.storedLine(env.event(wfModule, fundsID).Event).GetCount())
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

	assert.Equal(t, "0", totalClaimed(env))
	assert.Equal(t, []string{"0", "0", "0"}, claimed(t, env))

	assert.Equal(t, "0 0 0 0 75", env.sums(wfModule, wfOther))
	assert.Nil(t, env.total(wfModule, wfToken))
	// A direct transfer: earned and withdrawn at once.
	assert.Equal(t, "75 75 0 0 0", env.sums(wfRescue, wfOther))

	// No role changed.
	assert.Equal(t, []relation{{roleNonWaterfall, module, 300, 0, "0"}}, env.relations(wfRescue))

	// The two events name each other as upstream event.
	recoverID := "rnwfe-" + txHex(2) + "-9"
	receiveID := "rec-" + recoverID + "-" + hexAddress(wfRescue)

	recovered := env.event(wfModule, recoverID)
	assert.Equal(t, activity.RecoverNonWaterfallFunds, recovered.Type)
	assert.Equal(t, "amount=70 nonWaterfallToken="+hexAddress(wfOther), dataOf(recovered))
	assert.Equal(t, wfRescue, recovered.UpstreamAccount)
	assert.Equal(t, receiveID, recovered.upstreamID)
	assert.Equal(t, []string{receiveID}, env.childIDs(recoverID))

	received := env.event(wfRescue, receiveID)
	assert.Equal(t, activity.ReceiveNonWaterfallFunds, received.Type)
	assert.Empty(t, received.Data)
	assert.Equal(t, wfModule, received.UpstreamAccount)
	assert.Equal(t, recoverID, received.upstreamID)
	assert.Equal(t, []string{recoverID}, env.childIDs(receiveID))
	assert.Same(t, received.Event, recovered.Upstream)
	assert.Same(t, recovered.Event, received.Upstream)

	// The module's line names the receiver, the receiver's the module; both
	// show the token and the amount.
	line := env.storedLine(recovered.Event)
	assert.Equal(t, wfRescue, line.GetParty())
	assert.Equal(t, "70", amountOf(line.GetAmounts()[0].GetAmount()).String())

	line = env.storedLine(received.Event)
	assert.Equal(t, wfModule, line.GetContract())
	assert.Equal(t, "70", amountOf(line.GetAmounts()[0].GetAmount()).String())

	// A recipient the handlers have not seen gets events and amounts but no
	// account: the mapping creates none here.
	env.run(recoverStep(330, 4, wfOther, "1"))
	assert.Nil(t, env.account(wfOther).Info())
	assert.Equal(t, "1 1 0 0 0", env.sums(wfOther, wfOther))
	assert.Len(t, env.eventIDs(wfOther), 1)
}

func TestWaterfallErrors(t *testing.T) {
	residualLess := func(t *testing.T, env *testEnv) {
		t.Helper()

		// A waterfall whose residual tranche is missing cannot come from the
		// factory; it is written directly.
		txn := env.begin()
		module, err := txn.Account(t.Context(), wfModule)
		require.NoError(t, err)

		module.SetInfo(&splitspb.Account{Type: typeWaterfall, CreatedBlock: 300})
		module.SetContract(&splitspb.Waterfall{
			Token: module.Token(wfToken), NonWaterfallRecipient: zeroAddress,
			Tranches: []*splitspb.Tranche{{Size: []byte{10}, Recipient: wfFirst}},
		})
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

	waterfall := env.account(wfModule).Waterfall()
	require.NotNil(t, waterfall)
	assert.Equal(t, parentRecoup, env.account(wfModule).Info().GetParent())
	require.Len(t, waterfall.GetTranches(), 2)
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, waterfall.GetTranches()[0].GetRecipientType())

	require.NotNil(t, env.account(v1Split).Split())
	assert.Equal(t, parentRecoup, env.account(v1Split).Info().GetParent())
	assert.Len(t, env.members(v1Split), 3)
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, env.typeOf(v1Split))

	assert.Nil(t, env.account(v1Carol).Split())
	assert.Equal(t, []relation{
		{roleRecipient, hexAddress(v1Split), 300, 2, "200000"},
		{roleTranche, module, 300, 1, "0"},
	}, env.relations(v1Carol))

	// The relations name the construction their contract is a part of. It
	// was set by the last log of the transaction; the roles began before.
	assert.Equal(t, []splitspb.ParentKind{parentRecoup, parentRecoup}, parents(env, v1Carol))
	assert.Equal(t, []splitspb.ParentKind{parentRecoup}, parents(env, wfRescue))
	assert.Equal(t, []splitspb.ParentKind{parentRecoup}, parents(env, v1Controller))

	// CreateRecoup saves no event and touches no account.
	assert.False(t, env.exists(wfRecoup))
	assert.Equal(t, []string{"cwme-" + txHex(1) + "-4"}, env.eventIDs(wfModule))

	// A second CreateRecoup in a later block changes nothing: no file is
	// written.
	again := recoup
	again.log = testLog(wfRecoup, 400, 2, 5)
	env.run(again)

	assert.Empty(t, env.writes[len(env.writes)-1].keys)
	assert.Equal(t, []relation{{roleNonWaterfall, module, 300, 0, "0"}}, env.relations(wfRescue))
	assert.Equal(t, []relation{{roleControl, hexAddress(v1Split), 300, 0, "0"}},
		env.relations(v1Controller))
}

// The parent arrives in a later block than the creation: the roles keep the
// block they began in, and the relations of everybody who holds one in the
// module or in the split name the parent.
func TestCreateRecoupLater(t *testing.T) {
	env := newTestEnv(t)
	env.run(
		createSplitStep(),
		createWaterfallStep(wfRescue, addresses(v1Split, wfLast), 100),
	)

	assert.Equal(t, []splitspb.ParentKind{0}, parents(env, wfRescue))

	env.run(step{
		log: testLog(wfRecoup, 350, 2, 5), apply: handleCreateRecoup,
		args: args("waterfallModule", wfModule),
	})

	module := hexAddress(wfModule)
	split := hexAddress(v1Split)

	assert.Equal(t, parentRecoup, env.account(wfModule).Info().GetParent())
	assert.Equal(t, parentRecoup, env.account(v1Split).Info().GetParent())

	assert.Equal(t, []relation{{roleNonWaterfall, module, 300, 0, "0"}}, env.relations(wfRescue))
	assert.Equal(t, []relation{{roleTranche, module, 300, 0, "0"}}, env.relations(v1Split))
	assert.Equal(t, []relation{{roleTranche, module, 300, 1, "0"}}, env.relations(wfLast))
	assert.Equal(t, []relation{{roleControl, split, 100, 0, "0"}}, env.relations(v1Controller))
	assert.Equal(t, []relation{{roleRecipient, split, 100, 0, "500000"}}, env.relations(v1Alice))

	for _, holder := range [][]byte{wfRescue, v1Split, wfLast, v1Controller, v1Alice} {
		assert.Equal(t, []splitspb.ParentKind{parentRecoup}, parents(env, holder),
			"relation of %s", hexAddress(holder))
	}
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
			env.run(test.step)

			batch := env.writes[len(env.writes)-1]

			sort.Strings(test.written)
			assert.Equal(t, test.written, batch.byHandlers)
			assert.Equal(t, batch.byHandlers, batch.afterFinish, "accounts written when the batch is finished")

			owners := make(map[string]struct{}, len(batch.keys))
			for _, key := range batch.keys {
				owners[ownerOf(key)] = struct{}{}
			}

			assert.Len(t, owners, len(test.written))

			for _, address := range test.written {
				assert.Contains(t, owners, address)
			}
		})
	}
}
