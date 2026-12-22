package importer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/pk910/splits-explorer/indexer/catalog"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/dump/pgdump"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// Reasons for rows that are not imported. They appear in the report.
const (
	reasonClosed        = "closed block_range (row was removed)"
	reasonBadRange      = "column block_range has an unexpected format"
	reasonBadID         = "id does not have the expected form"
	reasonUnknownType   = "unknown type name"
	reasonUnknownParent = "unknown parent entity type"
	reasonNoParentRow   = "parent row is missing"
	reasonIDNotAccount  = "id differs from account"
	reasonNotStored     = "the store does not hold this table"
	reasonOtherContract = "balance in a contract that is neither SplitMain nor the warehouse"
	// reasonRecipientID is for the earnings and withdrawals of push-split
	// recipients that the subgraph files under the recipient entity's id,
	// "{split}-{recipient}-{idx}", instead of the recipient's address. They
	// belong to no address.
	reasonRecipientID = "account is a recipient id, not an address"

	anomalyNegativeAmount = "negative amount"
)

// span is the block range of a row: the block it was last written in and,
// for a row that was removed, the block of its removal.
type span struct {
	lower, upper uint64
	open         bool
}

// accountRow is a row of the accounts table.
type accountRow struct {
	kind    splitspb.AccountType
	created uint64
}

// share is a recipient of a split or a holder of a liquid split, as its row
// says it.
type share struct {
	account []byte
	index   uint32
	amount  []byte
	span    span
}

type splitState struct {
	settings *splitspb.Split
	lower    uint64
	// recipients holds the rows of current and of removed recipients.
	recipients []share
}

type liquidState struct {
	settings *splitspb.LiquidSplit
	holders  []share
}

type tranche struct {
	index     uint32
	start     []byte
	size      []byte
	claimed   []byte
	recipient []byte
	span      span
}

type waterfallState struct {
	token                 []byte
	totalClaimed          []byte
	nonWaterfallRecipient []byte
	tranches              []tranche
}

type stream struct {
	id      uint64
	token   []byte
	total   []byte
	start   uint64
	claimed []byte
}

type vestingState struct {
	beneficiary []byte
	period      []byte
	streams     []stream
}

type pairOverride struct {
	base, quote []byte
	factor      []byte
}

// swap is what was swapped from one token into another.
type swap struct {
	input, output []byte
	inputAmount   *big.Int
	outputAmount  []byte
}

type swapperState struct {
	settings    *splitspb.Swapper
	outputToken []byte
	lower       uint64
	overrides   []pairOverride
	swaps       []swap
}

// walletSwap is what a wallet swapped from one token.
type walletSwap struct {
	input   []byte
	amount  []byte
	outputs []swap
}

type walletState struct {
	settings *splitspb.PassThroughWallet
	lower    uint64
	swaps    []*walletSwap
}

type oraclePair struct {
	base, quote []byte
	pair        *splitspb.OraclePair
}

type oracleState struct {
	settings *splitspb.Oracle
	created  uint64
	pairs    []*oraclePair
}

// earning is one row of contract_account_earnings of a split.
type earning struct {
	account, token []byte
	amount         *big.Int
}

// total collects the sums of one address in one token.
type total struct {
	earned, withdrawn, splitMain, warehouse, distributed *big.Int
	block                                                uint64
}

func (t *total) add(sum **big.Int, amount *big.Int, block uint64) {
	if *sum == nil {
		*sum = new(big.Int)
	}

	(*sum).Add(*sum, amount)
	t.block = max(t.block, block)
}

// chainImport is the import of one chain.
type chainImport struct {
	imp    *importer
	info   chain.Info
	dir    string
	report *ChainReport

	// splitMain and warehouse are the two contracts balances are kept in.
	splitMain, warehouse []byte
	// balanceContracts counts the balance rows per contract when the chain
	// has no configuration that names the two.
	balanceContracts map[string]int64

	accounts map[string]*accountRow
	parents  map[string]splitspb.ParentKind

	splits       map[string]*splitState
	liquidSplits map[string]*liquidState
	waterfalls   map[string]*waterfallState
	// waterfallTokens holds the token of every waterfall the dump has a row
	// of, by the address as the dump writes it.
	waterfallTokens map[string][]byte
	vestings        map[string]*vestingState
	swappers        map[string]*swapperState
	wallets         map[string]*walletState
	walletSwaps     map[string]*walletSwap
	oracles         map[string]*oracleState
	oraclePairs     map[string]*oraclePair

	// earnings holds, per contract, the earnings rows that name it.
	earnings map[string][]earning
	// totals holds the sums per address and token.
	totals map[string]map[string]*total
	// otherBalances are balance rows of chains without configuration, kept
	// until the two contracts are known.
	otherBalances []balanceRow
	// relations holds the relations of every address.
	relations map[string][]*splitspb.Relation

	tokens tokenSource
	// feedSort collects the lines of contracts in the order of the chain's
	// feed; feedMu guards it.
	feedSort *sorter
	feedMu   sync.Mutex
	catalog  *catalog.Catalog
	// addresses are the addresses that get files.
	addresses map[string]struct{}
}

