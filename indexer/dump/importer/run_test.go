package importer

import (
	"bytes"
	"context"
	"encoding/hex"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/catalog"
	"github.com/pk910/splits-explorer/indexer/dump/dumptest"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
)

func raw(t *testing.T, address string) []byte {
	t.Helper()

	out, err := hex.DecodeString(strings.TrimPrefix(address, "0x"))
	require.NoError(t, err)

	return out
}

const zero = dumptest.Zero

func tx(n int) string { return dumptest.Tx(n) }

// recording is a store that remembers how each key was written.
type recording struct {
	store.Store

	mu   sync.Mutex
	puts map[string]store.PutOptions
}

func (s *recording) Put(ctx context.Context, key string, data []byte, opts store.PutOptions) (string, error) {
	s.mu.Lock()
	s.puts[key] = opts
	s.mu.Unlock()

	return s.Store.Put(ctx, key, data, opts)
}

var (
	user1, user2, user3 = dumptest.User1, dumptest.User2, dumptest.User3
	split1, split2      = dumptest.Split1, dumptest.Split2
	liquid1             = dumptest.Liquid1
	waterfall1          = dumptest.Waterfall1
	lostWaterfall       = dumptest.LostWaterfall
	vesting1            = dumptest.Vesting1
	swapper1            = dumptest.Swapper1
	wallet1             = dumptest.Wallet1
	oracle1, oracle2    = dumptest.Oracle1, dumptest.Oracle2
	token1, token2      = dumptest.Token1, dumptest.Token2
)

func buildDump(t *testing.T) []byte {
	t.Helper()

	text, err := dumptest.Build()
	require.NoError(t, err)

	return text
}

type fixture struct {
	store  *recording
	report *Report
}

func runImport(t *testing.T, text []byte) *fixture {
	t.Helper()

	inner, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	st := &recording{Store: inner, puts: make(map[string]store.PutOptions, 64)}

	log := logrus.New()
	log.SetOutput(io.Discard)

	report, err := New(log, &Config{WorkDir: t.TempDir(), Workers: 3}, st).Run(context.Background(),
		bytes.NewReader(text))
	require.NoError(t, err)

	return &fixture{store: st, report: report}
}

func (f *fixture) account(t *testing.T, address string) *ledger.Account {
	t.Helper()

	account, err := ledger.Load(context.Background(), reader{st: f.store}, 100, raw(t, address))
	require.NoError(t, err)
	require.True(t, account.Exists(), "%s has a head", address)

	return account
}

func kindsOf(lines []*splitspb.Line) []splitspb.EventKind {
	kinds := make([]splitspb.EventKind, 0, len(lines))
	for _, line := range lines {
		kinds = append(kinds, line.GetKind())
	}

	return kinds
}

func TestImportWritesTheFilesOfEveryAddress(t *testing.T) {
	ctx := context.Background()
	f := runImport(t, buildDump(t))

	split := f.account(t, split1)
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, split.Type())
	assert.Equal(t, uint64(100), split.Info().GetCreatedBlock())
	require.NotNil(t, split.Split())
	assert.Equal(t, raw(t, user2), split.Split().GetController())
	assert.Equal(t, []byte{0x0f, 0x42, 0x40}, split.Split().GetTotalAllocation())
	assert.Equal(t, splitspb.Direction_DIRECTION_PULL, split.Split().GetDirection())

	members, err := split.Members(ctx)
	require.NoError(t, err)
	require.Len(t, members, 3)
	assert.Equal(t, raw(t, user1), members[0].GetAddress())
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_USER, members[0].GetType())
	assert.Equal(t, []byte{0x02, 0x58}, members[0].GetEarned()[0].GetAmount())
	assert.Equal(t, raw(t, token1), split.TokenAddress(members[0].GetEarned()[0].GetToken()))
	assert.Equal(t, uint32(1), members[1].GetIndex())
	assert.True(t, members[2].GetFormer(), "an address that earned and is no recipient any more")
	assert.True(t, members[2].GetEarned()[0].GetNegative())
	assert.Equal(t, uint32(2), split.MemberCount())

	lines, err := split.Lines(ctx)
	require.NoError(t, err)
	assert.Equal(t, []splitspb.EventKind{
		splitspb.EventKind_EVENT_KIND_SPLIT_SET, splitspb.EventKind_EVENT_KIND_DISTRIBUTION,
		splitspb.EventKind_EVENT_KIND_CONTROL_TRANSFER,
	}, kindsOf(lines))
	assert.Equal(t, uint32(2), lines[0].GetCount())
	assert.Equal(t, raw(t, tx(2)), lines[1].GetTxHash())
	assert.Equal(t, raw(t, user3), lines[1].GetParty())
	require.Len(t, lines[1].GetAmounts(), 2, "what was distributed and the distributor's fee")
	assert.Equal(t, raw(t, user1), lines[2].GetOldValue())
	assert.Equal(t, raw(t, user2), lines[2].GetNewValue())

	detail, err := split.Detail(ctx, lines[1])
	require.NoError(t, err)
	require.Len(t, detail.GetDistribution().GetPayments(), 2)

	total, err := split.Total(ctx, raw(t, token1))
	require.NoError(t, err)
	assert.Equal(t, []byte{0x03, 0xf2}, total.GetDistributed())
	assert.Equal(t, uint64(110), total.GetChangedBlock())
}

