package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/dump/pgdump"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// Reasons for rows that are not imported. They appear in the report.
const (
	reasonClosed        = "closed block_range (row was replaced or removed)"
	reasonBadRange      = "column block_range has an unexpected format"
	reasonBadID         = "id does not have the expected form"
	reasonUnknownType   = "unknown type name"
	reasonUnknownParent = "unknown parent entity type"
	reasonNoParentRow   = "parent row is missing"
	reasonIDNotAccount  = "id differs from account"
)

// builder collects what the state tables say about one address.
type builder struct {
	records []*spxpb.StateRecord
	rels    []*spxpb.Relation
}

// chainImport is the second pass for one chain.
type chainImport struct {
	imp    *importer
	info   chain.Info
	dir    string
	report *ChainReport

	accounts map[string]*builder
	reg      *registry.Registry
	feed     *feedSeed

	splits         map[string]*spxpb.Split
	waterfalls     map[string]*spxpb.Waterfall
	vestings       map[string]*spxpb.Vesting
	liquidSplits   map[string]*spxpb.LiquidSplit
	swappers       map[string]*spxpb.Swapper
	wallets        map[string]*spxpb.PassThroughWallet
	walletBalances map[string]*spxpb.PassThroughSwapBalance
	uniOracles     map[string]*spxpb.UniV3Oracle
	clOracles      map[string]*spxpb.ChainlinkOracle
	clPairs        map[string]*spxpb.ChainlinkPairDetail
}

func (c *chainImport) builder(address []byte) *builder {
	b := c.accounts[string(address)]
	if b == nil {
		b = &builder{}
		c.accounts[string(address)] = b
	}

	return b
}

func (c *chainImport) relation(target []byte, rel *spxpb.Relation) {
	b := c.builder(target)
	b.rels = append(b.rels, rel)
}

// eachRow calls fn for every row of one table file of the chain. For tables
// with a block_range column, rows whose range is closed are skipped and lower
// is the block the row became valid in. fn returns a skipRow to leave a row
// out with a reason.
func (c *chainImport) eachRow(
	ctx context.Context,
	table string,
	fn func(f *fields, lower uint64) error,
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

		var lower uint64

		if _, ranged := tbl.Index(rangeColumn); ranged {
			var open bool

			lower, _, open, err = parseRange(row.Text(rangeColumn))
			if err != nil {
				c.report.skip(table, reasonBadRange, 1)

				continue
			}

			if !open {
				c.report.skip(table, reasonClosed, 1)

				continue
			}
		}

		err = fn(&fields{row: row}, lower)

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

func parentType(f *fields) (spxpb.ParentEntityType, error) {
	name := f.optText("parent_entity_type")
	if name == nil {
		return spxpb.ParentEntityType_PARENT_ENTITY_TYPE_UNSPECIFIED, nil
	}

	parent := spxpb.ParentEntityTypeFromName(*name)
	if parent == spxpb.ParentEntityType_PARENT_ENTITY_TYPE_UNSPECIFIED {
		return parent, skipRow(reasonUnknownParent)
	}

	return parent, nil
}

// contractRow reads the columns all contract tables share and checks that
// the row's id is the account it belongs to.
func contractRow(f *fields) (address []byte, parent spxpb.ParentEntityType, err error) {
	address = f.address("id")
	if f.text("account") != f.text("id") {
		return nil, 0, skipRow(reasonIDNotAccount)
	}

	parent, err = parentType(f)

	return address, parent, err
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
		c.loadWithdrawConfigs, c.loadTokens,
	}

	for _, step := range steps {
		if err := step(ctx); err != nil {
			return err
		}
	}

	c.finishState()

	return nil
}

