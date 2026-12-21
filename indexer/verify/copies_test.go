package verify

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/copies"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

func copyAddr(n byte) []byte {
	out := make([]byte, 20)
	out[19] = n

	return out
}

// copyWorld is a small chain with every kind of copy: a split with two
// recipients (a user and a vesting module), the liquid split it pays out
// for, a swapper with its oracle, and the user's own records.
type copyWorld struct {
	accounts  map[string]*spxpb.Account
	records   map[string][]*spxpb.StateRecord
	relations map[string][]*spxpb.Relation
	events    map[string][]*spxpb.Event
}

var (
	cwSplit, cwLiquid, cwUser = copyAddr(1), copyAddr(2), copyAddr(3)
	cwVesting, cwSwapper      = copyAddr(4), copyAddr(5)
	cwOracle, cwToken         = copyAddr(6), copyAddr(9)
)

func newCopyWorld() *copyWorld {
	w := &copyWorld{
		accounts: map[string]*spxpb.Account{
			string(cwSplit):   {Type: spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2, LatestActivity: 500},
			string(cwLiquid):  {Type: spxpb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT, LatestActivity: 400},
			string(cwUser):    {Type: spxpb.AccountType_ACCOUNT_TYPE_USER},
			string(cwVesting): {Type: spxpb.AccountType_ACCOUNT_TYPE_VESTING, LatestActivity: 300},
			string(cwSwapper): {Type: spxpb.AccountType_ACCOUNT_TYPE_SWAPPER, LatestActivity: 200},
		},
		records:   make(map[string][]*spxpb.StateRecord, 8),
		relations: make(map[string][]*spxpb.Relation, 8),
		// The user received two distributions of the split; the later one
		// is its last activity through it.
		events: map[string][]*spxpb.Event{string(cwUser): {
			{RawId: "first", Timestamp: 480, UpstreamAccount: cwSplit},
			{RawId: "second", Timestamp: 490, UpstreamAccount: cwSplit},
			{RawId: "own", Timestamp: 495},
		}},
	}

	amount := &spxpb.RecipientAmount{
		Recipient: cwUser, Token: cwToken, Earned: []byte{5}, Withdrawn: []byte{2}, WithdrawnNegative: true,
	}

	split := &spxpb.StateRecord{Record: &spxpb.StateRecord_Split{Split: &spxpb.Split{
		Parent:     spxpb.ParentEntityType_PARENT_ENTITY_TYPE_LIQUID_SPLIT,
		Controller: cwLiquid, DistributorFee: []byte{9}, Paused: true,
		Direction:   spxpb.DistributeDirection_DISTRIBUTE_DIRECTION_PUSH,
		LiquidSplit: cwLiquid, ChangedBlock: 11,
		Recipients: []*spxpb.Recipient{
			{Account: cwUser, Idx: 0, Ownership: []byte{60}, SinceBlock: 12},
			{Account: cwVesting, Idx: 1, Ownership: []byte{40}, SinceBlock: 13},
		},
	}}}
	liquid := &spxpb.StateRecord{Record: &spxpb.StateRecord_LiquidSplit{LiquidSplit: &spxpb.LiquidSplit{
		Split: cwSplit, DistributorFee: []byte{1},
		Holders:            []*spxpb.Holder{{Account: cwUser, Ownership: []byte{7}, SinceBlock: 14}},
		SplitDistributions: []*spxpb.TokenValue{{Token: cwToken, Amount: []byte{50}}},
	}}}
	vesting := &spxpb.StateRecord{Record: &spxpb.StateRecord_Vesting{Vesting: &spxpb.Vesting{
		Beneficiary: cwSplit, ChangedBlock: 15,
	}}}
	oracle := &spxpb.StateRecord{Record: &spxpb.StateRecord_Univ3Oracle{Univ3Oracle: &spxpb.UniV3Oracle{
		Base: &spxpb.OracleBase{Type: spxpb.OracleType_ORACLE_TYPE_UNISWAP_V3_TWAP},
		PairDetails: []*spxpb.UniV3PairDetail{
			{Base: cwToken, Quote: copyAddr(8)}, {Base: copyAddr(7), Quote: cwToken},
		},
	}}}

	oracleType, pairs := copies.OraclePairs(oracle)
	swapper := &spxpb.StateRecord{Record: &spxpb.StateRecord_Swapper{Swapper: &spxpb.Swapper{
		Owner: cwUser, Beneficiary: cwSplit, Oracle: cwOracle, ChangedBlock: 16,
		OracleType: oracleType, OraclePairs: pairs,
	}}}

	w.records[string(cwSplit)] = []*spxpb.StateRecord{
		split, {Record: &spxpb.StateRecord_RecipientAmount{RecipientAmount: amount}},
		{Record: &spxpb.StateRecord_TokenAmount{TokenAmount: &spxpb.TokenAmount{
			Kind: spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_DISTRIBUTED, Token: cwToken, Amount: []byte{50},
		}}},
	}
	w.records[string(cwLiquid)] = []*spxpb.StateRecord{
		liquid, {Record: &spxpb.StateRecord_RecipientAmount{RecipientAmount: amount}},
	}
	w.records[string(cwVesting)] = []*spxpb.StateRecord{vesting}
	w.records[string(cwSwapper)] = []*spxpb.StateRecord{swapper}
	w.records[string(cwOracle)] = []*spxpb.StateRecord{oracle}
	w.records[string(cwUser)] = []*spxpb.StateRecord{
		{Record: &spxpb.StateRecord_TokenAmount{TokenAmount: &spxpb.TokenAmount{
			Kind: spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_EARNINGS, Contract: cwSplit, Token: cwToken,
			Amount: []byte{5},
		}}},
		{Record: &spxpb.StateRecord_TokenAmount{TokenAmount: &spxpb.TokenAmount{
			Kind: spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_WITHDRAWN, Contract: cwSplit, Token: cwToken,
			Amount: []byte{2}, Negative: true,
		}}},
		// Earned from a user (a warehouse sender): nobody carries a copy.
		{Record: &spxpb.StateRecord_TokenAmount{TokenAmount: &spxpb.TokenAmount{
			Kind: spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_EARNINGS, Contract: cwUser, Token: cwToken,
			Amount: []byte{1},
		}}},
	}

	lookup := func(address []byte) copies.Info {
		return copies.InfoOf(w.accounts[string(address)], split.GetSplit())
	}

	for _, address := range [][]byte{cwSplit, cwLiquid, cwVesting, cwSwapper} {
		record := w.records[string(address)][0]
		copies.Fill(record, func(named []byte) copies.Info {
			info := lookup(named)
			if string(named) != string(cwSplit) {
				info.RecipientCount = 0
			}

			return info
		})

		for _, target := range copies.Relations(address, w.accounts[string(address)], record) {
			if string(target.Address) == string(cwUser) && string(address) == string(cwSplit) {
				target.Relation.LatestActivity = 490
			}

			w.relations[string(target.Address)] = append(w.relations[string(target.Address)], target.Relation)
		}
	}

	return w
}

