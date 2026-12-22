// Package activity turns the events of the protocol's accounting into the
// lines and details of an address's log.
//
// The accounting this store reproduces records one event per address and
// log, with a few named values, and links events that belong together: the
// distribution of a split and what each recipient received from it. A line
// is the summary of one such event; what the linked events add (who was
// paid, who was added) becomes counts on the line and the detail behind it.
//
// The importer and the handlers both describe events with Event and get
// their lines from Line, so that the same event gives the same line
// wherever it comes from.
package activity

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math/big"
	"sort"
	"strings"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// Type is the type of an event in the protocol's accounting.
type Type string

// The event types.
const (
	SetSplit                            Type = "setSplitEvent"
	RecipientAdded                      Type = "recipientAddedEvent"
	RecipientRemoved                    Type = "recipientRemovedEvent"
	DistributionFeeUpdated              Type = "distributionFeeUpdatedEvent"
	DistributionPaused                  Type = "distributionPausedEvent"
	Distribution                        Type = "distributionEvent"
	ReceiveDistribution                 Type = "receiveDistributionEvent"
	DistributeDistribution              Type = "distributeDistributionEvent"
	Withdrawal                          Type = "withdrawalEvent"
	TokenWithdrawal                     Type = "tokenWithdrawalEvent"
	ControlTransfer                     Type = "controlTransferEvent"
	FromUserControlTransfer             Type = "fromUserControlTransferEvent"
	ToUserControlTransfer               Type = "toUserControlTransferEvent"
	OwnershipTransferred                Type = "ownershipTransferredEvent"
	CreateVestingModule                 Type = "createVestingModuleEvent"
	CreateVestingStream                 Type = "createVestingStreamEvent"
	ReleaseVestingFunds                 Type = "releaseVestingFundsEvent"
	ReceiveVestedFunds                  Type = "receiveVestedFundsEvent"
	CreateWaterfallModule               Type = "createWaterfallModuleEvent"
	WaterfallRecipientAdded             Type = "waterfallRecipientAddedEvent"
	WaterfallFunds                      Type = "waterfallFundsEvent"
	ReceiveWaterfallFunds               Type = "receiveWaterfallFundsEvent"
	RecoverNonWaterfallFunds            Type = "recoverNonWaterfallFundsEvent"
	ReceiveNonWaterfallFunds            Type = "receiveNonWaterfallFundsEvent"
	CreateLiquidSplit                   Type = "createLiquidSplitEvent"
	NFTTransfer                         Type = "nftTransferEvent"
	NFTAdded                            Type = "nftAddedEvent"
	NFTRemoved                          Type = "nftRemovedEvent"
	CreateSwapper                       Type = "createSwapperEvent"
	UpdateSwapperBeneficiary            Type = "updateSwapperBeneficiaryEvent"
	SwapperBeneficiaryAdded             Type = "swapperBeneficiaryAddedEvent"
	SwapperBeneficiaryRemoved           Type = "swapperBeneficiaryRemovedEvent"
	UpdateSwapperToken                  Type = "updateSwapperTokenEvent"
	UpdateSwapperOracle                 Type = "updateSwapperOracleEvent"
	UpdateDefaultScaledOfferFactor      Type = "updateDefaultScaledOfferFactorEvent"
	UpdateScaledOfferFactorOverrides    Type = "updateScaledOfferFactorOverridesEvent"
	SwapFunds                           Type = "swapFundsEvent"
	ReceiveSwappedFunds                 Type = "receiveSwappedFundsEvent"
	CreatePassThroughWallet             Type = "createPassThroughWalletEvent"
	UpdatePassThroughAccount            Type = "updatePassThroughAccountEvent"
	PassThroughFunds                    Type = "passThroughFundsEvent"
	ReceivePassThroughFunds             Type = "receivePassThroughFundsEvent"
	OwnerSwapDiversifierFunds           Type = "ownerSwapDiversifierFundsEvent"
	ReceiveOwnerSwappedDiversifierFunds Type = "receiveOwnerSwappedDiversifierFundsEvent"
	WalletExecCall                      Type = "walletExecCallEvent"
	WarehouseWithdraw                   Type = "warehouseWithdrawEvent"
	WarehouseApproval                   Type = "warehouseApprovalEvent"
	WarehouseNonceInvalidation          Type = "warehouseNonceInvalidationEvent"
	WarehouseOperatorSet                Type = "warehouseOperatorSetEvent"
	WarehouseWithdrawConfigUpdate       Type = "warehouseWithdrawConfigUpdateEvent"

	// Transfers between accounts of the warehouse have no line: no page
	// ever showed them.
	WarehouseTransfer         Type = "warehouseTransferEvent"
	WarehouseReceivedTransfer Type = "warehouseReceivedTransferEvent"
	WarehouseSentTransfer     Type = "warehouseSentTransferEvent"
)