func (c *chainImport) loadAccounts(ctx context.Context) error {
	return c.eachRow(ctx, "accounts", func(f *fields, _ uint64) error {
		address := f.address("id")
		typ := spxpb.AccountTypeFromName(f.text("type"))
		record := &spxpb.Account{
			Type:           typ,
			CreatedBlock:   f.uint("created_block"),
			LatestBlock:    f.uint("latest_block"),
			LatestActivity: f.uint("latest_activity"),
		}

		if err := f.err(); err != nil {
			return err
		}

		if typ == spxpb.AccountType_ACCOUNT_TYPE_UNSPECIFIED {
			return skipRow(reasonUnknownType)
		}

		b := c.builder(address)
		b.records = append(b.records, &spxpb.StateRecord{
			Record: &spxpb.StateRecord_Account{Account: record},
		})
		c.report.Accounts++

		if typ == spxpb.AccountType_ACCOUNT_TYPE_USER {
			return nil
		}

		c.report.Contracts++

		return c.reg.AddContract(&spxpb.Contract{
			Address: address, Type: typ, CreatedBlock: record.GetCreatedBlock(),
		})
	})
}

func (c *chainImport) loadBasicContracts(ctx context.Context) error {
	return c.eachRow(ctx, "basic_contracts", func(f *fields, _ uint64) error {
		address, parent, err := contractRow(f)
		if err != nil {
			return err
		}

		if err := f.err(); err != nil {
			return err
		}

		b := c.builder(address)
		b.records = append(b.records, &spxpb.StateRecord{
			Record: &spxpb.StateRecord_BasicContract{
				BasicContract: &spxpb.BasicContract{Parent: parent},
			},
		})

		return nil
	})
}

