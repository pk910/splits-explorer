package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/catalog"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// newTestTxn returns a batch view over the seeded store, with the catalog
// and the feed it works on.
func newTestTxn(t *testing.T, st store.Store, caller chain.Caller) (*Txn, *catalog.Catalog, *ledger.Feed) {
	t.Helper()

	ctx := context.Background()

	contracts, err := catalog.Load(ctx, NewReader(st), testChainID, readCursor(t, st).Catalog)
	require.NoError(t, err)

	feed, err := ledger.LoadFeed(ctx, NewReader(st), testChainID)
	require.NoError(t, err)

	return NewTxn(quietLog(), TxnParams{
		Reader:    NewReader(st),
		Contracts: fakeContracts{id: testChainID},
		Caller:    caller,
		Catalog:   contracts,
		Batch:     testBatch,
	}), contracts, feed
}

// testBatch is the number of the batch the test views compute.
const testBatch = 12

// The details of a batch go into its pack, which is the first of its files;
// the line says where, in the log of the address and in the feed.
func TestTxnFilesPacksDetails(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	seed(t, st)

	txn, _, feed := newTestTxn(t, st, &fakeCaller{})

	account, err := txn.Account(ctx, addr(1))
	require.NoError(t, err)

	line := &splitspb.Line{Kind: splitspb.EventKind_EVENT_KIND_WALLET_CALLS_EXECUTED, Block: 500, Timestamp: 1_700_000_500}
	detail := &splitspb.Detail{Body: &splitspb.Detail_Calls{Calls: &splitspb.Calls{}}}

	_, err = account.Append(ctx, line, detail)
	require.NoError(t, err)

	out, err := txn.Files(ctx, feed, []FeedLine{{Account: account, Line: line}})
	require.NoError(t, err)
	require.NotEmpty(t, out)

	pack := out[0]
	assert.Equal(t, files.DetailPackKey(testChainID, testBatch, 0), pack.Key)

	for _, file := range out[1:] {
		assert.NotEqual(t, files.KindDetail, file.Kind, file.Key)
		assert.NotEqual(t, files.KindDetailPack, file.Kind, file.Key)
	}

	var stored splitspb.Feed

	for _, file := range out {
		if file.Key == files.FeedKey(testChainID) {
			require.NoError(t, files.Decode(files.KindFeed, file.Body, &stored))
		}
	}

	require.NotEmpty(t, stored.GetLines())

	at := stored.GetLines()[0].GetLine().GetDetailAt()
	require.NotNil(t, at, "the feed's copy of the line says where the detail is")
	assert.Equal(t, uint64(testBatch), at.GetBatch())
	assert.False(t, stored.GetLines()[0].GetLine().GetDetail())

	slice, err := files.PackSlice(pack.Body, at.GetOffset(), at.GetLength())
	require.NoError(t, err)
	require.NoError(t, files.Decode(files.KindDetail, slice, &splitspb.Detail{}))
}

func TestTxnAccount(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	seed(t, st)

	txn, _, feed := newTestTxn(t, st, &fakeCaller{})

	known, err := txn.Account(ctx, addr(1))
	require.NoError(t, err)
	assert.True(t, known.Exists())
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_USER, known.Type())

	same, err := txn.Account(ctx, addr(1))
	require.NoError(t, err)
	assert.Same(t, known, same, "one account per address and batch")

	fresh, err := txn.Account(ctx, addr(0x77))
	require.NoError(t, err)
	assert.False(t, fresh.Exists(), "an address without a head is an empty account")

	_, err = txn.Account(ctx, []byte{1, 2, 3})
	require.Error(t, err)

	loaded, written := txn.Accounts()
	assert.Equal(t, 2, loaded)
	assert.Zero(t, written)

	// Nothing changed: no files, and the view is over.
	out, err := txn.Files(ctx, feed, nil)
	require.NoError(t, err)
	assert.Empty(t, out)

	_, err = txn.Account(ctx, addr(1))
	require.ErrorIs(t, err, errTxnFinished)

	_, err = txn.Token(ctx, addr(1))
	require.ErrorIs(t, err, errTxnFinished)
	require.ErrorIs(t, txn.Track(chain.NewContract{Address: addr(5)},
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT, 1), errTxnFinished)

	_, err = txn.Files(ctx, feed, nil)
	require.ErrorIs(t, err, errTxnFinished)
}

