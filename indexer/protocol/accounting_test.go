package protocol

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

func TestJointIDAndData(t *testing.T) {
	assert.Equal(t, "sse-0xab-7", jointID("sse", "0xab", "7"))
	assert.Equal(t, `{"token":"0x00","amount":"12"}`,
		encodeData(pair{"token", "0x00"}, pair{"amount", "12"}))
	assert.Equal(t, `{"a":"1"}`, encodeData(pair{"a", "1"}, pair{"skipped", ""}))
	assert.Equal(t, `{}`, encodeData())
	assert.Equal(t, `{"k":"q\"\\"}`, encodeData(pair{"k", `q"\`}))
}

func TestCreateAccount(t *testing.T) {
	const (
		split   = spxpb.AccountType_ACCOUNT_TYPE_SPLIT
		splitV2 = spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2
		none    = spxpb.AccountType_ACCOUNT_TYPE_UNSPECIFIED
	)

	tests := []struct {
		name string
		// existing is the type the account has at block 10; none for no
		// account.
		existing spxpb.AccountType
		create   spxpb.AccountType
		want     *spxpb.Account
		wantErr  error
	}{
		{
			name: "new user", existing: none, create: typeUser,
			want: &spxpb.Account{
				Type: typeUser, CreatedBlock: 20, LatestBlock: 20, LatestActivity: 1_700_000_020,
			},
		},
		{
			name: "new contract", existing: none, create: split,
			want: &spxpb.Account{
				Type: split, CreatedBlock: 20, LatestBlock: 20, LatestActivity: 1_700_000_020,
			},
		},
		{
			name: "user seen again is untouched", existing: typeUser, create: typeUser,
			want: &spxpb.Account{
				Type: typeUser, CreatedBlock: 10, LatestBlock: 10, LatestActivity: 1_700_000_010,
			},
		},
		{
			name: "user becomes a contract", existing: typeUser, create: split,
			want: &spxpb.Account{
				Type: split, CreatedBlock: 10, LatestBlock: 20, LatestActivity: 1_700_000_020,
			},
		},
		{
			name: "contract seen as user keeps its type", existing: split, create: typeUser,
			want: &spxpb.Account{
				Type: split, CreatedBlock: 10, LatestBlock: 10, LatestActivity: 1_700_000_010,
			},
		},
		{
			name: "same contract type is untouched", existing: split, create: split,
			want: &spxpb.Account{
				Type: split, CreatedBlock: 10, LatestBlock: 10, LatestActivity: 1_700_000_010,
			},
		},
		{
			name: "contract to another contract", existing: split, create: splitV2,
			wantErr: ErrContractToContract,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := newTestEnv(t)
			ctx := context.Background()
			txn := env.begin()

			if test.existing != none {
				first := testLog(testSplitMain, 10, 1, 0)
				require.NoError(t, newLogRun(txn, &first).createAccount(ctx, a(1), test.existing))
			}

			second := testLog(testSplitMain, 20, 2, 0)
			err := newLogRun(txn, &second).createAccount(ctx, a(1), test.create)

			if test.wantErr != nil {
				require.ErrorIs(t, err, test.wantErr)

				return
			}

			require.NoError(t, err)
			env.commit(txn)

			got := env.snapshot(a(1)).State.Account()
			assert.Equal(t, test.want.GetType(), got.GetType())
			assert.Equal(t, test.want.GetCreatedBlock(), got.GetCreatedBlock())
			assert.Equal(t, test.want.GetLatestBlock(), got.GetLatestBlock())
			assert.Equal(t, test.want.GetLatestActivity(), got.GetLatestActivity())
		})
	}
}

func TestUpdateAccount(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	txn := env.begin()

	at := func(block uint64) *logRun {
		log := testLog(testSplitMain, block, byte(block), 0)

		return newLogRun(txn, &log)
	}

	require.ErrorIs(t, at(5).updateAccount(ctx, a(1)), ErrNoAccount)

	require.NoError(t, at(10).createAndUpdateAccount(ctx, a(1)))
	require.NoError(t, at(30).createAndUpdateAccount(ctx, a(1)))
	// An older block does not move the account back, nor does the same one.
	require.NoError(t, at(20).updateAccount(ctx, a(1)))
	require.NoError(t, at(30).updateAccount(ctx, a(1)))

	env.commit(txn)

	got := env.snapshot(a(1)).State.Account()
	assert.Equal(t, typeUser, got.GetType())
	assert.Equal(t, uint64(10), got.GetCreatedBlock())
	assert.Equal(t, uint64(30), got.GetLatestBlock())
	assert.Equal(t, uint64(1_700_000_030), got.GetLatestActivity())
}

func TestAmounts(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	txn := env.begin()
	log := testLog(testWarehouse, 10, 1, 0)
	r := newLogRun(txn, &log)

	token, contract := a(0xee), testWarehouse

	// Signed arithmetic: below zero and back.
	require.NoError(t, r.updateContractTokenBalance(ctx, contract, a(1), token, big10("-5")))
	require.NoError(t, r.updateContractTokenBalance(ctx, contract, a(1), token, big10("-3")))
	require.NoError(t, r.updateContractTokenBalance(ctx, contract, a(2), token, big10("-5")))
	require.NoError(t, r.updateContractTokenBalance(ctx, contract, a(2), token, big10("5")))
	require.NoError(t, r.setContractTokenBalance(ctx, contract, a(3), token, bigOne))
	require.NoError(t, r.addContractEarnings(ctx, contract, a(3), token, big10("7")))
	require.NoError(t, r.addContractEarnings(ctx, contract, a(3), token, big10("8")))
	require.NoError(t, r.addContractWithdrawals(ctx, contract, a(3), token, big10("0")))
	require.NoError(t, r.addContractDeposits(ctx, contract, a(3), token, big10("9")))
	require.NoError(t, r.updateDistributionAmount(ctx, a(3), token,
		big10("340282366920938463463374607431768211456")))

	env.commit(txn)

	assert.Equal(t, "-8", env.amount(a(1), kindBalance, contract, token))
	assert.Equal(t, "0", env.amount(a(2), kindBalance, contract, token))
	assert.Equal(t, "1", env.amount(a(3), kindBalance, contract, token))
	assert.Equal(t, "15", env.amount(a(3), kindEarnings, contract, token))
	assert.Equal(t, "0", env.amount(a(3), kindWithdrawn, contract, token))
	assert.Equal(t, "9", env.amount(a(3), kindDeposited, contract, token))
	assert.Equal(t, "340282366920938463463374607431768211456",
		env.amount(a(3), kindDistributed, nil, token))
	assert.Equal(t, "", env.amount(a(3), kindDistributed, contract, token))
}

func TestGetBasicContract(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	for _, block := range []uint64{10, 20} {
		txn := env.begin()
		log := testLog(testSplitMain, block, byte(block), 0)

		require.NoError(t, newLogRun(txn, &log).getBasicContract(ctx, testSplitMain))
		env.commit(txn)
	}

	state := env.snapshot(testSplitMain).State
	require.NotNil(t, state.BasicContract())
	// The account is created with the entity and not touched again.
	assert.Equal(t, typeUser, state.Account().GetType())
	assert.Equal(t, uint64(10), state.Account().GetLatestBlock())
}

func TestEventPolicy(t *testing.T) {
	const (
		typeWithdrawal = spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WITHDRAWAL
		typeToken      = spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_TOKEN_WITHDRAWAL
	)

	build := func(txn Txn) *logRun {
		log := testLog(testSplitMain, 10, 1, 7)
		r := newLogRun(txn, &log)

		id := r.saveWithdrawalEvent(a(1))
		r.handleTokenWithdrawalEvent(id, a(0xb), big10("2"), a(1))
		r.handleTokenWithdrawalEvent(id, a(0xa), big10("1"), a(1))
		// Saving an id again replaces the entity.
		r.handleTokenWithdrawalEvent(id, a(0xb), big10("3"), a(1))

		return r
	}

	we := "we-" + txHex(1) + "-7-" + hexAddress(a(1))

	tests := []struct {
		name   string
		policy account.EventPolicy
		// want lists the stored ids; children the ids inside the withdrawal
		// event.
		want     []string
		children []string
	}{
		{
			name:   "default: token withdrawals are children only",
			policy: account.DefaultEventPolicy(),
			want:   []string{we},
			children: []string{
				"t-" + we + "-" + hexAddress(a(0xa)),
				"t-" + we + "-" + hexAddress(a(0xb)),
			},
		},
		{
			name:   "store everything",
			policy: account.EventPolicy{},
			want: []string{
				"t-" + we + "-" + hexAddress(a(0xa)),
				"t-" + we + "-" + hexAddress(a(0xb)),
				we,
			},
			children: []string{
				"t-" + we + "-" + hexAddress(a(0xa)),
				"t-" + we + "-" + hexAddress(a(0xb)),
			},
		},
		{
			name:     "children dropped",
			policy:   account.EventPolicy{Drop: []spxpb.AccountEventType{typeToken}},
			want:     []string{we},
			children: []string{},
		},
		{
			name:   "upstream dropped, children keep its id",
			policy: account.EventPolicy{Drop: []spxpb.AccountEventType{typeWithdrawal}},
			want: []string{
				"t-" + we + "-" + hexAddress(a(0xa)),
				"t-" + we + "-" + hexAddress(a(0xb)),
			},
		},
		{
			name: "upstream dropped, embedded-only children become entries",
			policy: account.EventPolicy{
				Drop:      []spxpb.AccountEventType{typeWithdrawal},
				EmbedOnly: []spxpb.AccountEventType{typeToken},
			},
			want: []string{
				"t-" + we + "-" + hexAddress(a(0xa)),
				"t-" + we + "-" + hexAddress(a(0xb)),
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := newTestEnv(t)
			env.policy = test.policy

			txn := env.begin()
			require.NoError(t, build(txn).events.flush(context.Background(), txn))
			env.commit(txn)

			assert.Equal(t, test.want, env.eventIDs(a(1)))

			for _, event := range env.events(a(1)) {
				assert.Empty(t, event.GetAccount(), "a top-level event has no account")

				if event.GetType() == typeWithdrawal {
					ids := make([]string, 0, len(event.GetChildren()))

					for _, child := range event.GetChildren() {
						ids = append(ids, child.ID())
						assert.Equal(t, a(1), child.GetAccount())
						assert.Nil(t, child.GetUpstreamEvent())
						assert.Empty(t, child.GetUpstreamRawId())
					}

					assert.Equal(t, test.children, ids)

					continue
				}

				if event.GetUpstreamEvent() == nil {
					assert.Equal(t, we, event.GetUpstreamRawId())
				} else {
					assert.Equal(t, we, event.UpstreamID())
					assert.Equal(t, a(1), event.GetUpstreamEvent().GetAccount())
					assert.Empty(t, event.GetUpstreamEvent().GetChildren())
				}

				if event.ID() == "t-"+we+"-"+hexAddress(a(0xb)) {
					assert.Equal(t, `{"token":"`+hexAddress(a(0xb))+`","amount":"3"}`, dataOf(event))
				}
			}
		})
	}
}

func TestTransactionScratch(t *testing.T) {
	env := newTestEnv(t)
	txn := env.begin()

	first := testLog(testSplitMain, 10, 1, 3)
	second := testLog(testSplitMain, 10, 1, 4)

	newLogRun(txn, &first).saveSetSplitEvent(a(1), "create")
	newLogRun(txn, &second).saveSetSplitEvent(a(2), "create")
	newLogRun(txn, &second).saveWithdrawalEvent(a(3))

	ids, ok := txn.Tx(first.TxHash).Get(ScratchSetSplitEvents)
	require.True(t, ok)
	assert.Equal(t, []string{"sse-" + txHex(1) + "-3", "sse-" + txHex(1) + "-4"}, ids)

	ids, ok = txn.Tx(first.TxHash).Get(ScratchWithdrawEvents)
	require.True(t, ok)
	assert.Equal(t, []string{"we-" + txHex(1) + "-4-" + hexAddress(a(3))}, ids)

	_, ok = txn.Tx(first.TxHash).Get(ScratchDistributionEvents)
	assert.False(t, ok)
}
