package activity

import (
	"fmt"
	"math/big"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/splitspb"
)

func addr(n byte) []byte {
	out := make([]byte, 20)
	out[19] = n

	return out
}

func hexAddr(n byte) string { return fmt.Sprintf("0x%x", addr(n)) }

func amount(n int64) []byte { return big.NewInt(n).Bytes() }

// table resolves tokens to the order they are first asked for, and knows
// the types of a few addresses.
type table struct {
	tokens [][]byte
	types  map[byte]splitspb.AccountType
}

func (t *table) Token(address []byte) uint32 {
	for i, known := range t.tokens {
		if string(known) == string(address) {
			return uint32(i)
		}
	}

	t.tokens = append(t.tokens, address)

	return uint32(len(t.tokens) - 1)
}

func (t *table) AccountType(address []byte) splitspb.AccountType { return t.types[address[19]] }

func newTable() *table {
	return &table{types: map[byte]splitspb.AccountType{
		1: splitspb.AccountType_ACCOUNT_TYPE_SPLIT, 2: splitspb.AccountType_ACCOUNT_TYPE_USER,
		3: splitspb.AccountType_ACCOUNT_TYPE_USER, 4: splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
	}}
}

// link sets the upstream of every child.
func link(event *Event) *Event {
	for _, derived := range event.Children {
		derived.Upstream = event
		derived.UpstreamAccount = event.Account
		derived.Block, derived.LogIndex, derived.Timestamp, derived.TxHash =
			event.Block, event.LogIndex, event.Timestamp, event.TxHash
	}

	return event
}

func TestDistribution(t *testing.T) {
	distribution := link(&Event{
		Type: Distribution, Account: addr(1), Block: 50, Timestamp: 1000, TxHash: []byte{9}, LogIndex: 7,
		Data: map[string]string{"token": hexAddr(90), "amount": "1000", "distributor": hexAddr(3)},
		Children: []*Event{
			{Type: ReceiveDistribution, Account: addr(4), Data: map[string]string{"token": hexAddr(90), "amount": "600"}},
			{Type: ReceiveDistribution, Account: addr(2), Data: map[string]string{"token": hexAddr(90), "amount": "390"}},
			{Type: DistributeDistribution, Account: addr(3), Data: map[string]string{"token": hexAddr(90), "amount": "10"}},
		},
	})

	resolver := newTable()

	line, detail, err := Line(distribution, resolver)
	require.NoError(t, err)
	assert.Equal(t, splitspb.EventKind_EVENT_KIND_DISTRIBUTION, line.GetKind())
	assert.Equal(t, uint64(50), line.GetBlock())
	assert.Equal(t, uint32(7), line.GetLogIndex())
	assert.Empty(t, line.GetContract(), "a contract's own line names no contract")
	assert.Equal(t, addr(3), line.GetParty())
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_USER, line.GetPartyType())
	assert.Equal(t, uint32(2), line.GetCount())
	require.Len(t, line.GetAmounts(), 2)
	assert.Equal(t, amount(1000), line.GetAmounts()[0].GetAmount())
	assert.Equal(t, amount(10), line.GetAmounts()[1].GetAmount(), "the distributor's fee")
	assert.Equal(t, addr(90), resolver.tokens[line.GetAmounts()[0].GetToken()])

	payments := detail.GetDistribution().GetPayments()
	require.Len(t, payments, 2)
	assert.Equal(t, addr(2), payments[0].GetRecipient(), "ordered by recipient")
	assert.Equal(t, amount(390), payments[0].GetAmount())
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2, payments[1].GetRecipientType())

	received, detail, err := Line(distribution.Children[0], resolver)
	require.NoError(t, err)
	assert.Nil(t, detail)
	assert.Equal(t, splitspb.EventKind_EVENT_KIND_DISTRIBUTION_RECEIVED, received.GetKind())
	assert.Equal(t, addr(1), received.GetContract())
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, received.GetContractType())
	assert.Equal(t, amount(600), received.GetAmounts()[0].GetAmount())

	fee, _, err := Line(distribution.Children[2], resolver)
	require.NoError(t, err)
	assert.Equal(t, splitspb.EventKind_EVENT_KIND_DISTRIBUTION_FEE_RECEIVED, fee.GetKind())

	// A distribution nobody received from has no detail.
	distribution.Children = nil

	line, detail, err = Line(distribution, resolver)
	require.NoError(t, err)
	assert.Zero(t, line.GetCount())
	assert.Nil(t, detail)
}

