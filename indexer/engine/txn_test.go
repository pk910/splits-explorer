package engine

import (
	"context"
	"errors"
	"math/big"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/protocol"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

func newTestTxn(t *testing.T, st store.Store, caller chain.Caller) (*Txn, *registry.Registry) {
	t.Helper()

	reg, err := registry.Load(context.Background(), st, testChainID, 0)
	require.NoError(t, err)

	return NewTxn(quietLog(), TxnParams{
		Store:     st,
		Contracts: fakeContracts{id: testChainID},
		Caller:    caller,
		Registry:  reg,
		Limits:    testLimits,
		Policy:    account.DefaultEventPolicy(),
	}), reg
}

func TestTxnAccount(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	seed(t, st)

	txn, _ := newTestTxn(t, st, &fakeCaller{})
	assert.Equal(t, uint64(testChainID), txn.Chain().ChainID())
	assert.Equal(t, account.DefaultEventPolicy(), txn.Policy())

	known, err := txn.Account(ctx, addr(1))
	require.NoError(t, err)
	assert.True(t, known.Exists())
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_USER, known.State().Type())

	fresh, err := txn.Account(ctx, addr(0x77))
	require.NoError(t, err)
	assert.False(t, fresh.Exists())

	// One instance per address: a change is visible through the next lookup.
	known.AddAmount(spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_BALANCE, toyContract, toyToken, big.NewInt(5))

	again, err := txn.Account(ctx, addr(1))
	require.NoError(t, err)
	assert.Same(t, known, again)

	amount, ok := again.State().Amount(spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_BALANCE, toyContract, toyToken)
	require.True(t, ok)
	assert.Equal(t, int64(5), amount.Int64())

	_, err = txn.Account(ctx, []byte{1, 2, 3})
	require.Error(t, err)

	// Nothing reaches the store before the batch is committed.
	before := dump(t, st)
	batch, err := txn.Batch(t.Context(), 1, 101, 110)
	require.NoError(t, err)
	requireSameStore(t, before, dump(t, st))

	// Only the changed account is in the batch.
	require.Len(t, batch.Mutations, 1)
	assert.Equal(t, spx.HeadKey(testChainID, addr(1)), batch.Mutations[0].Key)
	assert.Equal(t, journal.OpAppend, batch.Mutations[0].Op)
	assert.Equal(t, &journal.Batch{
		ChainID: testChainID, Number: 1, FromBlock: 101, ToBlock: 110, Mutations: batch.Mutations,
	}, batch)

	// The view is over.
	_, err = txn.Account(ctx, addr(1))
	require.Error(t, err)
	_, err = txn.Token(ctx, goodCoin)
	require.Error(t, err)
	require.Error(t, txn.Track(chain.NewContract{Address: wallet}, spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2, 1))
	_, err = txn.Batch(t.Context(), 1, 101, 110)
	require.Error(t, err)
}

func TestTxnBatchIsDeterministic(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	seed(t, st)

	build := func(order []uint32) *journal.Batch {
		txn, _ := newTestTxn(t, st, tokenCaller(goodCoin, "TOY", 18))

		for _, n := range order {
			file, err := txn.Account(ctx, addr(n))
			require.NoError(t, err)

			file.AddAmount(spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_BALANCE, toyContract, toyToken, big.NewInt(int64(n)))
		}

		require.NoError(t, txn.Track(chain.NewContract{Address: wallet, Kind: chain.KindSplitWalletV2},
			spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2, 105))

		_, err := txn.Token(ctx, goodCoin)
		require.NoError(t, err)

		batch, err := txn.Batch(t.Context(), 1, 101, 110)
		require.NoError(t, err)

		return batch
	}

	first := build([]uint32{4, 0x500, 1, 3, 2})
	second := build([]uint32{2, 3, 0x500, 4, 1})
	assert.Equal(t, first, second)

	keys := make([]string, 0, len(first.Mutations))
	for _, m := range first.Mutations {
		keys = append(keys, m.Key)
	}

	// Accounts by address, then the registry: contracts, tokens.
	assert.Equal(t, []string{
		spx.HeadKey(testChainID, addr(1)), spx.HeadKey(testChainID, addr(2)),
		spx.HeadKey(testChainID, addr(3)), spx.HeadKey(testChainID, addr(4)),
		spx.HeadKey(testChainID, addr(0x500)),
		spx.ContractsKey(testChainID), spx.TokensKey(testChainID),
	}, keys)
}