// toyChanges makes the same changes through a batch view every time it is
// called on a view of the same store.
func toyChanges(t *testing.T, txn *Txn) []FeedLine {
	t.Helper()

	ctx := context.Background()
	batch := toyHandlers(txn)

	// Addresses in descending order: the files must not follow it.
	for i, log := range []chain.Log{
		toyLog(101, 0, 0, opCreate, addr(4), wallet),
		toyLog(101, 1, 0, opTransfer, addr(3), addr(0x200)),
		toyLog(102, 0, 0, opFollowed, wallet, nil),
		toyLog(102, 1, 0, opFollowed, swapper, nil),
		toyLog(103, 0, 0, opToken, addr(1), goodCoin),
	} {
		handled, err := batch.Dispatch(ctx, &log)
		require.NoError(t, err, "log %d", i)
		require.True(t, handled)
	}

	require.NoError(t, batch.Finish(ctx))

	return batch.FeedLines()
}

func TestTxnFiles(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	seed(t, st)

	txn, contracts, feed := newTestTxn(t, st, tokenCaller(goodCoin))
	lines := toyChanges(t, txn)
	require.Len(t, lines, 3)

	out, err := txn.Files(ctx, feed, lines)
	require.NoError(t, err)

	keys := make([]string, 0, len(out))
	for _, file := range out {
		keys = append(keys, file.Key)

		kind, err := files.KindOf(file.Body)
		require.NoError(t, err)
		assert.Equal(t, file.Kind, kind)
	}

	// The accounts in the order of their addresses, then the feed, then the
	// catalog.
	assert.Equal(t, []string{
		files.HeadKey(testChainID, addr(1)),
		files.HeadKey(testChainID, addr(3)),
		files.HeadKey(testChainID, addr(4)),
		files.HeadKey(testChainID, addr(0x200)),
		files.HeadKey(testChainID, wallet),
		files.HeadKey(testChainID, swapper),
		files.FeedKey(testChainID),
		files.ContractsKey(testChainID, 0),
		files.TokensKey(testChainID, 0),
	}, keys)

	loaded, written := txn.Accounts()
	assert.Equal(t, 6, loaded)
	assert.Equal(t, 6, written)
	assert.True(t, txn.Followed())
	assert.False(t, contracts.Changed(), "the catalog stands as its files")

	fields := logrus.Fields{}
	countKinds(append(out, ledger.Output{Key: "gone", Remove: true}), fields)
	assert.Equal(t, logrus.Fields{
		"files_head": 6, "files_feed": 1, "files_contracts": 1, "files_tokens": 1, "files_removed": 1,
	}, fields)

	// The same changes over the same store give the same files, byte for
	// byte.
	again, _, feedAgain := newTestTxn(t, st, tokenCaller(goodCoin))

	second, err := again.Files(ctx, feedAgain, toyChanges(t, again))
	require.NoError(t, err)
	assert.Equal(t, out, second)

	// Once the files are in the store, a view that changes nothing writes
	// nothing, and the feed goes on from where it stands.
	for i := range out {
		require.NoError(t, journal.Apply(ctx, st, &out[i]))
	}

	idle := NewTxn(quietLog(), TxnParams{
		Reader: NewReader(st), Contracts: fakeContracts{id: testChainID}, Caller: &fakeCaller{},
		Catalog: contracts,
	})

	_, err = idle.Account(ctx, wallet)
	require.NoError(t, err)

	nothing, err := idle.Files(ctx, feed, nil)
	require.NoError(t, err)
	assert.Empty(t, nothing)
}

func TestTxnFilesRejectsFeedLinesOutOfOrder(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	seed(t, st)

	txn, _, feed := newTestTxn(t, st, tokenCaller(goodCoin))
	lines := toyChanges(t, txn)
	lines[0], lines[2] = lines[2], lines[0]

	_, err := txn.Files(ctx, feed, lines)
	require.ErrorContains(t, err, "out of order")
}