var kinds = map[Type]splitspb.EventKind{
	SetSplit:                            splitspb.EventKind_EVENT_KIND_SPLIT_SET,
	RecipientAdded:                      splitspb.EventKind_EVENT_KIND_RECIPIENT_ADDED,
	RecipientRemoved:                    splitspb.EventKind_EVENT_KIND_RECIPIENT_REMOVED,
	DistributionFeeUpdated:              splitspb.EventKind_EVENT_KIND_DISTRIBUTOR_FEE_UPDATED,
	DistributionPaused:                  splitspb.EventKind_EVENT_KIND_DISTRIBUTION_PAUSED,
	Distribution:                        splitspb.EventKind_EVENT_KIND_DISTRIBUTION,
	ReceiveDistribution:                 splitspb.EventKind_EVENT_KIND_DISTRIBUTION_RECEIVED,
	DistributeDistribution:              splitspb.EventKind_EVENT_KIND_DISTRIBUTION_FEE_RECEIVED,
	Withdrawal:                          splitspb.EventKind_EVENT_KIND_WITHDRAWAL,
	ControlTransfer:                     splitspb.EventKind_EVENT_KIND_CONTROL_TRANSFER,
	FromUserControlTransfer:             splitspb.EventKind_EVENT_KIND_CONTROL_TRANSFER_FROM,
	ToUserControlTransfer:               splitspb.EventKind_EVENT_KIND_CONTROL_TRANSFER_TO,
	OwnershipTransferred:                splitspb.EventKind_EVENT_KIND_OWNERSHIP_TRANSFERRED,
	CreateVestingModule:                 splitspb.EventKind_EVENT_KIND_VESTING_MODULE_CREATED,
	CreateVestingStream:                 splitspb.EventKind_EVENT_KIND_VESTING_STREAM_CREATED,
	ReleaseVestingFunds:                 splitspb.EventKind_EVENT_KIND_VESTING_FUNDS_RELEASED,
	ReceiveVestedFunds:                  splitspb.EventKind_EVENT_KIND_VESTED_FUNDS_RECEIVED,
	CreateWaterfallModule:               splitspb.EventKind_EVENT_KIND_WATERFALL_MODULE_CREATED,
	WaterfallRecipientAdded:             splitspb.EventKind_EVENT_KIND_WATERFALL_RECIPIENT_ADDED,
	WaterfallFunds:                      splitspb.EventKind_EVENT_KIND_WATERFALL_FUNDS,
	ReceiveWaterfallFunds:               splitspb.EventKind_EVENT_KIND_WATERFALL_FUNDS_RECEIVED,
	RecoverNonWaterfallFunds:            splitspb.EventKind_EVENT_KIND_NON_WATERFALL_FUNDS_RECOVERED,
	ReceiveNonWaterfallFunds:            splitspb.EventKind_EVENT_KIND_NON_WATERFALL_FUNDS_RECEIVED,
	CreateLiquidSplit:                   splitspb.EventKind_EVENT_KIND_LIQUID_SPLIT_CREATED,
	NFTTransfer:                         splitspb.EventKind_EVENT_KIND_NFT_TRANSFER,
	NFTAdded:                            splitspb.EventKind_EVENT_KIND_NFT_ADDED,
	NFTRemoved:                          splitspb.EventKind_EVENT_KIND_NFT_REMOVED,
	CreateSwapper:                       splitspb.EventKind_EVENT_KIND_SWAPPER_CREATED,
	UpdateSwapperBeneficiary:            splitspb.EventKind_EVENT_KIND_SWAPPER_BENEFICIARY_UPDATED,
	SwapperBeneficiaryAdded:             splitspb.EventKind_EVENT_KIND_SWAPPER_BENEFICIARY_ADDED,
	SwapperBeneficiaryRemoved:           splitspb.EventKind_EVENT_KIND_SWAPPER_BENEFICIARY_REMOVED,
	UpdateSwapperToken:                  splitspb.EventKind_EVENT_KIND_SWAPPER_TOKEN_UPDATED,
	UpdateSwapperOracle:                 splitspb.EventKind_EVENT_KIND_SWAPPER_ORACLE_UPDATED,
	UpdateDefaultScaledOfferFactor:      splitspb.EventKind_EVENT_KIND_SWAPPER_DEFAULT_FACTOR_UPDATED,
	UpdateScaledOfferFactorOverrides:    splitspb.EventKind_EVENT_KIND_SWAPPER_FACTOR_OVERRIDES_UPDATED,
	SwapFunds:                           splitspb.EventKind_EVENT_KIND_SWAP_FUNDS,
	ReceiveSwappedFunds:                 splitspb.EventKind_EVENT_KIND_SWAPPED_FUNDS_RECEIVED,
	CreatePassThroughWallet:             splitspb.EventKind_EVENT_KIND_PASS_THROUGH_WALLET_CREATED,
	UpdatePassThroughAccount:            splitspb.EventKind_EVENT_KIND_PASS_THROUGH_ACCOUNT_UPDATED,
	PassThroughFunds:                    splitspb.EventKind_EVENT_KIND_PASS_THROUGH_FUNDS,
	ReceivePassThroughFunds:             splitspb.EventKind_EVENT_KIND_PASS_THROUGH_FUNDS_RECEIVED,
	OwnerSwapDiversifierFunds:           splitspb.EventKind_EVENT_KIND_DIVERSIFIER_FUNDS_SWAPPED,
	ReceiveOwnerSwappedDiversifierFunds: splitspb.EventKind_EVENT_KIND_DIVERSIFIER_SWAPPED_FUNDS_RECEIVED,
	WalletExecCall:                      splitspb.EventKind_EVENT_KIND_WALLET_CALLS_EXECUTED,
	WarehouseWithdraw:                   splitspb.EventKind_EVENT_KIND_WAREHOUSE_WITHDRAWAL,
	WarehouseApproval:                   splitspb.EventKind_EVENT_KIND_WAREHOUSE_APPROVAL,
	WarehouseNonceInvalidation:          splitspb.EventKind_EVENT_KIND_WAREHOUSE_NONCE_INVALIDATED,
	WarehouseOperatorSet:                splitspb.EventKind_EVENT_KIND_WAREHOUSE_OPERATOR_SET,
	WarehouseWithdrawConfigUpdate:       splitspb.EventKind_EVENT_KIND_WAREHOUSE_WITHDRAW_CONFIG_UPDATED,
}

