package protocol

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// The files a chain's logs give must not depend on how the logs were
// grouped into batches: every fixture is run once with a batch per block
// and once with all its logs in one batch, and the two stores must hold the
// same files, byte for byte.
func TestFilesDoNotDependOnBatches(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "*.json"))
	require.NoError(t, err)
	require.NotEmpty(t, files)

	for _, file := range files {
		raw, err := os.ReadFile(file)
		require.NoError(t, err)

		fx := &fixture{}
		require.NoError(t, json.Unmarshal(raw, fx), file)

		t.Run(filepath.Base(file), func(t *testing.T) {
			perBlock := dispatchFixture(t, fx)

			env := fixtureEnv(t, fx)
			txn := env.begin()

			for _, logs := range fixtureBlocks(t, fx) {
				txn.block = logs[0].Block

				for i := range logs {
					_, err := Dispatch(t.Context(), txn, &logs[i])
					require.NoError(t, err)
				}
			}

			env.commit(txn)

			keys := func(store *memory) []string {
				out := make([]string, 0, len(store.objects))
				for key := range store.objects {
					out = append(out, key)
				}

				sort.Strings(out)

				return out
			}

			require.Equal(t, keys(perBlock.store), keys(env.store))

			for key, file := range perBlock.store.objects {
				assert.Equal(t, file, env.store.objects[key], "file %s", key)
			}
		})
	}
}

// A role that begins and ends inside one batch is a relation all the same:
// it began in the block of the log that gave it and it ended.
func TestRoleBeginsAndEndsInOneBatch(t *testing.T) {
	env := newTestEnv(t)
	env.run(
		createSplitStep(),
		step{
			log:   testLog(testSplitMain, 200, 2, 9),
			apply: handleUpdateSplit,
			args: args("split", v1Split, "accounts", addresses(v1Alice, v1Bob),
				"percentAllocations", numbers(500000, 500000), "distributorFee", big10("0")),
		},
		step{
			log:   testLog(testSplitMain, 300, 3, 1),
			apply: handleUpdateSplit,
			args: args("split", v1Split, "accounts", addresses(v1Alice, v1Bob, v1Carol),
				"percentAllocations", numbers(500000, 300000, 200000), "distributorFee", big10("0")),
		},
	)

	carols := env.storedRelations(v1Carol)
	require.Len(t, carols, 2)
	assert.True(t, carols[0].GetEnded())
	assert.Equal(t, uint64(100), carols[0].GetSinceBlock())
	assert.False(t, carols[1].GetEnded())
	assert.Equal(t, uint64(300), carols[1].GetSinceBlock())

	// Bob's share went up and down again; his role is the one of block 100.
	assert.Equal(t, []relation{{roleRecipient, hexAddress(v1Split), 100, 1, "300000"}}, env.relations(v1Bob))
	assert.Len(t, env.storedRelations(v1Bob), 1)
}

// An address that turns from a user into a contract: the files that show
// its type next to it are brought up to date, those of the contracts it has
// a role in. Lines keep the type of the time they were written.
func TestTypeOfAnAddressIsCarriedIntoContracts(t *testing.T) {
	var (
		env       = newTestEnv(t)
		subject   = a(0x5b)
		waterfall = a(0x71)
		vesting   = a(0x72)
		wallet    = a(0x73)
		token     = a(0xee)
	)

	env.run(
		// The subject is a recipient of a split,
		step{
			log:   testLog(testSplitMain, 100, 1, 1),
			apply: handleCreateSplit,
			args: args("split", v1Split, "accounts", addresses(v1Alice, subject),
				"percentAllocations", numbers(500000, 500000), "distributorFee", big10("0"),
				"controller", zeroAddress),
		},
		// the recipient of both tranches of a waterfall,
		step{
			log:   testLog(a(0xf1), 100, 1, 2),
			apply: handleCreateWaterfallModule,
			args: args("waterfallModule", waterfall, "token", token,
				"nonWaterfallRecipient", zeroAddress, "recipients", addresses(subject, subject),
				"thresholds", numbers(1000)),
		},
		// the beneficiary of a vesting module
		step{
			log:   testLog(a(0xf2), 100, 1, 3),
			apply: handleCreateVestingModule,
			args:  args("vestingModule", vesting, "beneficiary", subject, "vestingPeriod", big10("60")),
		},
		// and the pass-through account of a wallet.
		step{
			log:   testLog(a(0xf3), 100, 1, 4),
			apply: handleCreatePassThroughWallet,
			args:  args("passThroughWallet", wallet, "params", []any{v1Alice, false, subject}),
		},
	)

	shown := func() []splitspb.AccountType {
		module := env.account(waterfall).Waterfall()

		return []splitspb.AccountType{
			env.members(v1Split)[0].Type,
			module.GetTranches()[0].GetRecipientType(),
			module.GetTranches()[1].GetRecipientType(),
			env.account(vesting).Vesting().GetBeneficiaryType(),
			env.account(wallet).PassThroughWallet().GetPassThroughAccountType(),
		}
	}

	assert.Equal(t, hexAddress(subject), env.members(v1Split)[0].Address)
	assert.Equal(t, []splitspb.AccountType{typeUser, typeUser, typeUser, typeUser, typeUser}, shown())

	// The address becomes a split. Nothing else happens to the four
	// contracts in that batch.
	env.run(step{
		log:   testLog(testSplitMain, 200, 2, 1),
		apply: handleCreateSplit,
		args: args("split", subject, "accounts", addresses(v1Alice, v1Bob),
			"percentAllocations", numbers(500000, 500000), "distributorFee", big10("0"),
			"controller", zeroAddress),
	})

	const split = splitspb.AccountType_ACCOUNT_TYPE_SPLIT

	assert.Equal(t, split, env.typeOf(subject))
	assert.Equal(t, uint64(100), env.account(subject).Info().GetCreatedBlock(), "the account is as old as before")
	assert.Equal(t, []splitspb.AccountType{split, split, split, split, split}, shown())

	// The files of the four contracts were written for it, found through
	// the subject's relations.
	written := env.writes[len(env.writes)-1]
	for _, contract := range [][]byte{v1Split, waterfall, vesting, wallet} {
		assert.NotContains(t, written.byHandlers, hexAddress(contract))
		assert.Contains(t, written.afterFinish, hexAddress(contract))
	}

	// The split's line about its creation still shows a user.
	account, lines := env.lines(v1Split)
	require.Len(t, lines, 1)

	detail, err := account.Detail(t.Context(), lines[0].GetSeq())
	require.NoError(t, err)
	assert.Equal(t, typeUser, detail.GetSplitChange().GetAdded()[1].GetType())

	// A batch in which nothing changes its type writes none of them.
	env.run(distributeStep(300, 3, token, "1000", zeroAddress))

	written = env.writes[len(env.writes)-1]
	assert.Equal(t, written.byHandlers, written.afterFinish)
	assert.NotContains(t, written.afterFinish, hexAddress(waterfall))
}
