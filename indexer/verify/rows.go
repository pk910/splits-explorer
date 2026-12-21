// Package verify decodes a store into rows: one row per record, laid out as
// the tables of the Splits dump were. Everything that checks a store works
// on these rows: against the dump (package dump/verify), and later against
// another store and against the chain.
package verify

import (
	"context"
	"encoding/hex"
	"math/big"
	"strconv"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/copies"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// Null stands for a NULL column in a row. No column value can equal it.
const Null = "\x00NULL"

// Tables that have no counterpart in the dump but follow from its rows.
const (
	// TableRelations holds one row per reverse lookup the dump answered with
	// a secondary index: address, role, contract, index, ownership, since
	// block.
	TableRelations = "(relations)"
	// TableContracts holds one row per tracked contract: address, type,
	// created block.
	TableContracts = "(contract registry)"
	// TableEvents is the table of activity events.
	TableEvents = "account_events"
)

// RowFunc receives one row: its table and its column values in the order of
// the table's entry in columns.
type RowFunc func(table string, values []string)

// HexAddr formats an address as the dump does.
func HexAddr(b []byte) string { return "0x" + hex.EncodeToString(b) }

func bytea(b []byte) string { return `\x` + hex.EncodeToString(b) }

func decimal(amount []byte) string { return new(big.Int).SetBytes(amount).String() }

// Utoa formats an unsigned integer.
func Utoa(v uint64) string { return strconv.FormatUint(v, 10) }

func boolText(v bool) string {
	if v {
		return "t"
	}

	return "f"
}

func orNull(text string) string {
	if text == "" {
		return Null
	}

	return text
}

func optUint(v *uint64) string {
	if v == nil {
		return Null
	}

	return Utoa(*v)
}

func optBool(v *bool) string {
	if v == nil {
		return Null
	}

	return boolText(*v)
}

func optAddr(b []byte) string {
	if b == nil {
		return Null
	}

	return HexAddr(b)
}

func optDecimal(b []byte) string {
	if b == nil {
		return Null
	}

	return decimal(b)
}

// stateRows turns the folded state of one account into dump rows.
func stateRows(address []byte, state *account.State, emit RowFunc) {
	id := HexAddr(address)

	for _, record := range state.Records() {
		switch rec := record.GetRecord().(type) {
		case *spxpb.StateRecord_Account:
			a := rec.Account
			emit("accounts", []string{
				id, a.GetType().SubgraphName(), Utoa(a.GetCreatedBlock()), Utoa(a.GetLatestBlock()),
				Utoa(a.GetLatestActivity()),
			})
		case *spxpb.StateRecord_BasicContract:
			emit("basic_contracts", []string{
				id, id, orNull(rec.BasicContract.GetParent().SubgraphName()),
			})
		case *spxpb.StateRecord_Split:
			splitRows(id, rec.Split, emit)
		case *spxpb.StateRecord_Waterfall:
			waterfallRows(id, rec.Waterfall, emit)
		case *spxpb.StateRecord_Vesting:
			vestingRows(id, rec.Vesting, emit)
		case *spxpb.StateRecord_LiquidSplit:
			liquidSplitRows(id, rec.LiquidSplit, emit)
		case *spxpb.StateRecord_Swapper:
			swapperRows(id, rec.Swapper, emit)
		case *spxpb.StateRecord_PassThroughWallet:
			walletRows(id, rec.PassThroughWallet, emit)
		case *spxpb.StateRecord_Univ3Oracle:
			uniOracleRows(id, rec.Univ3Oracle, emit)
		case *spxpb.StateRecord_ChainlinkOracle:
			chainlinkOracleRows(id, rec.ChainlinkOracle, emit)
		case *spxpb.StateRecord_UnknownOracle:
			base := rec.UnknownOracle.GetBase()
			emit("unknown_oracles", []string{
				id, base.GetType().SubgraphName(), optUint(base.CreatedBlock),
				optUint(base.LatestBlock), optUint(base.LatestActivity),
			})
		case *spxpb.StateRecord_TokenAmount:
			amountRow(id, rec.TokenAmount, emit)
		case *spxpb.StateRecord_WithdrawConfig:
			emit("warehouse_withdraw_configs", []string{
				id, id, decimal(rec.WithdrawConfig.GetIncentive()),
				boolText(rec.WithdrawConfig.GetPaused()),
			})
		}
	}
}

func splitRows(id string, split *spxpb.Split, emit RowFunc) {
	salt := Null
	if split.Salt != nil {
		salt = "0x" + hex.EncodeToString(split.GetSalt())
	}

	emit("splits", []string{
		id, id, orNull(split.GetParent().SubgraphName()), HexAddr(split.GetController()),
		decimal(split.GetDistributorFee()), HexAddr(split.GetPendingController()),
		boolText(split.GetPaused()), split.GetDirection().SubgraphName(),
		HexAddr(split.GetCreator()), salt,
	})

	for _, recipient := range split.GetRecipients() {
		account := HexAddr(recipient.GetAccount())
		idx := Utoa(uint64(recipient.GetIdx()))

		emit("split_recipients", []string{
			id + "-" + account + "-" + idx, id, idx, account, decimal(recipient.GetOwnership()),
		})
	}
}

func waterfallRows(id string, waterfall *spxpb.Waterfall, emit RowFunc) {
	emit("waterfall_modules", []string{
		id, id, orNull(waterfall.GetParent().SubgraphName()), HexAddr(waterfall.GetToken()),
		decimal(waterfall.GetTotalClaimed()), HexAddr(waterfall.GetNonWaterfallRecipient()),
	})

	for _, tranche := range waterfall.GetTranches() {
		emit("waterfall_tranches", []string{
			id + "-" + Utoa(uint64(tranche.GetIdx())), id, decimal(tranche.GetStartAmount()),
			optDecimal(tranche.Size), decimal(tranche.GetClaimedAmount()),
			HexAddr(tranche.GetRecipient()),
		})
	}
}

func vestingRows(id string, vesting *spxpb.Vesting, emit RowFunc) {
	emit("vesting_modules", []string{
		id, id, orNull(vesting.GetParent().SubgraphName()), decimal(vesting.GetPeriod()),
		HexAddr(vesting.GetBeneficiary()),
	})

	for _, stream := range vesting.GetStreams() {
		streamID := Utoa(stream.GetStreamId())

		emit("vesting_streams", []string{
			id + "-" + streamID, streamID, HexAddr(stream.GetToken()),
			decimal(stream.GetTotalAmount()), Utoa(stream.GetStartTime()), id,
			decimal(stream.GetClaimedAmount()),
		})
	}
}

func liquidSplitRows(id string, liquid *spxpb.LiquidSplit, emit RowFunc) {
	emit("liquid_splits", []string{
		id, id, orNull(liquid.GetParent().SubgraphName()), decimal(liquid.GetDistributorFee()),
		HexAddr(liquid.GetSplit()), boolText(liquid.GetFactoryGenerated()),
	})

	for _, holder := range liquid.GetHolders() {
		account := HexAddr(holder.GetAccount())

		emit("holders", []string{id + "-" + account, id, account, decimal(holder.GetOwnership())})
	}
}

func swapperRows(id string, swapper *spxpb.Swapper, emit RowFunc) {
	emit("swappers", []string{
		id, id, orNull(swapper.GetParent().SubgraphName()), HexAddr(swapper.GetOwner()),
		boolText(swapper.GetPaused()), HexAddr(swapper.GetBeneficiary()),
		HexAddr(swapper.GetTokenToBeneficiary()), decimal(swapper.GetDefaultScaledOfferFactor()),
		HexAddr(swapper.GetOracle()),
	})

	for _, override := range swapper.GetOverrides() {
		base, quote := HexAddr(override.GetBase()), HexAddr(override.GetQuote())

		emit("swapper_pair_overrides", []string{
			id + "-" + base + "-" + quote, id, base, quote, decimal(override.GetScaledOfferFactor()),
		})
	}

	for _, balance := range swapper.GetSwapBalances() {
		in, out := HexAddr(balance.GetInputToken()), HexAddr(balance.GetOutputToken())

		emit("swap_balances", []string{
			id + "-" + in + "-" + out, id, in, decimal(balance.GetInputAmount()), out,
			decimal(balance.GetOutputAmount()),
		})
	}
}

func walletRows(id string, wallet *spxpb.PassThroughWallet, emit RowFunc) {
	emit("pass_through_wallets", []string{
		id, id, orNull(wallet.GetParent().SubgraphName()), HexAddr(wallet.GetOwner()),
		boolText(wallet.GetPaused()), HexAddr(wallet.GetPassThroughAccount()),
	})

	for _, balance := range wallet.GetSwapBalances() {
		in := HexAddr(balance.GetInputToken())
		balanceID := id + "-" + in

		emit("pass_through_wallet_swap_balances", []string{
			balanceID, in, decimal(balance.GetInputAmount()), id,
		})

		for _, output := range balance.GetOutputs() {
			token := HexAddr(output.GetToken())

			emit("pass_through_wallet_swap_balance_outputs", []string{
				balanceID + "-" + token, token, decimal(output.GetAmount()), balanceID,
			})
		}
	}
}

func oracleBaseValues(id string, base *spxpb.OracleBase) []string {
	return []string{
		id, base.GetType().SubgraphName(), optUint(base.CreatedBlock), optUint(base.LatestBlock),
		optUint(base.LatestActivity), optAddr(base.Owner), optBool(base.Paused),
	}
}

func uniOracleRows(id string, oracle *spxpb.UniV3Oracle, emit RowFunc) {
	emit("uniswap_v3twap_oracles",
		append(oracleBaseValues(id, oracle.GetBase()), optDecimal(oracle.DefaultPeriod)))

	for _, detail := range oracle.GetPairDetails() {
		base, quote := HexAddr(detail.GetBase()), HexAddr(detail.GetQuote())

		emit("uniswap_v3twap_pair_details", []string{
			id + "-" + base + "-" + quote, id, base, quote, bytea(detail.GetPool()),
			Utoa(uint64(detail.GetFee())), decimal(detail.GetPeriod()),
		})
	}
}

func chainlinkOracleRows(id string, oracle *spxpb.ChainlinkOracle, emit RowFunc) {
	feed := Null
	if oracle.SequencerFeed != nil {
		feed = bytea(oracle.GetSequencerFeed())
	}

	emit("chainlink_oracles", append(oracleBaseValues(id, oracle.GetBase()), feed))

	for _, detail := range oracle.GetPairDetails() {
		base, quote := HexAddr(detail.GetBase()), HexAddr(detail.GetQuote())
		detailID := id + "-" + base + "-" + quote

		emit("chainlink_pair_details", []string{
			detailID, id, base, quote, boolText(detail.GetInverted()),
		})

		for _, f := range detail.GetFeeds() {
			emit("chainlink_feeds", []string{
				detailID + "-" + HexAddr(f.GetAggregatorV3()), detailID, bytea(f.GetAggregatorV3()),
				decimal(f.GetDecimals()), decimal(f.GetStaleAfter()), boolText(f.GetMul()),
			})
		}
	}
}

var amountTables = map[spxpb.TokenAmountKind]struct{ table, prefix string }{
	spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_BALANCE:   {"contract_account_balances", "b"},
	spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_EARNINGS:  {"contract_account_earnings", "e"},
	spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_WITHDRAWN: {"contract_account_withdrawals", "w"},
	spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_DEPOSITED: {"contract_account_deposits", "d"},
}

func amountRow(id string, amount *spxpb.TokenAmount, emit RowFunc) {
	owner := id
	token := HexAddr(amount.GetToken())
	value := account.SignedAmount(amount).String()

	if amount.GetKind() == spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_DISTRIBUTED {
		emit("token_distributions", []string{"d-" + owner + "-" + token, value, token, owner})

		return
	}

	target, ok := amountTables[amount.GetKind()]
	if !ok {
		return
	}

	contract := HexAddr(amount.GetContract())

	emit(target.table, []string{
		target.prefix + "-" + contract + "-" + token + "-" + owner, token, value, owner, contract,
	})
}

// relationRows turns the folded relations of one account into rows of the
// relations pseudo-table.
func relationRows(address []byte, relations []*spxpb.Relation, emit RowFunc) {
	for _, rel := range relations {
		emit(TableRelations, RelationValues(HexAddr(address), rel.GetRole(),
			HexAddr(rel.GetContract()), uint64(rel.GetIdx()), decimal(rel.GetOwnership()),
			rel.GetSinceBlock()))
	}
}

// RelationValues returns the row of one relation in the relations table.
func RelationValues(
	address string,
	role spxpb.Role,
	contract string,
	idx uint64,
	ownership string,
	since uint64,
) []string {
	return []string{address, role.String(), contract, Utoa(idx), ownership, Utoa(since)}
}

// eventValues returns the account_events row of an event. upstreamID replaces
// the event's own upstream reference; children embedded in their upstream
// event do not carry it.
func eventValues(owner []byte, event *spxpb.Event, upstreamID string) []string {
	upstreamAccount := Null
	if event.UpstreamAccount != nil {
		upstreamAccount = HexAddr(event.GetUpstreamAccount())
	}

	transaction := Null
	if hash, ok := event.Transaction(); ok {
		transaction = "0x" + hex.EncodeToString(hash)
	}

	data := Null
	if text, ok := event.DataString(); ok {
		data = text
	}

	return []string{
		event.ID(), event.GetType().SubgraphName(), HexAddr(owner), Utoa(event.GetTimestamp()),
		upstreamAccount, orNull(upstreamID), Utoa(event.GetLogIndex()), transaction, data,
		Utoa(event.GetBlock()),
	}
}

// eventRows turns one stored event into dump rows: its own row, the rows of
// the children that exist only inside it, and the rows of the three small
// tables that hang off events.
func eventRows(owner []byte, event *spxpb.Event, policy account.EventPolicy, emit RowFunc) {
	id := event.ID()
	block := Utoa(event.GetBlock())

	emit(TableEvents, eventValues(owner, event, event.UpstreamID()))

	for _, child := range event.GetChildren() {
		if policy.EmbeddedOnly(child.GetType()) {
			emit(TableEvents, eventValues(child.GetAccount(), child, id))
		}
	}

	for _, call := range event.GetCalls() {
		callID := call.GetRawId()
		if callID == "" {
			callID = "0x" + hex.EncodeToString(event.GetTxHash()) + "-" + HexAddr(call.GetTo()) +
				"-" + Utoa(uint64(call.GetIdx()))
		}

		emit("calls", []string{
			callID, bytea(call.GetTo()), bytea(call.GetData()), decimal(call.GetValue()), id, block,
		})
	}

	for _, balance := range event.GetBalances() {
		token := HexAddr(balance.GetToken())

		emit("pass_through_funds_balances", []string{
			id + "-" + token, token, decimal(balance.GetAmount()), id, block,
		})
	}

	// On a receiveOwnerSwappedDiversifierFundsEvent the swap balance is a
	// copy of another event's row, not a row.
	if event.GetType() != spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_OWNER_SWAP_DIVERSIFIER_FUNDS {
		return
	}

	for _, balance := range event.GetSwapBalances() {
		in, out := HexAddr(balance.GetInputToken()), HexAddr(balance.GetOutputToken())

		balanceID := balance.GetRawId()
		if balanceID == "" {
			balanceID = id + "-" + HexAddr(balance.GetAccount()) + "-" + in + "-" + out
		}

		emit("swap_diversifier_funds_balances", []string{
			balanceID, in, decimal(balance.GetInputAmount()), out,
			decimal(balance.GetOutputAmount()), id, block,
		})
	}
}

// AccountRows decodes one account of the store into rows. embedded is called
// for every copy of an event stored inside another event, with the row the
// copy claims to be a copy of; pair is called once per (upstream id, event
// id) link, with side +1 from the derived event's entry and -1 from the
// upstream event's list of children. check, if not nil, takes the account in
// for the check that copies equal their originals.
func AccountRows(
	ctx context.Context,
	snap *account.Snapshot,
	policy account.EventPolicy,
	emit RowFunc,
	embedded func(values []string),
	pair func(upstreamID, eventID string, side int),
	check *Copies,
) error {
	stateRows(snap.Address, snap.State, emit)
	relationRows(snap.Address, snap.Relations, emit)

	activity := make(copies.Activity, 4)

	err := snap.Events(ctx, func(event *spxpb.Event) error {
		eventRows(snap.Address, event, policy, emit)
		activity.Note(event)

		id := event.ID()

		if upstream := event.GetUpstreamEvent(); upstream != nil {
			embedded(eventValues(upstream.GetAccount(), upstream, upstream.GetUpstreamRawId()))
			pair(upstream.ID(), id, +1)
		}

		for _, child := range event.GetChildren() {
			if policy.EmbeddedOnly(child.GetType()) {
				continue
			}

			embedded(eventValues(child.GetAccount(), child, id))
			pair(id, child.ID(), -1)
		}

		return nil
	})
	if err != nil {
		return err
	}

	if check != nil {
		check.Account(snap, activity)
	}

	return nil
}