// The accounting lets what a recipient received go below zero.
func TestNegativeAmountReceived(t *testing.T) {
	distribution := link(&Event{
		Type: Distribution, Account: addr(1), Block: 50, LogIndex: 7,
		Data: map[string]string{"token": hexAddr(90), "amount": "0", "distributor": hexAddr(3)},
		Children: []*Event{
			{Type: ReceiveDistribution, Account: addr(4), Data: map[string]string{"token": hexAddr(90), "amount": "-600"}},
			{Type: ReceiveDistribution, Account: addr(2), Data: map[string]string{"token": hexAddr(90), "amount": "-0"}},
		},
	})

	resolver := newTable()

	received, _, err := Line(distribution.Children[0], resolver)
	require.NoError(t, err)
	assert.Equal(t, amount(600), received.GetAmounts()[0].GetAmount())
	assert.True(t, received.GetAmounts()[0].GetNegative())

	nothing, _, err := Line(distribution.Children[1], resolver)
	require.NoError(t, err)
	assert.Empty(t, nothing.GetAmounts()[0].GetAmount())
	assert.False(t, nothing.GetAmounts()[0].GetNegative(), "zero has no sign")

	distribution.Children = append(distribution.Children,
		&Event{Type: ReceiveDistribution, Account: addr(4), Data: map[string]string{"token": hexAddr(90), "amount": "5"}},
		&Event{Type: ReceiveDistribution, Account: addr(4), Data: map[string]string{"token": hexAddr(90), "amount": "-700"}})

	_, detail, err := Line(distribution, resolver)
	require.NoError(t, err)

	payments := detail.GetDistribution().GetPayments()
	require.Len(t, payments, 4)
	assert.False(t, payments[0].GetNegative())
	assert.Equal(t, amount(700), payments[1].GetAmount(), "of one recipient, the lowest value first")
	assert.True(t, payments[1].GetNegative())
	assert.Equal(t, amount(600), payments[2].GetAmount())
	assert.True(t, payments[2].GetNegative())
	assert.Equal(t, amount(5), payments[3].GetAmount())

	distribution.Children[0].Data["amount"] = "-x"

	_, _, err = Line(distribution.Children[0], resolver)
	require.ErrorContains(t, err, "not a number")
}

func TestSplitSet(t *testing.T) {
	set := link(&Event{
		Type: SetSplit, Account: addr(1), Data: map[string]string{"type": "update"},
		Children: []*Event{
			{Type: RecipientAdded, Account: addr(3), Data: map[string]string{"ownership": "400", "totalAllocation": "1000", "idx": "1"}},
			{Type: RecipientAdded, Account: addr(2), Data: map[string]string{"ownership": "600", "totalAllocation": "1000", "idx": "0"}},
			{Type: RecipientRemoved, Account: addr(4), Data: map[string]string{"idx": "2"}},
		},
	})

	line, detail, err := Line(set, newTable())
	require.NoError(t, err)
	assert.Equal(t, splitspb.Variant_VARIANT_UPDATED, line.GetVariant())
	assert.Equal(t, uint32(2), line.GetCount())

	change := detail.GetSplitChange()
	require.Len(t, change.GetAdded(), 2)
	assert.Equal(t, addr(2), change.GetAdded()[0].GetAddress(), "ordered by position")
	assert.Equal(t, amount(600), change.GetAdded()[0].GetShare())
	assert.Equal(t, amount(1000), change.GetTotalAllocation())
	require.Len(t, change.GetRemoved(), 1)
	assert.Equal(t, uint32(2), change.GetRemoved()[0].GetIndex())

	added, _, err := Line(set.Children[0], newTable())
	require.NoError(t, err)
	assert.Equal(t, addr(1), added.GetContract())
	assert.Equal(t, amount(400), added.GetShare())
	assert.Equal(t, amount(1000), added.GetShareTotal())
	assert.Equal(t, uint32(1), added.GetIndex())

	set.Data["type"] = "replace"
	_, _, err = Line(set, newTable())
	require.ErrorContains(t, err, `unknown type "replace"`)
}

