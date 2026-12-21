package verify

import (
	"context"
	"encoding/hex"
	"math/big"
	"strconv"

	"github.com/pk910/splits-explorer/account"
	"github.com/pk910/splits-explorer/spxpb"
)

// rowFunc receives one row: its table and its column values in the order of
// the table's entry in columns.
type rowFunc func(table string, values []string)

func hexAddr(b []byte) string { return "0x" + hex.EncodeToString(b) }

func bytea(b []byte) string { return `\x` + hex.EncodeToString(b) }

func decimal(amount []byte) string { return new(big.Int).SetBytes(amount).String() }

func utoa(v uint64) string { return strconv.FormatUint(v, 10) }

func boolText(v bool) string {
	if v {
		return "t"
	}

	return "f"
}

func orNull(text string) string {
	if text == "" {
		return null
	}

	return text
}

func optUint(v *uint64) string {
	if v == nil {
		return null
	}

	return utoa(*v)
}

func optBool(v *bool) string {
	if v == nil {
		return null
	}

	return boolText(*v)
}

func optAddr(b []byte) string {
	if b == nil {
		return null
	}

	return hexAddr(b)
}

func optDecimal(b []byte) string {
	if b == nil {
		return null
	}

	return decimal(b)
}

// stateRows turns the folded state of one account into dump rows.
func stateRows(address []byte, state *account.State, emit rowFunc) {
	id := hexAddr(address)

	for _, record := range state.Records() {
		switch rec := record.GetRecord().(type) {
		case *spxpb.StateRecord_Account:
			a := rec.Account
			emit("accounts", []string{
				id, a.GetType().SubgraphName(), utoa(a.GetCreatedBlock()), utoa(a.GetLatestBlock()),
				utoa(a.GetLatestActivity()),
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

func splitRows(id string, split *spxpb.Split, emit rowFunc) {
	salt := null
	if split.Salt != nil {
		salt = "0x" + hex.EncodeToString(split.GetSalt())
	}

	emit("splits", []string{
		id, id, orNull(split.GetParent().SubgraphName()), hexAddr(split.GetController()),
		decimal(split.GetDistributorFee()), hexAddr(split.GetPendingController()),
		boolText(split.GetPaused()), split.GetDirection().SubgraphName(),
		hexAddr(split.GetCreator()), salt,
	})

	for _, recipient := range split.GetRecipients() {
		account := hexAddr(recipient.GetAccount())
		idx := utoa(uint64(recipient.GetIdx()))

		emit("split_recipients", []string{
			id + "-" + account + "-" + idx, id, idx, account, decimal(recipient.GetOwnership()),
		})
	}
}

func waterfallRows(id string, waterfall *spxpb.Waterfall, emit rowFunc) {
	emit("waterfall_modules", []string{
		id, id, orNull(waterfall.GetParent().SubgraphName()), hexAddr(waterfall.GetToken()),
		decimal(waterfall.GetTotalClaimed()), hexAddr(waterfall.GetNonWaterfallRecipient()),
	})

	for _, tranche := range waterfall.GetTranches() {
		emit("waterfall_tranches", []string{
			id + "-" + utoa(uint64(tranche.GetIdx())), id, decimal(tranche.GetStartAmount()),
			optDecimal(tranche.Size), decimal(tranche.GetClaimedAmount()),
			hexAddr(tranche.GetRecipient()),
		})
	}
}

func vestingRows(id string, vesting *spxpb.Vesting, emit rowFunc) {
	emit("vesting_modules", []string{
		id, id, orNull(vesting.GetParent().SubgraphName()), decimal(vesting.GetPeriod()),
		hexAddr(vesting.GetBeneficiary()),
	})

	for _, stream := range vesting.GetStreams() {
		streamID := utoa(stream.GetStreamId())

		emit("vesting_streams", []string{
			id + "-" + streamID, streamID, hexAddr(stream.GetToken()),
			decimal(stream.GetTotalAmount()), utoa(stream.GetStartTime()), id,
			decimal(stream.GetClaimedAmount()),
		})
	}
}

func liquidSplitRows(id string, liquid *spxpb.LiquidSplit, emit rowFunc) {
	emit("liquid_splits", []string{
		id, id, orNull(liquid.GetParent().SubgraphName()), decimal(liquid.GetDistributorFee()),
		hexAddr(liquid.GetSplit()), boolText(liquid.GetFactoryGenerated()),
	})

	for _, holder := range liquid.GetHolders() {
		account := hexAddr(holder.GetAccount())

		emit("holders", []string{id + "-" + account, id, account, decimal(holder.GetOwnership())})
	}
}

func swapperRows(id string, swapper *spxpb.Swapper, emit rowFunc) {
	emit("swappers", []string{
		id, id, orNull(swapper.GetParent().SubgraphName()), hexAddr(swapper.GetOwner()),
		boolText(swapper.GetPaused()), hexAddr(swapper.GetBeneficiary()),
		hexAddr(swapper.GetTokenToBeneficiary()), decimal(swapper.GetDefaultScaledOfferFactor()),
		hexAddr(swapper.GetOracle()),
	})

	for _, override := range swapper.GetOverrides() {
		base, quote := hexAddr(override.GetBase()), hexAddr(override.GetQuote())

		emit("swapper_pair_overrides", []string{
			id + "-" + base + "-" + quote, id, base, quote, decimal(override.GetScaledOfferFactor()),
		})
	}

	for _, balance := range swapper.GetSwapBalances() {
		in, out := hexAddr(balance.GetInputToken()), hexAddr(balance.GetOutputToken())

		emit("swap_balances", []string{
			id + "-" + in + "-" + out, id, in, decimal(balance.GetInputAmount()), out,
			decimal(balance.GetOutputAmount()),
		})
	}
}

func walletRows(id string, wallet *spxpb.PassThroughWallet, emit rowFunc) {
	emit("pass_through_wallets", []string{
		id, id, orNull(wallet.GetParent().SubgraphName()), hexAddr(wallet.GetOwner()),
		boolText(wallet.GetPaused()), hexAddr(wallet.GetPassThroughAccount()),
	})

	for _, balance := range wallet.GetSwapBalances() {
		in := hexAddr(balance.GetInputToken())
		balanceID := id + "-" + in

		emit("pass_through_wallet_swap_balances", []string{
			balanceID, in, decimal(balance.GetInputAmount()), id,
		})

		for _, output := range balance.GetOutputs() {
			token := hexAddr(output.GetToken())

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

func uniOracleRows(id string, oracle *spxpb.UniV3Oracle, emit rowFunc) {
	emit("uniswap_v3twap_oracles",
		append(oracleBaseValues(id, oracle.GetBase()), optDecimal(oracle.DefaultPeriod)))

	for _, detail := range oracle.GetPairDetails() {
		base, quote := hexAddr(detail.GetBase()), hexAddr(detail.GetQuote())

		emit("uniswap_v3twap_pair_details", []string{
			id + "-" + base + "-" + quote, id, base, quote, bytea(detail.GetPool()),
			utoa(uint64(detail.GetFee())), decimal(detail.GetPeriod()),
		})
	}
}

func chainlinkOracleRows(id string, oracle *spxpb.ChainlinkOracle, emit rowFunc) {
	feed := null
	if oracle.SequencerFeed != nil {
		feed = bytea(oracle.GetSequencerFeed())
	}

	emit("chainlink_oracles", append(oracleBaseValues(id, oracle.GetBase()), feed))

	for _, detail := range oracle.GetPairDetails() {
		base, quote := hexAddr(detail.GetBase()), hexAddr(detail.GetQuote())
		detailID := id + "-" + base + "-" + quote

		emit("chainlink_pair_details", []string{
			detailID, id, base, quote, boolText(detail.GetInverted()),
		})

		for _, f := range detail.GetFeeds() {
			emit("chainlink_feeds", []string{
				detailID + "-" + hexAddr(f.GetAggregatorV3()), detailID, bytea(f.GetAggregatorV3()),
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

func amountRow(id string, amount *spxpb.TokenAmount, emit rowFunc) {
	owner := id
	if amount.GetRawAccount() != "" {
		owner = amount.GetRawAccount()
	}

	token := hexAddr(amount.GetToken())
	value := account.SignedAmount(amount).String()

	if amount.GetKind() == spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_DISTRIBUTED {
		emit("token_distributions", []string{"d-" + owner + "-" + token, value, token, owner})

		return
	}

	target, ok := amountTables[amount.GetKind()]
	if !ok {
		return
	}

	contract := hexAddr(amount.GetContract())

	emit(target.table, []string{
		target.prefix + "-" + contract + "-" + token + "-" + owner, token, value, owner, contract,
	})
}

// relationRows turns the folded relations of one account into rows of the
// relations pseudo-table.
func relationRows(address []byte, relations []*spxpb.Relation, emit rowFunc) {
	for _, rel := range relations {
		emit(TableRelations, relationValues(hexAddr(address), rel.GetRole(),
			hexAddr(rel.GetContract()), uint64(rel.GetIdx()), decimal(rel.GetOwnership()),
			rel.GetSinceBlock()))
	}
}

func relationValues(
	address string,
	role spxpb.Role,
	contract string,
	idx uint64,
	ownership string,
	since uint64,
) []string {
	return []string{address, role.String(), contract, utoa(idx), ownership, utoa(since)}
}

// eventValues returns the account_events row of an event. upstreamID replaces
// the event's own upstream reference; children embedded in their upstream
// event do not carry it.
func eventValues(owner []byte, event *spxpb.Event, upstreamID string) []string {
	upstreamAccount := null
	if event.UpstreamAccount != nil {
		upstreamAccount = hexAddr(event.GetUpstreamAccount())
	}

	transaction := null
	if hash, ok := event.Transaction(); ok {
		transaction = "0x" + hex.EncodeToString(hash)
	}

	data := null
	if text, ok := event.DataString(); ok {
		data = text
	}

	return []string{
		event.ID(), event.GetType().SubgraphName(), hexAddr(owner), utoa(event.GetTimestamp()),
		upstreamAccount, orNull(upstreamID), utoa(event.GetLogIndex()), transaction, data,
		utoa(event.GetBlock()),
	}
}

// eventRows turns one stored event into dump rows: its own row, the rows of
// the children that exist only inside it, and the rows of the three small
// tables that hang off events.
func eventRows(owner []byte, event *spxpb.Event, policy account.EventPolicy, emit rowFunc) {
	id := event.ID()
	block := utoa(event.GetBlock())

	emit(tableEvents, eventValues(owner, event, event.UpstreamID()))

	for _, child := range event.GetChildren() {
		if policy.EmbeddedOnly(child.GetType()) {
			emit(tableEvents, eventValues(child.GetAccount(), child, id))
		}
	}

	for _, call := range event.GetCalls() {
		callID := call.GetRawId()
		if callID == "" {
			callID = "0x" + hex.EncodeToString(event.GetTxHash()) + "-" + hexAddr(call.GetTo()) +
				"-" + utoa(uint64(call.GetIdx()))
		}

		emit("calls", []string{
			callID, bytea(call.GetTo()), bytea(call.GetData()), decimal(call.GetValue()), id, block,
		})
	}

	for _, balance := range event.GetBalances() {
		token := hexAddr(balance.GetToken())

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
		in, out := hexAddr(balance.GetInputToken()), hexAddr(balance.GetOutputToken())

		balanceID := balance.GetRawId()
		if balanceID == "" {
			balanceID = id + "-" + hexAddr(balance.GetAccount()) + "-" + in + "-" + out
		}

		emit("swap_diversifier_funds_balances", []string{
			balanceID, in, decimal(balance.GetInputAmount()), out,
			decimal(balance.GetOutputAmount()), id, block,
		})
	}
}

// accountRows decodes one account of the store into rows. embedded is called
// for every copy of an event stored inside another event, with the row the
// copy claims to be a copy of; pair is called once per (upstream id, event
// id) link, with side +1 from the derived event's entry and -1 from the
// upstream event's list of children.
func accountRows(
	ctx context.Context,
	snap *account.Snapshot,
	policy account.EventPolicy,
	emit rowFunc,
	embedded func(values []string),
	pair func(upstreamID, eventID string, side int),
) error {
	stateRows(snap.Address, snap.State, emit)
	relationRows(snap.Address, snap.Relations, emit)

	return snap.Events(ctx, func(event *spxpb.Event) error {
		eventRows(snap.Address, event, policy, emit)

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
}
