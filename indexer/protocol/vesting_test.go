package protocol

import (
	"math/big"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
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

func TestCreateVestingModule(t *testing.T) {
	env := newTestEnv(t)
	env.run(createVestingModuleStep())

	state := env.snapshot(vestModule).State
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_VESTING, state.Type())
	assert.Equal(t, uint64(200), state.Account().GetCreatedBlock())

	vesting := state.Vesting()
	require.NotNil(t, vesting)
	assert.Equal(t, "31536000", amountOf(vesting.GetPeriod()).String())
	assert.Equal(t, vestBeneficiary, vesting.GetBeneficiary())
	assert.Equal(t, spxpb.ParentEntityType_PARENT_ENTITY_TYPE_UNSPECIFIED, vesting.GetParent())
	assert.Empty(t, vesting.GetStreams())

	assert.Equal(t, typeUser, env.snapshot(vestBeneficiary).State.Type())
	assert.Equal(t, []relation{
		{spxpb.Role_ROLE_BENEFICIARY, hexAddress(vestModule), 200, 0, "0"},
	}, env.relations(vestBeneficiary))

	// The module is followed and filed in the contract registry.
	assert.Equal(t, chain.KindVestingModule, env.tracked[string(vestModule)])
	require.NotNil(t, env.registry[string(vestModule)])
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_VESTING,
		env.registry[string(vestModule)].GetType())
	assert.Equal(t, uint64(200), env.registry[string(vestModule)].GetCreatedBlock())

	id := "cvme-" + txHex(1) + "-3"
	assert.Equal(t, []string{id}, env.eventIDs(vestModule))

	event := env.event(vestModule, id)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_CREATE_VESTING_MODULE, event.GetType())
	assert.Equal(t, "<none>", dataOf(event))
	assert.Empty(t, event.GetUpstreamAccount())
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

	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, env.snapshot(v1Split).State.Type())
	assert.Equal(t, []relation{
		{spxpb.Role_ROLE_BENEFICIARY, hexAddress(vestModule), 200, 0, "0"},
	}, env.relations(v1Split))
}

// A module deployed to an address that was seen before, as a recipient of a
// split (the dump has such modules on Optimism and Arbitrum): the account
// keeps the block it was first seen in, the module's relation carries the
// block of the deployment.
func TestCreateVestingModuleAtKnownAddress(t *testing.T) {
	env := newTestEnv(t)

	split := createSplitStep()
	split.args = args("split", v1Split, "accounts", addresses(v1Alice, vestModule),
		"percentAllocations", numbers(500000, 500000),
		"distributorFee", big10("0"), "controller", zeroAddress)
	env.run(split)

	require.Equal(t, typeUser, env.snapshot(vestModule).State.Type())

	env.run(createVestingModuleStep())

	account := env.snapshot(vestModule).State.Account()
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_VESTING, account.GetType())
	assert.Equal(t, uint64(100), account.GetCreatedBlock())
	assert.Equal(t, uint64(200), account.GetLatestBlock())
	assert.Equal(t, uint64(1_700_000_200), account.GetLatestActivity())

	require.NotNil(t, env.registry[string(vestModule)])
	assert.Equal(t, uint64(100), env.registry[string(vestModule)].GetCreatedBlock())
	assert.Equal(t, chain.KindVestingModule, env.tracked[string(vestModule)])

	assert.Equal(t, []relation{
		{spxpb.Role_ROLE_BENEFICIARY, hexAddress(vestModule), 200, 0, "0"},
	}, env.relations(vestBeneficiary))
}

