package protocol

import (
	"math/big"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/splitspb"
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
	// Deposit by an address for itself, deposit by Dave for Alice, transfer
	// from the first address to Bob.
	require.NoError(t, applyStep(txn, transferStep(1, v2Wallet, zeroAddress, v2Wallet, "1000")))
	require.NoError(t, applyStep(txn, transferStep(2, v1Dave, zeroAddress, v1Alice, "70")))
	require.NoError(t, applyStep(txn, transferStep(3, v2Wallet, v2Wallet, v1Bob, "400")))
	assert.Equal(t, []string{hexAddress(v1Token), hexAddress(v1Token), hexAddress(v1Token)},
		txn.tokenReads)
	env.commit(txn)

	// The zero address is the counterparty of every deposit: its balance
	// is negative, as in the dump.
	assert.Equal(t, "0 0 0 -1070 0", env.sums(zeroAddress, v1Token))
	assert.Equal(t, typeUser, env.typeOf(zeroAddress))

	// A deposit for oneself is no earning.
	assert.Equal(t, "0 0 0 600 0", env.sums(v2Wallet, v1Token))
	// A deposit on behalf of somebody is earned by the receiver, as is a
	// transfer between accounts.
	assert.Equal(t, "70 0 0 70 0", env.sums(v1Alice, v1Token))
	assert.Equal(t, "400 0 0 400 0", env.sums(v1Bob, v1Token))

	// The warehouse gets a user account.
	assert.Equal(t, typeUser, env.typeOf(testWarehouse))

	for _, user := range [][]byte{v2Wallet, v1Dave, v1Alice, v1Bob} {
		assert.Equal(t, typeUser, env.typeOf(user))
		// Transfers inside the warehouse have no line.
		assert.Empty(t, env.eventIDs(user))
		// None of the senders is a split: nobody has a member list.
		assert.Empty(t, env.members(user))
	}
}

// What a split pays its recipients through the warehouse is earned from the
// split: it is added to the split's member list.
func TestWarehouseTransferFromSplit(t *testing.T) {
	env := v2Env(t, false)

	transfer := transferStep(3, v2Wallet, v2Wallet, v1Bob, "400")
	transfer.log = testLog(testWarehouse, 300, 3, 3)

	other := transferStep(4, v2Wallet, v2Wallet, v1Dave, "5")
	other.log = testLog(testWarehouse, 300, 3, 4)

	env.run(transfer, other)

	assert.Equal(t, "400 0 0 400 0", env.sums(v1Bob, v1Token))
	assert.Equal(t, "400", env.earnedFrom(v2Wallet, v1Bob, v1Token))
	assert.Equal(t, "0 0 0 -405 0", env.sums(v2Wallet, v1Token))

	// Dave is no recipient of the split: he is listed as a former member.
	members := env.members(v2Wallet)
	require.Len(t, members, 3)
	assert.Equal(t, member{
		Address: hexAddress(v1Dave), Type: typeUser, Share: "0", Former: true,
		Earned: map[string]string{hexAddress(v1Token): "5"},
	}, members[2])
	assert.Empty(t, env.relations(v1Dave))

	// The files of the split and of the two receivers were written, and
	// the warehouse's account; nothing else.
	written := env.writes[len(env.writes)-1]
	assert.Equal(t, written.byHandlers, written.afterFinish)
	assert.ElementsMatch(t, []string{
		hexAddress(v2Wallet), hexAddress(v1Bob), hexAddress(v1Dave), hexAddress(testWarehouse),
	}, written.afterFinish)
}

