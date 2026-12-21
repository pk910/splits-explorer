package importer

import (
	"github.com/pk910/splits-explorer/indexer/copies"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// The store keeps, with each address, what its page lists about other
// addresses, so that a page reads the objects of one address only. This file
// fills those copies in once all tables of a chain are in memory, by the
// rules of package copies.

// noteRecipientAmount remembers an earnings or withdrawals row for the copy
// in the file of the contract it names.
func (c *chainImport) noteRecipientAmount(amount *spxpb.TokenAmount, recipient []byte) {
	if amount.GetKind() != spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_EARNINGS &&
		amount.GetKind() != spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_WITHDRAWN {
		return
	}

	perContract := c.recipientAmounts[string(amount.GetContract())]
	if perContract == nil {
		perContract = make(map[string]*spxpb.RecipientAmount, 4)
		c.recipientAmounts[string(amount.GetContract())] = perContract
	}

	key := string(recipient) + string(amount.GetToken())

	entry := perContract[key]
	if entry == nil {
		entry = &spxpb.RecipientAmount{Recipient: recipient, Token: amount.GetToken()}
		perContract[key] = entry
	}

	switch amount.GetKind() {
	case spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_EARNINGS:
		entry.Earned, entry.EarnedNegative = amount.GetAmount(), amount.GetNegative()
	case spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_WITHDRAWN:
		entry.Withdrawn, entry.WithdrawnNegative = amount.GetAmount(), amount.GetNegative()
	}
}

// noteDistributed remembers a token distribution row for the copy in the
// liquid split whose payout split made it.
func (c *chainImport) noteDistributed(account []byte, amount *spxpb.TokenAmount) {
	c.distributed[string(account)] = append(c.distributed[string(account)],
		&spxpb.TokenValue{Token: amount.GetToken(), Amount: amount.GetAmount()})
}

// lookup returns what copies say about an address.
func (c *chainImport) lookup(address []byte) copies.Info {
	return copies.InfoOf(c.accountRecords[string(address)], c.splits[string(address)])
}

// fillCopies writes the copies into the contract records and derives every
// relation from them.
func (c *chainImport) fillCopies() {
	// The copies that come from another contract's records first, so that
	// the relations derived below carry them.
	oracles := make(map[string]*spxpb.StateRecord, len(c.uniOracles)+len(c.clOracles)+len(c.unknownOracles))

	for address, oracle := range c.uniOracles {
		oracles[address] = &spxpb.StateRecord{Record: &spxpb.StateRecord_Univ3Oracle{Univ3Oracle: oracle}}
	}

	for address, oracle := range c.clOracles {
		oracles[address] = &spxpb.StateRecord{Record: &spxpb.StateRecord_ChainlinkOracle{ChainlinkOracle: oracle}}
	}

	for address, oracle := range c.unknownOracles {
		oracles[address] = &spxpb.StateRecord{Record: &spxpb.StateRecord_UnknownOracle{UnknownOracle: oracle}}
	}

	for _, swapper := range c.swappers {
		swapper.OracleType, swapper.OraclePairs = copies.OraclePairs(oracles[string(swapper.GetOracle())])
	}

	for address, liquid := range c.liquidSplits {
		payout := liquid.GetSplit()

		// The payout split learns which liquid split it belongs to, and the
		// liquid split carries what that split distributed.
		if split := c.splits[string(payout)]; split != nil {
			split.LiquidSplit = []byte(address)
		}

		liquid.SplitDistributions = append([]*spxpb.TokenValue(nil), c.distributed[string(payout)]...)
		copies.SortTokenValues(liquid.SplitDistributions)
	}

	derive := func(address string, record *spxpb.StateRecord) {
		copies.Fill(record, c.lookup)

		for _, target := range copies.Relations([]byte(address), c.accountRecords[address], record) {
			c.relation(target.Address, target.Relation)
		}
	}

	for address, split := range c.splits {
		derive(address, &spxpb.StateRecord{Record: &spxpb.StateRecord_Split{Split: split}})
	}

	for address, waterfall := range c.waterfalls {
		derive(address, &spxpb.StateRecord{Record: &spxpb.StateRecord_Waterfall{Waterfall: waterfall}})
	}

	for address, vesting := range c.vestings {
		derive(address, &spxpb.StateRecord{Record: &spxpb.StateRecord_Vesting{Vesting: vesting}})
	}

	for address, liquid := range c.liquidSplits {
		derive(address, &spxpb.StateRecord{Record: &spxpb.StateRecord_LiquidSplit{LiquidSplit: liquid}})
	}

	for address, swapper := range c.swappers {
		derive(address, &spxpb.StateRecord{Record: &spxpb.StateRecord_Swapper{Swapper: swapper}})
	}

	for address, wallet := range c.wallets {
		derive(address, &spxpb.StateRecord{
			Record: &spxpb.StateRecord_PassThroughWallet{PassThroughWallet: wallet},
		})
	}

	// What each address earned from and withdrew from a split, in the state
	// of that split and of the liquid split it is the payout split of.
	for contract, amounts := range c.recipientAmounts {
		if !copies.IsSplit(c.accountRecords[contract].GetType()) {
			continue
		}

		sorted := make([]*spxpb.RecipientAmount, 0, len(amounts))
		for _, amount := range amounts {
			sorted = append(sorted, amount)
		}

		copies.SortRecipientAmounts(sorted)

		holders := [][]byte{[]byte(contract)}
		if split := c.splits[contract]; split != nil && len(split.GetLiquidSplit()) > 0 {
			holders = append(holders, split.GetLiquidSplit())
		}

		for _, holder := range holders {
			b := c.builder(holder)

			for _, amount := range sorted {
				b.records = append(b.records, &spxpb.StateRecord{
					Record: &spxpb.StateRecord_RecipientAmount{RecipientAmount: amount},
				})
			}
		}
	}
}