// The tokens of a withdrawal are part of its line; more than four go into
// the detail.
func TestWithdrawal(t *testing.T) {
	withdrawal := &Event{Type: Withdrawal, Account: addr(2)}

	for n := byte(5); n >= 1; n-- {
		withdrawal.Children = append(withdrawal.Children, &Event{
			Type: TokenWithdrawal, Account: addr(2),
			Data: map[string]string{"token": hexAddr(90 + n), "amount": fmt.Sprint(n)},
		})
	}

	link(withdrawal)

	resolver := newTable()

	line, detail, err := Line(withdrawal, resolver)
	require.NoError(t, err)
	assert.Equal(t, uint32(5), line.GetCount())
	require.Len(t, line.GetAmounts(), InlineAmounts)
	assert.Equal(t, addr(91), resolver.tokens[line.GetAmounts()[0].GetToken()], "ordered by token")
	require.Len(t, detail.GetAmounts().GetAmounts(), 5)

	withdrawal.Children = withdrawal.Children[:4]

	line, detail, err = Line(withdrawal, resolver)
	require.NoError(t, err)
	assert.Len(t, line.GetAmounts(), 4)
	assert.Nil(t, detail)

	// The token of a withdrawal has no line of its own.
	line, detail, err = Line(withdrawal.Children[0], resolver)
	require.NoError(t, err)
	assert.Nil(t, line)
	assert.Nil(t, detail)

	_, ok := KindOf(WarehouseTransfer)
	assert.False(t, ok)
}

func TestControlTransfer(t *testing.T) {
	transfer := link(&Event{
		Type: ControlTransfer, Account: addr(1), Data: map[string]string{"type": "transfer"},
		Children: []*Event{
			{Type: FromUserControlTransfer, Account: addr(2)},
			{Type: ToUserControlTransfer, Account: addr(3)},
		},
	})

	line, _, err := Line(transfer, newTable())
	require.NoError(t, err)
	assert.Equal(t, splitspb.Variant_VARIANT_TRANSFER, line.GetVariant())
	assert.Equal(t, addr(2), line.GetOldValue())
	assert.Equal(t, addr(3), line.GetNewValue())

	from, _, err := Line(transfer.Children[0], newTable())
	require.NoError(t, err)
	assert.Equal(t, addr(1), from.GetContract())
	assert.Equal(t, addr(3), from.GetParty(), "the other user")

	to, _, err := Line(transfer.Children[1], newTable())
	require.NoError(t, err)
	assert.Equal(t, addr(2), to.GetParty())

	// Control given up: nobody receives it.
	transfer.Children = transfer.Children[:1]

	from, _, err = Line(transfer.Children[0], newTable())
	require.NoError(t, err)
	assert.Empty(t, from.GetParty())
}

func TestValuesFromTheUpstreamEvent(t *testing.T) {
	release := link(&Event{
		Type: ReleaseVestingFunds, Account: addr(1), Data: map[string]string{"token": hexAddr(90), "amount": "77"},
		Children: []*Event{{Type: ReceiveVestedFunds, Account: addr(2)}},
	})

	line, _, err := Line(release, newTable())
	require.NoError(t, err)
	assert.Equal(t, addr(2), line.GetParty())

	received, _, err := Line(release.Children[0], newTable())
	require.NoError(t, err)
	assert.Equal(t, amount(77), received.GetAmounts()[0].GetAmount())

	funds := link(&Event{
		Type: PassThroughFunds, Account: addr(1),
		Balances: []TokenValue{{Token: addr(92), Amount: amount(2)}, {Token: addr(91), Amount: amount(1)}},
		Children: []*Event{{Type: ReceivePassThroughFunds, Account: addr(4)}},
	})

	resolver := newTable()

	line, detail, err := Line(funds.Children[0], resolver)
	require.NoError(t, err)
	assert.Nil(t, detail)
	assert.Equal(t, uint32(2), line.GetCount())
	assert.Equal(t, addr(91), resolver.tokens[line.GetAmounts()[0].GetToken()])

	waterfall := &Event{Type: WaterfallFunds, Account: addr(1), Data: map[string]string{"amount": "5"}}
	_, _, err = Line(waterfall, newTable())
	require.ErrorContains(t, err, "token is not given")

	waterfall.Token = addr(93)

	waterfall.Children = []*Event{
		{Type: ReceiveWaterfallFunds, Account: addr(2), Data: map[string]string{"token": hexAddr(93), "amount": "5"}},
	}

	line, detail, err = Line(link(waterfall), newTable())
	require.NoError(t, err)
	assert.Equal(t, amount(5), line.GetAmounts()[0].GetAmount())
	assert.Equal(t, uint32(1), line.GetCount())
	assert.Equal(t, addr(2), detail.GetDistribution().GetPayments()[0].GetRecipient())
}