func (w *copyWorld) check(t *testing.T) (int64, []string) {
	t.Helper()

	ctx := context.Background()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	check := NewCopies()

	for _, address := range [][]byte{cwSplit, cwLiquid, cwUser, cwVesting, cwSwapper, cwOracle} {
		file := account.New(1, address, account.DefaultLimits())

		if acct := w.accounts[string(address)]; acct != nil {
			file.SetAccount(acct)
		}

		for _, record := range w.records[string(address)] {
			file.Set(record)
		}

		for _, rel := range w.relations[string(address)] {
			file.AddRelation(rel)
		}

		for _, event := range w.events[string(address)] {
			require.NoError(t, file.Emit(event))
		}

		result, err := file.Commit(0)
		require.NoError(t, err)

		for _, m := range result.Mutations {
			require.NoError(t, journal.Apply(ctx, st, m, 0))
		}

		snap, err := account.Read(ctx, st, 1, address)
		require.NoError(t, err)

		activity := make(copies.Activity, 2)

		require.NoError(t, snap.Events(ctx, func(event *spxpb.Event) error {
			activity.Note(event)

			return nil
		}))

		check.Account(snap, activity)
	}

	return check.Differences(20)
}

func (w *copyWorld) relation(holder []byte, role spxpb.Role) *spxpb.Relation {
	for _, rel := range w.relations[string(holder)] {
		if rel.GetRole() == role {
			return rel
		}
	}

	return nil
}