func TestImportTotalsAndRelationsOfAUser(t *testing.T) {
	ctx := context.Background()
	f := runImport(t, buildDump(t))

	user := f.account(t, user1)

	total, err := user.Total(ctx, raw(t, token1))
	require.NoError(t, err)
	assert.Equal(t, []byte{0x02, 0x9e}, total.GetEarned(), "from the split and from the waterfall")
	assert.Equal(t, []byte{0x02, 0x58}, total.GetWithdrawn())
	assert.Empty(t, total.GetSplitMainBalance())
	assert.Equal(t, uint64(150), total.GetChangedBlock())

	total, err = user.Total(ctx, raw(t, token2))
	require.NoError(t, err)
	assert.Equal(t, []byte{44}, total.GetWarehouseBalance())
	assert.Equal(t, uint64(122), total.GetChangedBlock(), "the balance elsewhere and the deposit do not count")

	relations, err := user.Relations(ctx)
	require.NoError(t, err)

	type held struct {
		contract string
		role     splitspb.Role
		since    uint64
		ended    bool
	}

	got := make([]held, 0, len(relations))
	for _, relation := range relations {
		got = append(got, held{
			contract: hexAddress(relation.GetContract()), role: relation.GetRole(),
			since: relation.GetSinceBlock(), ended: relation.GetEnded(),
		})
	}

	assert.Equal(t, []held{
		{contract: swapper1, role: splitspb.Role_ROLE_BENEFICIARY, since: 65},
		{contract: vesting1, role: splitspb.Role_ROLE_BENEFICIARY, since: 70},
		{contract: waterfall1, role: splitspb.Role_ROLE_TRANCHE_RECIPIENT, since: 80},
		{contract: liquid1, role: splitspb.Role_ROLE_HOLDER, since: 91},
		{contract: split1, role: splitspb.Role_ROLE_RECIPIENT, since: 100},
	}, got)

	lines, err := user.Lines(ctx)
	require.NoError(t, err)
	assert.Equal(t, []splitspb.EventKind{
		splitspb.EventKind_EVENT_KIND_RECIPIENT_ADDED, splitspb.EventKind_EVENT_KIND_DISTRIBUTION_RECEIVED,
		splitspb.EventKind_EVENT_KIND_WITHDRAWAL, splitspb.EventKind_EVENT_KIND_CONTROL_TRANSFER_FROM,
	}, kindsOf(lines))
	assert.Equal(t, raw(t, split1), lines[0].GetContract())
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, lines[0].GetContractType())
	assert.Equal(t, uint32(1), lines[2].GetCount(), "the token of the withdrawal")
	assert.Equal(t, raw(t, user2), lines[3].GetParty(), "the other side of the transfer")

	// A removed recipient and holder keeps an ended relation.
	relations, err = f.account(t, user3).Relations(ctx)
	require.NoError(t, err)
	require.Len(t, relations, 3)
	assert.Equal(t, splitspb.Role_ROLE_NON_WATERFALL_RECIPIENT, relations[0].GetRole())
	assert.Equal(t, uint64(80), relations[0].GetSinceBlock(), "the block the waterfall was created in")
	assert.True(t, relations[1].GetEnded())
	assert.Equal(t, splitspb.Role_ROLE_HOLDER, relations[1].GetRole())
	assert.Equal(t, []byte{0x03, 0xef}, relations[1].GetShareTotal(), "1000 + 0 + 7")
	assert.True(t, relations[2].GetEnded())
	assert.Equal(t, splitspb.Role_ROLE_RECIPIENT, relations[2].GetRole())
	assert.Equal(t, uint64(95), relations[2].GetSinceBlock())
}