// KindOf returns the kind of the line an event type gives. ok is false for
// types that have no line of their own: warehouse transfers, and the token
// of a withdrawal, which is a part of the withdrawal's line.
func KindOf(eventType Type) (kind splitspb.EventKind, ok bool) {
	kind, ok = kinds[eventType]

	return kind, ok
}

// shown lists, for each account type, the events that have a line in the
// log of an address of that type. An event that changes what an address
// earned or holds still does so; it is only not listed where the page of
// that kind of account does not show it. A split, for example, lists what
// it distributed and not what it received as the recipient of another
// split.
var shown = map[splitspb.AccountType][]Type{
	splitspb.AccountType_ACCOUNT_TYPE_USER: {
		Withdrawal, WarehouseWithdraw, ReceiveDistribution, DistributeDistribution,
		FromUserControlTransfer, ToUserControlTransfer, RecipientAdded, RecipientRemoved,
		WaterfallRecipientAdded, ReceiveWaterfallFunds, ReceiveNonWaterfallFunds,
		SwapperBeneficiaryAdded, SwapperBeneficiaryRemoved, ReceiveSwappedFunds,
		ReceivePassThroughFunds, ReceiveOwnerSwappedDiversifierFunds, NFTAdded, NFTRemoved,
		ReceiveVestedFunds,
	},
	splitspb.AccountType_ACCOUNT_TYPE_SPLIT: {SetSplit, Distribution, ControlTransfer},
	splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2: {
		SetSplit, ControlTransfer, Distribution, DistributionPaused, DistributionFeeUpdated,
	},
	splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1: {
		SetSplit, ControlTransfer, Distribution, DistributionPaused, DistributionFeeUpdated,
	},
	splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2: {
		SetSplit, ControlTransfer, Distribution, DistributionPaused, DistributionFeeUpdated,
	},
	splitspb.AccountType_ACCOUNT_TYPE_VESTING: {CreateVestingModule, CreateVestingStream, ReleaseVestingFunds},
	splitspb.AccountType_ACCOUNT_TYPE_WATERFALL: {
		CreateWaterfallModule, WaterfallFunds, RecoverNonWaterfallFunds,
	},
	splitspb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT: {CreateLiquidSplit, NFTTransfer},
	splitspb.AccountType_ACCOUNT_TYPE_SWAPPER: {
		CreateSwapper, UpdateSwapperBeneficiary, UpdateSwapperToken, UpdateSwapperOracle,
		UpdateDefaultScaledOfferFactor, UpdateScaledOfferFactorOverrides, SwapFunds,
	},
	splitspb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET: {
		CreatePassThroughWallet, UpdatePassThroughAccount, PassThroughFunds, OwnerSwapDiversifierFunds,
	},
}

