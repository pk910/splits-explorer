package verify

import (
	"context"
	"encoding/hex"
	"math/big"
	"strconv"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	stores "github.com/pk910/splits-explorer/indexer/verify"
)

// The tables both sides are turned into. Each row is a list of texts; the
// comments give the columns.
const (
	// address, type, created block: the accounts of the protocol.
	tableAccounts = "accounts"
	// address, created block: oracles that are no account of the protocol.
	tableOracleAccounts = "oracle accounts"
	// address, parent kind: accounts that are a part of a larger construction.
	tableParents = "parents"
	// address, controller, pending controller, distributor fee, paused,
	// direction, creator, total allocation, liquid split.
	tableSplits = "splits"
	// address, distributor fee, split, created by the factory.
	tableLiquidSplits = "liquid splits"
	// contract, member, member type, index, share, former.
	tableMembers = "members"
	// contract, member, token, amount.
	tableEarned = "member earnings"
	// address, token, total claimed, recipient of other tokens.
	tableWaterfalls = "waterfalls"
	// waterfall, position, start, size, claimed, recipient, recipient type.
	tableTranches = "waterfall tranches"
	// address, period, beneficiary, beneficiary type.
	tableVestings = "vesting modules"
	// module, stream id, token, total, start time, claimed.
	tableStreams = "vesting streams"
	// address, owner, paused, beneficiary, output token, default offer
	// factor, oracle.
	tableSwappers = "swappers"
	// swapper, base, quote, offer factor.
	tableOverrides = "swapper pair overrides"
	// address, owner, paused, pass-through account and its type.
	tableWallets = "pass-through wallets"
	// contract, input token, amount: what a swapper or wallet swapped.
	tableSwapInputs = "swap inputs"
	// contract, input token, output token, amount.
	tableSwapOutputs = "swap outputs"
	// address, kind, owner, paused, default period, sequencer feed.
	tableOracles = "oracles"
	// oracle, base, quote, pool, fee, period, inverted.
	tableOraclePairs = "oracle pairs"
	// oracle, base, quote, aggregator, decimals, stale after, mul.
	tableOracleFeeds = "oracle feeds"
	// address, token, earned, withdrawn, balance in SplitMain, balance in
	// the warehouse, distributed.
	tableTotals = "totals"
	// address, contract, contract type, parent kind, role, index, share,
	// total: the roles an address holds now.
	tableRelations = "current relations"
	// address, kind of line, number of lines.
	tableEvents = "events"
	// address, type, created block, oracle kind: the catalog.
	tableFollowed = "followed contracts"
	// address, symbol, decimals: the catalog.
	tableTokens = "tokens"
)

type rowFunc func(table string, values []string)

func hexOf(value []byte) string { return "0x" + hex.EncodeToString(value) }

// decimal formats an amount field.
func decimal(amount []byte) string { return new(big.Int).SetBytes(amount).String() }

func signed(amount []byte, negative bool) string { return ledger.Signed(amount, negative).String() }

func uintText(value uint64) string { return strconv.FormatUint(value, 10) }

func boolText(value bool) string {
	if value {
		return "t"
	}

	return "f"
}

// optional formats a field that may be absent.
func optional[T any](value *T, format func(T) string) string {
	if value == nil {
		return null
	}

	return format(*value)
}

func optionalBytes(value []byte, format func([]byte) string) string {
	if value == nil {
		return null
	}

	return format(value)
}