func TestImportContractSettings(t *testing.T) {
	ctx := context.Background()
	f := runImport(t, buildDump(t))

	liquid := f.account(t, liquid1)
	assert.Equal(t, raw(t, split2), liquid.LiquidSplit().GetSplit())

	members, err := liquid.Members(ctx)
	require.NoError(t, err)
	require.Len(t, members, 3)
	assert.Equal(t, raw(t, user2), members[1].GetAddress(), "a holder of nothing stays a member")
	assert.Empty(t, members[1].GetShare())
	assert.True(t, members[2].GetFormer(), "earned from the split behind the liquid split")

	total, err := liquid.Total(ctx, raw(t, token1))
	require.NoError(t, err)
	assert.Equal(t, []byte{9}, total.GetDistributed(), "what the split behind it distributed")

	payout := f.account(t, split2)
	assert.Equal(t, raw(t, liquid1), payout.Split().GetLiquidSplit())
	assert.Equal(t, splitspb.ParentKind_PARENT_KIND_LIQUID_SPLIT, payout.Info().GetParent())
	assert.Empty(t, payout.Split().GetTotalAllocation())

	waterfall := f.account(t, waterfall1)
	require.Len(t, waterfall.Waterfall().GetTranches(), 2)
	assert.Equal(t, raw(t, token1), waterfall.TokenAddress(waterfall.Waterfall().GetToken()))
	assert.Nil(t, waterfall.Waterfall().GetTranches()[1].Size)
	assert.Equal(t, []byte{100}, waterfall.Waterfall().GetTranches()[0].GetSize())

	lines, err := waterfall.Lines(ctx)
	require.NoError(t, err)
	require.Len(t, lines, 1)
	assert.Equal(t, raw(t, token1), waterfall.TokenAddress(lines[0].GetAmounts()[0].GetToken()))

	// A waterfall whose row was removed has no settings; its payouts still
	// show its token.
	lost := f.account(t, lostWaterfall)
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_WATERFALL, lost.Type())
	assert.Nil(t, lost.Contract())

	lines, err = lost.Lines(ctx)
	require.NoError(t, err)
	require.Len(t, lines, 1)
	assert.Equal(t, raw(t, token2), lost.TokenAddress(lines[0].GetAmounts()[0].GetToken()))

	vesting := f.account(t, vesting1)
	require.Len(t, vesting.Vesting().GetStreams(), 2)
	assert.Equal(t, uint64(0), vesting.Vesting().GetStreams()[0].GetId())

	swapper := f.account(t, swapper1)
	require.Len(t, swapper.Swapper().GetSwapTotals(), 1, "one entry per input token")
	assert.Equal(t, []byte{10}, swapper.Swapper().GetSwapTotals()[0].GetInputAmount())
	require.Len(t, swapper.Swapper().GetSwapTotals()[0].GetOutputs(), 2)
	assert.Equal(t, raw(t, zero),
		swapper.TokenAddress(swapper.Swapper().GetSwapTotals()[0].GetOutputs()[0].GetToken()))
	assert.Equal(t, splitspb.ParentKind_PARENT_KIND_DIVERSIFIER, swapper.Info().GetParent())

	wallet := f.account(t, wallet1)
	assert.True(t, wallet.PassThroughWallet().GetPaused())
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, wallet.PassThroughWallet().GetPassThroughAccountType())
	require.Len(t, wallet.PassThroughWallet().GetSwapTotals(), 1)

	// An oracle of a factory is not also an unknown one.
	oracle := f.account(t, oracle1)
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_ORACLE, oracle.Type())
	assert.Equal(t, uint64(30), oracle.Info().GetCreatedBlock())
	assert.Equal(t, splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP, oracle.Oracle().GetKind())
	require.Len(t, oracle.Oracle().GetPairs(), 1)
	assert.Equal(t, raw(t, user3), oracle.Oracle().GetPairs()[0].GetPool())

	// An account of the protocol that a swapper names as its oracle keeps
	// its type.
	named := f.account(t, oracle2)
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_USER, named.Type())
	assert.Equal(t, splitspb.OracleKind_ORACLE_KIND_UNKNOWN, named.Oracle().GetKind())
}

