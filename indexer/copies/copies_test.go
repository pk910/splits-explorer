package copies

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/spxpb"
)

func addr(n byte) []byte {
	out := make([]byte, 20)
	out[19] = n

	return out
}

func roles(targets []Target) map[spxpb.Role][]byte {
	out := make(map[spxpb.Role][]byte, len(targets))
	for _, target := range targets {
		out[target.Relation.GetRole()] = target.Address
	}

	return out
}

func TestSplitRelations(t *testing.T) {
	account := &spxpb.Account{Type: spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2, LatestActivity: 77}
	record := &spxpb.StateRecord{Record: &spxpb.StateRecord_Split{Split: &spxpb.Split{
		Parent:     spxpb.ParentEntityType_PARENT_ENTITY_TYPE_RECOUP,
		Controller: addr(1), PendingController: make([]byte, 20),
		DistributorFee: []byte{3}, Paused: true,
		Direction:    spxpb.DistributeDirection_DISTRIBUTE_DIRECTION_PULL,
		ChangedBlock: 40,
		Recipients: []*spxpb.Recipient{
			{Account: addr(2), Idx: 0, Ownership: []byte{1, 0}, SinceBlock: 41},
			{Account: addr(3), Idx: 1, Ownership: []byte{44}, SinceBlock: 42},
		},
	}}}

	targets := Relations(addr(9), account, record)
	require.Len(t, targets, 3, "the zero pending controller gives no relation")

	controller := targets[0].Relation
	assert.Equal(t, addr(1), targets[0].Address)
	assert.Equal(t, spxpb.Role_ROLE_CONTROLLER, controller.GetRole())
	assert.Equal(t, uint64(40), controller.GetSinceBlock())
	assert.Empty(t, controller.GetTotalOwnership())

	second := targets[2].Relation
	assert.Equal(t, addr(3), targets[2].Address)
	assert.Equal(t, addr(9), second.GetContract())
	assert.Equal(t, uint32(1), second.GetIdx())
	assert.Equal(t, uint64(42), second.GetSinceBlock())
	assert.Equal(t, []byte{44}, second.GetOwnership())
	assert.Equal(t, []byte{1, 44}, second.GetTotalOwnership(), "256 + 44")
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2, second.GetContractType())
	assert.Equal(t, spxpb.ParentEntityType_PARENT_ENTITY_TYPE_RECOUP, second.GetParent())
	assert.Zero(t, second.GetLatestActivity(), "set by whoever writes the relation")
	assert.True(t, second.GetPaused())
	assert.Equal(t, []byte{3}, second.GetDistributorFee())
	assert.Equal(t, spxpb.DistributeDirection_DISTRIBUTE_DIRECTION_PULL, second.GetDirection())
}

func TestOtherRelations(t *testing.T) {
	zero := make([]byte, 20)

	tests := []struct {
		name   string
		record *spxpb.StateRecord
		want   map[spxpb.Role][]byte
	}{
		{"waterfall", &spxpb.StateRecord{Record: &spxpb.StateRecord_Waterfall{Waterfall: &spxpb.Waterfall{
			NonWaterfallRecipient: zero,
			Tranches:              []*spxpb.Tranche{{Idx: 0, Recipient: addr(1)}},
		}}}, map[spxpb.Role][]byte{spxpb.Role_ROLE_TRANCHE_RECIPIENT: addr(1)}},
		{"vesting", &spxpb.StateRecord{Record: &spxpb.StateRecord_Vesting{Vesting: &spxpb.Vesting{
			Beneficiary: zero,
		}}}, map[spxpb.Role][]byte{spxpb.Role_ROLE_BENEFICIARY: zero}},
		{"liquid split", &spxpb.StateRecord{Record: &spxpb.StateRecord_LiquidSplit{LiquidSplit: &spxpb.LiquidSplit{
			Split: addr(7), Holders: []*spxpb.Holder{{Account: addr(1), Ownership: []byte{5}}},
		}}}, map[spxpb.Role][]byte{spxpb.Role_ROLE_HOLDER: addr(1)}},
		{"swapper", &spxpb.StateRecord{Record: &spxpb.StateRecord_Swapper{Swapper: &spxpb.Swapper{
			Owner: zero, Beneficiary: addr(2), Oracle: addr(3),
		}}}, map[spxpb.Role][]byte{spxpb.Role_ROLE_BENEFICIARY: addr(2)}},
		{"pass-through wallet", &spxpb.StateRecord{Record: &spxpb.StateRecord_PassThroughWallet{
			PassThroughWallet: &spxpb.PassThroughWallet{Owner: addr(1), PassThroughAccount: addr(2), Paused: true},
		}}, map[spxpb.Role][]byte{spxpb.Role_ROLE_OWNER: addr(1), spxpb.Role_ROLE_PASS_THROUGH: addr(2)}},
		{"not a contract record", &spxpb.StateRecord{Record: &spxpb.StateRecord_Account{}}, map[spxpb.Role][]byte{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			targets := Relations(addr(9), &spxpb.Account{}, tt.record)
			assert.Equal(t, tt.want, roles(targets))
		})
	}

	holder := Relations(addr(9), nil, tests[2].record)[0].Relation
	assert.Equal(t, addr(7), holder.GetSplit())
	assert.Equal(t, []byte{5}, holder.GetTotalOwnership())
}