func TestCopiesEqualOriginals(t *testing.T) {
	count, samples := newCopyWorld().check(t)
	require.Zero(t, count, strings.Join(samples, "\n"))

	split := func(w *copyWorld) *spxpb.Split { return w.records[string(cwSplit)][0].GetSplit() }
	liquid := func(w *copyWorld) *spxpb.LiquidSplit { return w.records[string(cwLiquid)][0].GetLiquidSplit() }
	swapper := func(w *copyWorld) *spxpb.Swapper { return w.records[string(cwSwapper)][0].GetSwapper() }

	tests := []struct {
		name   string
		mutate func(w *copyWorld)
		want   string
	}{
		{"a recipient's account type", func(w *copyWorld) {
			split(w).Recipients[1].AccountType = spxpb.AccountType_ACCOUNT_TYPE_USER
		}, "account type or recipient count"},
		{"a beneficiary's recipient count", func(w *copyWorld) {
			w.records[string(cwVesting)][0].GetVesting().BeneficiaryRecipientCount = 3
		}, "account type or recipient count"},
		{"a holder's account type", func(w *copyWorld) {
			liquid(w).Holders[0].AccountType = spxpb.AccountType_ACCOUNT_TYPE_SPLIT
		}, "account type or recipient count"},
		{"a swapper owner's type", func(w *copyWorld) {
			swapper(w).OwnerType = spxpb.AccountType_ACCOUNT_TYPE_VESTING
		}, "account type or recipient count"},
		{"a relation's contract type", func(w *copyWorld) {
			w.relation(cwUser, spxpb.Role_ROLE_RECIPIENT).ContractType = spxpb.AccountType_ACCOUNT_TYPE_SPLIT
		}, "relation ROLE_RECIPIENT to 0x0000000000000000000000000000000000000001 differs"},
		{"a relation's latest activity", func(w *copyWorld) {
			w.relation(cwUser, spxpb.Role_ROLE_RECIPIENT).LatestActivity = 500
		}, "has latest activity 500, the address's last event from that contract is at 490"},
		{"a latest activity without an event", func(w *copyWorld) {
			w.relation(cwUser, spxpb.Role_ROLE_HOLDER).LatestActivity = 400
		}, "has latest activity 400, the address's last event from that contract is at 0"},
		{"a relation's paused flag", func(w *copyWorld) {
			w.relation(cwLiquid, spxpb.Role_ROLE_CONTROLLER).Paused = false
		}, "relation ROLE_CONTROLLER"},
		{"a relation's total", func(w *copyWorld) {
			w.relation(cwUser, spxpb.Role_ROLE_HOLDER).TotalOwnership = []byte{8}
		}, "relation ROLE_HOLDER"},
		{"a holder relation's payout split", func(w *copyWorld) {
			w.relation(cwUser, spxpb.Role_ROLE_HOLDER).Split = nil
		}, "relation ROLE_HOLDER"},
		{"a relation's distributor fee", func(w *copyWorld) {
			w.relation(cwVesting, spxpb.Role_ROLE_RECIPIENT).DistributorFee = nil
		}, "relation ROLE_RECIPIENT"},
		{"a missing relation", func(w *copyWorld) {
			w.relations[string(cwOracle)] = nil
		}, "relation ROLE_ORACLE to 0x0000000000000000000000000000000000000005 is missing"},
		{"a relation without origin", func(w *copyWorld) {
			w.relations[string(cwVesting)] = append(w.relations[string(cwVesting)],
				&spxpb.Relation{Role: spxpb.Role_ROLE_OWNER, Contract: cwSwapper})
		}, "follows from no record of that contract"},
		{"the split's liquid split", func(w *copyWorld) {
			split(w).LiquidSplit = nil
		}, "the split names liquid split"},
		{"the liquid split's distributions", func(w *copyWorld) {
			liquid(w).SplitDistributions[0].Amount = []byte{51}
		}, "copy of its payout split's distributions differs"},
		{"the swapper's oracle pairs", func(w *copyWorld) {
			swapper(w).OraclePairs = swapper(w).OraclePairs[:1]
		}, "copy of its oracle's type and pairs differs"},
		{"the swapper's oracle type", func(w *copyWorld) {
			swapper(w).OracleType = spxpb.OracleType_ORACLE_TYPE_CHAINLINK
		}, "copy of its oracle's type and pairs differs"},
		{"a split's recipient amount", func(w *copyWorld) {
			w.records[string(cwSplit)][1] = &spxpb.StateRecord{Record: &spxpb.StateRecord_RecipientAmount{
				RecipientAmount: &spxpb.RecipientAmount{Recipient: cwUser, Token: cwToken, Earned: []byte{6}},
			}}
		}, "the split's recipient amounts differ"},
		{"a liquid split's missing recipient amounts", func(w *copyWorld) {
			w.records[string(cwLiquid)] = w.records[string(cwLiquid)][:1]
		}, "the liquid split's recipient amounts differ"},
		{"recipient amounts where none belong", func(w *copyWorld) {
			w.records[string(cwVesting)] = append(w.records[string(cwVesting)], w.records[string(cwSplit)][1])
		}, "neither a split nor a liquid split"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newCopyWorld()
			tt.mutate(w)

			count, samples := w.check(t)
			require.NotZero(t, count)
			assert.Contains(t, strings.Join(samples, "\n"), tt.want)
		})
	}
}