var shownSet = func() map[splitspb.AccountType]map[Type]bool {
	sets := make(map[splitspb.AccountType]map[Type]bool, len(shown))

	for accountType, types := range shown {
		sets[accountType] = make(map[Type]bool, len(types))
		for _, eventType := range types {
			sets[accountType][eventType] = true
		}
	}

	return sets
}()

// Shown reports whether an event of a type has a line in the log of an
// address of an account type. An address that is no account of the
// protocol is a user.
func Shown(accountType splitspb.AccountType, eventType Type) bool {
	if accountType == splitspb.AccountType_ACCOUNT_TYPE_UNSPECIFIED {
		accountType = splitspb.AccountType_ACCOUNT_TYPE_USER
	}

	return shownSet[accountType][eventType]
}

// TypeOf returns the event type whose line has a kind.
func TypeOf(kind splitspb.EventKind) (Type, bool) {
	for eventType, candidate := range kinds {
		if candidate == kind {
			return eventType, true
		}
	}

	return "", false
}

// InlineAmounts is the number of token amounts a line holds; an event with
// more has them in its detail.
const InlineAmounts = 4

// TokenValue is an amount of a token.
type TokenValue struct {
	Token  []byte
	Amount []byte
}

// Call is one call a wallet executed.
type Call struct {
	To, Data, Value []byte
}

// Swap is one swap of a diversifier's funds.
type Swap struct {
	Account      []byte
	InputToken   []byte
	InputAmount  []byte
	OutputToken  []byte
	OutputAmount []byte
}

// Event is one event of the protocol's accounting.
type Event struct {
	Type Type
	// Account is the address whose log the event stands in.
	Account   []byte
	Block     uint64
	Timestamp uint64
	TxHash    []byte
	LogIndex  uint32
	// Data are the named values of the event.
	Data map[string]string

	// UpstreamAccount is the contract the event comes from, on events in
	// the log of another address.
	UpstreamAccount []byte
	// Upstream is the event this one derives from: the distribution behind
	// what a recipient received. Children are the events that derive from
	// this one.
	Upstream *Event
	Children []*Event

	// Token is the token of the event where the data does not name it: a
	// waterfall's token on its payouts.
	Token []byte
	// Balances are the amounts a wallet passed on, Swaps the swaps of a
	// diversifier's funds (on the event of an address a swap paid: that one
	// swap), Calls the calls a wallet executed.
	Balances []TokenValue
	Swaps    []Swap
	Calls    []Call
}

// Resolver gives what a line needs beyond the event.
type Resolver interface {
	// Token returns the position of a token in the table of the address
	// the line is written for.
	Token(address []byte) uint32
	// AccountType returns the account type of an address; unspecified if
	// it has none.
	AccountType(address []byte) splitspb.AccountType
}

type builder struct {
	event    *Event
	resolver Resolver
	line     *splitspb.Line
	failure  error
}

func (b *builder) fail(format string, args ...any) {
	if b.failure == nil {
		b.failure = fmt.Errorf("activity: %s in block %d, log %d: %s",
			b.event.Type, b.event.Block, b.event.LogIndex, fmt.Sprintf(format, args...))
	}
}

// number reads a decimal value of the data as an amount.
func (b *builder) number(source *Event, key string) []byte {
	text, ok := source.Data[key]
	if !ok || text == "" {
		return nil
	}

	value, ok := new(big.Int).SetString(text, 10)
	if !ok || value.Sign() < 0 {
		b.fail("value %q of %q is not a number", text, key)

		return nil
	}

	return value.Bytes()
}

// signed reads a decimal value of the data that the accounting lets go
// below zero: what a recipient received from a distribution is a difference
// of two sums there.
func (b *builder) signed(source *Event, key string) (amount []byte, negative bool) {
	text, ok := source.Data[key]
	if !ok || text == "" {
		return nil, false
	}

	value, ok := new(big.Int).SetString(text, 10)
	if !ok {
		b.fail("value %q of %q is not a number", text, key)

		return nil, false
	}

	return value.Abs(value).Bytes(), strings.HasPrefix(text, "-") && value.Sign() != 0
}