// The accounting has two events for a transfer; neither has a line.
func TestWarehouseTransferEvents(t *testing.T) {
	wte := "wte-" + txHex(1) + "-3"
	wrte := "wrte-" + txHex(1) + "-3"

	env := newTestEnv(t)
	env.run(transferStep(3, v1Dave, v2Wallet, v1Bob, "400"))

	transfer := env.event(v2Wallet, wte)
	assert.Equal(t, activity.WarehouseTransfer, transfer.Type)
	assert.Equal(t, "amount=400 caller="+hexAddress(v1Dave)+" receiver="+hexAddress(v1Bob)+
		" sender="+hexAddress(v2Wallet)+" token="+hexAddress(v1Token), dataOf(transfer))
	assert.Empty(t, transfer.UpstreamAccount)
	assert.NotEmpty(t, transfer.TxHash)
	assert.Equal(t, []string{wrte}, env.childIDs(wte))

	received := env.event(v1Bob, wrte)
	assert.Equal(t, activity.WarehouseReceivedTransfer, received.Type)
	assert.Empty(t, received.Data)
	assert.Empty(t, received.UpstreamAccount)
	assert.Empty(t, received.TxHash, "saved without a transaction")
	assert.Equal(t, wte, received.upstreamID)
	assert.Equal(t, v2Wallet, received.Upstream.Account)

	// No "sent" event exists: the mapping never saves it.
	assert.Len(t, env.savedOrder, 2)

	for _, user := range [][]byte{v2Wallet, v1Bob, v1Dave} {
		assert.Empty(t, env.eventIDs(user))
		assert.Empty(t, env.lineKinds(user))
	}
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
	assert.Equal(t, activity.WarehouseWithdraw, event.Type)
	assert.Equal(t, "amount=69 owner="+hexAddress(v1Alice)+" reward=1 token="+hexAddress(v1Token)+
		" withdrawer="+hexAddress(v1Dave), dataOf(event))
	assert.Empty(t, event.UpstreamAccount)

	line := env.storedLine(event.Event)
	assert.Equal(t, splitspb.EventKind_EVENT_KIND_WAREHOUSE_WITHDRAWAL, line.GetKind())
	assert.Equal(t, v1Dave, line.GetParty())
	assert.Equal(t, typeUser, line.GetPartyType())
	require.Len(t, line.GetAmounts(), 2)
	assert.Equal(t, "69", amountOf(line.GetAmounts()[0].GetAmount()).String())
	assert.Equal(t, "1", amountOf(line.GetAmounts()[1].GetAmount()).String())

	// The balance changes with the Transfer event of the burn.
	assert.Equal(t, "0 69 0 0 0", env.sums(v1Alice, v1Token))
	assert.Equal(t, typeUser, env.typeOf(v1Dave))
	assert.Empty(t, env.eventIDs(v1Dave))
	assert.Equal(t, typeUser, env.typeOf(testWarehouse))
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

	ids := []string{
		"wae-" + txHex(1) + "-1",
		"wose-" + txHex(1) + "-2",
		"wnie-" + txHex(1) + "-3",
		"wwce-" + txHex(1) + "-4",
	}

	assert.Equal(t, ids, env.eventIDs(v1Alice))
	assert.Equal(t, []string{
		"1 WAREHOUSE_APPROVAL", "2 WAREHOUSE_OPERATOR_SET", "3 WAREHOUSE_NONCE_INVALIDATED",
		"4 WAREHOUSE_WITHDRAW_CONFIG_UPDATED",
	}, env.lineKinds(v1Alice))

	events := make([]*savedEvent, 0, len(ids))
	for _, id := range ids {
		events = append(events, env.event(v1Alice, id))
	}

	assert.Equal(t, activity.WarehouseApproval, events[0].Type)
	assert.Equal(t, "amount=12 owner="+hexAddress(v1Alice)+" spender="+hexAddress(v1Bob),
		dataOf(events[0]))
	assert.Equal(t, activity.WarehouseOperatorSet, events[1].Type)
	assert.Empty(t, events[1].Data, "the mapping never assigns the data")
	assert.Equal(t, activity.WarehouseNonceInvalidation, events[2].Type)
	assert.Equal(t, "nonce=42", dataOf(events[2]))
	assert.Equal(t, activity.WarehouseWithdrawConfigUpdate, events[3].Type)
	assert.Equal(t, "incentive=250 paused=true", dataOf(events[3]))

	for _, event := range events {
		assert.Empty(t, event.UpstreamAccount)
		assert.NotEmpty(t, event.TxHash)
	}

	approved := env.storedLine(events[0].Event)
	assert.Equal(t, "12", amountOf(approved.GetNewValue()).String())
	assert.Equal(t, v1Bob, approved.GetParty())
	assert.Equal(t, "42", amountOf(env.storedLine(events[2].Event).GetNewValue()).String())

	// The configuration is kept in its line only.
	configured := env.storedLine(events[3].Event)
	assert.Equal(t, "250", amountOf(configured.GetNewValue()).String())
	assert.True(t, configured.GetFlag())
	assert.Nil(t, env.account(v1Alice).Contract())

	// Spender and operator get accounts, nothing else.
	for _, user := range [][]byte{v1Bob, v1Carol} {
		assert.Equal(t, typeUser, env.typeOf(user))
		assert.Empty(t, env.eventIDs(user))
	}

	// These four do not give the warehouse an account.
	assert.False(t, env.exists(testWarehouse))

	// A second config.
	config.log = testLog(testWarehouse, 200, 2, 1)
	config.args = args("owner", v1Alice, "config", []any{big10("0"), false})
	env.run(config)

	second := env.event(v1Alice, "wwce-"+txHex(2)+"-1")
	assert.Equal(t, "incentive=0 paused=false", dataOf(second))
	assert.Empty(t, env.storedLine(second.Event).GetNewValue())
	assert.False(t, env.storedLine(second.Event).GetFlag())
	assert.Len(t, env.lineKinds(v1Alice), 5)
}