func TestVestingStreams(t *testing.T) {
	env := newTestEnv(t)
	env.run(createVestingModuleStep())

	// Stream 1 is created before stream 0: the record keeps them in order
	// of their ids.
	txn := env.begin()
	require.NoError(t, applyStep(txn, createVestingStreamStep(210, 2, 1, vestToken, "900")))
	require.NoError(t, applyStep(txn, createVestingStreamStep(211, 3, 0, zeroAddress, "0")))
	assert.Equal(t, []string{hexAddress(vestToken), hexAddress(zeroAddress)}, txn.tokenReads)
	env.commit(txn)

	state := env.snapshot(vestModule).State
	assert.Equal(t, uint64(211), state.Account().GetLatestBlock())
	assert.Equal(t, uint64(200), state.Account().GetCreatedBlock())

	streams := state.Vesting().GetStreams()
	require.Len(t, streams, 2)
	assert.Equal(t, uint64(0), streams[0].GetStreamId())
	assert.Equal(t, zeroAddress, streams[0].GetToken())
	assert.Equal(t, "0", amountOf(streams[0].GetTotalAmount()).String())
	assert.Equal(t, uint64(1_700_000_211), streams[0].GetStartTime())
	assert.Equal(t, uint64(1), streams[1].GetStreamId())
	assert.Equal(t, vestToken, streams[1].GetToken())
	assert.Equal(t, "900", amountOf(streams[1].GetTotalAmount()).String())
	assert.Equal(t, uint64(1_700_000_210), streams[1].GetStartTime())
	assert.Equal(t, "0", amountOf(streams[1].GetClaimedAmount()).String())

	// The module's own row did not change: the beneficiary's relation keeps
	// the block of the creation.
	assert.Equal(t, vestBeneficiary, state.Vesting().GetBeneficiary())
	assert.Equal(t, []relation{
		{spxpb.Role_ROLE_BENEFICIARY, hexAddress(vestModule), 200, 0, "0"},
	}, env.relations(vestBeneficiary))

	created := env.event(vestModule, "cvse-"+txHex(2)+"-1")
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_CREATE_VESTING_STREAM, created.GetType())
	assert.Equal(t, `{"token":"`+hexAddress(vestToken)+`","amount":"900"}`, dataOf(created))
	assert.Equal(t, `{"token":"`+hexAddress(zeroAddress)+`","amount":"0"}`,
		dataOf(env.event(vestModule, "cvse-"+txHex(3)+"-1")))

	// Two releases of stream 1 add up.
	env.run(
		releaseVestingStreamStep(220, 4, 1, "100"),
		releaseVestingStreamStep(230, 5, 1, "250"),
	)

	state = env.snapshot(vestModule).State
	assert.Equal(t, uint64(230), state.Account().GetLatestBlock())

	streams = state.Vesting().GetStreams()
	require.Len(t, streams, 2)
	assert.Equal(t, "0", amountOf(streams[0].GetClaimedAmount()).String())
	assert.Equal(t, "350", amountOf(streams[1].GetClaimedAmount()).String())
	assert.Equal(t, "900", amountOf(streams[1].GetTotalAmount()).String())

	releaseID := "rvfe-" + txHex(5) + "-2"
	receiveID := "rec-" + releaseID + "-" + hexAddress(vestBeneficiary)

	release := env.event(vestModule, releaseID)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RELEASE_VESTING_FUNDS, release.GetType())
	assert.Equal(t, `{"token":"`+hexAddress(vestToken)+`","amount":"250"}`, dataOf(release))
	require.Len(t, release.GetChildren(), 1)
	assert.Equal(t, receiveID, release.GetChildren()[0].ID())
	assert.Equal(t, vestBeneficiary, release.GetChildren()[0].GetAccount())

	receive := env.event(vestBeneficiary, receiveID)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_VESTED_FUNDS, receive.GetType())
	assert.Equal(t, "<none>", dataOf(receive))
	assert.Equal(t, vestModule, receive.GetUpstreamAccount())
	assert.Equal(t, releaseID, receive.UpstreamID())
	assert.Equal(t, vestModule, receive.GetUpstreamEvent().GetAccount())
	assert.Equal(t, dataOf(release), dataOf(receive.GetUpstreamEvent()))

	assert.Len(t, env.eventIDs(vestBeneficiary), 2)
	// A release is no earning in the books: the mapping keeps no amounts.
	assert.Equal(t, "", env.amount(vestBeneficiary, kindEarnings, vestModule, vestToken))
	assert.Equal(t, "", env.amount(vestBeneficiary, kindWithdrawn, vestModule, vestToken))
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

	streams := env.snapshot(vestModule).State.Vesting().GetStreams()
	require.Len(t, streams, 1)
	assert.Equal(t, zeroAddress, streams[0].GetToken())
	assert.Equal(t, "5", amountOf(streams[0].GetTotalAmount()).String())
	assert.Equal(t, "0", amountOf(streams[0].GetClaimedAmount()).String())
	assert.Equal(t, uint64(1_700_000_230), streams[0].GetStartTime())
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