func TestTxnEmptyBatch(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	seed(t, st)

	txn, _ := newTestTxn(t, st, &fakeCaller{})

	// Reading changes nothing, and neither does a contract that has neither
	// an account type nor an oracle type.
	_, err := txn.Account(ctx, addr(1))
	require.NoError(t, err)
	require.NoError(t, txn.Track(chain.NewContract{Address: oracle, Kind: chain.KindUnknown},
		spxpb.AccountType_ACCOUNT_TYPE_UNSPECIFIED, 105))

	batch, err := txn.Batch(t.Context(), 1, 101, 110)
	require.NoError(t, err)
	assert.Empty(t, batch.Mutations)
	assert.False(t, txn.RegistryChanged())
}

func TestTxnTrack(t *testing.T) {
	st := newStore(t)
	seed(t, st)

	txn, reg := newTestTxn(t, st, &fakeCaller{})

	// From the registry.
	kind, ok := txn.Tracked(swapper)
	require.True(t, ok)
	assert.Equal(t, chain.KindSwapper, kind)

	_, ok = txn.Tracked(wallet)
	assert.False(t, ok)

	// A new contract: followed at once, and recorded in the registry.
	require.NoError(t, txn.Track(chain.NewContract{Address: wallet, Kind: chain.KindSplitWalletV2},
		spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2, 105))

	kind, ok = txn.Tracked(wallet)
	require.True(t, ok)
	assert.Equal(t, chain.KindSplitWalletV2, kind)

	recorded, ok := reg.Contract(wallet)
	require.True(t, ok)
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2, recorded.GetType())
	assert.Equal(t, uint64(105), recorded.GetCreatedBlock())
	assert.True(t, txn.RegistryChanged())

	// Registering it again adds no second record.
	require.NoError(t, txn.Track(chain.NewContract{Address: wallet, Kind: chain.KindSplitWalletV2},
		spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2, 300))
	assert.Equal(t, 2, reg.ContractCount())

	recorded, _ = reg.Contract(wallet)
	assert.Equal(t, uint64(105), recorded.GetCreatedBlock())

	// An oracle has no account type: it is recorded by its oracle type.
	require.NoError(t, txn.Track(chain.NewContract{Address: oracle, Kind: chain.KindUniV3Oracle},
		spxpb.AccountType_ACCOUNT_TYPE_UNSPECIFIED, 106))

	kind, ok = txn.Tracked(oracle)
	require.True(t, ok)
	assert.Equal(t, chain.KindUniV3Oracle, kind)

	recordedOracle, ok := reg.Contract(oracle)
	require.True(t, ok)
	assert.Equal(t, spxpb.OracleType_ORACLE_TYPE_UNISWAP_V3_TWAP, recordedOracle.GetOracle())
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_UNSPECIFIED, recordedOracle.GetType())

	// A v1 split is recorded but is not a contract to follow.
	v1 := addr(0x600)
	require.NoError(t, txn.Track(chain.NewContract{Address: v1},
		spxpb.AccountType_ACCOUNT_TYPE_SPLIT, 107))

	_, ok = txn.Tracked(v1)
	assert.False(t, ok)

	_, ok = reg.Contract(v1)
	assert.True(t, ok)

	// Refused: users and malformed addresses.
	require.Error(t, txn.Track(chain.NewContract{Address: addr(0x601)},
		spxpb.AccountType_ACCOUNT_TYPE_USER, 108))
	require.Error(t, txn.Track(chain.NewContract{Address: []byte{1}},
		spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2, 108))

	// The batch carries the registry change.
	batch, err := txn.Batch(t.Context(), 1, 101, 110)
	require.NoError(t, err)
	require.Len(t, batch.Mutations, 1)
	assert.Equal(t, spx.ContractsKey(testChainID), batch.Mutations[0].Key)
}

