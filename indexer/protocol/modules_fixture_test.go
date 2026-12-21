package protocol

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// The fixtures of the vesting and waterfall modules carry, next to the rows
// every fixture has (fixtureExpect), the dump rows of the module itself.
// TestFixtures runs these files like all others and checks events, accounts,
// splits and amounts; TestModuleFixtures checks the module rows and the
// reverse lookups the importer derives from them.
type moduleFixture struct {
	Expect struct {
		Waterfalls     []waterfallRow     `json:"waterfalls"`
		Tranches       []trancheRow       `json:"tranches"`
		VestingModules []vestingModuleRow `json:"vestingModules"`
		VestingStreams []vestingStreamRow `json:"vestingStreams"`
	} `json:"expect"`
}

// waterfallRow is a row of waterfall_modules. Block is the lower bound of
// the row's block_range, here and in the other rows.
type waterfallRow struct {
	ID                    string  `json:"id"`
	Block                 uint64  `json:"block"`
	Parent                *string `json:"parent"`
	Token                 string  `json:"token"`
	TotalClaimedAmount    string  `json:"totalClaimedAmount"`
	NonWaterfallRecipient string  `json:"nonWaterfallRecipient"`
}

// trancheRow is a row of waterfall_tranches.
type trancheRow struct {
	ID            string  `json:"id"`
	Account       string  `json:"account"`
	Block         uint64  `json:"block"`
	StartAmount   string  `json:"startAmount"`
	Size          *string `json:"size"`
	ClaimedAmount string  `json:"claimedAmount"`
	Recipient     string  `json:"recipient"`
}

// vestingModuleRow is a row of vesting_modules.
type vestingModuleRow struct {
	ID            string  `json:"id"`
	Block         uint64  `json:"block"`
	Parent        *string `json:"parent"`
	VestingPeriod string  `json:"vestingPeriod"`
	Beneficiary   string  `json:"beneficiary"`
}

// vestingStreamRow is a row of vesting_streams.
type vestingStreamRow struct {
	ID            string `json:"id"`
	Account       string `json:"account"`
	StreamID      string `json:"streamId"`
	Token         string `json:"token"`
	TotalAmount   string `json:"totalAmount"`
	StartTime     string `json:"startTime"`
	ClaimedAmount string `json:"claimedAmount"`
}

// moduleRelation is a reverse lookup as text: holder, role, since block and
// position.
func moduleRelation(holder string, role spxpb.Role, since uint64, idx uint32) string {
	return strings.Join([]string{
		holder, role.String(), strconv.FormatUint(since, 10), strconv.FormatUint(uint64(idx), 10),
	}, " ")
}

func checkWaterfalls(t *testing.T, env *testEnv, fx *moduleFixture, want map[string][]string) {
	t.Helper()

	for _, row := range fx.Expect.Waterfalls {
		waterfall := env.snapshot(unhex(t, row.ID)).State.Waterfall()
		require.NotNil(t, waterfall, "waterfall %s", row.ID)

		assert.Equal(t, row, waterfallRow{
			ID: row.ID, Block: row.Block,
			Parent:                optional(waterfall.GetParent().SubgraphName(), waterfall.GetParent() != 0),
			Token:                 hexAddress(waterfall.GetToken()),
			TotalClaimedAmount:    amountOf(waterfall.GetTotalClaimed()).String(),
			NonWaterfallRecipient: hexAddress(waterfall.GetNonWaterfallRecipient()),
		})

		want[row.ID] = []string{}

		// The row's block is on the record; the relations of a waterfall
		// carry none, because a payout moves it.
		assert.Equal(t, row.Block, waterfall.GetChangedBlock(), "changed block of %s", row.ID)

		if !isZeroAddress(unhex(t, row.NonWaterfallRecipient)) {
			want[row.ID] = append(want[row.ID], moduleRelation(row.NonWaterfallRecipient,
				spxpb.Role_ROLE_NON_WATERFALL_RECIPIENT, 0, 0))
		}

		got := make([]trancheRow, 0, len(waterfall.GetTranches()))

		for _, tranche := range waterfall.GetTranches() {
			got = append(got, trancheRow{
				ID:            trancheID(unhex(t, row.ID), tranche.GetIdx()),
				Account:       row.ID,
				StartAmount:   amountOf(tranche.GetStartAmount()).String(),
				Size:          optional(amountOf(tranche.GetSize()).String(), tranche.Size != nil),
				ClaimedAmount: amountOf(tranche.GetClaimedAmount()).String(),
				Recipient:     hexAddress(tranche.GetRecipient()),
			})
		}

		rows := make([]trancheRow, 0, len(fx.Expect.Tranches))

		for _, tranche := range fx.Expect.Tranches {
			if tranche.Account != row.ID {
				continue
			}

			idx, err := strconv.ParseUint(strings.TrimPrefix(tranche.ID, row.ID+"-"), 10, 32)
			require.NoError(t, err, "tranche id %s", tranche.ID)

			want[row.ID] = append(want[row.ID], moduleRelation(tranche.Recipient,
				spxpb.Role_ROLE_TRANCHE_RECIPIENT, 0, uint32(idx)))

			stored := trancheAt(waterfall, uint32(idx))
			require.NotNil(t, stored, "tranche %s", tranche.ID)
			assert.Equal(t, tranche.Block, stored.GetSinceBlock(), "since block of %s", tranche.ID)

			tranche.Block = 0
			rows = append(rows, tranche)
		}

		// Stored in order of position, like the importer stores them.
		assert.Equal(t, rows, got, "tranches of %s", row.ID)
	}
}