type balanceRow struct {
	contract, account, token []byte
	amount                   *big.Int
	block                    uint64
}

// tokenSource is what the dump's tokens table says about tokens.
type tokenSource map[string]*splitspb.Token

var _ ledger.TokenSource = tokenSource(nil)

// Token returns the symbol and decimals of a token, nil for one the dump
// does not list.
func (t tokenSource) Token(_ context.Context, address []byte) (*splitspb.Token, error) {
	return t[string(address)], nil
}

func newChainImport(imp *importer, info chain.Info, report *ChainReport) *chainImport {
	return &chainImport{
		imp:              imp,
		info:             info,
		dir:              filepath.Join(imp.cfg.WorkDir, info.Name),
		report:           report,
		balanceContracts: make(map[string]int64, 2),
		accounts:         make(map[string]*accountRow, 1<<16),
		parents:          make(map[string]splitspb.ParentKind, 1<<10),
		splits:           make(map[string]*splitState, 1<<12),
		liquidSplits:     make(map[string]*liquidState, 16),
		waterfalls:       make(map[string]*waterfallState, 16),
		waterfallTokens:  make(map[string][]byte, 16),
		vestings:         make(map[string]*vestingState, 64),
		swappers:         make(map[string]*swapperState, 64),
		wallets:          make(map[string]*walletState, 16),
		walletSwaps:      make(map[string]*walletSwap, 16),
		oracles:          make(map[string]*oracleState, 8),
		oraclePairs:      make(map[string]*oraclePair, 16),
		earnings:         make(map[string][]earning, 1<<12),
		totals:           make(map[string]map[string]*total, 1<<14),
		relations:        make(map[string][]*splitspb.Relation, 1<<14),
		tokens:           make(tokenSource, 1<<10),
		catalog:          catalog.New(info.ID),
		addresses:        make(map[string]struct{}, 1<<16),
	}
}

func (c *chainImport) typeOf(address []byte) splitspb.AccountType {
	if row := c.accounts[string(address)]; row != nil {
		return row.kind
	}

	return splitspb.AccountType_ACCOUNT_TYPE_UNSPECIFIED
}

func (c *chainImport) total(address, token []byte) *total {
	perToken := c.totals[string(address)]
	if perToken == nil {
		perToken = make(map[string]*total, 2)
		c.totals[string(address)] = perToken
	}

	sums := perToken[string(token)]
	if sums == nil {
		sums = &total{}
		perToken[string(token)] = sums
	}

	return sums
}

// eachRow calls fn for every row of one table file of the chain. For tables
// with a block_range column, at is the range of the row; fn returns a
// skipRow to leave a row out with a reason.
func (c *chainImport) eachRow(
	ctx context.Context,
	table string,
	fn func(f *fields, at span) error,
) error {
	file, err := os.Open(filepath.Join(c.dir, table+tableFileSuffix))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("importer: open table file: %w", err)
	}

	defer func() { _ = file.Close() }()

	reader := pgdump.NewReader(file)

	for count := 0; ; count++ {
		if count%8192 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}

		tbl, line, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("importer: table %s: %w", table, err)
		}

		row, err := pgdump.Decode(tbl, line)
		if err != nil {
			return fmt.Errorf("importer: table %s line %d: %w", table, reader.Line, err)
		}

		c.report.RowsRead[table]++

		var at span

		if _, ranged := tbl.Index(rangeColumn); ranged {
			at.lower, at.upper, at.open, err = parseRange(row.Text(rangeColumn))
			if err != nil {
				c.report.skip(table, reasonBadRange, 1)

				continue
			}
		}

		err = fn(&fields{row: row}, at)

		var skip skipRow

		switch {
		case err == nil:
		case errors.As(err, &skip):
			c.report.skip(table, string(skip), 1)
		default:
			return fmt.Errorf("importer: table %s line %d: %w", table, reader.Line, err)
		}
	}
}

// current wraps a row handler for tables of which only the rows that still
// stand are imported.
func current(fn func(f *fields, lower uint64) error) func(*fields, span) error {
	return func(f *fields, at span) error {
		if !at.open {
			return skipRow(reasonClosed)
		}

		return fn(f, at.lower)
	}
}

// removedToo takes the rows of a table whether they still stand or were
// removed: what a swapper or wallet swapped stays what it swapped when the
// accounting drops the row. The dump holds one version of every row.
func removedToo(fn func(f *fields, lower uint64) error) func(*fields, span) error {
	return func(f *fields, at span) error {
		return fn(f, at.lower)
	}
}