func TestTxnToken(t *testing.T) {
	ctx := context.Background()
	rpcDown := errors.New("rpc is down")

	bytes32Symbol := make([]byte, 32)
	copy(bytes32Symbol, "MKR")

	symbol := func(s string) *string { return &s }
	decimals := func(d int32) *int32 { return &d }

	tests := []struct {
		name         string
		answers      map[string][]byte
		errs         map[string]error
		wantSymbol   *string
		wantDecimals *int32
		wantErr      error
	}{
		{
			name: "both calls answer",
			answers: map[string][]byte{
				callKey(goodCoin, symbolCall): abiString("USDC"), callKey(goodCoin, decimalsCall): abiNumber(6),
			},
			wantSymbol: symbol("USDC"), wantDecimals: decimals(6),
		},
		{
			name:    "both calls revert",
			answers: nil,
		},
		{
			name:         "symbol reverts",
			answers:      map[string][]byte{callKey(goodCoin, decimalsCall): abiNumber(18)},
			wantDecimals: decimals(18),
		},
		{
			name:       "decimals reverts",
			answers:    map[string][]byte{callKey(goodCoin, symbolCall): abiString("WETH")},
			wantSymbol: symbol("WETH"),
		},
		{
			name: "symbol is bytes32, which does not decode as a string",
			answers: map[string][]byte{
				callKey(goodCoin, symbolCall): bytes32Symbol, callKey(goodCoin, decimalsCall): abiNumber(18),
			},
			wantDecimals: decimals(18),
		},
		{
			name: "no code at the address: empty return data",
			answers: map[string][]byte{
				callKey(goodCoin, symbolCall): {}, callKey(goodCoin, decimalsCall): {},
			},
		},
		{
			name: "empty symbol and zero decimals are values, not reverts",
			answers: map[string][]byte{
				callKey(goodCoin, symbolCall): abiString(""), callKey(goodCoin, decimalsCall): abiNumber(0),
			},
			wantSymbol: symbol(""), wantDecimals: decimals(0),
		},
		{
			name: "decimals that do not fit",
			answers: map[string][]byte{
				callKey(goodCoin, symbolCall):   abiString("BIG"),
				callKey(goodCoin, decimalsCall): abiNumber(1 << 40),
			},
			wantSymbol: symbol("BIG"),
		},
		{
			name:    "a failing endpoint is an error, not a revert",
			errs:    map[string]error{callKey(goodCoin, symbolCall): rpcDown},
			wantErr: rpcDown,
		},
		{
			name:    "also on the second call",
			answers: map[string][]byte{callKey(goodCoin, symbolCall): abiString("USDC")},
			errs:    map[string]error{callKey(goodCoin, decimalsCall): rpcDown},
			wantErr: rpcDown,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			caller := &fakeCaller{answers: test.answers, errs: test.errs}
			txn, reg := newTestTxn(t, newStore(t), caller)

			token, err := txn.Token(ctx, goodCoin)

			if test.wantErr != nil {
				require.ErrorIs(t, err, test.wantErr)
				assert.Zero(t, reg.TokenCount(), "nothing is recorded")
				assert.False(t, txn.RegistryChanged())

				return
			}

			require.NoError(t, err)
			assert.Equal(t, goodCoin, token.GetAddress())
			assert.Equal(t, test.wantSymbol, token.Symbol)
			assert.Equal(t, test.wantDecimals, token.Decimals)
			assert.Equal(t, 2, caller.calls)

			// The token is created once: the registry answers from now on.
			again, err := txn.Token(ctx, goodCoin)
			require.NoError(t, err)
			assert.Same(t, token, again)
			assert.Equal(t, 2, caller.calls)
			assert.True(t, txn.RegistryChanged())

			batch, err := txn.Batch(t.Context(), 1, 1, 2)
			require.NoError(t, err)
			require.Len(t, batch.Mutations, 1)
			assert.Equal(t, spx.TokensKey(testChainID), batch.Mutations[0].Key)
		})
	}

	t.Run("malformed address", func(t *testing.T) {
		txn, _ := newTestTxn(t, newStore(t), &fakeCaller{})

		_, err := txn.Token(ctx, []byte{1, 2})
		require.Error(t, err)
	})
}