func checkVestings(t *testing.T, env *testEnv, fx *moduleFixture, want map[string][]string) {
	t.Helper()

	for _, row := range fx.Expect.VestingModules {
		vesting := env.snapshot(unhex(t, row.ID)).State.Vesting()
		require.NotNil(t, vesting, "vesting module %s", row.ID)

		assert.Equal(t, row, vestingModuleRow{
			ID: row.ID, Block: row.Block,
			Parent:        optional(vesting.GetParent().SubgraphName(), vesting.GetParent() != 0),
			VestingPeriod: amountOf(vesting.GetPeriod()).String(),
			Beneficiary:   hexAddress(vesting.GetBeneficiary()),
		})

		want[row.ID] = []string{
			moduleRelation(row.Beneficiary, spxpb.Role_ROLE_BENEFICIARY, row.Block, 0),
		}

		got := make([]vestingStreamRow, 0, len(vesting.GetStreams()))

		for _, stream := range vesting.GetStreams() {
			id := strconv.FormatUint(stream.GetStreamId(), 10)

			got = append(got, vestingStreamRow{
				ID: jointID(row.ID, id), Account: row.ID, StreamID: id,
				Token:         hexAddress(stream.GetToken()),
				TotalAmount:   amountOf(stream.GetTotalAmount()).String(),
				StartTime:     strconv.FormatUint(stream.GetStartTime(), 10),
				ClaimedAmount: amountOf(stream.GetClaimedAmount()).String(),
			})
		}

		rows := make([]vestingStreamRow, 0, len(fx.Expect.VestingStreams))

		for _, stream := range fx.Expect.VestingStreams {
			if stream.Account == row.ID {
				rows = append(rows, stream)
			}
		}

		// Stored in order of stream id, like the importer stores them.
		assert.Equal(t, rows, got, "streams of %s", row.ID)
	}
}

// TestModuleFixtures runs the fixtures that hold rows of waterfall or
// vesting modules and compares the stored module records, and every relation
// that points at one of the modules, with those rows.
func TestModuleFixtures(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "*.json"))
	require.NoError(t, err)

	ran := 0

	for _, file := range files {
		raw, err := os.ReadFile(file)
		require.NoError(t, err)

		modules := &moduleFixture{}
		require.NoError(t, json.Unmarshal(raw, modules), file)

		if len(modules.Expect.Waterfalls)+len(modules.Expect.VestingModules) == 0 {
			continue
		}

		ran++

		fx := &fixture{}
		require.NoError(t, json.Unmarshal(raw, fx), file)

		t.Run(strings.TrimSuffix(filepath.Base(file), ".json"), func(t *testing.T) {
			env := fixtureEnv(t, fx)

			for _, logs := range fixtureBlocks(t, fx) {
				txn := env.begin()

				for i := range logs {
					handled, err := Dispatch(t.Context(), txn, &logs[i])
					require.NoError(t, err)
					require.True(t, handled, "log %d of block %d", logs[i].LogIndex, logs[i].Block)
				}

				env.commit(txn)
			}

			want := make(map[string][]string, 2)
			checkWaterfalls(t, env, modules, want)
			checkVestings(t, env, modules, want)

			got := make(map[string][]string, len(want))
			for module := range want {
				got[module] = []string{}
			}

			for address := range env.touched {
				for _, rel := range env.relations([]byte(address)) {
					if _, ok := want[rel.Contract]; ok {
						got[rel.Contract] = append(got[rel.Contract], moduleRelation(
							hexAddress([]byte(address)), rel.Role, rel.Since, rel.Idx))
					}
				}
			}

			for module, relations := range want {
				sort.Strings(relations)
				sort.Strings(got[module])
				assert.Equal(t, relations, got[module], "relations of %s", module)
			}
		})
	}

	assert.GreaterOrEqual(t, ran, 10, "fixtures with module rows")
}