// contractRow reads the columns all contract tables share: the address,
// which must be the row's id, and the parent kind.
func (c *chainImport) contractRow(f *fields) ([]byte, error) {
	address := f.address("id")
	if f.text("account") != f.text("id") {
		return nil, skipRow(reasonIDNotAccount)
	}

	if name := f.optText("parent_entity_type"); name != nil {
		parent, ok := parentKinds[*name]
		if !ok {
			return nil, skipRow(reasonUnknownParent)
		}

		if f.bad == "" {
			c.parents[string(address)] = parent
		}
	}

	return address, nil
}

// expectID checks that a row's id is the given parts joined by "-".
func expectID(f *fields, parts ...string) error {
	if f.text("id") != strings.Join(parts, "-") {
		return skipRow(reasonBadID)
	}

	return nil
}

// loadState reads every state table of the chain into memory.
func (c *chainImport) loadState(ctx context.Context) error {
	steps := []func(context.Context) error{
		c.loadAccounts, c.loadBasicContracts, c.loadSplits, c.loadWaterfalls, c.loadVestings,
		c.loadLiquidSplits, c.loadSwappers, c.loadWallets, c.loadOracles, c.loadAmounts,
		c.loadTokens,
	}

	for _, step := range steps {
		if err := step(ctx); err != nil {
			return err
		}
	}

	for _, table := range []string{"contract_account_deposits", "warehouse_withdraw_configs"} {
		err := c.eachRow(ctx, table, func(*fields, span) error { return skipRow(reasonNotStored) })
		if err != nil {
			return err
		}
	}

	if err := c.settleBalances(); err != nil {
		return err
	}

	c.finishState()
	c.deriveRelations()
	c.fillCatalog()

	return nil
}

func (c *chainImport) loadAccounts(ctx context.Context) error {
	return c.eachRow(ctx, "accounts", current(func(f *fields, _ uint64) error {
		address := f.address("id")
		kind, known := accountTypes[f.text("type")]
		row := &accountRow{kind: kind, created: f.uint("created_block")}

		if err := f.err(); err != nil {
			return err
		}

		if !known {
			return skipRow(reasonUnknownType)
		}

		c.accounts[string(address)] = row
		c.addresses[string(address)] = struct{}{}
		c.report.Accounts++

		if kind != splitspb.AccountType_ACCOUNT_TYPE_USER {
			c.report.Contracts++
		}

		return nil
	}))
}

func (c *chainImport) loadBasicContracts(ctx context.Context) error {
	return c.eachRow(ctx, "basic_contracts", current(func(f *fields, _ uint64) error {
		if _, err := c.contractRow(f); err != nil {
			return err
		}

		return f.err()
	}))
}

func (c *chainImport) loadSplits(ctx context.Context) error {
	err := c.eachRow(ctx, "splits", current(func(f *fields, lower uint64) error {
		address, err := c.contractRow(f)
		if err != nil {
			return err
		}

		direction, known := directions[f.text("distribute_direction")]
		split := &splitspb.Split{
			Controller:        f.address("controller"),
			PendingController: f.address("new_potential_controller"),
			DistributorFee:    f.amount("distributor_fee"),
			Paused:            f.bool("distributions_paused"),
			Direction:         direction,
			Creator:           f.address("creator"),
		}

		if err := f.err(); err != nil {
			return err
		}

		if !known {
			return skipRow(reasonUnknownType)
		}

		c.splits[string(address)] = &splitState{settings: split, lower: lower}

		return nil
	}))
	if err != nil {
		return err
	}

	return c.eachRow(ctx, "split_recipients", func(f *fields, at span) error {
		splitAddress := f.address("split")
		recipient := share{
			account: f.address("account"), index: f.uint32("idx"), amount: f.amount("ownership"), span: at,
		}

		if err := f.err(); err != nil {
			return err
		}

		if err := expectID(f, f.text("split"), f.text("account"), f.text("idx")); err != nil {
			return err
		}

		split := c.splits[string(splitAddress)]
		if split == nil {
			return skipRow(reasonNoParentRow)
		}

		split.recipients = append(split.recipients, recipient)

		return nil
	})
}