func TestTxnTrack(t *testing.T) {
	st := newStore(t)
	seed(t, st)

	txn, contracts, _ := newTestTxn(t, st, &fakeCaller{})

	kind, ok := txn.Tracked(swapper)
	require.True(t, ok, "from the catalog")
	assert.Equal(t, chain.KindSwapper, kind)
	assert.False(t, txn.Followed())

	// A followed contract: tracked at once, and catalogued.
	require.NoError(t, txn.Track(chain.NewContract{Address: wallet, Kind: chain.KindSplitWalletV2},
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1, 77))

	kind, ok = txn.Tracked(wallet)
	require.True(t, ok)
	assert.Equal(t, chain.KindSplitWalletV2, kind)
	assert.True(t, txn.Followed())

	entry, ok := contracts.Contract(wallet)
	require.True(t, ok)
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1, entry.GetType())
	assert.Equal(t, uint64(77), entry.GetCreatedBlock())

	// Tracking it again changes nothing, whatever the block.
	require.NoError(t, txn.Track(chain.NewContract{Address: wallet, Kind: chain.KindSplitWalletV2},
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1, 99))

	entry, _ = contracts.Contract(wallet)
	assert.Equal(t, uint64(77), entry.GetCreatedBlock())

	// An oracle is followed under the kind of its oracle kind.
	require.NoError(t, txn.Track(chain.NewContract{Address: oracle, Kind: chain.KindChainlinkOracle},
		splitspb.AccountType_ACCOUNT_TYPE_ORACLE, 80))

	kind, ok = txn.Tracked(oracle)
	require.True(t, ok)
	assert.Equal(t, chain.KindChainlinkOracle, kind)

	entry, _ = contracts.Contract(oracle)
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_ORACLE, entry.GetType())
	assert.Equal(t, splitspb.OracleKind_ORACLE_KIND_CHAINLINK, entry.GetOracle())

	// Contracts that are catalogued but not followed: a v1 split, and an
	// oracle no factory of the chain created.
	require.NoError(t, txn.Track(chain.NewContract{Address: addr(0x501)},
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT, 81))
	require.NoError(t, txn.Track(chain.NewContract{Address: addr(0x502)},
		splitspb.AccountType_ACCOUNT_TYPE_ORACLE, 82))

	for _, address := range [][]byte{addr(0x501), addr(0x502)} {
		_, ok = txn.Tracked(address)
		assert.False(t, ok)

		_, ok = contracts.Contract(address)
		assert.True(t, ok)
	}

	entry, _ = contracts.Contract(addr(0x502))
	assert.Equal(t, splitspb.OracleKind_ORACLE_KIND_UNKNOWN, entry.GetOracle())

	// What the next batch follows is what this one followed.
	next := NewTracked(contracts)
	assert.Equal(t, 3, next.Len())

	kind, _ = next.Kind(oracle)
	assert.Equal(t, chain.KindChainlinkOracle, kind)

	// Refused: a user, a bad address, and an account type that would be
	// followed under another kind than the one named.
	require.Error(t, txn.Track(chain.NewContract{Address: addr(0x503)},
		splitspb.AccountType_ACCOUNT_TYPE_USER, 1))
	require.Error(t, txn.Track(chain.NewContract{Address: []byte{1}, Kind: chain.KindSwapper},
		splitspb.AccountType_ACCOUNT_TYPE_SWAPPER, 1))
	require.Error(t, txn.Track(chain.NewContract{Address: addr(0x504), Kind: chain.KindSwapper},
		splitspb.AccountType_ACCOUNT_TYPE_VESTING, 1))
	require.Error(t, txn.Track(chain.NewContract{Address: addr(0x505), Kind: chain.KindSwapper},
		splitspb.AccountType_ACCOUNT_TYPE_ORACLE, 1))
	require.Error(t, txn.Track(chain.NewContract{Address: addr(0x506), Kind: chain.KindSplitWalletV2},
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT, 1))

	_, ok = contracts.Contract(addr(0x504))
	assert.False(t, ok)
}

