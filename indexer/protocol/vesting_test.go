package protocol

import (
	"math/big"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// Test addresses of the vesting scenario.
var (
	vestFactory     = a(0x71)
	vestModule      = a(0x72)
	vestBeneficiary = a(0x73)
	vestToken       = a(0x74)
)

// createVestingModuleStep creates the scenario's module in block 200,
// transaction 1, log 3.
func createVestingModuleStep() step {
	return step{
		log:   testLog(vestFactory, 200, 1, 3),
		apply: handleCreateVestingModule,
		args: args("vestingModule", vestModule, "beneficiary", vestBeneficiary,
			"vestingPeriod", big10("31536000")),
	}
}

func createVestingStreamStep(block uint64, tx byte, id int64, token []byte, amount string) step {
	return step{
		log:   testLog(vestModule, block, tx, 1),
		apply: handleCreateVestingStream,
		args:  args("id", big.NewInt(id), "token", token, "amount", big10(amount)),
	}
}

func releaseVestingStreamStep(block uint64, tx byte, id int64, amount string) step {
	return step{
		log:   testLog(vestModule, block, tx, 2),
		apply: handleReleaseFromVestingStream,
		args:  args("id", big.NewInt(id), "amount", big10(amount)),
	}
}

const roleBeneficiary = splitspb.Role_ROLE_BENEFICIARY

func TestCreateVestingModule(t *testing.T) {
	env := newTestEnv(t)
	env.run(createVestingModuleStep())

	account := env.account(vestModule)
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_VESTING, account.Type())
	assert.Equal(t, uint64(200), account.Info().GetCreatedBlock())
	assert.Equal(t, splitspb.ParentKind_PARENT_KIND_UNSPECIFIED, account.Info().GetParent())

	vesting := account.Vesting()
	require.NotNil(t, vesting)
	assert.Equal(t, "31536000", amountOf(vesting.GetPeriod()).String())
	assert.Equal(t, vestBeneficiary, vesting.GetBeneficiary())
	assert.Equal(t, typeUser, vesting.GetBeneficiaryType())
	assert.Empty(t, vesting.GetStreams())

	assert.Equal(t, typeUser, env.typeOf(vestBeneficiary))
	assert.Equal(t, []relation{
		{roleBeneficiary, hexAddress(vestModule), 200, 0, "0"},
	}, env.relations(vestBeneficiary))
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_VESTING,
		env.storedRelations(vestBeneficiary)[0].GetContractType())

	// The module is followed and filed in the catalog.
	assert.Equal(t, chain.KindVestingModule, env.tracked[string(vestModule)])
	require.NotNil(t, env.catalog[string(vestModule)])
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_VESTING,
		env.catalog[string(vestModule)].GetType())
	assert.Equal(t, uint64(200), env.catalog[string(vestModule)].GetCreatedBlock())

	id := "cvme-" + txHex(1) + "-3"
	assert.Equal(t, []string{id}, env.eventIDs(vestModule))

	event := env.event(vestModule, id)
	assert.Equal(t, activity.CreateVestingModule, event.Type)
	assert.Empty(t, event.Data)
	assert.Empty(t, event.UpstreamAccount)
	assert.Empty(t, env.eventIDs(vestBeneficiary))
	assert.False(t, env.exists(vestFactory), "the factory is not an account")
}

// A beneficiary that was a contract before keeps its type.
func TestCreateVestingModuleForSplit(t *testing.T) {
	env := newTestEnv(t)

	create := createVestingModuleStep()
	create.args = args("vestingModule", vestModule, "beneficiary", v1Split,
		"vestingPeriod", big10("1"))
	env.run(createSplitStep(), create)

	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, env.typeOf(v1Split))
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT,
		env.account(vestModule).Vesting().GetBeneficiaryType())
	assert.Equal(t, []relation{
		{roleBeneficiary, hexAddress(vestModule), 200, 0, "0"},
	}, env.relations(v1Split))
}