func TestImportFeedCatalogAndStatus(t *testing.T) {
	ctx := context.Background()
	f := runImport(t, buildDump(t))
	source := reader{st: f.store}

	file, found, err := source.Read(ctx, files.FeedKey(100))
	require.NoError(t, err)
	require.True(t, found)

	var feed splitspb.Feed
	require.NoError(t, files.Decode(files.KindFeed, file, &feed))
	require.Len(t, feed.GetLines(), 5, "the lines of contracts, not those of users")
	assert.Equal(t, raw(t, lostWaterfall), feed.GetLines()[0].GetContract(), "the newest first")
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_WATERFALL, feed.GetLines()[0].GetContractType())
	assert.Equal(t, splitspb.EventKind_EVENT_KIND_SPLIT_SET, feed.GetLines()[4].GetLine().GetKind())
	assert.Equal(t, "ONE", feed.GetTokens()[1].GetSymbol())

	file, found, err = source.Read(ctx, files.GlobalFeedKey)
	require.NoError(t, err)
	require.True(t, found)

	var global splitspb.Feed
	require.NoError(t, files.Decode(files.KindFeed, file, &global))
	require.Len(t, global.GetLines(), 5)
	assert.Equal(t, uint64(100), global.GetLines()[0].GetChain())

	data, _, err := f.store.Get(ctx, files.StatusKey)
	require.NoError(t, err)

	state, err := status.Decode(data)
	require.NoError(t, err)
	require.Len(t, state.Chains, 1)
	assert.Equal(t, status.Chain{
		ID: 100, Name: "xdai", Block: 200, BlockTime: 1700000155, CommitTime: state.Chains[0].CommitTime,
	}, state.Chains[0])

	data, _, err = f.store.Get(ctx, files.CursorKey(100))
	require.NoError(t, err)

	cursor, err := status.DecodeCursor(data)
	require.NoError(t, err)
	assert.Equal(t, uint64(200), cursor.Block)
	assert.Zero(t, cursor.Batch)
	assert.Equal(t, catalog.Size{ContractChunks: 1, TokenChunks: 1}, cursor.Catalog)

	known, err := catalog.Load(ctx, source, 100, cursor.Catalog)
	require.NoError(t, err)

	contracts := known.Contracts()
	require.Len(t, contracts, 9, "eight contract accounts and the oracle of a factory")

	entry, ok := known.Contract(raw(t, oracle1))
	require.True(t, ok)
	assert.Equal(t, splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP, entry.GetOracle())

	_, ok = known.Contract(raw(t, oracle2))
	assert.False(t, ok, "an oracle that is only named is not followed")

	token, ok := known.Token(raw(t, token2))
	require.True(t, ok)
	assert.Nil(t, token.Symbol)

	// What browsers read is public; the indexer's own state is not.
	for key, opts := range f.store.puts {
		assert.Equal(t, !files.IsPrivate(key), opts.Public, key)

		switch {
		case files.IsPrivate(key):
			assert.Empty(t, opts.CacheControl, key)
		case key == files.StatusKey:
			assert.Equal(t, store.CacheStatus, opts.CacheControl, key)
		case strings.Contains(key, "/d/"):
			assert.Equal(t, store.CacheSealed, opts.CacheControl, key)
		default:
			assert.Equal(t, store.CacheFile, opts.CacheControl, key)
		}
	}
}

func TestImportReport(t *testing.T) {
	f := runImport(t, buildDump(t))

	require.Len(t, f.report.Chains, 1)
	report := f.report.Chains[0]

	assert.Equal(t, int64(12), report.Accounts)
	assert.Equal(t, int64(8), report.Contracts)
	assert.Equal(t, int64(13), report.Addresses, "the accounts and the oracle of the factory")
	assert.Equal(t, int64(5), report.FeedLines)
	assert.Equal(t, uint64(200), report.CursorBlock)
	assert.Equal(t, 3, report.MaxChildren)

	skipped := map[string]map[string]int64{
		"account_events": {
			reasonNoLine: 3, reasonClosed: 1, reasonUnknownType: 1,
		},
		"accounts":                  {reasonUnknownType: 1},
		"split_recipients":          {reasonNoParentRow: 1},
		"unknown_oracles":           {"address is also an oracle of a factory": 1},
		"contract_account_earnings": {reasonRecipientID: 1},
		"contract_account_balances": {reasonOtherContract: 1},
		"contract_account_deposits": {reasonNotStored: 1},
		"transactions":              {reasonNotImported: 1},
		"waterfall_modules":         {reasonClosed: 1},
		"waterfall_tranches":        {reasonNoParentRow: 1},
	}
	assert.Equal(t, skipped, report.RowsSkipped)
	assert.Equal(t, map[string]int64{
		anomalyMissingUpstream:                                 1,
		anomalyNegativeAmount + " (contract_account_earnings)": 1,
	}, report.Anomalies)

	heads := report.Kinds[files.KindHead.String()]
	require.NotNil(t, heads)
	assert.Equal(t, int64(13), heads.Files)
	assert.Equal(t, files.LimitOf(files.KindHead).Target, heads.Target)
	assert.Zero(t, heads.AboveTarget)
	assert.Len(t, heads.Largest, 10)
	assert.GreaterOrEqual(t, heads.Largest[0].Bytes, heads.Largest[9].Bytes)

	var count int64
	for _, stats := range report.Kinds {
		count += stats.Files
	}

	assert.Equal(t, report.Objects, count)
	assert.Equal(t, int64(len(f.store.puts)-2), report.Objects, "all but the feed over all chains and the status")

	var text bytes.Buffer
	require.NoError(t, f.report.WriteText(&text))
	assert.Contains(t, text.String(), "== xdai (chain 100) ==")
	assert.Contains(t, text.String(), `largest files of kind "head"`)
	assert.Contains(t, text.String(), "above 32768 bytes: 0")
}

