package protocol

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

func TestJointIDAndData(t *testing.T) {
	assert.Equal(t, "sse-0xab-7", jointID("sse", "0xab", "7"))

	event := &pendingEvent{event: &activity.Event{}}

	event.setData(pair{"token", "0x00"}, pair{"amount", "12"})
	assert.Equal(t, map[string]string{"token": "0x00", "amount": "12"}, event.event.Data)

	// A name without a value is left out.
	event.setData(pair{"a", "1"}, pair{"skipped", ""})
	assert.Equal(t, map[string]string{"a": "1"}, event.event.Data)

	event.setData()
	assert.Empty(t, event.event.Data)
}

func TestCreateAccount(t *testing.T) {
	const (
		split   = splitspb.AccountType_ACCOUNT_TYPE_SPLIT
		splitV2 = splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2
		none    = splitspb.AccountType_ACCOUNT_TYPE_UNSPECIFIED
	)

	tests := []struct {
		name string
		// existing is the type the account has at block 10; none for no
		// account.
		existing splitspb.AccountType
		create   splitspb.AccountType
		want     *splitspb.Account
		wantErr  error
	}{
		{
			name: "new user", existing: none, create: typeUser,
			want: &splitspb.Account{Type: typeUser, CreatedBlock: 20},
		},
		{
			name: "new contract", existing: none, create: split,
			want: &splitspb.Account{Type: split, CreatedBlock: 20},
		},
		{
			name: "user seen again is untouched", existing: typeUser, create: typeUser,
			want: &splitspb.Account{Type: typeUser, CreatedBlock: 10},
		},
		{
			name: "user becomes a contract", existing: typeUser, create: split,
			want: &splitspb.Account{Type: split, CreatedBlock: 10},
		},
		{
			name: "contract seen as user keeps its type", existing: split, create: typeUser,
			want: &splitspb.Account{Type: split, CreatedBlock: 10},
		},
		{
			name: "same contract type is untouched", existing: split, create: split,
			want: &splitspb.Account{Type: split, CreatedBlock: 10},
		},
		{
			name: "contract to another contract", existing: split, create: splitV2,
			wantErr: ErrContractToContract,
		},
		{
			// An oracle is no account of the protocol: the address gets its
			// account as if it had none.
			name: "oracle becomes an account", existing: typeOracle, create: typeUser,
			want: &splitspb.Account{Type: typeUser, CreatedBlock: 20},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := newTestEnv(t)
			ctx := context.Background()
			txn := env.begin()

			switch test.existing {
			case none:
			case typeOracle:
				account, err := txn.Account(ctx, a(1))
				require.NoError(t, err)
				account.SetInfo(&splitspb.Account{Type: typeOracle, CreatedBlock: 10})
			default:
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

			got := env.account(a(1)).Info()
			assert.Equal(t, test.want.GetType(), got.GetType())
			assert.Equal(t, test.want.GetCreatedBlock(), got.GetCreatedBlock())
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
	// An account that exists is left as it is, whatever the block.
	require.NoError(t, at(20).updateAccount(ctx, a(1)))
	require.NoError(t, at(30).updateAccount(ctx, a(1)))

	env.commit(txn)

	got := env.account(a(1)).Info()
	assert.Equal(t, typeUser, got.GetType())
	assert.Equal(t, uint64(10), got.GetCreatedBlock())

	// Seeing the account again changes nothing: nothing is written.
	txn = env.begin()
	require.NoError(t, at(40).createAndUpdateAccount(ctx, a(1)))
	require.NoError(t, at(40).updateAccount(ctx, a(1)))
	env.commit(txn)
	assert.Empty(t, env.writes[len(env.writes)-1].keys)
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
	// The balance inside SplitMain is another sum than the one inside the
	// warehouse.
	require.NoError(t, r.updateContractTokenBalance(ctx, testSplitMain, a(2), token, big10("4")))
	require.NoError(t, r.setContractTokenBalance(ctx, a(3), token, bigOne))
	require.NoError(t, r.addContractEarnings(ctx, contract, a(3), token, big10("7")))
	require.NoError(t, r.addContractEarnings(ctx, contract, a(3), token, big10("8")))
	require.NoError(t, r.addContractWithdrawals(ctx, a(4), token, big10("0")))
	require.NoError(t, r.updateDistributionAmount(ctx, a(3), token,
		big10("340282366920938463463374607431768211456")))

	env.commit(txn)

	assert.Equal(t, "0 0 0 -8 0", env.sums(a(1), token))
	assert.Equal(t, "0 0 4 0 0", env.sums(a(2), token))
	assert.Equal(t, "15 0 1 0 340282366920938463463374607431768211456", env.sums(a(3), token))
	// A total is created with zero too.
	assert.Equal(t, &total{
		Earned: "0", Withdrawn: "0", SplitMain: "0", Warehouse: "0", Distributed: "0", Changed: 10,
	}, env.total(a(4), token))
	// The warehouse is no split: what was earned from it is in no member
	// list.
	assert.Empty(t, env.members(contract))

	// A change that alters nothing is none: the total keeps its block and
	// nothing is written.
	txn = env.begin()
	later := testLog(testWarehouse, 20, 2, 0)
	r = newLogRun(txn, &later)

	require.NoError(t, r.setContractTokenBalance(ctx, a(3), token, bigOne))
	require.NoError(t, r.addContractWithdrawals(ctx, a(4), token, big10("0")))
	env.commit(txn)

	assert.Empty(t, env.writes[len(env.writes)-1].keys)
	assert.Equal(t, uint64(10), env.total(a(3), token).Changed)

	// A distributed sum has no sign.
	txn = env.begin()
	r = newLogRun(txn, &later)
	require.ErrorIs(t, r.updateDistributionAmount(ctx, a(4), token, big10("-1")),
		ErrNegativeDistribution)
}

// What an address earns from a split is added to its own total and to the
// split's member list, also for an address that is no member.
func TestEarningsFromSplit(t *testing.T) {
	env := newTestEnv(t)
	env.run(createSplitStep())

	ctx := context.Background()
	txn := env.begin()
	log := testLog(testWarehouse, 150, 2, 0)
	r := newLogRun(txn, &log)

	require.NoError(t, r.createAccount(ctx, v1Dave, typeUser))
	require.NoError(t, r.addContractEarnings(ctx, v1Split, v1Alice, v1Token, big10("7")))
	require.NoError(t, r.addContractEarnings(ctx, v1Split, v1Alice, v1Token, big10("-2")))
	require.NoError(t, r.addContractEarnings(ctx, v1Split, v1Dave, v1Token, big10("3")))
	env.commit(txn)

	assert.Equal(t, "5 0 0 0 0", env.sums(v1Alice, v1Token))
	assert.Equal(t, "5", env.earnedFrom(v1Split, v1Alice, v1Token))
	assert.Equal(t, "3", env.earnedFrom(v1Split, v1Dave, v1Token))

	members := env.members(v1Split)
	require.Len(t, members, 4)
	assert.Equal(t, member{
		Address: hexAddress(v1Dave), Type: typeUser, Share: "0", Former: true,
		Earned: map[string]string{hexAddress(v1Token): "3"},
	}, members[3])
	assert.Equal(t, uint32(3), env.account(v1Split).MemberCount())
	assert.Empty(t, env.relations(v1Dave), "earning from a split is no role in it")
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

	// The account is created once and not touched again.
	info := env.account(testSplitMain).Info()
	assert.Equal(t, typeUser, info.GetType())
	assert.Equal(t, uint64(10), info.GetCreatedBlock())
	assert.Empty(t, env.writes[1].keys)
}

// The tokens of a withdrawal are events of their own in the accounting and
// a part of the withdrawal's line in the log.
func TestWithdrawalLine(t *testing.T) {
	env := newTestEnv(t)
	txn := env.begin()

	require.NoError(t, applyStep(txn, step{
		log: testLog(testSplitMain, 10, 1, 7),
		apply: func(_ context.Context, r *logRun, _ abi.Args) error {
			id := r.saveWithdrawalEvent(a(1))
			r.handleTokenWithdrawalEvent(id, a(0xb), big10("2"), a(1))
			r.handleTokenWithdrawalEvent(id, a(0xa), big10("1"), a(1))
			// Saving an id again replaces the entity.
			r.handleTokenWithdrawalEvent(id, a(0xb), big10("3"), a(1))

			return nil
		},
	}))
	env.commit(txn)

	we := "we-" + txHex(1) + "-7-" + hexAddress(a(1))

	assert.Equal(t, []string{we}, env.eventIDs(a(1)), "one line")
	assert.Equal(t, []string{
		"t-" + we + "-" + hexAddress(a(0xa)),
		"t-" + we + "-" + hexAddress(a(0xb)),
	}, env.childIDs(we))

	token := env.event(a(1), "t-"+we+"-"+hexAddress(a(0xb)))
	assert.Equal(t, "amount=3 token="+hexAddress(a(0xb)), dataOf(token))
	assert.Equal(t, we, token.upstreamID)
	assert.Nil(t, env.storedLine(token.Event))

	account, lines := env.lines(a(1))
	require.Len(t, lines, 1)

	line := lines[0]
	assert.Equal(t, splitspb.EventKind_EVENT_KIND_WITHDRAWAL, line.GetKind())
	assert.Equal(t, uint64(10), line.GetBlock())
	assert.Equal(t, uint32(7), line.GetLogIndex())
	assert.Equal(t, uint32(2), line.GetCount())
	assert.False(t, line.GetDetail())

	// Ordered by token.
	require.Len(t, line.GetAmounts(), 2)
	assert.Equal(t, a(0xa), account.TokenAddress(line.GetAmounts()[0].GetToken()))
	assert.Equal(t, "1", amountOf(line.GetAmounts()[0].GetAmount()).String())
	assert.Equal(t, a(0xb), account.TokenAddress(line.GetAmounts()[1].GetToken()))
	assert.Equal(t, "3", amountOf(line.GetAmounts()[1].GetAmount()).String())

	// An address that is no contract has no line in the feed.
	assert.Empty(t, txn.memory.FeedLines())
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