func TestSwapsAndCalls(t *testing.T) {
	swapped := &Event{Type: OwnerSwapDiversifierFunds, Account: addr(1), Swaps: []Swap{
		{Account: addr(3), InputToken: addr(91), InputAmount: amount(5), OutputToken: addr(92), OutputAmount: amount(6)},
		{Account: addr(2), InputToken: addr(91), InputAmount: amount(7), OutputToken: addr(92), OutputAmount: amount(8)},
	}}

	line, detail, err := Line(swapped, newTable())
	require.NoError(t, err)
	assert.Equal(t, uint32(2), line.GetCount())
	assert.Equal(t, addr(2), detail.GetSwaps().GetSwaps()[0].GetAccount())

	paid := &Event{
		Type: ReceiveOwnerSwappedDiversifierFunds, Account: addr(2), UpstreamAccount: addr(1), Swaps: swapped.Swaps[1:],
	}

	line, detail, err = Line(paid, newTable())
	require.NoError(t, err)
	assert.Nil(t, detail)
	require.Len(t, line.GetAmounts(), 2)
	assert.Equal(t, amount(8), line.GetAmounts()[1].GetAmount())

	calls := &Event{Type: WalletExecCall, Account: addr(1), Calls: []Call{{To: addr(5), Data: []byte{1, 2}}}}

	line, detail, err = Line(calls, newTable())
	require.NoError(t, err)
	assert.Equal(t, uint32(1), line.GetCount())
	assert.Equal(t, []byte{1, 2}, detail.GetCalls().GetCalls()[0].GetData())
}

// Every type of event either has a kind or is one of those without a line.
func TestEveryKindHasOneType(t *testing.T) {
	seen := map[splitspb.EventKind]Type{}

	for eventType, kind := range kinds {
		require.NotEqual(t, splitspb.EventKind_EVENT_KIND_UNSPECIFIED, kind)
		require.Empty(t, seen[kind], "%s and %s give the same kind", eventType, seen[kind])

		seen[kind] = eventType
	}

	assert.Len(t, seen, len(splitspb.EventKind_name)-1)
}

func TestLess(t *testing.T) {
	a := &splitspb.Line{Block: 5, LogIndex: 2, Kind: splitspb.EventKind_EVENT_KIND_DISTRIBUTION_RECEIVED}
	b := &splitspb.Line{Block: 5, LogIndex: 2, Kind: splitspb.EventKind_EVENT_KIND_DISTRIBUTION_FEE_RECEIVED}
	c := &splitspb.Line{Block: 5, LogIndex: 3, Kind: splitspb.EventKind_EVENT_KIND_SPLIT_SET}
	d := &splitspb.Line{Block: 6, Kind: splitspb.EventKind_EVENT_KIND_SPLIT_SET}

	assert.True(t, Less(a, b))
	assert.False(t, Less(b, a))
	assert.True(t, Less(b, c))
	assert.True(t, Less(c, d))

	// Positions in different token tables do not decide the order.
	x := &splitspb.Line{Amounts: []*splitspb.TokenAmount{{Token: 9, Amount: amount(1)}}}
	y := &splitspb.Line{Amounts: []*splitspb.TokenAmount{{Token: 1, Amount: amount(2)}}}

	assert.True(t, Less(x, y))
	assert.Equal(t, uint32(9), x.GetAmounts()[0].GetToken(), "the line is not changed")
}

func TestShown(t *testing.T) {
	user, split := splitspb.AccountType_ACCOUNT_TYPE_USER, splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2

	assert.True(t, Shown(user, ReceiveDistribution))
	assert.True(t, Shown(splitspb.AccountType_ACCOUNT_TYPE_UNSPECIFIED, ReceiveDistribution), "no account: a user")
	assert.False(t, Shown(split, ReceiveDistribution), "a split does not list what it received")
	assert.True(t, Shown(split, Distribution))
	assert.True(t, Shown(split, DistributionPaused))
	assert.False(t, Shown(splitspb.AccountType_ACCOUNT_TYPE_SPLIT, DistributionPaused))
	assert.False(t, Shown(splitspb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET, ReceiveVestedFunds))
	assert.True(t, Shown(splitspb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET, PassThroughFunds))
	assert.False(t, Shown(user, OwnershipTransferred))
	assert.False(t, Shown(splitspb.AccountType_ACCOUNT_TYPE_ORACLE, SwapFunds))

	// Every listed type has a line.
	for accountType, types := range shown {
		for _, eventType := range types {
			_, ok := KindOf(eventType)
			assert.True(t, ok, "%s for %s", eventType, accountType)
		}
	}
}