// A module deployed to an address that was seen before, as a recipient of a
// split (the dump has such modules on Optimism and Arbitrum): the account
// keeps the block it was first seen in, the beneficiary's role begins with
// the deployment, and the split shows the new type next to its member.
func TestCreateVestingModuleAtKnownAddress(t *testing.T) {
	env := newTestEnv(t)

	split := createSplitStep()
	split.args = args("split", v1Split, "accounts", addresses(v1Alice, vestModule),
		"percentAllocations", numbers(500000, 500000),
		"distributorFee", big10("0"), "controller", zeroAddress)
	env.run(split)

	require.Equal(t, typeUser, env.typeOf(vestModule))
	require.Equal(t, typeUser, env.members(v1Split)[0].Type)

	env.run(createVestingModuleStep())

	info := env.account(vestModule).Info()
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_VESTING, info.GetType())
	assert.Equal(t, uint64(100), info.GetCreatedBlock())

	require.NotNil(t, env.catalog[string(vestModule)])
	assert.Equal(t, uint64(100), env.catalog[string(vestModule)].GetCreatedBlock())
	assert.Equal(t, chain.KindVestingModule, env.tracked[string(vestModule)])

	assert.Equal(t, []relation{
		{roleBeneficiary, hexAddress(vestModule), 200, 0, "0"},
	}, env.relations(vestBeneficiary))

	// The address turned from a user into a contract: the split it is a
	// member of is found through its relations and shows the type. The
	// line it got as a user keeps the type of then.
	members := env.members(v1Split)
	assert.Equal(t, hexAddress(vestModule), members[0].Address)
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_VESTING, members[0].Type)
	assert.Equal(t, typeUser, members[1].Type)
	assert.Contains(t, env.writes[len(env.writes)-1].afterFinish, hexAddress(v1Split))
	assert.NotContains(t, env.writes[len(env.writes)-1].byHandlers, hexAddress(v1Split))

	detail, err := env.account(v1Split).Detail(t.Context(), &splitspb.Line{})
	require.NoError(t, err)
	assert.Equal(t, typeUser, detail.GetSplitChange().GetAdded()[1].GetType())
}

// streamsOf returns the stored streams of a module as
// "id token total start claimed".
func streamsOf(env *testEnv, module []byte) []string {
	account := env.account(module)
	out := make([]string, 0, 2)

	for _, stream := range account.Vesting().GetStreams() {
		out = append(out, strconv.FormatUint(stream.GetId(), 10)+" "+
			hexAddress(account.TokenAddress(stream.GetToken()))+" "+
			amountOf(stream.GetTotal()).String()+" "+
			strconv.FormatUint(stream.GetStartTime(), 10)+" "+
			amountOf(stream.GetClaimed()).String())
	}

	return out
}

func TestVestingStreams(t *testing.T) {
	env := newTestEnv(t)
	env.run(createVestingModuleStep())

	// Stream 1 is created before stream 0: the settings keep them in order
	// of their ids.
	txn := env.begin()
	require.NoError(t, applyStep(txn, createVestingStreamStep(210, 2, 1, vestToken, "900")))
	require.NoError(t, applyStep(txn, createVestingStreamStep(211, 3, 0, zeroAddress, "0")))
	assert.Equal(t, []string{hexAddress(vestToken), hexAddress(zeroAddress)}, txn.tokenReads)
	env.commit(txn)

	assert.Equal(t, uint64(200), env.account(vestModule).Info().GetCreatedBlock())
	assert.Equal(t, []string{
		"0 " + hexAddress(zeroAddress) + " 0 1700000211 0",
		"1 " + hexAddress(vestToken) + " 900 1700000210 0",
	}, streamsOf(env, vestModule))

	// A stream changes no role: the beneficiary's files are not written.
	assert.Equal(t, vestBeneficiary, env.account(vestModule).Vesting().GetBeneficiary())
	assert.Equal(t, []relation{
		{roleBeneficiary, hexAddress(vestModule), 200, 0, "0"},
	}, env.relations(vestBeneficiary))
	assert.Equal(t, []string{hexAddress(vestModule)}, env.writes[len(env.writes)-1].afterFinish)

	created := env.event(vestModule, "cvse-"+txHex(2)+"-1")
	assert.Equal(t, activity.CreateVestingStream, created.Type)
	assert.Equal(t, "amount=900 token="+hexAddress(vestToken), dataOf(created))
	assert.Equal(t, "amount=0 token="+hexAddress(zeroAddress),
		dataOf(env.event(vestModule, "cvse-"+txHex(3)+"-1")))
	assert.Equal(t, "900", amountOf(env.storedLine(created.Event).GetAmounts()[0].GetAmount()).String())

	// Two releases of stream 1 add up.
	env.run(
		releaseVestingStreamStep(220, 4, 1, "100"),
		releaseVestingStreamStep(230, 5, 1, "250"),
	)

	assert.Equal(t, []string{
		"0 " + hexAddress(zeroAddress) + " 0 1700000211 0",
		"1 " + hexAddress(vestToken) + " 900 1700000210 350",
	}, streamsOf(env, vestModule))

	releaseID := "rvfe-" + txHex(5) + "-2"
	receiveID := "rec-" + releaseID + "-" + hexAddress(vestBeneficiary)

	release := env.event(vestModule, releaseID)
	assert.Equal(t, activity.ReleaseVestingFunds, release.Type)
	assert.Equal(t, "amount=250 token="+hexAddress(vestToken), dataOf(release))
	assert.Equal(t, []string{receiveID}, env.childIDs(releaseID))

	released := env.storedLine(release.Event)
	assert.Equal(t, vestBeneficiary, released.GetParty())
	assert.Equal(t, "250", amountOf(released.GetAmounts()[0].GetAmount()).String())

	receive := env.event(vestBeneficiary, receiveID)
	assert.Equal(t, activity.ReceiveVestedFunds, receive.Type)
	assert.Empty(t, receive.Data)
	assert.Equal(t, vestModule, receive.UpstreamAccount)
	assert.Equal(t, releaseID, receive.upstreamID)
	assert.Same(t, release.Event, receive.Upstream)

	// The beneficiary's line shows the amount of the release it derives
	// from.
	received := env.storedLine(receive.Event)
	assert.Equal(t, vestModule, received.GetContract())
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_VESTING, received.GetContractType())
	assert.Equal(t, "250", amountOf(received.GetAmounts()[0].GetAmount()).String())

	assert.Len(t, env.eventIDs(vestBeneficiary), 2)
	// A release is no earning in the books: the mapping keeps no amounts.
	assert.Nil(t, env.total(vestBeneficiary, vestToken))
}

