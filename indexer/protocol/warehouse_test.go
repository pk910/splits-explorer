package protocol

import (
	"math/big"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// transferStep is a Transfer of v1Token in block 100, transaction 1.
func transferStep(logIndex uint64, caller, sender, receiver []byte, amount string) step {
	return step{
		log:   testLog(testWarehouse, 100, 1, logIndex),
		apply: handleWarehouseTransfer,
		args: args("caller", caller, "sender", sender, "receiver", receiver,
			"id", new(big.Int).SetBytes(v1Token), "amount", big10(amount)),
	}
}

func TestTokenOfID(t *testing.T) {
	token, err := tokenOfID(big10("238"))
	require.NoError(t, err)
	assert.Equal(t, a(0xee), token)

	token, err = tokenOfID(new(big.Int).SetBytes(testWarehouse))
	require.NoError(t, err)
	assert.Equal(t, testWarehouse, token)

	_, err = tokenOfID(new(big.Int).Lsh(bigOne, 160))
	require.Error(t, err)
}

func TestWarehouseTransfer(t *testing.T) {
	env := newTestEnv(t)

	txn := env.begin()
	// Deposit by the split for itself, deposit by Dave for Alice, transfer
	// from the split to Bob.
	require.NoError(t, applyStep(txn, transferStep(1, v2Wallet, zeroAddress, v2Wallet, "1000")))
	require.NoError(t, applyStep(txn, transferStep(2, v1Dave, zeroAddress, v1Alice, "70")))
	require.NoError(t, applyStep(txn, transferStep(3, v2Wallet, v2Wallet, v1Bob, "400")))
	assert.Equal(t, []string{hexAddress(v1Token), hexAddress(v1Token), hexAddress(v1Token)},
		txn.tokenReads)
	env.commit(txn)

	// The zero address is the counterparty of every deposit: its balance
	// is negative, as in the dump.
	assert.Equal(t, "-1070", env.amount(zeroAddress, kindBalance, testWarehouse, v1Token))
	assert.Equal(t, typeUser, env.snapshot(zeroAddress).State.Type())

	assert.Equal(t, "600", env.amount(v2Wallet, kindBalance, testWarehouse, v1Token))
	assert.Equal(t, "", env.amount(v2Wallet, kindEarnings, v2Wallet, v1Token),
		"a deposit for oneself is no earning")
	assert.Equal(t, "", env.amount(v2Wallet, kindDeposited, testWarehouse, v1Token))

	assert.Equal(t, "70", env.amount(v1Alice, kindBalance, testWarehouse, v1Token))
	assert.Equal(t, "70", env.amount(v1Alice, kindEarnings, v1Dave, v1Token))
	assert.Equal(t, "70", env.amount(v1Alice, kindDeposited, testWarehouse, v1Token))

	assert.Equal(t, "400", env.amount(v1Bob, kindBalance, testWarehouse, v1Token))
	assert.Equal(t, "400", env.amount(v1Bob, kindEarnings, v2Wallet, v1Token))
	assert.Equal(t, "", env.amount(v1Bob, kindDeposited, testWarehouse, v1Token))

	warehouse := env.snapshot(testWarehouse).State
	require.NotNil(t, warehouse.BasicContract())
	assert.Equal(t, typeUser, warehouse.Type())

	for _, user := range [][]byte{v2Wallet, v1Dave, v1Alice, v1Bob} {
		assert.Equal(t, typeUser, env.snapshot(user).State.Type())
		// The two transfer event types are dropped by the default policy.
		assert.Empty(t, env.eventIDs(user))
	}
}

func TestWarehouseTransferEventsWhenStored(t *testing.T) {
	const (
		typeTransfer = spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_TRANSFER
		typeReceived = spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_RECEIVED_TRANSFER
	)

	wte := "wte-" + txHex(1) + "-3"
	wrte := "wrte-" + txHex(1) + "-3"

	t.Run("everything stored", func(t *testing.T) {
		env := newTestEnv(t)
		env.policy = account.EventPolicy{}
		env.run(transferStep(3, v1Dave, v2Wallet, v1Bob, "400"))

		transfer := env.event(v2Wallet, wte)
		assert.Equal(t, typeTransfer, transfer.GetType())
		assert.Equal(t, `{"caller":"`+hexAddress(v1Dave)+`","sender":"`+hexAddress(v2Wallet)+
			`","receiver":"`+hexAddress(v1Bob)+`","token":"`+hexAddress(v1Token)+
			`","amount":"400"}`, dataOf(transfer))
		assert.Empty(t, transfer.GetUpstreamAccount())
		assert.False(t, transfer.GetNoTransaction())
		require.Len(t, transfer.GetChildren(), 1)
		assert.Equal(t, wrte, transfer.GetChildren()[0].ID())
		assert.Equal(t, v1Bob, transfer.GetChildren()[0].GetAccount())

		received := env.event(v1Bob, wrte)
		assert.Equal(t, typeReceived, received.GetType())
		assert.Equal(t, "<none>", dataOf(received))
		assert.Empty(t, received.GetUpstreamAccount())
		assert.True(t, received.GetNoTransaction())
		assert.Equal(t, wte, received.UpstreamID())
		assert.Equal(t, v2Wallet, received.GetUpstreamEvent().GetAccount())

		_, ok := received.Transaction()
		assert.False(t, ok)

		// No "sent" event exists: the mapping never saves it.
		assert.Equal(t, []string{wte}, env.eventIDs(v2Wallet))
		assert.Empty(t, env.eventIDs(v1Dave))
	})

	t.Run("only the transfer dropped", func(t *testing.T) {
		env := newTestEnv(t)
		env.policy = account.EventPolicy{Drop: []spxpb.AccountEventType{typeTransfer}}
		env.run(transferStep(3, v1Dave, v2Wallet, v1Bob, "400"))

		assert.Empty(t, env.eventIDs(v2Wallet))

		received := env.event(v1Bob, wrte)
		assert.Nil(t, received.GetUpstreamEvent())
		assert.Equal(t, wte, received.GetUpstreamRawId())
	})
}

func TestWarehouseWithdraw(t *testing.T) {
	env := newTestEnv(t)
	env.run(step{
		log:   testLog(testWarehouse, 100, 1, 4),
		apply: handleWarehouseWithdraw,
		args: args("owner", v1Alice, "token", v1Token, "withdrawer", v1Dave,
			"amount", big10("69"), "reward", big10("1")),
	})

	event := env.event(v1Alice, "wwe-"+txHex(1)+"-4")
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_WITHDRAW, event.GetType())
	assert.Equal(t, `{"withdrawer":"`+hexAddress(v1Dave)+`","owner":"`+hexAddress(v1Alice)+
		`","token":"`+hexAddress(v1Token)+`","amount":"69","reward":"1"}`, dataOf(event))
	assert.Empty(t, event.GetUpstreamAccount())

	assert.Equal(t, "69", env.amount(v1Alice, kindWithdrawn, testWarehouse, v1Token))
	assert.Equal(t, "", env.amount(v1Alice, kindBalance, testWarehouse, v1Token),
		"the balance changes with the Transfer event of the burn")
	assert.Equal(t, typeUser, env.snapshot(v1Dave).State.Type())
	assert.Empty(t, env.eventIDs(v1Dave))
	assert.NotNil(t, env.snapshot(testWarehouse).State.BasicContract())
	assert.Len(t, env.tokens, 1)
}

