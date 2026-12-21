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

	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// The fixtures of the vesting and waterfall modules carry, next to the rows
// every fixture has (fixtureExpect), the dump rows of the module itself.
// TestFixtures runs these files like all others and checks lines, accounts,
// splits and amounts; TestModuleFixtures checks the settings of the modules
// and the roles they give against the module rows.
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

func checkWaterfalls(t *testing.T, env *testEnv, fx *moduleFixture) {
	t.Helper()

	for _, row := range fx.Expect.Waterfalls {
		address := unhex(t, row.ID)
		account := env.account(address)

		waterfall := account.Waterfall()
		require.NotNil(t, waterfall, "waterfall %s", row.ID)

		assert.Equal(t, row, waterfallRow{
			ID: row.ID, Block: row.Block,
			Parent:                parentOf(account),
			Token:                 hexAddress(account.TokenAddress(waterfall.GetToken())),
			TotalClaimedAmount:    amountOf(waterfall.GetTotalClaimed()).String(),
			NonWaterfallRecipient: hexAddress(waterfall.GetNonWaterfallRecipient()),
		})

		roles := []string{}

		if !isZeroAddress(unhex(t, row.NonWaterfallRecipient)) {
			roles = append(roles, roleText(row.NonWaterfallRecipient,
				splitspb.Role_ROLE_NON_WATERFALL_RECIPIENT, 0, "0", "0"))
		}

		got := make([]trancheRow, 0, len(waterfall.GetTranches()))

		for idx, tranche := range waterfall.GetTranches() {
			got = append(got, trancheRow{
				ID:            trancheID(address, uint32(idx)),
				Account:       row.ID,
				StartAmount:   amountOf(tranche.GetStart()).String(),
				Size:          optional(amountOf(tranche.GetSize()).String(), tranche.Size != nil),
				ClaimedAmount: amountOf(tranche.GetClaimed()).String(),
				Recipient:     hexAddress(tranche.GetRecipient()),
			})

			// The type the settings show next to a recipient is the one
			// its account has.
			assert.Equal(t, env.typeOf(tranche.GetRecipient()), tranche.GetRecipientType(),
				"recipient type of tranche %d of %s", idx, row.ID)
		}

		rows := make([]trancheRow, 0, len(fx.Expect.Tranches))
		latest := make(map[string]uint64, len(fx.Expect.Tranches))

		for _, tranche := range fx.Expect.Tranches {
			if tranche.Account != row.ID {
				continue
			}

			idx, err := strconv.ParseUint(strings.TrimPrefix(tranche.ID, row.ID+"-"), 10, 32)
			require.NoError(t, err, "tranche id %s", tranche.ID)

			// A tranche's row begins anew with every payout it takes; the
			// role of its recipient began no later.
			text := roleText(tranche.Recipient, splitspb.Role_ROLE_TRANCHE_RECIPIENT, uint32(idx), "0", "0")
			roles = append(roles, text)
			latest[text] = tranche.Block

			tranche.Block = 0
			rows = append(rows, tranche)
		}

		sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })

		// Stored in the order of their positions.
		assert.Equal(t, rows, got, "tranches of %s", row.ID)

		sort.Strings(roles)
		assert.Equal(t, roles, rolesIn(t, env, address, latest), "roles in %s", row.ID)
	}
}

func checkVestings(t *testing.T, env *testEnv, fx *moduleFixture) {
	t.Helper()

	for _, row := range fx.Expect.VestingModules {
		address := unhex(t, row.ID)
		account := env.account(address)

		vesting := account.Vesting()
		require.NotNil(t, vesting, "vesting module %s", row.ID)

		assert.Equal(t, row, vestingModuleRow{
			ID: row.ID, Block: row.Block,
			Parent:        parentOf(account),
			VestingPeriod: amountOf(vesting.GetPeriod()).String(),
			Beneficiary:   hexAddress(vesting.GetBeneficiary()),
		})
		assert.Equal(t, env.typeOf(vesting.GetBeneficiary()), vesting.GetBeneficiaryType(),
			"beneficiary type of %s", row.ID)

		// The module's row never changes after its creation: the role
		// began in the block the row did.
		role := roleText(row.Beneficiary, splitspb.Role_ROLE_BENEFICIARY, 0, "0", "0")
		assert.Equal(t, []string{role}, rolesIn(t, env, address, map[string]uint64{role: row.Block}),
			"roles in %s", row.ID)

		got := make([]vestingStreamRow, 0, len(vesting.GetStreams()))

		for _, stream := range vesting.GetStreams() {
			id := strconv.FormatUint(stream.GetId(), 10)

			got = append(got, vestingStreamRow{
				ID: jointID(row.ID, id), Account: row.ID, StreamID: id,
				Token:         hexAddress(account.TokenAddress(stream.GetToken())),
				TotalAmount:   amountOf(stream.GetTotal()).String(),
				StartTime:     strconv.FormatUint(stream.GetStartTime(), 10),
				ClaimedAmount: amountOf(stream.GetClaimed()).String(),
			})
		}

		rows := make([]vestingStreamRow, 0, len(fx.Expect.VestingStreams))

		for _, stream := range fx.Expect.VestingStreams {
			if stream.Account == row.ID {
				rows = append(rows, stream)
			}
		}

		// Stored in the order of the stream ids.
		assert.Equal(t, rows, got, "streams of %s", row.ID)
	}
}

// TestModuleFixtures runs the fixtures that hold rows of waterfall or
// vesting modules and compares the stored settings of the modules, and the
// roles every address the handlers touched holds in one of them, with those
// rows.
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
			env := dispatchFixture(t, fx)

			checkWaterfalls(t, env, modules)
			checkVestings(t, env, modules)
		})
	}

	assert.GreaterOrEqual(t, ran, 10, "fixtures with module rows")
}