func TestTxnToken(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	seed(t, st)

	caller := tokenCaller(goodCoin)
	// A token whose symbol() answers with something that is no string, and
	// one whose decimals do not fit.
	odd := addr(0x73)
	caller.answers[callKey(odd, symbolCall)] = abiNumber(7)
	caller.answers[callKey(odd, decimalsCall)] = append([]byte{1}, make([]byte, 31)...)

	txn, contracts, _ := newTestTxn(t, st, caller)

	token, err := txn.Token(ctx, goodCoin)
	require.NoError(t, err)
	assert.Equal(t, goodCoin, token.GetAddress())
	assert.Equal(t, "TOY", token.GetSymbol())
	assert.Equal(t, int32(18), token.GetDecimals())
	assert.Equal(t, 2, caller.called())

	again, err := txn.Token(ctx, goodCoin)
	require.NoError(t, err)
	assert.Same(t, token, again)
	assert.Equal(t, 2, caller.called(), "the catalog answers")

	for _, address := range [][]byte{badCoin, odd} {
		token, err = txn.Token(ctx, address)
		require.NoError(t, err)
		assert.Nil(t, token.Symbol)
		assert.Nil(t, token.Decimals)

		_, ok := contracts.Token(address)
		assert.True(t, ok, "a token that does not answer is recorded all the same")
	}

	// A failing endpoint is not a token without a symbol: nothing is
	// recorded, the batch fails.
	down := addr(0x74)
	caller.errs = map[string]error{callKey(down, decimalsCall): errors.New("rpc is down")}
	caller.answers[callKey(down, symbolCall)] = abiString("DWN")

	_, err = txn.Token(ctx, down)
	require.ErrorContains(t, err, "rpc is down")

	_, ok := contracts.Token(down)
	assert.False(t, ok)

	_, err = txn.Token(ctx, []byte{1, 2})
	require.Error(t, err)
}

func TestTxnCall(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	seed(t, st)

	caller := &fakeCaller{answers: map[string][]byte{callKey(addr(9), []byte{1, 2, 3, 4}): {0xff}}}
	txn, _, _ := newTestTxn(t, st, caller)

	assert.Equal(t, uint64(testChainID), txn.Chain().ChainID())

	out, err := txn.Call(ctx, addr(9), []byte{1, 2, 3, 4})
	require.NoError(t, err)
	assert.Equal(t, []byte{0xff}, out)

	_, err = txn.Call(ctx, addr(9), []byte{9})
	require.ErrorIs(t, err, chain.ErrReverted)
}

type fakeReceipts struct{ logs []chain.Log }

func (f *fakeReceipts) TransactionLogs(context.Context, []byte) ([]chain.Log, error) {
	return f.logs, nil
}

type fakeInputs struct{ transaction chain.Transaction }

func (f *fakeInputs) Transaction(context.Context, []byte) (*chain.Transaction, error) {
	return &f.transaction, nil
}

// The batch view hands out receipts and transactions if it was given their
// readers, and says so clearly if it was not.
func TestTxnTransactionReaders(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	seed(t, st)

	txn, _, _ := newTestTxn(t, st, &fakeCaller{})

	_, err := txn.TransactionLogs(ctx, make([]byte, 32))
	require.ErrorIs(t, err, ErrNoTransactionLogs)

	_, err = txn.TransactionInput(ctx, make([]byte, 32))
	require.ErrorIs(t, err, ErrNoTransactionInput)

	txn.params.Receipts = &fakeReceipts{logs: []chain.Log{{LogIndex: 7}}}
	txn.params.Inputs = &fakeInputs{transaction: chain.Transaction{From: addr(1), Input: []byte{7}}}

	logs, err := txn.TransactionLogs(ctx, make([]byte, 32))
	require.NoError(t, err)
	require.Len(t, logs, 1)
	assert.Equal(t, uint64(7), logs[0].LogIndex)

	transaction, err := txn.TransactionInput(ctx, make([]byte, 32))
	require.NoError(t, err)
	assert.Equal(t, addr(1), transaction.From)
	assert.Equal(t, []byte{7}, transaction.Input)
}

func TestDecodeABIString(t *testing.T) {
	long := "a symbol that is longer than one 32-byte word of return data"

	shifted := append(abiNumber(64), make([]byte, 32)...)
	shifted = append(shifted, abiString("OFF")[32:]...)

	tests := []struct {
		name string
		data []byte
		want string
		ok   bool
	}{
		{name: "short string", data: abiString("DAI"), want: "DAI", ok: true},
		{name: "empty string", data: abiString(""), want: "", ok: true},
		{name: "long string", data: abiString(long), want: long, ok: true},
		{name: "offset other than 32", data: shifted, want: "OFF", ok: true},
		{name: "invalid UTF-8 is replaced", data: abiString("A\xffB"), want: "A\uFFFDB", ok: true},
		{name: "no data", data: nil},
		{name: "one word", data: abiNumber(32)},
		{name: "offset beyond the data", data: append(abiNumber(4096), abiNumber(3)...)},
		{name: "offset that does not fit", data: append(bigWord(), abiNumber(3)...)},
		{name: "length beyond the data", data: append(abiNumber(32), abiNumber(5)...)},
		{name: "length that does not fit", data: append(abiNumber(32), bigWord()...)},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := decodeABIString(test.data)
			assert.Equal(t, test.ok, ok)
			assert.Equal(t, test.want, got)
		})
	}
}