// "new VestingStream(id)" replaces a stream of the same id.
func TestCreateVestingStreamAgain(t *testing.T) {
	env := newTestEnv(t)
	env.run(
		createVestingModuleStep(),
		createVestingStreamStep(210, 2, 0, vestToken, "900"),
		releaseVestingStreamStep(220, 3, 0, "100"),
		createVestingStreamStep(230, 4, 0, zeroAddress, "5"),
	)

	assert.Equal(t, []string{"0 " + hexAddress(zeroAddress) + " 5 1700000230 0"},
		streamsOf(env, vestModule))
}

func TestVestingErrors(t *testing.T) {
	tooLarge := new(big.Int).Lsh(bigOne, 64)

	tests := []struct {
		name string
		// setup runs in a batch of its own before the failing step.
		setup []step
		step  step
		want  error
	}{
		{
			name: "stream of an address without an account",
			step: createVestingStreamStep(210, 2, 0, vestToken, "1"),
			want: ErrNoAccount,
		},
		{
			name: "stream of an account that is no vesting module",
			setup: []step{{
				log:   testLog(testSplitMain, 100, 1, 5),
				apply: handleCreateSplit,
				args: args("split", vestModule, "accounts", addresses(v1Alice, v1Bob),
					"percentAllocations", numbers(500000, 500000),
					"distributorFee", big10("0"), "controller", zeroAddress),
			}},
			step: createVestingStreamStep(210, 2, 0, vestToken, "1"),
			want: ErrNoVesting,
		},
		{
			name: "release from an address that is no vesting module",
			step: releaseVestingStreamStep(210, 2, 0, "1"),
			want: ErrNoVesting,
		},
		{
			name:  "release from a stream that does not exist",
			setup: []step{createVestingModuleStep(), createVestingStreamStep(205, 2, 0, vestToken, "9")},
			step:  releaseVestingStreamStep(210, 3, 1, "1"),
			want:  ErrNoVestingStream,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := newTestEnv(t)
			if len(test.setup) > 0 {
				env.run(test.setup...)
			}

			require.ErrorIs(t, applyStep(env.begin(), test.step), test.want)
		})
	}

	t.Run("stream id beyond 64 bits", func(t *testing.T) {
		env := newTestEnv(t)
		env.run(createVestingModuleStep())

		create := createVestingStreamStep(210, 2, 0, vestToken, "1")
		create.args = args("id", tooLarge, "token", vestToken, "amount", big10("1"))
		require.Error(t, applyStep(env.begin(), create))

		release := releaseVestingStreamStep(210, 2, 0, "1")
		release.args = args("id", tooLarge, "amount", big10("1"))
		require.Error(t, applyStep(env.begin(), release))
	})

	t.Run("arguments of the wrong type", func(t *testing.T) {
		env := newTestEnv(t)

		create := createVestingModuleStep()
		create.args = args("vestingModule", vestModule, "beneficiary", "nobody",
			"vestingPeriod", big10("1"))
		require.Error(t, applyStep(env.begin(), create))

		create.args = args("vestingModule", vestModule, "beneficiary", vestBeneficiary)
		require.Error(t, applyStep(env.begin(), create))
	})
}