// address reads an address of the data.
func (b *builder) address(source *Event, key string) []byte {
	text, ok := source.Data[key]
	if !ok || text == "" {
		return nil
	}

	decoded, err := hex.DecodeString(strings.TrimPrefix(text, "0x"))
	if err != nil || len(decoded) != 20 {
		b.fail("value %q of %q is not an address", text, key)

		return nil
	}

	return decoded
}

func (b *builder) amount(token, amount []byte) {
	b.line.Amounts = append(b.line.Amounts, &splitspb.TokenAmount{
		Token: b.resolver.Token(token), Amount: amount,
	})
}

// tokenAmount adds the token and amount an event names under two keys.
func (b *builder) tokenAmount(source *Event, tokenKey, amountKey string) {
	if source == nil {
		return
	}

	token := b.address(source, tokenKey)
	if token == nil {
		b.fail("no %q", tokenKey)

		return
	}

	amount, negative := b.signed(source, amountKey)

	b.line.Amounts = append(b.line.Amounts, &splitspb.TokenAmount{
		Token: b.resolver.Token(token), Amount: amount, Negative: negative,
	})
}

func (b *builder) party(address []byte) {
	if len(address) == 0 {
		return
	}

	b.line.Party = address
	b.line.PartyType = b.resolver.AccountType(address)
}

// child returns the account of the first event of a type that derives from
// source.
func child(source *Event, eventType Type) []byte {
	if source == nil {
		return nil
	}

	for _, derived := range source.Children {
		if derived.Type == eventType {
			return derived.Account
		}
	}

	return nil
}

func count(source *Event, eventType Type) uint32 {
	var n uint32

	for _, derived := range source.Children {
		if derived.Type == eventType {
			n++
		}
	}

	return n
}

func sortedValues(values []TokenValue) []TokenValue {
	sorted := append([]TokenValue(nil), values...)

	sort.SliceStable(sorted, func(i, j int) bool {
		if c := bytes.Compare(sorted[i].Token, sorted[j].Token); c != 0 {
			return c < 0
		}

		return bytes.Compare(sorted[i].Amount, sorted[j].Amount) < 0
	})

	return sorted
}

// amounts puts token amounts on the line: the first InlineAmounts, ordered
// by token, with the number of all of them. If there are more, the detail
// holds every one.
func (b *builder) amounts(values []TokenValue) *splitspb.Detail {
	sorted := sortedValues(values)
	b.line.Count = uint32(len(sorted))

	for _, value := range sorted[:min(len(sorted), InlineAmounts)] {
		b.amount(value.Token, value.Amount)
	}

	if len(sorted) <= InlineAmounts {
		return nil
	}

	all := &splitspb.Amounts{Amounts: make([]*splitspb.TokenAmount, 0, len(sorted))}
	for _, value := range sorted {
		all.Amounts = append(all.Amounts, &splitspb.TokenAmount{
			Token: b.resolver.Token(value.Token), Amount: value.Amount,
		})
	}

	return &splitspb.Detail{Body: &splitspb.Detail_Amounts{Amounts: all}}
}

func (b *builder) variant(source *Event, key string) {
	switch text := source.Data[key]; text {
	case "create":
		b.line.Variant = splitspb.Variant_VARIANT_CREATED
	case "update":
		b.line.Variant = splitspb.Variant_VARIANT_UPDATED
	case "transfer":
		b.line.Variant = splitspb.Variant_VARIANT_TRANSFER
	case "initiate":
		b.line.Variant = splitspb.Variant_VARIANT_INITIATE
	case "cancel":
		b.line.Variant = splitspb.Variant_VARIANT_CANCEL
	case "mint":
		b.line.Variant = splitspb.Variant_VARIANT_MINT
	default:
		b.fail("unknown %s %q", key, text)
	}
}

func (b *builder) index(source *Event) {
	text, ok := source.Data["idx"]
	if !ok {
		return
	}

	value, ok := new(big.Int).SetString(text, 10)
	if !ok || !value.IsUint64() || value.Uint64() > 1<<32-1 {
		b.fail("position %q", text)

		return
	}

	b.line.Index = uint32(value.Uint64())
}