func bigWord() []byte {
	out := make([]byte, 32)
	out[0] = 1

	return out
}

func TestKindOf(t *testing.T) {
	tests := []struct {
		accountType splitspb.AccountType
		want        chain.Kind
		ok          bool
	}{
		{splitspb.AccountType_ACCOUNT_TYPE_UNSPECIFIED, chain.KindUnknown, false},
		{splitspb.AccountType_ACCOUNT_TYPE_USER, chain.KindUnknown, false},
		{splitspb.AccountType_ACCOUNT_TYPE_SPLIT, chain.KindUnknown, false},
		{splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2, chain.KindSplitWalletV2, true},
		{splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1, chain.KindSplitWalletV2, true},
		{splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2, chain.KindSplitWalletV2, true},
		{splitspb.AccountType_ACCOUNT_TYPE_VESTING, chain.KindVestingModule, true},
		{splitspb.AccountType_ACCOUNT_TYPE_WATERFALL, chain.KindWaterfallModule, true},
		{splitspb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT, chain.KindLiquidSplit, true},
		{splitspb.AccountType_ACCOUNT_TYPE_SWAPPER, chain.KindSwapper, true},
		{splitspb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET, chain.KindPassThroughWallet, true},
		{splitspb.AccountType_ACCOUNT_TYPE_ORACLE, chain.KindUnknown, false},
	}

	// Every account type of the schema is decided here.
	assert.Len(t, tests, len(splitspb.AccountType_name))

	for _, test := range tests {
		t.Run(test.accountType.String(), func(t *testing.T) {
			kind, ok := KindOf(test.accountType)
			assert.Equal(t, test.want, kind)
			assert.Equal(t, test.ok, ok)
		})
	}

	// Every oracle kind as well, and back.
	assert.Len(t, splitspb.OracleKind_name, 4)

	for oracleKind, want := range map[splitspb.OracleKind]chain.Kind{
		splitspb.OracleKind_ORACLE_KIND_UNSPECIFIED:     chain.KindUnknown,
		splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP: chain.KindUniV3Oracle,
		splitspb.OracleKind_ORACLE_KIND_CHAINLINK:       chain.KindChainlinkOracle,
		splitspb.OracleKind_ORACLE_KIND_UNKNOWN:         chain.KindUnknown,
	} {
		kind, ok := KindOfOracle(oracleKind)
		assert.Equal(t, want, kind)
		assert.Equal(t, want != chain.KindUnknown, ok)

		if ok {
			assert.Equal(t, oracleKind, oracleOfKind(kind))
		}
	}
}

func TestNewTracked(t *testing.T) {
	contracts := catalog.New(testChainID)

	add := func(n uint32, accountType splitspb.AccountType, oracleKind splitspb.OracleKind) {
		contracts.AddContract(&splitspb.Contract{Address: addr(n), Type: accountType, Oracle: oracleKind})
	}

	none := splitspb.OracleKind_ORACLE_KIND_UNSPECIFIED

	add(30, splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2, none)
	add(10, splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2, none)
	add(20, splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1, none)
	add(40, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, none)
	add(50, splitspb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT, none)
	add(60, splitspb.AccountType_ACCOUNT_TYPE_ORACLE, splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP)
	add(70, splitspb.AccountType_ACCOUNT_TYPE_UNSPECIFIED, splitspb.OracleKind_ORACLE_KIND_CHAINLINK)
	add(80, splitspb.AccountType_ACCOUNT_TYPE_ORACLE, splitspb.OracleKind_ORACLE_KIND_UNKNOWN)

	tracked := NewTracked(contracts)
	assert.Equal(t, 6, tracked.Len())
	assert.Equal(t, [][]byte{addr(10), addr(20), addr(30)}, tracked.Addresses(chain.KindSplitWalletV2))
	assert.Equal(t, [][]byte{addr(50)}, tracked.Addresses(chain.KindLiquidSplit))
	assert.Equal(t, [][]byte{addr(60)}, tracked.Addresses(chain.KindUniV3Oracle))
	assert.Equal(t, [][]byte{addr(70)}, tracked.Addresses(chain.KindChainlinkOracle))
	assert.Empty(t, tracked.Addresses(chain.KindSwapper))

	kind, ok := tracked.Kind(addr(50))
	require.True(t, ok)
	assert.Equal(t, chain.KindLiquidSplit, kind)

	for _, n := range []uint32{40, 80} {
		_, ok = tracked.Kind(addr(n))
		assert.False(t, ok, "a v1 split and an oracle of unknown kind are not followed")
	}
}