func TestImportRefusesIndexedChain(t *testing.T) {
	inner, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	_, err = inner.Put(context.Background(), files.JournalKey(100, 1), []byte("x"), store.PutOptions{})
	require.NoError(t, err)

	log := logrus.New()
	log.SetOutput(io.Discard)

	_, err = New(log, &Config{WorkDir: t.TempDir()}, inner).Run(context.Background(),
		bytes.NewReader(buildDump(t)))
	require.ErrorIs(t, err, ErrJournalsPresent)
}

// A later run for other chains keeps the chains of the earlier one in the
// status and in the feed over all chains.
func TestImportKeepsEarlierChains(t *testing.T) {
	ctx := context.Background()
	text := buildDump(t)
	other := bytes.ReplaceAll(text, []byte("\txdai\t"), []byte("\tblast\t"))

	inner, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	log := logrus.New()
	log.SetOutput(io.Discard)

	for _, input := range [][]byte{text, other} {
		_, err := New(log, &Config{WorkDir: t.TempDir()}, inner).Run(ctx, bytes.NewReader(input))
		require.NoError(t, err)
	}

	data, _, err := inner.Get(ctx, files.StatusKey)
	require.NoError(t, err)

	state, err := status.Decode(data)
	require.NoError(t, err)
	require.Len(t, state.Chains, 2)
	assert.False(t, state.Chains[0].Frozen)
	assert.True(t, state.Chains[1].Frozen, "a chain without configuration is not followed")

	file, _, err := inner.Get(ctx, files.GlobalFeedKey)
	require.NoError(t, err)

	var global splitspb.Feed
	require.NoError(t, files.Decode(files.KindFeed, file, &global))
	assert.Len(t, global.GetLines(), 10)

	// Without a configuration the chain's SplitMain is the one contract
	// besides the warehouse that balances name; here there are two.
	account, err := ledger.Load(ctx, reader{st: inner}, 81457, raw(t, user1))
	require.NoError(t, err)

	total, err := account.Total(ctx, raw(t, token2))
	require.NoError(t, err)
	assert.Equal(t, []byte{44}, total.GetWarehouseBalance())
}

func TestEventRecordsSurviveTheSortFiles(t *testing.T) {
	item := &record{id: "de-" + tx(1) + "-7", upstream: "up", event: activity.Event{
		Type: activity.Distribution, Account: []byte{1, 2}, Block: 9, Timestamp: 10, TxHash: []byte{3},
		LogIndex: 7, Data: map[string]string{"b": "2", "a": "1"}, UpstreamAccount: []byte{4}, Token: []byte{5},
		Balances: []activity.TokenValue{{Token: []byte{6}, Amount: nil}},
		Swaps:    []activity.Swap{{Account: []byte{7}, InputToken: []byte{8}, OutputAmount: []byte{9}}},
		Calls:    []activity.Call{{To: []byte{10}, Data: []byte{11, 12}}},
		Children: []*activity.Event{{Type: activity.ReceiveDistribution, Account: []byte{13}}},
		Upstream: &activity.Event{Type: activity.SetSplit, Children: []*activity.Event{{Type: activity.NFTAdded}}},
	}}

	encoded := putRecord(item)

	got, err := readRecord(encoded)
	require.NoError(t, err)
	assert.Equal(t, item, got)

	for cut := range len(encoded) {
		_, err := readRecord(encoded[:cut])
		require.Error(t, err, "cut at %d", cut)
	}
}

func TestTxHashOfID(t *testing.T) {
	hash := raw(t, tx(0xabc))

	tests := map[string][]byte{
		"de-" + tx(0xabc) + "-7":                hash,
		"rec-de-" + tx(0xabc) + "-7-" + user1:   hash,
		"add-sse-" + tx(0xabc) + "-12-" + user1: hash,
		tx(0xabc) + "-7":                        nil,
		"de-" + tx(0xabc):                       nil,
		"de-0x12-7":                             nil,
		"something else":                        nil,
	}

	for id, want := range tests {
		assert.Equal(t, want, txHashOfID(id), id)
	}
}