func (b *builder) splitChange() *splitspb.Detail {
	change := &splitspb.SplitChange{}

	for _, derived := range b.event.Children {
		entry := &splitspb.SplitChange_Entry{
			Address: derived.Account, Type: b.resolver.AccountType(derived.Account),
		}

		if text, ok := derived.Data["idx"]; ok {
			if value, ok := new(big.Int).SetString(text, 10); ok && value.IsUint64() {
				entry.Index = uint32(value.Uint64())
			}
		}

		switch derived.Type {
		case RecipientAdded:
			entry.Share = b.number(derived, "ownership")
			change.Added = append(change.Added, entry)

			if change.TotalAllocation == nil {
				change.TotalAllocation = b.number(derived, "totalAllocation")
			}
		case RecipientRemoved:
			change.Removed = append(change.Removed, entry)
		}
	}

	for _, entries := range [][]*splitspb.SplitChange_Entry{change.Added, change.Removed} {
		sort.SliceStable(entries, func(i, j int) bool {
			if entries[i].GetIndex() != entries[j].GetIndex() {
				return entries[i].GetIndex() < entries[j].GetIndex()
			}

			return bytes.Compare(entries[i].GetAddress(), entries[j].GetAddress()) < 0
		})
	}

	b.line.Count = uint32(len(change.Added))

	if len(change.Added)+len(change.Removed) == 0 {
		return nil
	}

	return &splitspb.Detail{Body: &splitspb.Detail_SplitChange{SplitChange: change}}
}

// paidValue returns the amount of a payment with its sign.
func paidValue(payment *splitspb.Distribution_Payment) *big.Int {
	value := new(big.Int).SetBytes(payment.GetAmount())
	if payment.GetNegative() {
		value.Neg(value)
	}

	return value
}

// payments lists what the events of one type that derive from this one
// say their addresses received.
func (b *builder) payments(received Type) *splitspb.Detail {
	payments := &splitspb.Distribution{}

	for _, derived := range b.event.Children {
		if derived.Type != received {
			continue
		}

		paid, negative := b.signed(derived, "amount")

		payments.Payments = append(payments.Payments, &splitspb.Distribution_Payment{
			Recipient: derived.Account, RecipientType: b.resolver.AccountType(derived.Account),
			Amount: paid, Negative: negative,
		})
	}

	sort.SliceStable(payments.Payments, func(i, j int) bool {
		x, y := payments.Payments[i], payments.Payments[j]
		if c := bytes.Compare(x.GetRecipient(), y.GetRecipient()); c != 0 {
			return c < 0
		}

		return paidValue(x).Cmp(paidValue(y)) < 0
	})

	b.line.Count = uint32(len(payments.Payments))

	if len(payments.Payments) == 0 {
		return nil
	}

	return &splitspb.Detail{Body: &splitspb.Detail_Distribution{Distribution: payments}}
}

func (b *builder) swap(swap *Swap) {
	b.amount(swap.InputToken, swap.InputAmount)
	b.amount(swap.OutputToken, swap.OutputAmount)
}

func (b *builder) swaps() *splitspb.Detail {
	swaps := &splitspb.Swaps{}

	sorted := append([]Swap(nil), b.event.Swaps...)
	sort.SliceStable(sorted, func(i, j int) bool {
		for _, c := range []int{
			bytes.Compare(sorted[i].Account, sorted[j].Account),
			bytes.Compare(sorted[i].InputToken, sorted[j].InputToken),
			bytes.Compare(sorted[i].OutputToken, sorted[j].OutputToken),
		} {
			if c != 0 {
				return c < 0
			}
		}

		return false
	})

	for i := range sorted {
		swaps.Swaps = append(swaps.Swaps, &splitspb.Swaps_Swap{
			Account:    sorted[i].Account,
			InputToken: b.resolver.Token(sorted[i].InputToken), InputAmount: sorted[i].InputAmount,
			OutputToken: b.resolver.Token(sorted[i].OutputToken), OutputAmount: sorted[i].OutputAmount,
		})
	}

	b.line.Count = uint32(len(swaps.Swaps))

	if len(swaps.Swaps) == 0 {
		return nil
	}

	return &splitspb.Detail{Body: &splitspb.Detail_Swaps{Swaps: swaps}}
}

func (b *builder) calls() *splitspb.Detail {
	calls := &splitspb.Calls{}

	for i := range b.event.Calls {
		calls.Calls = append(calls.Calls, &splitspb.Calls_Call{
			To: b.event.Calls[i].To, Data: b.event.Calls[i].Data, Value: b.event.Calls[i].Value,
		})
	}

	b.line.Count = uint32(len(calls.Calls))

	if len(calls.Calls) == 0 {
		return nil
	}

	return &splitspb.Detail{Body: &splitspb.Detail_Calls{Calls: calls}}
}