func (c *chainImport) loadWaterfalls(ctx context.Context) error {
	err := c.eachRow(ctx, "waterfall_modules", func(f *fields, at span) error {
		// The dump has waterfalls whose row was removed while their account
		// and their events stand. Such a waterfall has no settings; the
		// token it pays out, which never changes, is still what its payout
		// lines show.
		if !at.open {
			if token := f.address("token"); f.bad == "" {
				c.waterfallTokens[f.text("id")] = token
			}

			return skipRow(reasonClosed)
		}

		address, err := c.contractRow(f)
		if err != nil {
			return err
		}

		waterfall := &waterfallState{
			token:                 f.address("token"),
			totalClaimed:          f.amount("total_claimed_amount"),
			nonWaterfallRecipient: f.address("non_waterfall_recipient"),
		}

		if err := f.err(); err != nil {
			return err
		}

		c.waterfalls[string(address)] = waterfall
		c.waterfallTokens[f.text("id")] = waterfall.token

		return nil
	})
	if err != nil {
		return err
	}

	return c.eachRow(ctx, "waterfall_tranches", func(f *fields, at span) error {
		address := f.address("account")
		row := tranche{
			start: f.amount("start_amount"), size: f.optAmount("size"),
			claimed: f.amount("claimed_amount"), recipient: f.address("recipient"), span: at,
		}

		if err := f.err(); err != nil {
			return err
		}

		// The id is "{waterfall}-{position}".
		position, ok := strings.CutPrefix(f.text("id"), f.text("account")+"-")
		if !ok {
			return skipRow(reasonBadID)
		}

		index, err := parseUint(position)
		if err != nil || index > 1<<32-1 {
			return skipRow(reasonBadID)
		}

		row.index = uint32(index)

		waterfall := c.waterfalls[string(address)]
		if waterfall == nil {
			return skipRow(reasonNoParentRow)
		}

		waterfall.tranches = append(waterfall.tranches, row)

		return nil
	})
}

func (c *chainImport) loadVestings(ctx context.Context) error {
	err := c.eachRow(ctx, "vesting_modules", current(func(f *fields, _ uint64) error {
		address, err := c.contractRow(f)
		if err != nil {
			return err
		}

		vesting := &vestingState{period: f.amount("vesting_period"), beneficiary: f.address("beneficiary")}

		if err := f.err(); err != nil {
			return err
		}

		c.vestings[string(address)] = vesting

		return nil
	}))
	if err != nil {
		return err
	}

	return c.eachRow(ctx, "vesting_streams", current(func(f *fields, _ uint64) error {
		address := f.address("account")
		row := stream{
			id: f.uint("stream_id"), token: f.address("token"), total: f.amount("total_amount"),
			start: f.uint("start_time"), claimed: f.amount("claimed_amount"),
		}

		if err := f.err(); err != nil {
			return err
		}

		if err := expectID(f, f.text("account"), f.text("stream_id")); err != nil {
			return err
		}

		vesting := c.vestings[string(address)]
		if vesting == nil {
			return skipRow(reasonNoParentRow)
		}

		vesting.streams = append(vesting.streams, row)

		return nil
	}))
}

func (c *chainImport) loadLiquidSplits(ctx context.Context) error {
	err := c.eachRow(ctx, "liquid_splits", current(func(f *fields, _ uint64) error {
		address, err := c.contractRow(f)
		if err != nil {
			return err
		}

		liquid := &splitspb.LiquidSplit{
			DistributorFee: f.amount("distributor_fee"),
			Split:          f.address("split"),
			FactoryCreated: f.bool("is_factory_generated"),
		}

		if err := f.err(); err != nil {
			return err
		}

		c.liquidSplits[string(address)] = &liquidState{settings: liquid}

		return nil
	}))
	if err != nil {
		return err
	}

	return c.eachRow(ctx, "holders", func(f *fields, at span) error {
		address := f.address("liquid_split")
		holder := share{account: f.address("account"), amount: f.amount("ownership"), span: at}

		if err := f.err(); err != nil {
			return err
		}

		if err := expectID(f, f.text("liquid_split"), f.text("account")); err != nil {
			return err
		}

		liquid := c.liquidSplits[string(address)]
		if liquid == nil {
			return skipRow(reasonNoParentRow)
		}

		liquid.holders = append(liquid.holders, holder)

		return nil
	})
}

func (c *chainImport) loadSwappers(ctx context.Context) error {
	err := c.eachRow(ctx, "swappers", current(func(f *fields, lower uint64) error {
		address, err := c.contractRow(f)
		if err != nil {
			return err
		}

		swapper := &swapperState{
			settings: &splitspb.Swapper{
				Owner:              f.address("owner"),
				Beneficiary:        f.address("beneficiary"),
				Oracle:             f.address("oracle"),
				DefaultOfferFactor: f.amount("default_scaled_offer_factor"),
				Paused:             f.bool("paused"),
			},
			outputToken: f.address("token_to_beneficiary"),
			lower:       lower,
		}

		if err := f.err(); err != nil {
			return err
		}

		c.swappers[string(address)] = swapper

		return nil
	}))
	if err != nil {
		return err
	}

	err = c.eachRow(ctx, "swapper_pair_overrides", current(func(f *fields, _ uint64) error {
		address := f.address("swapper")
		override := pairOverride{
			base: f.address("base"), quote: f.address("quote"), factor: f.amount("scaled_offer_factor"),
		}

		if err := f.err(); err != nil {
			return err
		}

		if err := expectID(f, f.text("swapper"), f.text("base"), f.text("quote")); err != nil {
			return err
		}

		swapper := c.swappers[string(address)]
		if swapper == nil {
			return skipRow(reasonNoParentRow)
		}

		swapper.overrides = append(swapper.overrides, override)

		return nil
	}))
	if err != nil {
		return err
	}

	return c.eachRow(ctx, "swap_balances", removedToo(func(f *fields, _ uint64) error {
		address := f.address("swapper")
		row := swap{
			input: f.address("input_token"), inputAmount: new(big.Int).SetBytes(f.amount("input_amount")),
			output: f.address("output_token"), outputAmount: f.amount("output_amount"),
		}

		if err := f.err(); err != nil {
			return err
		}

		err := expectID(f, f.text("swapper"), f.text("input_token"), f.text("output_token"))
		if err != nil {
			return err
		}

		swapper := c.swappers[string(address)]
		if swapper == nil {
			return skipRow(reasonNoParentRow)
		}

		swapper.swaps = append(swapper.swaps, row)

		return nil
	}))
}