func (c *chainImport) loadSplits(ctx context.Context) error {
	err := c.eachRow(ctx, "splits", func(f *fields, lower uint64) error {
		address, parent, err := contractRow(f)
		if err != nil {
			return err
		}

		split := &spxpb.Split{
			Parent:            parent,
			Controller:        f.address("controller"),
			PendingController: f.address("new_potential_controller"),
			DistributorFee:    f.amount("distributor_fee"),
			Paused:            f.bool("distributions_paused"),
			Direction:         spxpb.DistributeDirectionFromName(f.text("distribute_direction")),
			Creator:           f.address("creator"),
		}

		if salt := f.optText("salt"); salt != nil {
			decoded, hashErr := parseHash(*salt)
			if hashErr != nil {
				f.fail("salt")
			}

			split.Salt = decoded
		}

		if err := f.err(); err != nil {
			return err
		}

		if split.GetDirection() == spxpb.DistributeDirection_DISTRIBUTE_DIRECTION_UNSPECIFIED {
			return skipRow(reasonUnknownType)
		}

		c.splits[string(address)] = split

		if !isZeroAddress(split.GetController()) {
			c.relation(split.GetController(), &spxpb.Relation{
				Role: spxpb.Role_ROLE_CONTROLLER, Contract: address, SinceBlock: lower,
			})
		}

		if !isZeroAddress(split.GetPendingController()) {
			c.relation(split.GetPendingController(), &spxpb.Relation{
				Role: spxpb.Role_ROLE_PENDING_CONTROLLER, Contract: address, SinceBlock: lower,
			})
		}

		return nil
	})
	if err != nil {
		return err
	}

	return c.eachRow(ctx, "split_recipients", func(f *fields, lower uint64) error {
		splitAddress := f.address("split")
		recipient := &spxpb.Recipient{
			Account:   f.address("account"),
			Idx:       f.uint32("idx"),
			Ownership: f.amount("ownership"),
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

		split.Recipients = append(split.Recipients, recipient)
		c.relation(recipient.GetAccount(), &spxpb.Relation{
			Role: spxpb.Role_ROLE_RECIPIENT, Contract: splitAddress, SinceBlock: lower,
			Idx: recipient.GetIdx(), Ownership: recipient.GetOwnership(),
		})

		return nil
	})
}

func (c *chainImport) loadWaterfalls(ctx context.Context) error {
	err := c.eachRow(ctx, "waterfall_modules", func(f *fields, lower uint64) error {
		address, parent, err := contractRow(f)
		if err != nil {
			return err
		}

		waterfall := &spxpb.Waterfall{
			Parent:                parent,
			Token:                 f.address("token"),
			TotalClaimed:          f.amount("total_claimed_amount"),
			NonWaterfallRecipient: f.address("non_waterfall_recipient"),
		}

		if err := f.err(); err != nil {
			return err
		}

		c.waterfalls[string(address)] = waterfall

		if !isZeroAddress(waterfall.GetNonWaterfallRecipient()) {
			c.relation(waterfall.GetNonWaterfallRecipient(), &spxpb.Relation{
				Role: spxpb.Role_ROLE_NON_WATERFALL_RECIPIENT, Contract: address, SinceBlock: lower,
			})
		}

		return nil
	})
	if err != nil {
		return err
	}

	return c.eachRow(ctx, "waterfall_tranches", func(f *fields, lower uint64) error {
		address := f.address("account")
		tranche := &spxpb.Tranche{
			StartAmount:   f.amount("start_amount"),
			Size:          f.optAmount("size"),
			ClaimedAmount: f.amount("claimed_amount"),
			Recipient:     f.address("recipient"),
		}

		if err := f.err(); err != nil {
			return err
		}

		// The id is "{waterfall}-{position}".
		position, ok := strings.CutPrefix(f.text("id"), f.text("account")+"-")
		if !ok {
			return skipRow(reasonBadID)
		}

		idx, err := parseUint(position)
		if err != nil || idx > 1<<32-1 {
			return skipRow(reasonBadID)
		}

		tranche.Idx = uint32(idx)

		waterfall := c.waterfalls[string(address)]
		if waterfall == nil {
			return skipRow(reasonNoParentRow)
		}

		waterfall.Tranches = append(waterfall.Tranches, tranche)
		c.relation(tranche.GetRecipient(), &spxpb.Relation{
			Role: spxpb.Role_ROLE_TRANCHE_RECIPIENT, Contract: address, SinceBlock: lower,
			Idx: tranche.GetIdx(),
		})

		return nil
	})
}

func (c *chainImport) loadVestings(ctx context.Context) error {
	err := c.eachRow(ctx, "vesting_modules", func(f *fields, lower uint64) error {
		address, parent, err := contractRow(f)
		if err != nil {
			return err
		}

		vesting := &spxpb.Vesting{
			Parent:      parent,
			Period:      f.amount("vesting_period"),
			Beneficiary: f.address("beneficiary"),
		}

		if err := f.err(); err != nil {
			return err
		}

		c.vestings[string(address)] = vesting
		c.relation(vesting.GetBeneficiary(), &spxpb.Relation{
			Role: spxpb.Role_ROLE_BENEFICIARY, Contract: address, SinceBlock: lower,
		})

		return nil
	})
	if err != nil {
		return err
	}

	return c.eachRow(ctx, "vesting_streams", func(f *fields, _ uint64) error {
		address := f.address("account")
		stream := &spxpb.VestingStream{
			StreamId:      f.uint("stream_id"),
			Token:         f.address("token"),
			TotalAmount:   f.amount("total_amount"),
			StartTime:     f.uint("start_time"),
			ClaimedAmount: f.amount("claimed_amount"),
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

		vesting.Streams = append(vesting.Streams, stream)

		return nil
	})
}

func (c *chainImport) loadLiquidSplits(ctx context.Context) error {
	err := c.eachRow(ctx, "liquid_splits", func(f *fields, _ uint64) error {
		address, parent, err := contractRow(f)
		if err != nil {
			return err
		}

		liquid := &spxpb.LiquidSplit{
			Parent:           parent,
			DistributorFee:   f.amount("distributor_fee"),
			Split:            f.address("split"),
			FactoryGenerated: f.bool("is_factory_generated"),
		}

		if err := f.err(); err != nil {
			return err
		}

		c.liquidSplits[string(address)] = liquid

		return nil
	})
	if err != nil {
		return err
	}

	return c.eachRow(ctx, "holders", func(f *fields, lower uint64) error {
		address := f.address("liquid_split")
		holder := &spxpb.Holder{
			Account:   f.address("account"),
			Ownership: f.amount("ownership"),
		}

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

		liquid.Holders = append(liquid.Holders, holder)
		c.relation(holder.GetAccount(), &spxpb.Relation{
			Role: spxpb.Role_ROLE_HOLDER, Contract: address, SinceBlock: lower,
			Ownership: holder.GetOwnership(),
		})

		return nil
	})
}

func (c *chainImport) loadSwappers(ctx context.Context) error {
	err := c.eachRow(ctx, "swappers", func(f *fields, lower uint64) error {
		address, parent, err := contractRow(f)
		if err != nil {
			return err
		}

		swapper := &spxpb.Swapper{
			Parent:                   parent,
			Owner:                    f.address("owner"),
			Paused:                   f.bool("paused"),
			Beneficiary:              f.address("beneficiary"),
			TokenToBeneficiary:       f.address("token_to_beneficiary"),
			DefaultScaledOfferFactor: f.amount("default_scaled_offer_factor"),
			Oracle:                   f.address("oracle"),
		}

		if err := f.err(); err != nil {
			return err
		}

		c.swappers[string(address)] = swapper

		if !isZeroAddress(swapper.GetOwner()) {
			c.relation(swapper.GetOwner(), &spxpb.Relation{
				Role: spxpb.Role_ROLE_OWNER, Contract: address, SinceBlock: lower,
			})
		}

		c.relation(swapper.GetBeneficiary(), &spxpb.Relation{
			Role: spxpb.Role_ROLE_BENEFICIARY, Contract: address, SinceBlock: lower,
		})

		return nil
	})
	if err != nil {
		return err
	}

	err = c.eachRow(ctx, "swapper_pair_overrides", func(f *fields, _ uint64) error {
		address := f.address("swapper")
		override := &spxpb.PairOverride{
			Base:              f.address("base"),
			Quote:             f.address("quote"),
			ScaledOfferFactor: f.amount("scaled_offer_factor"),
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

		swapper.Overrides = append(swapper.Overrides, override)

		return nil
	})
	if err != nil {
		return err
	}

	return c.eachRow(ctx, "swap_balances", func(f *fields, _ uint64) error {
		address := f.address("swapper")
		balance := &spxpb.SwapBalance{
			InputToken:   f.address("input_token"),
			InputAmount:  f.amount("input_amount"),
			OutputToken:  f.address("output_token"),
			OutputAmount: f.amount("output_amount"),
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

		swapper.SwapBalances = append(swapper.SwapBalances, balance)

		return nil
	})
}

func (c *chainImport) loadWallets(ctx context.Context) error {
	err := c.eachRow(ctx, "pass_through_wallets", func(f *fields, lower uint64) error {
		address, parent, err := contractRow(f)
		if err != nil {
			return err
		}

		wallet := &spxpb.PassThroughWallet{
			Parent:             parent,
			Owner:              f.address("owner"),
			Paused:             f.bool("paused"),
			PassThroughAccount: f.address("pass_through_account"),
		}

		if err := f.err(); err != nil {
			return err
		}

		c.wallets[string(address)] = wallet

		if !isZeroAddress(wallet.GetOwner()) {
			c.relation(wallet.GetOwner(), &spxpb.Relation{
				Role: spxpb.Role_ROLE_OWNER, Contract: address, SinceBlock: lower,
			})
		}

		c.relation(wallet.GetPassThroughAccount(), &spxpb.Relation{
			Role: spxpb.Role_ROLE_PASS_THROUGH, Contract: address, SinceBlock: lower,
		})

		return nil
	})
	if err != nil {
		return err
	}

	err = c.eachRow(ctx, "pass_through_wallet_swap_balances", func(f *fields, _ uint64) error {
		address := f.address("pass_through_wallet")
		balance := &spxpb.PassThroughSwapBalance{
			InputToken:  f.address("input_token"),
			InputAmount: f.amount("input_amount"),
		}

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

		wallet.SwapBalances = append(wallet.SwapBalances, balance)
		c.walletBalances[f.text("id")] = balance

		return nil
	})
	if err != nil {
		return err
	}

	return c.eachRow(ctx, "pass_through_wallet_swap_balance_outputs", func(f *fields, _ uint64) error {
		parentID := f.text("pass_through_wallet_swap_balance")
		output := &spxpb.TokenValue{Token: f.address("token"), Amount: f.amount("amount")}

		if err := f.err(); err != nil {
			return err
		}

		if err := expectID(f, parentID, f.text("token")); err != nil {
			return err
		}

		balance := c.walletBalances[parentID]
		if balance == nil {
			return skipRow(reasonNoParentRow)
		}

		balance.Outputs = append(balance.Outputs, output)

		return nil
	})
}

func oracleBase(f *fields, want spxpb.OracleType, owned bool) (*spxpb.OracleBase, error) {
	typ := spxpb.OracleTypeFromName(f.text("type"))
	base := &spxpb.OracleBase{
		Type:           typ,
		CreatedBlock:   f.optUint("created_block"),
		LatestBlock:    f.optUint("latest_block"),
		LatestActivity: f.optUint("latest_activity"),
	}

	if owned {
		base.Owner = f.optAddress("owner")
		base.Paused = f.optBool("paused")
	}

	if typ != want {
		return nil, skipRow(reasonUnknownType)
	}

	return base, nil
}

func (c *chainImport) loadOracles(ctx context.Context) error {
	err := c.eachRow(ctx, "uniswap_v3twap_oracles", func(f *fields, _ uint64) error {
		address := f.address("id")

		base, err := oracleBase(f, spxpb.OracleType_ORACLE_TYPE_UNISWAP_V3_TWAP, true)
		if err != nil {
			return err
		}

		oracle := &spxpb.UniV3Oracle{Base: base, DefaultPeriod: f.optAmount("default_period")}

		if err := f.err(); err != nil {
			return err
		}

		c.uniOracles[string(address)] = oracle

		return c.reg.AddContract(&spxpb.Contract{
			Address: address, CreatedBlock: base.GetCreatedBlock(), Oracle: base.GetType(),
		})
	})
	if err != nil {
		return err
	}

	err = c.eachRow(ctx, "uniswap_v3twap_pair_details", func(f *fields, _ uint64) error {
		address := f.address("oracle")
		fee := f.uint32("fee")
		detail := &spxpb.UniV3PairDetail{
			Base:   f.address("base"),
			Quote:  f.address("quote"),
			Pool:   f.bytea("pool"),
			Fee:    fee,
			Period: f.amount("period"),
		}

		if err := f.err(); err != nil {
			return err
		}

		if err := expectID(f, f.text("oracle"), f.text("base"), f.text("quote")); err != nil {
			return err
		}

		oracle := c.uniOracles[string(address)]
		if oracle == nil {
			return skipRow(reasonNoParentRow)
		}

		oracle.PairDetails = append(oracle.PairDetails, detail)

		return nil
	})
	if err != nil {
		return err
	}

	err = c.eachRow(ctx, "chainlink_oracles", func(f *fields, _ uint64) error {
		address := f.address("id")

		base, err := oracleBase(f, spxpb.OracleType_ORACLE_TYPE_CHAINLINK, true)
		if err != nil {
			return err
		}

		oracle := &spxpb.ChainlinkOracle{Base: base, SequencerFeed: f.optBytea("sequencer_feed")}

		if err := f.err(); err != nil {
			return err
		}

		c.clOracles[string(address)] = oracle

		return c.reg.AddContract(&spxpb.Contract{
			Address: address, CreatedBlock: base.GetCreatedBlock(), Oracle: base.GetType(),
		})
	})
	if err != nil {
		return err
	}

	err = c.eachRow(ctx, "chainlink_pair_details", func(f *fields, _ uint64) error {
		address := f.address("oracle")
		detail := &spxpb.ChainlinkPairDetail{
			Base:     f.address("base"),
			Quote:    f.address("quote"),
			Inverted: f.bool("inverted"),
		}

		if err := f.err(); err != nil {
			return err
		}

		if err := expectID(f, f.text("oracle"), f.text("base"), f.text("quote")); err != nil {
			return err
		}

		oracle := c.clOracles[string(address)]
		if oracle == nil {
			return skipRow(reasonNoParentRow)
		}

		oracle.PairDetails = append(oracle.PairDetails, detail)
		c.clPairs[f.text("id")] = detail

		return nil
	})
	if err != nil {
		return err
	}

	err = c.eachRow(ctx, "chainlink_feeds", func(f *fields, _ uint64) error {
		parentID := f.text("chainlink_pair_detail")
		feed := &spxpb.ChainlinkFeed{
			AggregatorV3: f.bytea("aggregator_v3"),
			Decimals:     f.amount("decimals"),
			StaleAfter:   f.amount("stale_after"),
			Mul:          f.bool("mul"),
		}

		if err := f.err(); err != nil {
			return err
		}

		if err := expectID(f, parentID, hexAddress(feed.GetAggregatorV3())); err != nil {
			return err
		}

		detail := c.clPairs[parentID]
		if detail == nil {
			return skipRow(reasonNoParentRow)
		}

		detail.Feeds = append(detail.Feeds, feed)

		return nil
	})
	if err != nil {
		return err
	}

	return c.eachRow(ctx, "unknown_oracles", func(f *fields, _ uint64) error {
		address := f.address("id")

		base, err := oracleBase(f, spxpb.OracleType_ORACLE_TYPE_UNKNOWN, false)
		if err != nil {
			return err
		}

		if err := f.err(); err != nil {
			return err
		}

		b := c.builder(address)
		b.records = append(b.records, &spxpb.StateRecord{
			Record: &spxpb.StateRecord_UnknownOracle{
				UnknownOracle: &spxpb.UnknownOracle{Base: base},
			},
		})

		return nil
	})
}

const (
	anomalyNegativeAmount = "negative amount"
	// reasonRecipientID is for the earnings and withdrawals of push-split
	// recipients. The subgraph (split-wallet-v2.mapping.ts, lines 340 and
	// 341) files them under the recipient entity's id,
	// "{split}-{recipient}-{idx}", instead of the recipient's address, so no
	// query of the old explorer ever returned them. What nobody could read
	// is not ported (architecture.md, principle 5).
	reasonRecipientID = "account is a recipient id, not an address (subgraph bug; never readable)"
)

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

func (c *chainImport) loadAmounts(ctx context.Context) error {
	tables := []struct {
		name   string
		prefix string
		kind   spxpb.TokenAmountKind
	}{
		{"contract_account_balances", "b", spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_BALANCE},
		{"contract_account_earnings", "e", spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_EARNINGS},
		{"contract_account_withdrawals", "w", spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_WITHDRAWN},
		{"contract_account_deposits", "d", spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_DEPOSITED},
	}

	for _, table := range tables {
		err := c.eachRow(ctx, table.name, func(f *fields, _ uint64) error {
			amount := &spxpb.TokenAmount{
				Kind:     table.kind,
				Contract: f.address("contract"),
				Token:    f.address("token"),
			}
			amount.Amount, amount.Negative = f.signedAmount("amount")

			if isRecipientID(f.text("account")) {
				return skipRow(reasonRecipientID)
			}

			owner := f.address("account")

			if err := f.err(); err != nil {
				return err
			}

			err := expectID(f, table.prefix, f.text("contract"), f.text("token"), f.text("account"))
			if err != nil {
				return err
			}

			if amount.GetNegative() {
				c.report.anomaly(anomalyNegativeAmount + " (" + table.name + ")")
			}

			b := c.builder(owner)
			b.records = append(b.records, &spxpb.StateRecord{
				Record: &spxpb.StateRecord_TokenAmount{TokenAmount: amount},
			})

			return nil
		})
		if err != nil {
			return err
		}
	}

	return c.eachRow(ctx, "token_distributions", func(f *fields, _ uint64) error {
		owner := f.address("account")
		amount := &spxpb.TokenAmount{
			Kind:   spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_DISTRIBUTED,
			Token:  f.address("token"),
			Amount: f.amount("amount"),
		}

		if err := f.err(); err != nil {
			return err
		}

		if err := expectID(f, "d", f.text("account"), f.text("token")); err != nil {
			return err
		}

		b := c.builder(owner)
		b.records = append(b.records, &spxpb.StateRecord{
			Record: &spxpb.StateRecord_TokenAmount{TokenAmount: amount},
		})

		return nil
	})
}

func (c *chainImport) loadWithdrawConfigs(ctx context.Context) error {
	return c.eachRow(ctx, "warehouse_withdraw_configs", func(f *fields, _ uint64) error {
		address := f.address("id")
		config := &spxpb.WithdrawConfig{Incentive: f.amount("incentive"), Paused: f.bool("paused")}

		if err := f.err(); err != nil {
			return err
		}

		if f.text("account") != f.text("id") {
			return skipRow(reasonIDNotAccount)
		}

		b := c.builder(address)
		b.records = append(b.records, &spxpb.StateRecord{
			Record: &spxpb.StateRecord_WithdrawConfig{WithdrawConfig: config},
		})

		return nil
	})
}

func (c *chainImport) loadTokens(ctx context.Context) error {
	return c.eachRow(ctx, "tokens", func(f *fields, _ uint64) error {
		token := &spxpb.Token{Address: f.address("id"), Symbol: f.optText("symbol")}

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

		c.report.Tokens++

		return c.reg.AddToken(token)
	})
}

// finishState puts the contract records, whose child rows are complete now,
// into the builders of their addresses, in a fixed order.
func (c *chainImport) finishState() {
	for address, split := range c.splits {
		sort.SliceStable(split.Recipients, func(i, j int) bool {
			return split.Recipients[i].GetIdx() < split.Recipients[j].GetIdx()
		})

		b := c.builder([]byte(address))
		b.records = append(b.records, &spxpb.StateRecord{Record: &spxpb.StateRecord_Split{Split: split}})
	}

	for address, waterfall := range c.waterfalls {
		sort.SliceStable(waterfall.Tranches, func(i, j int) bool {
			return waterfall.Tranches[i].GetIdx() < waterfall.Tranches[j].GetIdx()
		})

		b := c.builder([]byte(address))
		b.records = append(b.records, &spxpb.StateRecord{
			Record: &spxpb.StateRecord_Waterfall{Waterfall: waterfall},
		})
	}

	for address, vesting := range c.vestings {
		sort.SliceStable(vesting.Streams, func(i, j int) bool {
			return vesting.Streams[i].GetStreamId() < vesting.Streams[j].GetStreamId()
		})

		b := c.builder([]byte(address))
		b.records = append(b.records, &spxpb.StateRecord{
			Record: &spxpb.StateRecord_Vesting{Vesting: vesting},
		})
	}

	for address, liquid := range c.liquidSplits {
		sort.SliceStable(liquid.Holders, func(i, j int) bool {
			return string(liquid.Holders[i].GetAccount()) < string(liquid.Holders[j].GetAccount())
		})

		b := c.builder([]byte(address))
		b.records = append(b.records, &spxpb.StateRecord{
			Record: &spxpb.StateRecord_LiquidSplit{LiquidSplit: liquid},
		})
	}

	pairKey := func(base, quote []byte) string { return string(base) + string(quote) }

	for address, swapper := range c.swappers {
		sort.SliceStable(swapper.Overrides, func(i, j int) bool {
			a, b := swapper.Overrides[i], swapper.Overrides[j]

			return pairKey(a.GetBase(), a.GetQuote()) < pairKey(b.GetBase(), b.GetQuote())
		})
		sort.SliceStable(swapper.SwapBalances, func(i, j int) bool {
			a, b := swapper.SwapBalances[i], swapper.SwapBalances[j]

			return pairKey(a.GetInputToken(), a.GetOutputToken()) <
				pairKey(b.GetInputToken(), b.GetOutputToken())
		})

		b := c.builder([]byte(address))
		b.records = append(b.records, &spxpb.StateRecord{
			Record: &spxpb.StateRecord_Swapper{Swapper: swapper},
		})
	}

	for address, wallet := range c.wallets {
		sort.SliceStable(wallet.SwapBalances, func(i, j int) bool {
			return string(wallet.SwapBalances[i].GetInputToken()) <
				string(wallet.SwapBalances[j].GetInputToken())
		})

		for _, balance := range wallet.SwapBalances {
			sort.SliceStable(balance.Outputs, func(i, j int) bool {
				return string(balance.Outputs[i].GetToken()) < string(balance.Outputs[j].GetToken())
			})
		}

		b := c.builder([]byte(address))
		b.records = append(b.records, &spxpb.StateRecord{
			Record: &spxpb.StateRecord_PassThroughWallet{PassThroughWallet: wallet},
		})
	}

	for address, oracle := range c.uniOracles {
		sort.SliceStable(oracle.PairDetails, func(i, j int) bool {
			a, b := oracle.PairDetails[i], oracle.PairDetails[j]

			return pairKey(a.GetBase(), a.GetQuote()) < pairKey(b.GetBase(), b.GetQuote())
		})

		b := c.builder([]byte(address))
		b.records = append(b.records, &spxpb.StateRecord{
			Record: &spxpb.StateRecord_Univ3Oracle{Univ3Oracle: oracle},
		})
	}

	for address, oracle := range c.clOracles {
		// Feeds are ordered by aggregator, as the handlers store them; the
		// dump's own order is arbitrary.
		for _, detail := range oracle.PairDetails {
			sort.SliceStable(detail.Feeds, func(i, j int) bool {
				return string(detail.Feeds[i].GetAggregatorV3()) < string(detail.Feeds[j].GetAggregatorV3())
			})
		}

		sort.SliceStable(oracle.PairDetails, func(i, j int) bool {
			a, b := oracle.PairDetails[i], oracle.PairDetails[j]

			return pairKey(a.GetBase(), a.GetQuote()) < pairKey(b.GetBase(), b.GetQuote())
		})

		b := c.builder([]byte(address))
		b.records = append(b.records, &spxpb.StateRecord{
			Record: &spxpb.StateRecord_ChainlinkOracle{ChainlinkOracle: oracle},
		})
	}

	for _, b := range c.accounts {
		sort.SliceStable(b.rels, func(i, j int) bool {
			x, y := b.rels[i], b.rels[j]

			switch {
			case x.GetSinceBlock() != y.GetSinceBlock():
				return x.GetSinceBlock() < y.GetSinceBlock()
			case string(x.GetContract()) != string(y.GetContract()):
				return string(x.GetContract()) < string(y.GetContract())
			case x.GetRole() != y.GetRole():
				return x.GetRole() < y.GetRole()
			default:
				return x.GetIdx() < y.GetIdx()
			}
		})
	}
}