// withdrawal collects the tokens of a withdrawal, which the accounting
// records as events of their own.
func (b *builder) withdrawal() *splitspb.Detail {
	values := make([]TokenValue, 0, len(b.event.Children))

	for _, derived := range b.event.Children {
		if derived.Type != TokenWithdrawal {
			continue
		}

		values = append(values, TokenValue{
			Token: b.address(derived, "token"), Amount: b.number(derived, "amount"),
		})
	}

	return b.amounts(values)
}

// Line returns the line of an event and its detail, if it has one. Token
// fields hold positions the resolver gave. An event type that has no line
// of its own gives nil.
func Line(event *Event, resolver Resolver) (*splitspb.Line, *splitspb.Detail, error) {
	kind, ok := KindOf(event.Type)
	if !ok {
		return nil, nil, nil
	}

	b := &builder{event: event, resolver: resolver, line: &splitspb.Line{
		Kind: kind, Block: event.Block, Timestamp: event.Timestamp,
		TxHash: event.TxHash, LogIndex: event.LogIndex,
	}}

	if len(event.UpstreamAccount) > 0 && !bytes.Equal(event.UpstreamAccount, event.Account) {
		b.line.Contract = event.UpstreamAccount
		b.line.ContractType = resolver.AccountType(event.UpstreamAccount)
	}

	detail := b.fill()

	if b.failure != nil {
		return nil, nil, b.failure
	}

	return b.line, detail, nil
}