func (c *chainImport) loadWallets(ctx context.Context) error {
	err := c.eachRow(ctx, "pass_through_wallets", current(func(f *fields, lower uint64) error {
		address, err := c.contractRow(f)
		if err != nil {
			return err
		}

		wallet := &walletState{
			settings: &splitspb.PassThroughWallet{
				Owner:              f.address("owner"),
				PassThroughAccount: f.address("pass_through_account"),
				Paused:             f.bool("paused"),
			},
			lower: lower,
		}

		if err := f.err(); err != nil {
			return err
		}

		c.wallets[string(address)] = wallet

		return nil
	}))
	if err != nil {
		return err
	}

	err = c.eachRow(ctx, "pass_through_wallet_swap_balances", removedToo(func(f *fields, _ uint64) error {
		address := f.address("pass_through_wallet")
		row := &walletSwap{input: f.address("input_token"), amount: f.amount("input_amount")}

		if err := f.err(); err != nil {
			return err
		}

		if err := expectID(f, f.text("pass_through_wallet"), f.text("input_token")); err != nil {
			return err
		}

		wallet := c.wallets[string(address)]
		if wallet == nil {
			return skipRow(reasonNoParentRow)
		}

		wallet.swaps = append(wallet.swaps, row)
		c.walletSwaps[f.text("id")] = row

		return nil
	}))
	if err != nil {
		return err
	}

	return c.eachRow(ctx, "pass_through_wallet_swap_balance_outputs", removedToo(func(f *fields, _ uint64) error {
		parentID := f.text("pass_through_wallet_swap_balance")
		output := swap{output: f.address("token"), outputAmount: f.amount("amount")}

		if err := f.err(); err != nil {
			return err
		}

		if err := expectID(f, parentID, f.text("token")); err != nil {
			return err
		}

		row := c.walletSwaps[parentID]
		if row == nil {
			return skipRow(reasonNoParentRow)
		}

		row.outputs = append(row.outputs, output)

		return nil
	}))
}

// oracleRow reads the columns the oracle tables share. An address that has
// a row in one of the factory tables and one among the unknown oracles is
// the factory's.
func (c *chainImport) oracleRow(f *fields, table string, owned bool) (*oracleState, error) {
	address := f.address("id")

	kind, known := oracleKinds[f.text("type")]
	if !known || oracleTables[table] != kind {
		return nil, skipRow(reasonUnknownType)
	}

	oracle := &oracleState{settings: &splitspb.Oracle{Kind: kind}}

	if created := f.optUint("created_block"); created != nil {
		oracle.created = *created
	}

	if owned {
		oracle.settings.Owner = f.optAddress("owner")
		oracle.settings.Paused = f.optBool("paused")
	}

	if f.bad != "" {
		return oracle, nil
	}

	if existing := c.oracles[string(address)]; existing != nil &&
		kind == splitspb.OracleKind_ORACLE_KIND_UNKNOWN {
		return nil, skipRow("address is also an oracle of a factory")
	}

	c.oracles[string(address)] = oracle
	c.addresses[string(address)] = struct{}{}

	return oracle, nil
}

var oracleTables = map[string]splitspb.OracleKind{
	"uniswap_v3twap_oracles": splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP,
	"chainlink_oracles":      splitspb.OracleKind_ORACLE_KIND_CHAINLINK,
	"unknown_oracles":        splitspb.OracleKind_ORACLE_KIND_UNKNOWN,
}