func TestCacheable(t *testing.T) {
	head := files.HeadKey(1, addr(1))

	for key, want := range map[string]bool{
		head:                                   true,
		files.ActivityChunkKey(1, addr(1), 3):  true,
		files.ActivityIndexKey(1, addr(1)):     true,
		files.MembersPageKey(1, addr(1), 0):    true,
		files.RelationsChunkKey(1, addr(1), 0): true,
		files.TotalsPageKey(1, addr(1), 0):     true,
		files.FeedKey(8453):                    true,
		files.FeedChunkKey(8453, 2):            true,
		files.CursorKey(1):                     true,
		files.ContractsKey(1, 0):               true,
		files.TokensKey(1, 4):                  true,
		files.DetailKey(1, addr(1), 9):         false,
		files.DetailPackKey(1, 12, 0):          false,
		files.HintStateKey(1):                  false,
		files.PriceStateKey(1):                 false,
		files.PricesKey(1):                     false,
		files.PricesPageKey(1, 3):              false,
		files.TokenListKey(1):                  false,
		files.TokenListPageKey(1, 3):           false,
		files.ContractListKey(1, "all"):        false,
		files.ContractPageKey(1, "vesting", 2): false,
		files.ContractListStateKey(1):          false,
		files.JournalKey(1, 12):                false,
		files.StatusKey:                        false,
		files.GlobalFeedKey:                    false,
		"elsewhere/1/a/00":                     false,
	} {
		assert.Equal(t, want, Cacheable(key), key)
	}
}

// A token the catalog knows is read from the chain again when this process
// has not read it, so that a renamed token gets its new symbol: a few per
// batch, once each, and a call that fails changes nothing.
func TestTxnRereadsKnownTokens(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	seed(t, st)

	old, decimals := "TKO", int32(18)
	renamed, flaky := addr(0x501), addr(0x502)

	caller := &fakeCaller{
		answers: map[string][]byte{
			callKey(renamed, symbolCall):   abiString("TAIKO"),
			callKey(renamed, decimalsCall): abiNumber(18),
		},
		errs: map[string]error{callKey(flaky, symbolCall): errors.New("rpc is down")},
	}

	txn, contracts, _ := newTestTxn(t, st, caller)
	contracts.SetToken(&splitspb.Token{Address: renamed, Symbol: &old, Decimals: &decimals})
	contracts.SetToken(&splitspb.Token{Address: flaky, Symbol: &old, Decimals: &decimals})

	token, err := txn.Token(ctx, renamed)
	require.NoError(t, err)
	assert.Equal(t, "TAIKO", token.GetSymbol())
	assert.Equal(t, int32(18), token.GetDecimals())
	assert.Equal(t, 2, caller.called())

	// Read once: the next lookup asks nothing.
	_, err = txn.Token(ctx, renamed)
	require.NoError(t, err)
	assert.Equal(t, 2, caller.called())

	// A call that fails leaves the token as it was, and the batch goes on.
	token, err = txn.Token(ctx, flaky)
	require.NoError(t, err)
	assert.Equal(t, "TKO", token.GetSymbol())

	stored, _ := contracts.Token(renamed)
	assert.Equal(t, "TAIKO", stored.GetSymbol())

	// No more than a few a batch: a registry of thousands is read again
	// over many batches, not in one.
	before := caller.called()

	for n := uint32(0); n < 10; n++ {
		known := addr(0x600 + n)
		contracts.SetToken(&splitspb.Token{Address: known, Symbol: &old, Decimals: &decimals})

		_, err := txn.Token(ctx, known)
		require.NoError(t, err)
	}

	assert.Equal(t, 2*(maxRereads-2), caller.called()-before, "two of the batch's share were used above")
}