func TestWarehouseSettings(t *testing.T) {
	env := newTestEnv(t)
	log := func(logIndex uint64) step {
		return step{log: testLog(testWarehouse, 100, 1, logIndex)}
	}

	approval := log(1)
	approval.apply = handleWarehouseApproval
	approval.args = args("owner", v1Alice, "spender", v1Bob,
		"id", new(big.Int).SetBytes(v1Token), "amount", big10("12"))

	operator := log(2)
	operator.apply = handleWarehouseOperatorSet
	operator.args = args("owner", v1Alice, "spender", v1Carol, "approved", true)

	nonce := log(3)
	nonce.apply = handleWarehouseNonceInvalidation
	nonce.args = args("owner", v1Alice, "nonce", big10("42"))

	config := log(4)
	config.apply = handleWarehouseWithdrawConfigUpdated
	config.args = args("owner", v1Alice, "config", []any{big10("250"), true})

	env.run(approval, operator, nonce, config)

	assert.Equal(t, []string{
		"wae-" + txHex(1) + "-1",
		"wose-" + txHex(1) + "-2",
		"wnie-" + txHex(1) + "-3",
		"wwce-" + txHex(1) + "-4",
	}, env.eventIDs(v1Alice))

	events := env.events(v1Alice)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_APPROVAL, events[0].GetType())
	assert.Equal(t, `{"owner":"`+hexAddress(v1Alice)+`","spender":"`+hexAddress(v1Bob)+
		`","amount":"12"}`, dataOf(events[0]))
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_OPERATOR_SET,
		events[1].GetType())
	assert.Equal(t, "<none>", dataOf(events[1]), "the mapping never assigns the data")
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_NONCE_INVALIDATION,
		events[2].GetType())
	assert.Equal(t, `{"nonce":"42"}`, dataOf(events[2]))
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_WITHDRAW_CONFIG_UPDATE,
		events[3].GetType())
	assert.Equal(t, `{"incentive":"250","paused":"true"}`, dataOf(events[3]))

	for _, event := range events {
		assert.Empty(t, event.GetUpstreamAccount())
		assert.False(t, event.GetNoTransaction())
	}

	stored := env.snapshot(v1Alice).State.WithdrawConfig()
	require.NotNil(t, stored)
	assert.Equal(t, "250", amountOf(stored.GetIncentive()).String())
	assert.True(t, stored.GetPaused())

	// Spender and operator get accounts, nothing else.
	for _, user := range [][]byte{v1Bob, v1Carol} {
		assert.Equal(t, typeUser, env.snapshot(user).State.Type())
		assert.Empty(t, env.eventIDs(user))
	}

	// These four do not create the warehouse's BasicContract.
	assert.False(t, env.exists(testWarehouse))

	// A second config replaces the first.
	config.log = testLog(testWarehouse, 200, 2, 1)
	config.args = args("owner", v1Alice, "config", []any{big10("0"), false})
	env.run(config)

	stored = env.snapshot(v1Alice).State.WithdrawConfig()
	assert.Empty(t, stored.GetIncentive())
	assert.False(t, stored.GetPaused())
	assert.Equal(t, `{"incentive":"0","paused":"false"}`,
		dataOf(env.event(v1Alice, "wwce-"+txHex(2)+"-1")))
	assert.Equal(t, uint64(200), env.snapshot(v1Alice).State.Account().GetLatestBlock())
}