func (c *chainImport) loadOracles(ctx context.Context) error {
	const uniswap, chainlink = "uniswap_v3twap_oracles", "chainlink_oracles"

	err := c.eachRow(ctx, uniswap, current(func(f *fields, _ uint64) error {
		period := f.optAmount("default_period")

		oracle, err := c.oracleRow(f, uniswap, true)
		if err != nil {
			return err
		}

		oracle.settings.DefaultPeriod = period

		return f.err()
	}))
	if err != nil {
		return err
	}

	err = c.eachRow(ctx, "uniswap_v3twap_pair_details", current(func(f *fields, _ uint64) error {
		address := f.address("oracle")
		pair := &oraclePair{
			base: f.address("base"), quote: f.address("quote"),
			pair: &splitspb.OraclePair{Pool: f.bytea("pool"), Fee: f.uint32("fee"), Period: f.amount("period")},
		}

		if err := f.err(); err != nil {
			return err
		}

		if err := expectID(f, f.text("oracle"), f.text("base"), f.text("quote")); err != nil {
			return err
		}

		oracle := c.oracles[string(address)]
		if oracle == nil {
			return skipRow(reasonNoParentRow)
		}

		oracle.pairs = append(oracle.pairs, pair)

		return nil
	}))
	if err != nil {
		return err
	}

	err = c.eachRow(ctx, chainlink, current(func(f *fields, _ uint64) error {
		feed := f.optBytea("sequencer_feed")

		oracle, err := c.oracleRow(f, chainlink, true)
		if err != nil {
			return err
		}

		oracle.settings.SequencerFeed = feed

		return f.err()
	}))
	if err != nil {
		return err
	}

	err = c.eachRow(ctx, "chainlink_pair_details", current(func(f *fields, _ uint64) error {
		address := f.address("oracle")
		pair := &oraclePair{
			base: f.address("base"), quote: f.address("quote"),
			pair: &splitspb.OraclePair{Inverted: f.bool("inverted")},
		}

		if err := f.err(); err != nil {
			return err
		}

		if err := expectID(f, f.text("oracle"), f.text("base"), f.text("quote")); err != nil {
			return err
		}

		oracle := c.oracles[string(address)]
		if oracle == nil {
			return skipRow(reasonNoParentRow)
		}

		oracle.pairs = append(oracle.pairs, pair)
		c.oraclePairs[f.text("id")] = pair

		return nil
	}))
	if err != nil {
		return err
	}

	err = c.eachRow(ctx, "chainlink_feeds", current(func(f *fields, _ uint64) error {
		parentID := f.text("chainlink_pair_detail")
		feed := &splitspb.ChainlinkFeed{
			Aggregator: f.bytea("aggregator_v3"),
			Decimals:   f.amount("decimals"),
			StaleAfter: f.amount("stale_after"),
			Mul:        f.bool("mul"),
		}

		if err := f.err(); err != nil {
			return err
		}

		if err := expectID(f, parentID, hexAddress(feed.GetAggregator())); err != nil {
			return err
		}

		pair := c.oraclePairs[parentID]
		if pair == nil {
			return skipRow(reasonNoParentRow)
		}

		pair.pair.Feeds = append(pair.pair.Feeds, feed)

		return nil
	}))
	if err != nil {
		return err
	}

	return c.eachRow(ctx, "unknown_oracles", current(func(f *fields, _ uint64) error {
		if _, err := c.oracleRow(f, "unknown_oracles", false); err != nil {
			return err
		}

		return f.err()
	}))
}

// isRecipientID reports whether text has the form "{split}-{recipient}-{idx}".
func isRecipientID(text string) bool {
	parts := strings.Split(text, "-")
	if len(parts) != 3 {
		return false
	}

	if _, err := parseAddress(parts[0]); err != nil {
		return false
	}

	if _, err := parseAddress(parts[1]); err != nil {
		return false
	}

	_, err := parseUint(parts[2])

	return err == nil
}

// amountRow reads a row of one of the contract_account tables.
func (c *chainImport) amountRow(f *fields, table, prefix string) (contract, account, token []byte, amount *big.Int, err error) {
	contract, token = f.address("contract"), f.address("token")
	digits, negative := f.signedAmount("amount")

	if isRecipientID(f.text("account")) {
		return nil, nil, nil, nil, skipRow(reasonRecipientID)
	}

	account = f.address("account")

	if err := f.err(); err != nil {
		return nil, nil, nil, nil, err
	}

	if err := expectID(f, prefix, f.text("contract"), f.text("token"), f.text("account")); err != nil {
		return nil, nil, nil, nil, err
	}

	if negative {
		c.report.anomaly(anomalyNegativeAmount + " (" + table + ")")
	}

	return contract, account, token, ledger.Signed(digits, negative), nil
}