func TestTxnScratchAndCall(t *testing.T) {
	ctx := context.Background()
	caller := &fakeCaller{answers: map[string][]byte{callKey(addr(9), []byte{1, 2, 3, 4}): {0xff}}}
	txn, _ := newTestTxn(t, newStore(t), caller)

	var _ protocol.Txn = txn

	one := txn.Tx([]byte("tx-1"))
	one.Set("seen", 3)

	same := txn.Tx([]byte("tx-1"))
	value, ok := same.Get("seen")
	require.True(t, ok)
	assert.Equal(t, 3, value)

	_, ok = txn.Tx([]byte("tx-2")).Get("seen")
	assert.False(t, ok, "another transaction has its own scratch space")

	out, err := txn.Call(ctx, addr(9), []byte{1, 2, 3, 4})
	require.NoError(t, err)
	assert.Equal(t, []byte{0xff}, out)

	_, err = txn.Call(ctx, addr(9), []byte{9})
	require.ErrorIs(t, err, chain.ErrReverted)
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
		accountType spxpb.AccountType
		want        chain.Kind
		ok          bool
	}{
		{spxpb.AccountType_ACCOUNT_TYPE_UNSPECIFIED, chain.KindUnknown, false},
		{spxpb.AccountType_ACCOUNT_TYPE_USER, chain.KindUnknown, false},
		{spxpb.AccountType_ACCOUNT_TYPE_SPLIT, chain.KindUnknown, false},
		{spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2, chain.KindSplitWalletV2, true},
		{spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1, chain.KindSplitWalletV2, true},
		{spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2, chain.KindSplitWalletV2, true},
		{spxpb.AccountType_ACCOUNT_TYPE_VESTING, chain.KindVestingModule, true},
		{spxpb.AccountType_ACCOUNT_TYPE_WATERFALL, chain.KindWaterfallModule, true},
		{spxpb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT, chain.KindLiquidSplit, true},
		{spxpb.AccountType_ACCOUNT_TYPE_SWAPPER, chain.KindSwapper, true},
		{spxpb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET, chain.KindPassThroughWallet, true},
	}

	// Every account type of the schema is decided here.
	assert.Len(t, tests, len(spxpb.AccountType_name))

	for _, test := range tests {
		t.Run(test.accountType.String(), func(t *testing.T) {
			kind, ok := KindOf(test.accountType)
			assert.Equal(t, test.want, kind)
			assert.Equal(t, test.ok, ok)
		})
	}
}

func TestNewTracked(t *testing.T) {
	reg := registry.New(testChainID, 0)

	add := func(n uint32, accountType spxpb.AccountType) {
		require.NoError(t, reg.AddContract(&spxpb.Contract{Address: addr(n), Type: accountType}))
	}

	add(30, spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2)
	add(10, spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2)
	add(20, spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1)
	add(40, spxpb.AccountType_ACCOUNT_TYPE_SPLIT)
	add(50, spxpb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT)

	tracked := NewTracked(reg)
	assert.Equal(t, 4, tracked.Len())
	assert.Equal(t, [][]byte{addr(10), addr(20), addr(30)}, tracked.Addresses(chain.KindSplitWalletV2))
	assert.Equal(t, [][]byte{addr(50)}, tracked.Addresses(chain.KindLiquidSplit))
	assert.Empty(t, tracked.Addresses(chain.KindSwapper))

	kind, ok := tracked.Kind(addr(50))
	require.True(t, ok)
	assert.Equal(t, chain.KindLiquidSplit, kind)

	_, ok = tracked.Kind(addr(40))
	assert.False(t, ok, "a v1 split is not followed")
}

type fakeReceipts struct{ logs []chain.Log }

func (f *fakeReceipts) TransactionLogs(context.Context, []byte) ([]chain.Log, error) {
	return f.logs, nil
}

// The batch view hands out transaction receipts if it was given a reader,
// and says so clearly if it was not.
func TestTxnTransactionLogs(t *testing.T) {
	st := newStore(t)
	seed(t, st)

	txn, _ := newTestTxn(t, st, &fakeCaller{})

	var reader protocol.TransactionLogReader = txn

	_, err := reader.TransactionLogs(context.Background(), make([]byte, 32))
	require.ErrorIs(t, err, protocol.ErrNoTransactionLogs)

	txn.params.Receipts = &fakeReceipts{logs: []chain.Log{{LogIndex: 7}}}

	logs, err := reader.TransactionLogs(context.Background(), make([]byte, 32))
	require.NoError(t, err)
	require.Len(t, logs, 1)
	assert.Equal(t, uint64(7), logs[0].LogIndex)
}

type fakeInputs struct{ transaction chain.Transaction }

func (f *fakeInputs) Transaction(context.Context, []byte) (*chain.Transaction, error) {
	return &f.transaction, nil
}