// readStore turns every file of a chain into rows. With explain nil the
// rows are counted into state; otherwise explain is called for each row and
// nothing is counted.
func (v *verifier) readStore(ctx context.Context, state *chainState, explain rowFunc) error {
	chainID := state.info.ID

	var (
		mu    sync.Mutex
		heads = make([][]byte, 0, 1<<16)
	)

	err := stores.Addresses(ctx, v.st, chainID, "", func(address []byte) error {
		heads = append(heads, address)

		return nil
	})
	if err != nil {
		return err
	}

	sink := func(table string, values []string) {
		if explain != nil {
			explain(table, values)

			return
		}

		rows := state.rows[table]
		if rows == nil {
			rows = make(map[uint64]int32, 1024)
			state.rows[table] = rows
		}

		rows[v.hash(values)]++
		state.table(table).StoreRows++
	}

	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(v.cfg.Workers)

	for _, address := range heads {
		group.Go(func() error {
			account, err := ledger.Load(groupCtx, stores.Reader(v.st), chainID, address)
			if err != nil {
				return err
			}

			type row struct {
				table  string
				values []string
			}

			var rows []row

			err = addressRows(groupCtx, account, func(table string, values ...string) {
				rows = append(rows, row{table: table, values: values})
			})
			if err != nil {
				return err
			}

			mu.Lock()
			defer mu.Unlock()

			for _, item := range rows {
				sink(item.table, item.values)
			}

			return nil
		})
	}

	if err := group.Wait(); err != nil {
		return err
	}

	cursor, err := stores.ReadCursor(ctx, v.st, chainID)
	if err != nil {
		return err
	}

	contracts, err := stores.Contracts(ctx, v.st, chainID, cursor.Catalog.ContractChunks)
	if err != nil {
		return err
	}

	for _, contract := range contracts {
		sink(tableFollowed, []string{
			hexOf(contract.GetAddress()), contract.GetType().String(),
			uintText(contract.GetCreatedBlock()), contract.GetOracle().String(),
		})
	}

	tokens, err := stores.Tokens(ctx, v.st, chainID, cursor.Catalog.TokenChunks)
	if err != nil {
		return err
	}

	for _, token := range tokens {
		sink(tableTokens, []string{
			hexOf(token.GetAddress()),
			optional(token.Symbol, func(s string) string { return s }),
			optional(token.Decimals, func(d int32) string { return strconv.Itoa(int(d)) }),
		})
	}

	if explain == nil {
		state.result.Addresses = int64(len(heads))
		state.result.CursorBlock = cursor.Block
	}

	return nil
}

// addressRows turns the files of one address into rows.
func addressRows(ctx context.Context, account *ledger.Account, emit func(table string, values ...string)) error {
	self := hexOf(account.Address())
	token := func(position uint32) string { return hexOf(account.TokenAddress(position)) }

	if info := account.Info(); info != nil {
		if info.GetType() == splitspb.AccountType_ACCOUNT_TYPE_ORACLE {
			emit(tableOracleAccounts, self, uintText(info.GetCreatedBlock()))
		} else {
			emit(tableAccounts, self, info.GetType().String(), uintText(info.GetCreatedBlock()))
		}

		if info.GetParent() != splitspb.ParentKind_PARENT_KIND_UNSPECIFIED {
			emit(tableParents, self, info.GetParent().String())
		}
	}

	settingsRows(account, self, token, emit)

	members, err := account.Members(ctx)
	if err != nil {
		return err
	}

	for _, member := range members {
		emit(tableMembers, self, hexOf(member.GetAddress()), member.GetType().String(),
			uintText(uint64(member.GetIndex())), decimal(member.GetShare()), boolText(member.GetFormer()))

		for _, earned := range member.GetEarned() {
			emit(tableEarned, self, hexOf(member.GetAddress()), token(earned.GetToken()),
				signed(earned.GetAmount(), earned.GetNegative()))
		}
	}

	totals, err := account.Totals(ctx)
	if err != nil {
		return err
	}

	for _, total := range totals {
		emit(tableTotals, self, token(total.GetToken()),
			signed(total.GetEarned(), total.GetEarnedNegative()),
			signed(total.GetWithdrawn(), total.GetWithdrawnNegative()),
			signed(total.GetSplitMainBalance(), total.GetSplitMainBalanceNegative()),
			signed(total.GetWarehouseBalance(), total.GetWarehouseBalanceNegative()),
			decimal(total.GetDistributed()))
	}

	relations, err := account.Relations(ctx)
	if err != nil {
		return err
	}

	for _, relation := range relations {
		if relation.GetEnded() {
			continue
		}

		emit(tableRelations, self, hexOf(relation.GetContract()), relation.GetContractType().String(),
			relation.GetParent().String(), relation.GetRole().String(), uintText(uint64(relation.GetIndex())),
			decimal(relation.GetShare()), decimal(relation.GetShareTotal()))
	}

	lines, err := account.Lines(ctx)
	if err != nil {
		return err
	}

	kinds := make(map[splitspb.EventKind]uint64, 8)
	for _, line := range lines {
		kinds[line.GetKind()]++
	}

	for kind, count := range kinds {
		emit(tableEvents, self, kind.String(), uintText(count))
	}

	return nil
}