func (c *chainImport) loadAmounts(ctx context.Context) error {
	const balances, earnings, withdrawals = "contract_account_balances", "contract_account_earnings",
		"contract_account_withdrawals"

	err := c.eachRow(ctx, earnings, current(func(f *fields, lower uint64) error {
		contract, account, token, amount, err := c.amountRow(f, earnings, "e")
		if err != nil {
			return err
		}

		sums := c.total(account, token)
		sums.add(&sums.earned, amount, lower)

		// Members carry what they earned from a split; what an address
		// earned from any other contract is in its totals alone.
		if isSplit(c.typeOf(contract)) {
			c.earnings[string(contract)] = append(c.earnings[string(contract)],
				earning{account: account, token: token, amount: amount})
		}

		return nil
	}))
	if err != nil {
		return err
	}

	err = c.eachRow(ctx, withdrawals, current(func(f *fields, lower uint64) error {
		_, account, token, amount, err := c.amountRow(f, withdrawals, "w")
		if err != nil {
			return err
		}

		sums := c.total(account, token)
		sums.add(&sums.withdrawn, amount, lower)

		return nil
	}))
	if err != nil {
		return err
	}

	err = c.eachRow(ctx, balances, current(func(f *fields, lower uint64) error {
		contract, account, token, amount, err := c.amountRow(f, balances, "b")
		if err != nil {
			return err
		}

		row := balanceRow{contract: contract, account: account, token: token, amount: amount, block: lower}

		if c.splitMain == nil && c.warehouse == nil {
			c.balanceContracts[string(contract)]++
			c.otherBalances = append(c.otherBalances, row)

			return nil
		}

		return c.addBalance(&row)
	}))
	if err != nil {
		return err
	}

	return c.eachRow(ctx, "token_distributions", current(func(f *fields, lower uint64) error {
		account, token, amount := f.address("account"), f.address("token"), f.amount("amount")

		if err := f.err(); err != nil {
			return err
		}

		if err := expectID(f, "d", f.text("account"), f.text("token")); err != nil {
			return err
		}

		sums := c.total(account, token)
		sums.add(&sums.distributed, new(big.Int).SetBytes(amount), lower)

		return nil
	}))
}

func (c *chainImport) addBalance(row *balanceRow) error {
	sums := c.total(row.account, row.token)

	switch {
	case bytes.Equal(row.contract, c.splitMain):
		sums.add(&sums.splitMain, row.amount, row.block)
	case bytes.Equal(row.contract, c.warehouse):
		sums.add(&sums.warehouse, row.amount, row.block)
	default:
		// The row made an entry above; without a sum it is dropped again.
		c.dropEmptyTotal(row.account, row.token)

		return skipRow(reasonOtherContract)
	}

	return nil
}

func (c *chainImport) dropEmptyTotal(account, token []byte) {
	sums := c.totals[string(account)][string(token)]
	if sums != nil && sums.earned == nil && sums.withdrawn == nil && sums.splitMain == nil &&
		sums.warehouse == nil && sums.distributed == nil {
		delete(c.totals[string(account)], string(token))

		if len(c.totals[string(account)]) == 0 {
			delete(c.totals, string(account))
		}
	}
}

// settleBalances places the balance rows of a chain that has no
// configuration. The warehouse has the same address on every chain; the one
// other contract the rows name is the chain's SplitMain.
func (c *chainImport) settleBalances() error {
	if c.splitMain != nil || c.warehouse != nil {
		return nil
	}

	c.warehouse = c.imp.warehouse

	others := make([]string, 0, 2)

	for contract := range c.balanceContracts {
		if contract != string(c.warehouse) {
			others = append(others, contract)
		}
	}

	if len(others) == 1 {
		c.splitMain = []byte(others[0])
	}

	for i := range c.otherBalances {
		if err := c.addBalance(&c.otherBalances[i]); err != nil {
			var skip skipRow
			if !errors.As(err, &skip) {
				return err
			}

			c.report.skip("contract_account_balances", string(skip), 1)
		}
	}

	c.otherBalances = nil

	return nil
}

func (c *chainImport) loadTokens(ctx context.Context) error {
	return c.eachRow(ctx, "tokens", func(f *fields, _ span) error {
		token := &splitspb.Token{Address: f.address("id"), Symbol: f.optText("symbol")}

		if raw := f.optText("decimals"); raw != nil {
			value, err := strconv.ParseInt(*raw, 10, 32)
			if err != nil || strconv.FormatInt(value, 10) != *raw {
				f.fail("decimals")
			}

			decimals := int32(value)
			token.Decimals = &decimals
		}

		if err := f.err(); err != nil {
			return err
		}

		c.tokens[string(token.GetAddress())] = token
		c.report.Tokens++

		return nil
	})
}

func pairLess(baseA, quoteA, baseB, quoteB []byte) bool {
	if c := bytes.Compare(baseA, baseB); c != 0 {
		return c < 0
	}

	return bytes.Compare(quoteA, quoteB) < 0
}

