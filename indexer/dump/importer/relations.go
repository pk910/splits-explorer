package importer

import (
	"bytes"
	"math/big"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// The dump keeps one row per entity: a row that was changed carries the
// block of its last change as the lower bound of its range, and a row that
// was removed keeps its range closed at the block of the removal. Earlier
// states of a row are not in the dump.
//
// A relation therefore begins, as far as the dump tells, in the block its
// row was last written: the recipient's or holder's row for a share, the
// contract's row for a role the contract's settings name. Roles that cannot
// change after the contract was created (the recipients of a waterfall, the
// beneficiary of a vesting module) begin in the block of its creation. A
// removed recipient, holder or tranche gives an ended relation. Roles that
// ended by a change of a contract's settings left no row and give none.

// settingsOf returns the settings of the contract at an address, or nil.
// token gives the position of a token in the table of the file the message
// goes into.
func (c *chainImport) settingsOf(address []byte, token func([]byte) uint32) proto.Message {
	if split := c.splits[string(address)]; split != nil {
		settings, _ := proto.Clone(split.settings).(*splitspb.Split)

		total := new(big.Int)
		for i := range split.recipients {
			if split.recipients[i].span.open {
				total.Add(total, new(big.Int).SetBytes(split.recipients[i].amount))
			}
		}

		settings.TotalAllocation = total.Bytes()
		if total.Sign() == 0 {
			settings.TotalAllocation = nil
		}

		return settings
	}

	if liquid := c.liquidSplits[string(address)]; liquid != nil {
		return liquid.settings
	}

	if waterfall := c.waterfalls[string(address)]; waterfall != nil {
		settings := &splitspb.Waterfall{
			Token:                 token(waterfall.token),
			TotalClaimed:          waterfall.totalClaimed,
			NonWaterfallRecipient: waterfall.nonWaterfallRecipient,
		}

		for i := range waterfall.tranches {
			row := &waterfall.tranches[i]
			if !row.span.open {
				continue
			}

			settings.Tranches = append(settings.Tranches, &splitspb.Tranche{
				Start: row.start, Size: row.size, Claimed: row.claimed,
				Recipient: row.recipient, RecipientType: c.typeOf(row.recipient),
			})
		}

		return settings
	}

	if vesting := c.vestings[string(address)]; vesting != nil {
		settings := &splitspb.Vesting{
			Beneficiary: vesting.beneficiary, BeneficiaryType: c.typeOf(vesting.beneficiary),
			Period: vesting.period,
		}

		for i := range vesting.streams {
			row := &vesting.streams[i]
			settings.Streams = append(settings.Streams, &splitspb.VestingStream{
				Id: row.id, Token: token(row.token), Total: row.total,
				StartTime: row.start, Claimed: row.claimed,
			})
		}

		return settings
	}

	if swapper := c.swappers[string(address)]; swapper != nil {
		settings, _ := proto.Clone(swapper.settings).(*splitspb.Swapper)
		settings.OutputToken = token(swapper.outputToken)

		for i := range swapper.overrides {
			row := &swapper.overrides[i]
			settings.Overrides = append(settings.Overrides, &splitspb.PairOverride{
				Base: token(row.base), Quote: token(row.quote), OfferFactor: row.factor,
			})
		}

		// The rows are ordered by input and output token: one entry per
		// input token, with the sum of what went in.
		var (
			entry *splitspb.SwapTotal
			input []byte
			sum   *big.Int
		)

		for i := range swapper.swaps {
			row := &swapper.swaps[i]

			if entry == nil || !bytes.Equal(input, row.input) {
				entry = &splitspb.SwapTotal{InputToken: token(row.input)}
				input, sum = row.input, new(big.Int)
				settings.SwapTotals = append(settings.SwapTotals, entry)
			}

			sum.Add(sum, row.inputAmount)
			entry.InputAmount = amountBytes(sum)
			entry.Outputs = append(entry.Outputs, &splitspb.TokenAmount{
				Token: token(row.output), Amount: row.outputAmount,
			})
		}

		return settings
	}

	if wallet := c.wallets[string(address)]; wallet != nil {
		settings, _ := proto.Clone(wallet.settings).(*splitspb.PassThroughWallet)
		settings.PassThroughAccountType = c.typeOf(settings.GetPassThroughAccount())

		for _, row := range wallet.swaps {
			entry := &splitspb.SwapTotal{InputToken: token(row.input), InputAmount: row.amount}

			for i := range row.outputs {
				entry.Outputs = append(entry.Outputs, &splitspb.TokenAmount{
					Token: token(row.outputs[i].output), Amount: row.outputs[i].outputAmount,
				})
			}

			settings.SwapTotals = append(settings.SwapTotals, entry)
		}

		return settings
	}

	if oracle := c.oracles[string(address)]; oracle != nil {
		settings, _ := proto.Clone(oracle.settings).(*splitspb.Oracle)

		for _, row := range oracle.pairs {
			pair, _ := proto.Clone(row.pair).(*splitspb.OraclePair)
			pair.Base, pair.Quote = token(row.base), token(row.quote)
			settings.Pairs = append(settings.Pairs, pair)
		}

		return settings
	}

	return nil
}

func amountBytes(value *big.Int) []byte {
	if value.Sign() == 0 {
		return nil
	}

	return value.Bytes()
}

// shares returns the recipients of a split or the holders of a liquid
// split, removed ones included.
func (c *chainImport) shares(address []byte) []share {
	if split := c.splits[string(address)]; split != nil {
		return split.recipients
	}

	if liquid := c.liquidSplits[string(address)]; liquid != nil {
		return liquid.holders
	}

	return nil
}

// membersOf returns the current members of a split or liquid split.
func (c *chainImport) membersOf(address []byte) []*splitspb.Member {
	rows := c.shares(address)
	members := make([]*splitspb.Member, 0, len(rows))

	for i := range rows {
		if rows[i].span.open {
			members = append(members, &splitspb.Member{
				Address: rows[i].account, Type: c.typeOf(rows[i].account),
				Share: rows[i].amount, Index: rows[i].index,
			})
		}
	}

	return members
}

// since returns the block a role a contract gives began in.
func (c *chainImport) since(contract []byte, holding *ledger.Holding) uint64 {
	var created uint64
	if row := c.accounts[string(contract)]; row != nil {
		created = row.created
	}

	switch holding.Role {
	case splitspb.Role_ROLE_RECIPIENT, splitspb.Role_ROLE_HOLDER:
		for _, row := range c.shares(contract) {
			if row.span.open && row.index == holding.Index && bytes.Equal(row.account, holding.Address) {
				return row.span.lower
			}
		}
	case splitspb.Role_ROLE_CONTROLLER, splitspb.Role_ROLE_PENDING_CONTROLLER:
		if split := c.splits[string(contract)]; split != nil {
			return split.lower
		}
	case splitspb.Role_ROLE_OWNER, splitspb.Role_ROLE_BENEFICIARY, splitspb.Role_ROLE_PASS_THROUGH:
		if swapper := c.swappers[string(contract)]; swapper != nil {
			return swapper.lower
		}

		if wallet := c.wallets[string(contract)]; wallet != nil {
			return wallet.lower
		}
	}

	return created
}

// deriveRelations gives every address the relations that follow from the
// contracts of the chain.
func (c *chainImport) deriveRelations() {
	noToken := func([]byte) uint32 { return 0 }

	add := func(target []byte, relation *splitspb.Relation) {
		c.relations[string(target)] = append(c.relations[string(target)], relation)
		c.addresses[string(target)] = struct{}{}
	}

	contracts := make([]string, 0, len(c.splits)+len(c.vestings)+len(c.swappers))

	for address := range c.splits {
		contracts = append(contracts, address)
	}

	for address := range c.liquidSplits {
		contracts = append(contracts, address)
	}

	for address := range c.waterfalls {
		contracts = append(contracts, address)
	}

	for address := range c.vestings {
		contracts = append(contracts, address)
	}

	for address := range c.swappers {
		contracts = append(contracts, address)
	}

	for address := range c.wallets {
		contracts = append(contracts, address)
	}

	for _, key := range contracts {
		contract := []byte(key)
		kind, parent := c.typeOf(contract), c.parents[key]
		c.addresses[key] = struct{}{}

		holdings := ledger.Holdings(c.settingsOf(contract, noToken), c.membersOf(contract))
		for i := range holdings {
			holding := &holdings[i]

			add(holding.Address, &splitspb.Relation{
				Contract: contract, ContractType: kind, Parent: parent,
				Role: holding.Role, Index: holding.Index,
				Share: holding.Share, ShareTotal: holding.ShareTotal,
				SinceBlock: c.since(contract, holding),
			})
		}

		role := splitspb.Role_ROLE_RECIPIENT
		if c.liquidSplits[key] != nil {
			role = splitspb.Role_ROLE_HOLDER
		}

		rows := c.shares(contract)

		for i := range rows {
			ended := &rows[i]
			if ended.span.open {
				continue
			}

			// The total the share was a part of: the shares that stood in
			// the block before the removal.
			total := new(big.Int)

			for j := range rows {
				at := rows[j].span
				if at.lower < ended.span.upper && (at.open || at.upper >= ended.span.upper) {
					total.Add(total, new(big.Int).SetBytes(rows[j].amount))
				}
			}

			add(ended.account, &splitspb.Relation{
				Contract: contract, ContractType: kind, Parent: parent,
				Role: role, Index: ended.index, Share: ended.amount, ShareTotal: amountBytes(total),
				SinceBlock: ended.span.lower, Ended: true,
			})
		}

		if waterfall := c.waterfalls[key]; waterfall != nil {
			for i := range waterfall.tranches {
				row := &waterfall.tranches[i]
				if row.span.open {
					continue
				}

				add(row.recipient, &splitspb.Relation{
					Contract: contract, ContractType: kind, Parent: parent,
					Role: splitspb.Role_ROLE_TRANCHE_RECIPIENT, Index: row.index,
					SinceBlock: c.since(contract, &ledger.Holding{Role: splitspb.Role_ROLE_TRANCHE_RECIPIENT}),
					Ended:      true,
				})
			}
		}
	}
}