func TestFillAndNamed(t *testing.T) {
	types := map[string]spxpb.AccountType{
		string(addr(1)): spxpb.AccountType_ACCOUNT_TYPE_USER,
		string(addr(2)): spxpb.AccountType_ACCOUNT_TYPE_SPLIT,
	}
	lookup := func(address []byte) spxpb.AccountType { return types[string(address)] }

	split := &spxpb.StateRecord{Record: &spxpb.StateRecord_Split{Split: &spxpb.Split{
		Controller: addr(1), PendingController: addr(5),
		Recipients: []*spxpb.Recipient{{Account: addr(2)}, {Account: addr(6)}},
	}}}
	Fill(split, lookup)

	got := split.GetSplit()
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_USER, got.GetControllerType())
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_UNSPECIFIED, got.GetPendingControllerType())
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, got.GetRecipients()[0].GetAccountType())
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_UNSPECIFIED, got.GetRecipients()[1].GetAccountType(),
		"an address without an account")
	assert.Len(t, Named(split), 4)

	vesting := &spxpb.StateRecord{Record: &spxpb.StateRecord_Vesting{Vesting: &spxpb.Vesting{Beneficiary: addr(2)}}}
	Fill(vesting, lookup)
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, vesting.GetVesting().GetBeneficiaryType())
	assert.Equal(t, [][]byte{addr(2)}, Named(vesting))

	wallet := &spxpb.StateRecord{Record: &spxpb.StateRecord_PassThroughWallet{
		PassThroughWallet: &spxpb.PassThroughWallet{Owner: addr(1), PassThroughAccount: addr(2)},
	}}
	Fill(wallet, lookup)
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, wallet.GetPassThroughWallet().GetPassThroughAccountType())

	assert.Nil(t, Named(&spxpb.StateRecord{Record: &spxpb.StateRecord_Account{}}))
}

func TestActivity(t *testing.T) {
	activity := make(Activity, 2)

	activity.Note(&spxpb.Event{Timestamp: 50, UpstreamAccount: addr(1)})
	activity.Note(&spxpb.Event{Timestamp: 70, UpstreamAccount: addr(1)})
	activity.Note(&spxpb.Event{Timestamp: 60, UpstreamAccount: addr(1)})
	activity.Note(&spxpb.Event{Timestamp: 90, UpstreamAccount: addr(2)})
	// An event of the address's own, without an upstream account, involves
	// it through no contract.
	activity.Note(&spxpb.Event{Timestamp: 99})

	assert.Equal(t, uint64(70), activity.Of(addr(1)))
	assert.Equal(t, uint64(90), activity.Of(addr(2)))
	assert.Zero(t, activity.Of(addr(3)))
}

func TestOracleType(t *testing.T) {
	assert.Equal(t, spxpb.OracleType_ORACLE_TYPE_CHAINLINK, OracleType(&spxpb.StateRecord{
		Record: &spxpb.StateRecord_ChainlinkOracle{ChainlinkOracle: &spxpb.ChainlinkOracle{
			Base: &spxpb.OracleBase{Type: spxpb.OracleType_ORACLE_TYPE_CHAINLINK},
		}},
	}))
	assert.Equal(t, spxpb.OracleType_ORACLE_TYPE_UNKNOWN, OracleType(&spxpb.StateRecord{
		Record: &spxpb.StateRecord_UnknownOracle{UnknownOracle: &spxpb.UnknownOracle{
			Base: &spxpb.OracleBase{Type: spxpb.OracleType_ORACLE_TYPE_UNKNOWN},
		}},
	}))
	assert.Equal(t, spxpb.OracleType_ORACLE_TYPE_UNSPECIFIED, OracleType(nil))
	assert.Equal(t, spxpb.OracleType_ORACLE_TYPE_UNSPECIFIED,
		OracleType(&spxpb.StateRecord{Record: &spxpb.StateRecord_Split{}}), "not an oracle")

	assert.True(t, HoldsRecipientAmounts(spxpb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT))
	assert.False(t, HoldsRecipientAmounts(spxpb.AccountType_ACCOUNT_TYPE_WATERFALL))
}