// fill sets what the kind of the event shows and returns its detail.
//
//nolint:gocyclo // one case per kind of event
func (b *builder) fill() *splitspb.Detail {
	event, line := b.event, b.line

	switch event.Type {
	case SetSplit:
		b.variant(event, "type")

		return b.splitChange()
	case RecipientAdded:
		line.Share, line.ShareTotal = b.number(event, "ownership"), b.number(event, "totalAllocation")
		b.index(event)
	case RecipientRemoved:
		b.index(event)
	case DistributionFeeUpdated:
		line.NewValue = b.number(event, "distributorFee")
	case DistributionPaused:
		line.Flag = event.Data["paused"] == "true"
	case Distribution:
		b.tokenAmount(event, "token", "amount")
		b.party(b.address(event, "distributor"))

		// The fee is what the distributor's own event says it received.
		for _, derived := range event.Children {
			if derived.Type == DistributeDistribution {
				b.tokenAmount(derived, "token", "amount")

				break
			}
		}

		return b.payments(ReceiveDistribution)
	case ReceiveDistribution, DistributeDistribution, ReceiveWaterfallFunds:
		b.tokenAmount(event, "token", "amount")
	case Withdrawal:
		return b.withdrawal()
	case ControlTransfer:
		b.variant(event, "type")
		line.OldValue = child(event, FromUserControlTransfer)
		line.NewValue = child(event, ToUserControlTransfer)
	case FromUserControlTransfer:
		b.party(child(event.Upstream, ToUserControlTransfer))
	case ToUserControlTransfer:
		b.party(child(event.Upstream, FromUserControlTransfer))
	case OwnershipTransferred:
		line.OldValue, line.NewValue = b.address(event, "oldOwner"), b.address(event, "newOwner")
	case CreateVestingStream:
		b.tokenAmount(event, "token", "amount")
	case ReleaseVestingFunds:
		b.tokenAmount(event, "token", "amount")
		b.party(child(event, ReceiveVestedFunds))
	case ReceiveVestedFunds:
		b.tokenAmount(event.Upstream, "token", "amount")
	case CreateWaterfallModule:
		line.Count = count(event, WaterfallRecipientAdded)
	case WaterfallFunds:
		if len(event.Token) == 0 {
			b.fail("the waterfall's token is not given")

			return nil
		}

		b.amount(event.Token, b.number(event, "amount"))

		return b.payments(ReceiveWaterfallFunds)
	case RecoverNonWaterfallFunds:
		b.tokenAmount(event, "nonWaterfallToken", "amount")
		b.party(child(event, ReceiveNonWaterfallFunds))
	case ReceiveNonWaterfallFunds:
		b.tokenAmount(event.Upstream, "nonWaterfallToken", "amount")
	case NFTTransfer:
		b.variant(event, "transferType")
		line.Share = b.number(event, "amount")
		line.OldValue, line.NewValue = child(event, NFTRemoved), child(event, NFTAdded)
	case NFTAdded:
		if event.Upstream != nil {
			line.Share = b.number(event.Upstream, "amount")
		}

		b.party(child(event.Upstream, NFTRemoved))
	case NFTRemoved:
		if event.Upstream != nil {
			line.Share = b.number(event.Upstream, "amount")
		}

		b.party(child(event.Upstream, NFTAdded))
	case CreateSwapper:
		if token := b.address(event, "token"); token != nil {
			b.amount(token, nil)
		}

		b.party(child(event, SwapperBeneficiaryAdded))
	case UpdateSwapperBeneficiary:
		line.OldValue = child(event, SwapperBeneficiaryRemoved)
		line.NewValue = child(event, SwapperBeneficiaryAdded)
	case UpdateSwapperToken:
		b.amount(b.address(event, "oldToken"), nil)
		b.amount(b.address(event, "newToken"), nil)
	case UpdateSwapperOracle:
		line.OldValue, line.NewValue = b.address(event, "oldOracle"), b.address(event, "newOracle")
	case UpdateDefaultScaledOfferFactor:
		line.OldValue = b.number(event, "oldScaledOfferFactor")
		line.NewValue = b.number(event, "newScaledOfferFactor")
	case SwapFunds:
		b.tokenAmount(event, "inputToken", "inputAmount")
		b.tokenAmount(event, "outputToken", "outputAmount")
		b.party(child(event, ReceiveSwappedFunds))
	case ReceiveSwappedFunds:
		b.tokenAmount(event.Upstream, "inputToken", "inputAmount")
		b.tokenAmount(event.Upstream, "outputToken", "outputAmount")
	case CreatePassThroughWallet:
		b.party(b.address(event, "passThroughAccount"))
	case UpdatePassThroughAccount:
		line.OldValue = b.address(event, "oldPassThroughAccount")
		line.NewValue = b.address(event, "newPassThroughAccount")
	case PassThroughFunds:
		b.party(child(event, ReceivePassThroughFunds))

		return b.amounts(event.Balances)
	case ReceivePassThroughFunds:
		if event.Upstream != nil {
			return b.amounts(event.Upstream.Balances)
		}
	case OwnerSwapDiversifierFunds:
		return b.swaps()
	case ReceiveOwnerSwappedDiversifierFunds:
		if len(event.Swaps) > 0 {
			b.swap(&event.Swaps[0])
		}
	case WalletExecCall:
		return b.calls()
	case WarehouseWithdraw:
		token := b.address(event, "token")
		if token == nil {
			b.fail("no token")

			return nil
		}

		b.amount(token, b.number(event, "amount"))
		b.amount(token, b.number(event, "reward"))
		b.party(b.address(event, "withdrawer"))
	case WarehouseApproval:
		line.NewValue = b.number(event, "amount")
		b.party(b.address(event, "spender"))
	case WarehouseNonceInvalidation:
		line.NewValue = b.number(event, "nonce")
	case WarehouseWithdrawConfigUpdate:
		line.NewValue = b.number(event, "incentive")
		line.Flag = event.Data["paused"] == "true"
	}

	return nil
}

var comparable = proto.MarshalOptions{Deterministic: true}

// Less orders the lines of one address: by block, by log, and for the lines
// one log gives an address by kind, position and content. The order within
// a log is a convention; it is the same wherever the lines come from.
func Less(a, b *splitspb.Line) bool {
	switch {
	case a.GetBlock() != b.GetBlock():
		return a.GetBlock() < b.GetBlock()
	case a.GetLogIndex() != b.GetLogIndex():
		return a.GetLogIndex() < b.GetLogIndex()
	case a.GetKind() != b.GetKind():
		return a.GetKind() < b.GetKind()
	case a.GetIndex() != b.GetIndex():
		return a.GetIndex() < b.GetIndex()
	}

	if c := bytes.Compare(a.GetContract(), b.GetContract()); c != 0 {
		return c < 0
	}

	// Token positions depend on the table they point into, so they are
	// left out of the comparison of what remains.
	x, _ := comparable.Marshal(withoutTokens(a))
	y, _ := comparable.Marshal(withoutTokens(b))

	return bytes.Compare(x, y) < 0
}

func withoutTokens(line *splitspb.Line) *splitspb.Line {
	if len(line.GetAmounts()) == 0 {
		return line
	}

	copied, _ := proto.Clone(line).(*splitspb.Line)
	for _, amount := range copied.GetAmounts() {
		amount.Token = 0
	}

	return copied
}