// finishState orders the lists the dump gives in no particular order, and
// notes every address that gets files.
func (c *chainImport) finishState() {
	for _, split := range c.splits {
		sort.SliceStable(split.recipients, func(i, j int) bool {
			a, b := &split.recipients[i], &split.recipients[j]
			if a.index != b.index {
				return a.index < b.index
			}

			return bytes.Compare(a.account, b.account) < 0
		})
	}

	for address, liquid := range c.liquidSplits {
		sort.SliceStable(liquid.holders, func(i, j int) bool {
			return bytes.Compare(liquid.holders[i].account, liquid.holders[j].account) < 0
		})

		// The split a liquid split pays out through names it in turn.
		if split := c.splits[string(liquid.settings.GetSplit())]; split != nil {
			split.settings.LiquidSplit = []byte(address)
		}
	}

	for _, waterfall := range c.waterfalls {
		sort.SliceStable(waterfall.tranches, func(i, j int) bool {
			return waterfall.tranches[i].index < waterfall.tranches[j].index
		})
	}

	for _, vesting := range c.vestings {
		sort.SliceStable(vesting.streams, func(i, j int) bool {
			return vesting.streams[i].id < vesting.streams[j].id
		})
	}

	for _, swapper := range c.swappers {
		sort.SliceStable(swapper.overrides, func(i, j int) bool {
			a, b := &swapper.overrides[i], &swapper.overrides[j]

			return pairLess(a.base, a.quote, b.base, b.quote)
		})
		sort.SliceStable(swapper.swaps, func(i, j int) bool {
			a, b := &swapper.swaps[i], &swapper.swaps[j]

			return pairLess(a.input, a.output, b.input, b.output)
		})
	}

	for _, wallet := range c.wallets {
		sort.SliceStable(wallet.swaps, func(i, j int) bool {
			return bytes.Compare(wallet.swaps[i].input, wallet.swaps[j].input) < 0
		})

		for _, row := range wallet.swaps {
			sort.SliceStable(row.outputs, func(i, j int) bool {
				return bytes.Compare(row.outputs[i].output, row.outputs[j].output) < 0
			})
		}
	}

	for _, oracle := range c.oracles {
		// The feeds of a pair are ordered by aggregator: the dump's own
		// order is arbitrary.
		for _, pair := range oracle.pairs {
			feeds := pair.pair.GetFeeds()

			sort.SliceStable(feeds, func(i, j int) bool {
				return bytes.Compare(feeds[i].GetAggregator(), feeds[j].GetAggregator()) < 0
			})
		}

		sort.SliceStable(oracle.pairs, func(i, j int) bool {
			a, b := oracle.pairs[i], oracle.pairs[j]

			return pairLess(a.base, a.quote, b.base, b.quote)
		})
	}

	for address := range c.totals {
		c.addresses[address] = struct{}{}
	}

	for contract, rows := range c.earnings {
		c.addresses[contract] = struct{}{}

		// A fixed order, so that two runs build the members the same way.
		sort.SliceStable(rows, func(i, j int) bool {
			return pairLess(rows[i].account, rows[i].token, rows[j].account, rows[j].token)
		})
	}
}

// fillCatalog lists what the indexer follows on the chain: every contract
// account and every oracle a factory made, in the order they were created,
// and the tokens the dump knows.
func (c *chainImport) fillCatalog() {
	contracts := make([]*splitspb.Contract, 0, c.report.Contracts+int64(len(c.oracles)))

	for address, row := range c.accounts {
		if isContract(row.kind) {
			contracts = append(contracts, &splitspb.Contract{
				Address: []byte(address), Type: row.kind, CreatedBlock: row.created,
			})
		}
	}

	for address, oracle := range c.oracles {
		// An oracle a swapper only names is not followed. An address that
		// is an account of the protocol is listed as that.
		if oracle.settings.GetKind() == splitspb.OracleKind_ORACLE_KIND_UNKNOWN ||
			isContract(c.typeOf([]byte(address))) {
			continue
		}

		contracts = append(contracts, &splitspb.Contract{
			Address: []byte(address), Type: splitspb.AccountType_ACCOUNT_TYPE_ORACLE,
			CreatedBlock: oracle.created, Oracle: oracle.settings.GetKind(),
		})
	}

	sort.Slice(contracts, func(i, j int) bool {
		if contracts[i].GetCreatedBlock() != contracts[j].GetCreatedBlock() {
			return contracts[i].GetCreatedBlock() < contracts[j].GetCreatedBlock()
		}

		return bytes.Compare(contracts[i].GetAddress(), contracts[j].GetAddress()) < 0
	})

	for _, contract := range contracts {
		c.catalog.AddContract(contract)
	}

	tokens := make([]*splitspb.Token, 0, len(c.tokens))
	for _, token := range c.tokens {
		tokens = append(tokens, token)
	}

	sort.Slice(tokens, func(i, j int) bool {
		return bytes.Compare(tokens[i].GetAddress(), tokens[j].GetAddress()) < 0
	})

	for _, token := range tokens {
		c.catalog.SetToken(token)
	}
}