// The batch view hands out transactions if it was given a reader, and says
// so clearly if it was not.
func TestTxnTransactionInput(t *testing.T) {
	st := newStore(t)
	seed(t, st)

	txn, _ := newTestTxn(t, st, &fakeCaller{})

	var reader protocol.TransactionInputReader = txn

	_, err := reader.TransactionInput(context.Background(), make([]byte, 32))
	require.ErrorIs(t, err, protocol.ErrNoTransactionInput)

	txn.params.Inputs = &fakeInputs{transaction: chain.Transaction{From: addr(1), Input: []byte{7}}}

	transaction, err := reader.TransactionInput(context.Background(), make([]byte, 32))
	require.NoError(t, err)
	assert.Equal(t, addr(1), transaction.From)
	assert.Nil(t, transaction.To)
	assert.Equal(t, []byte{7}, transaction.Input)
}

// Events filed under a contract account get an entry in the chain's activity
// feed; events filed under a user do not.
func TestTxnFeedEntries(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	seed(t, st)

	txn, _ := newTestTxn(t, st, &fakeCaller{})

	contract, user := addr(0x7001), addr(0x7002)

	emit := func(address []byte, accountType spxpb.AccountType, timestamp uint64, id string) {
		file, err := txn.Account(ctx, address)
		require.NoError(t, err)

		file.SetAccount(&spxpb.Account{Type: accountType})

		event := &spxpb.Event{
			Type:      spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTION,
			Timestamp: timestamp, RawId: id,
		}
		require.NoError(t, file.Emit(event))
	}

	emit(contract, spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2, 20, "later")
	emit(contract, spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2, 10, "earlier")
	emit(user, spxpb.AccountType_ACCOUNT_TYPE_USER, 15, "of a user")

	_, err := txn.Batch(t.Context(), 1, 101, 110)
	require.NoError(t, err)

	entries := txn.FeedEntries()
	require.Len(t, entries, 2)
	assert.Equal(t, "earlier", entries[0].GetRawId(), "feed order, not emission order")
	assert.Equal(t, "later", entries[1].GetRawId())
	assert.Equal(t, contract, entries[0].GetContract())
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2, entries[0].GetAccountType())
}

// TestTxnBatchWritesCopies checks that ending a batch brings the copies up
// to date: a split set by a handler gives its recipient and its controller
// their relations, and the split the account types of both.
func TestTxnBatchWritesCopies(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)

	txn, _ := newTestTxn(t, st, &fakeCaller{})
	split, recipient, controller := addr(0x51), addr(0xa1), addr(0xc1)

	for _, user := range [][]byte{recipient, controller} {
		file, err := txn.Account(ctx, user)
		require.NoError(t, err)
		file.SetAccount(&spxpb.Account{Type: spxpb.AccountType_ACCOUNT_TYPE_USER, CreatedBlock: 101})
	}

	require.NoError(t, txn.Track(chain.NewContract{Address: split},
		spxpb.AccountType_ACCOUNT_TYPE_SPLIT, 101))

	file, err := txn.Account(ctx, split)
	require.NoError(t, err)
	file.SetAccount(&spxpb.Account{Type: spxpb.AccountType_ACCOUNT_TYPE_SPLIT, CreatedBlock: 101})
	file.SetSplit(&spxpb.Split{
		Controller: controller, PendingController: make([]byte, 20), ChangedBlock: 101,
		Recipients: []*spxpb.Recipient{{Account: recipient, Ownership: []byte{1}, SinceBlock: 101}},
	})

	batch, err := txn.Batch(ctx, 1, 101, 110)
	require.NoError(t, err)

	for _, m := range batch.Mutations {
		require.NoError(t, journal.Apply(ctx, st, m, batch.Number))
	}

	loaded, written := txn.Accounts()
	// The zero address is the pending controller: read for its type, not
	// written.
	assert.Equal(t, 4, loaded)
	assert.Equal(t, 3, written)

	for holder, role := range map[string]spxpb.Role{
		string(recipient):  spxpb.Role_ROLE_RECIPIENT,
		string(controller): spxpb.Role_ROLE_CONTROLLER,
	} {
		snap, err := account.Read(ctx, st, testChainID, []byte(holder))
		require.NoError(t, err)
		require.Len(t, snap.Relations, 1)
		assert.Equal(t, role, snap.Relations[0].GetRole())
		assert.Equal(t, split, snap.Relations[0].GetContract())
		assert.Equal(t, uint64(101), snap.Relations[0].GetSinceBlock())
		assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, snap.Relations[0].GetContractType())
	}

	snap, err := account.Read(ctx, st, testChainID, split)
	require.NoError(t, err)
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_USER, snap.State.Split().GetControllerType())
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_USER,
		snap.State.Split().GetRecipients()[0].GetAccountType())
}