func swapRows(self string, totals []*splitspb.SwapTotal, token func(uint32) string, emit func(string, ...string)) {
	for _, total := range totals {
		emit(tableSwapInputs, self, token(total.GetInputToken()), decimal(total.GetInputAmount()))

		for _, output := range total.GetOutputs() {
			emit(tableSwapOutputs, self, token(total.GetInputToken()), token(output.GetToken()),
				decimal(output.GetAmount()))
		}
	}
}

// settingsRows turns the settings of a contract into rows.
func settingsRows(account *ledger.Account, self string, token func(uint32) string, emit func(string, ...string)) {
	switch settings := account.Contract().(type) {
	case *splitspb.Split:
		emit(tableSplits, self, hexOf(settings.GetController()), hexOf(settings.GetPendingController()),
			decimal(settings.GetDistributorFee()), boolText(settings.GetPaused()), settings.GetDirection().String(),
			hexOf(settings.GetCreator()), decimal(settings.GetTotalAllocation()), hexOf(settings.GetLiquidSplit()))
	case *splitspb.LiquidSplit:
		emit(tableLiquidSplits, self, decimal(settings.GetDistributorFee()), hexOf(settings.GetSplit()),
			boolText(settings.GetFactoryCreated()))
	case *splitspb.Waterfall:
		emit(tableWaterfalls, self, token(settings.GetToken()), decimal(settings.GetTotalClaimed()),
			hexOf(settings.GetNonWaterfallRecipient()))

		for position, tranche := range settings.GetTranches() {
			emit(tableTranches, self, strconv.Itoa(position), decimal(tranche.GetStart()),
				optionalBytes(tranche.Size, decimal), decimal(tranche.GetClaimed()),
				hexOf(tranche.GetRecipient()), tranche.GetRecipientType().String())
		}
	case *splitspb.Vesting:
		emit(tableVestings, self, decimal(settings.GetPeriod()), hexOf(settings.GetBeneficiary()),
			settings.GetBeneficiaryType().String())

		for _, stream := range settings.GetStreams() {
			emit(tableStreams, self, uintText(stream.GetId()), token(stream.GetToken()),
				decimal(stream.GetTotal()), uintText(stream.GetStartTime()), decimal(stream.GetClaimed()))
		}
	case *splitspb.Swapper:
		emit(tableSwappers, self, hexOf(settings.GetOwner()), boolText(settings.GetPaused()),
			hexOf(settings.GetBeneficiary()), token(settings.GetOutputToken()),
			decimal(settings.GetDefaultOfferFactor()), hexOf(settings.GetOracle()))

		for _, override := range settings.GetOverrides() {
			emit(tableOverrides, self, token(override.GetBase()), token(override.GetQuote()),
				decimal(override.GetOfferFactor()))
		}

		swapRows(self, settings.GetSwapTotals(), token, emit)
	case *splitspb.PassThroughWallet:
		emit(tableWallets, self, hexOf(settings.GetOwner()), boolText(settings.GetPaused()),
			hexOf(settings.GetPassThroughAccount()), settings.GetPassThroughAccountType().String())
		swapRows(self, settings.GetSwapTotals(), token, emit)
	case *splitspb.Oracle:
		emit(tableOracles, self, settings.GetKind().String(), optionalBytes(settings.Owner, hexOf),
			optional(settings.Paused, boolText), optionalBytes(settings.DefaultPeriod, decimal),
			optionalBytes(settings.SequencerFeed, hexOf))

		for _, pair := range settings.GetPairs() {
			base, quote := token(pair.GetBase()), token(pair.GetQuote())
			emit(tableOraclePairs, self, base, quote, hexOf(pair.GetPool()), uintText(uint64(pair.GetFee())),
				decimal(pair.GetPeriod()), boolText(pair.GetInverted()))

			for _, feed := range pair.GetFeeds() {
				emit(tableOracleFeeds, self, base, quote, hexOf(feed.GetAggregator()),
					decimal(feed.GetDecimals()), decimal(feed.GetStaleAfter()), boolText(feed.GetMul()))
			}
		}
	}
}
