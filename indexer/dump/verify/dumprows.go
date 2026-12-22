package verify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/dump/pgdump"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// Reasons for rows of the dump the store does not hold. They appear in the
// result.
const (
	reasonClosed       = "row was removed (closed block_range)"
	reasonTable        = "the store does not hold this table"
	reasonNoLine       = "event type has no line"
	reasonNotListed    = "event is not listed for the account's type"
	reasonNoParent     = "the row it belongs to is missing or removed"
	reasonRecipientID  = "account is a recipient id, not an address"
	reasonUnknownType  = "unknown type name"
	reasonOtherOracle  = "address is also an oracle of a factory"
	reasonOtherBalance = "balance in a contract that is neither SplitMain nor the warehouse"
)

// columns names, per table of the dump, the columns that are kept of its
// rows. A table that is not listed is not held by the store.
var columns = map[string][]string{
	"accounts":                                 {"id", "type", "created_block"},
	"basic_contracts":                          {"id", "account", "parent_entity_type"},
	"splits":                                   {"id", "account", "parent_entity_type", "controller", "new_potential_controller", "distributor_fee", "distributions_paused", "distribute_direction", "creator"},
	"split_recipients":                         {"split", "account", "idx", "ownership"},
	"liquid_splits":                            {"id", "account", "parent_entity_type", "distributor_fee", "split", "is_factory_generated"},
	"holders":                                  {"liquid_split", "account", "ownership"},
	"waterfall_modules":                        {"id", "account", "parent_entity_type", "token", "total_claimed_amount", "non_waterfall_recipient"},
	"waterfall_tranches":                       {"id", "account", "start_amount", "size", "claimed_amount", "recipient"},
	"vesting_modules":                          {"id", "account", "parent_entity_type", "vesting_period", "beneficiary"},
	"vesting_streams":                          {"account", "stream_id", "token", "total_amount", "start_time", "claimed_amount"},
	"swappers":                                 {"id", "account", "parent_entity_type", "owner", "paused", "beneficiary", "token_to_beneficiary", "default_scaled_offer_factor", "oracle"},
	"swapper_pair_overrides":                   {"swapper", "base", "quote", "scaled_offer_factor"},
	"swap_balances":                            {"swapper", "input_token", "input_amount", "output_token", "output_amount"},
	"pass_through_wallets":                     {"id", "account", "parent_entity_type", "owner", "paused", "pass_through_account"},
	"uniswap_v3twap_oracles":                   {"id", "type", "created_block", "owner", "paused", "default_period"},
	"uniswap_v3twap_pair_details":              {"oracle", "base", "quote", "pool", "fee", "period"},
	"chainlink_oracles":                        {"id", "type", "created_block", "owner", "paused", "sequencer_feed"},
	"chainlink_pair_details":                   {"id", "oracle", "base", "quote", "inverted"},
	"chainlink_feeds":                          {"chainlink_pair_detail", "aggregator_v3", "decimals", "stale_after", "mul"},
	"unknown_oracles":                          {"id", "type", "created_block"},
	"contract_account_earnings":                {"contract", "account", "token", "amount"},
	"contract_account_withdrawals":             {"contract", "account", "token", "amount"},
	"contract_account_balances":                {"contract", "account", "token", "amount"},
	"token_distributions":                      {"account", "token", "amount"},
	"tokens":                                   {"id", "symbol", "decimals"},
	"pass_through_wallet_swap_balances":        {"id", "pass_through_wallet", "input_token", "input_amount"},
	"pass_through_wallet_swap_balance_outputs": {"pass_through_wallet_swap_balance", "token", "amount"},
}

// keptWhenRemoved are the tables whose removed rows still count: what a
// swapper or wallet swapped stays what it swapped when the accounting drops
// the row.
var keptWhenRemoved = map[string]bool{
	"swap_balances":                            true,
	"pass_through_wallet_swap_balances":        true,
	"pass_through_wallet_swap_balance_outputs": true,
}

// Tables whose rows belong to events and are not compared on their own.
var eventTables = map[string]bool{
	"calls": true, "pass_through_funds_balances": true, "swap_diversifier_funds_balances": true,
}

const (
	tableEventRows  = "account_events"
	chainColumn     = "_gs_chain"
	rangeColumn     = "block_range"
	blockColumn     = "block"
	zeroAddress     = "0x0000000000000000000000000000000000000000"
	warehouseSource = chain.SourceSplitsWarehouse
)

type eventKey struct {
	account string
	kind    splitspb.EventKind
}

// dumpChain is what the rows of the dump say about one chain.
type dumpChain struct {
	info     chain.Info
	maxBlock uint64
	// rows holds, per table, the kept columns of the rows that stand.
	rows map[string][][]string
	// events counts the events that have a line, per address and kind.
	events map[eventKey]int64
}

func newDumpChain(info chain.Info) *dumpChain {
	return &dumpChain{
		info:   info,
		rows:   make(map[string][][]string, len(columns)),
		events: make(map[eventKey]int64, 1<<12),
	}
}

// blocksOf returns the bounds of a block range, "[a,)" or "[a,b)".
func blocksOf(text string) (lower, upper uint64, open bool) {
	inner := strings.TrimSuffix(strings.TrimPrefix(text, "["), ")")
	low, high, _ := strings.Cut(inner, ",")
	lower, _ = strconv.ParseUint(low, 10, 64)

	if high == "" {
		return lower, 0, true
	}

	upper, _ = strconv.ParseUint(high, 10, 64)

	return lower, upper, false
}

// readDump takes in every row of the dump that belongs to one of the
// compared chains.
func (v *verifier) readDump(ctx context.Context, input io.Reader, states map[string]*chainState) (int64, error) {
	reader := pgdump.NewReader(input)

	var total int64

	for count := 0; ; count++ {
		if count%65536 == 0 {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
		}

		table, line, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return total, nil
		}

		if err != nil {
			return 0, fmt.Errorf("verify: read dump: %w", err)
		}

		total++

		chainIndex, ok := table.Index(chainColumn)
		if !ok {
			return 0, fmt.Errorf("verify: table %s has no %s column", table.Name, chainColumn)
		}

		chainName, _ := pgdump.RawField(line, chainIndex)

		state := states[string(chainName)]
		if state == nil {
			continue
		}

		row, err := pgdump.Decode(table, line)
		if err != nil {
			return 0, fmt.Errorf("verify: table %s line %d: %w", table.Name, reader.Line, err)
		}

		if err := state.take(table, row); err != nil {
			return 0, fmt.Errorf("verify: table %s line %d: %w", table.Name, reader.Line, err)
		}
	}
}

// take takes in one row of the dump.
func (c *chainState) take(table *pgdump.Table, row *pgdump.Row) error {
	name := table.Name
	result := c.table(name)
	result.DumpRows++

	open := true

	if _, ranged := table.Index(rangeColumn); ranged {
		var lower, upper uint64

		lower, upper, open = blocksOf(row.Text(rangeColumn))
		c.dump.maxBlock = max(c.dump.maxBlock, lower, upper)
	}

	if _, has := table.Index(blockColumn); has {
		block, _ := strconv.ParseUint(row.Text(blockColumn), 10, 64)
		c.dump.maxBlock = max(c.dump.maxBlock, block)
	}

	if eventTables[name] {
		return row.Err()
	}

	kept, held := columns[name]

	switch {
	case name == tableEventRows:
		if !open {
			c.notStored(name, reasonClosed, 1)

			break
		}

		kind, ok := activity.KindOf(activity.Type(row.Text("event_type")))
		if !ok {
			c.notStored(name, reasonNoLine, 1)

			break
		}

		c.dump.events[eventKey{account: row.Text("account"), kind: kind}]++
	case !held:
		c.notStored(name, reasonTable, 1)
	case !open && !keptWhenRemoved[name]:
		c.notStored(name, reasonClosed, 1)
	default:
		values := make([]string, len(kept))

		for i, column := range kept {
			value, isNull := row.Get(column)
			if isNull {
				value = null
			}

			values[i] = value
		}

		c.dump.rows[name] = append(c.dump.rows[name], values)
	}

	return row.Err()
}

// The names the dump gives the values of the store's enumerations.
var (
	accountTypes = map[string]splitspb.AccountType{
		"user":              splitspb.AccountType_ACCOUNT_TYPE_USER,
		"split":             splitspb.AccountType_ACCOUNT_TYPE_SPLIT,
		"splitV2":           splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
		"splitV2o1":         splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1,
		"splitV2o2":         splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2,
		"vesting":           splitspb.AccountType_ACCOUNT_TYPE_VESTING,
		"waterfall":         splitspb.AccountType_ACCOUNT_TYPE_WATERFALL,
		"liquidSplit":       splitspb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT,
		"swapper":           splitspb.AccountType_ACCOUNT_TYPE_SWAPPER,
		"passThroughWallet": splitspb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET,
	}
	parentKinds = map[string]splitspb.ParentKind{
		"liquidSplit": splitspb.ParentKind_PARENT_KIND_LIQUID_SPLIT,
		"recoup":      splitspb.ParentKind_PARENT_KIND_RECOUP,
		"diversifier": splitspb.ParentKind_PARENT_KIND_DIVERSIFIER,
	}
	directions = map[string]splitspb.Direction{
		"push": splitspb.Direction_DIRECTION_PUSH,
		"pull": splitspb.Direction_DIRECTION_PULL,
	}
)

// joined is the state of a chain while the rows of the dump are joined into
// the rows the store must hold.
type joined struct {
	chain  *dumpChain
	expect func(table string, values ...string)
	skip   func(table, reason string, count int64)

	types   map[string]splitspb.AccountType
	created map[string]string
	parents map[string]splitspb.ParentKind
	// contracts are the addresses that have settings, by the table of the
	// dump that gave them.
	contracts map[string]string
	// totals are the sums per address and token.
	totals map[string]map[string]*sums
	// relations are added as the contracts are walked.
	shares map[string][]member
}

type sums struct {
	earned, withdrawn, splitMain, warehouse, distributed big.Int
}

type member struct {
	account, index, share string
}

func (j *joined) typeName(address string) string { return j.types[address].String() }

func (j *joined) sums(address, token string) *sums {
	perToken := j.totals[address]
	if perToken == nil {
		perToken = make(map[string]*sums, 2)
		j.totals[address] = perToken
	}

	entry := perToken[token]
	if entry == nil {
		entry = &sums{}
		perToken[token] = entry
	}

	return entry
}

func amount(text string) *big.Int {
	value, ok := new(big.Int).SetString(text, 10)
	if !ok {
		return new(big.Int)
	}

	return value
}

// bytea turns the text of a bytea column into the form addresses have.
func bytea(text string) string {
	if text == null {
		return null
	}

	return "0x" + strings.TrimPrefix(text, `\x`)
}

func orZero(text string) string {
	if text == null {
		return "0"
	}

	return text
}

// isRecipientID reports whether text has the form "{split}-{recipient}-{idx}".
func isRecipientID(text string) bool {
	parts := strings.Split(text, "-")

	return len(parts) == 3 && len(parts[0]) == 42 && len(parts[1]) == 42
}

func (j *joined) relation(address, contract string, role splitspb.Role, index, share, total string) {
	j.expect(tableRelations, address, contract, j.typeName(contract), j.parents[contract].String(),
		role.String(), index, share, total)
}

// contractRows walks the rows of one contract table that are the row of
// their own address, notes the parent kind and calls fn with the columns
// after the three every contract table starts with.
func (j *joined) contractRows(table string, fn func(address string, values []string)) {
	for _, row := range j.chain.rows[table] {
		address := row[0]
		if row[1] != address {
			j.skip(table, "id differs from account", 1)

			continue
		}

		if row[2] != null {
			parent, ok := parentKinds[row[2]]
			if !ok {
				j.skip(table, "unknown parent entity type", 1)

				continue
			}

			j.parents[address] = parent
		}

		if fn != nil {
			j.contracts[address] = table
			fn(address, row[3:])
		}
	}
}

// finish joins the rows of the dump and hands every row the store must hold
// to expect.
func (c *dumpChain) finish(expect func(table string, values ...string), skip func(table, reason string, count int64)) {
	j := &joined{
		chain: c, expect: expect, skip: skip,
		types:     make(map[string]splitspb.AccountType, len(c.rows["accounts"])),
		created:   make(map[string]string, len(c.rows["accounts"])),
		parents:   make(map[string]splitspb.ParentKind, 64),
		contracts: make(map[string]string, 1024),
		totals:    make(map[string]map[string]*sums, 1024),
		shares:    make(map[string][]member, 1024),
	}

	for _, row := range c.rows["accounts"] {
		kind, ok := accountTypes[row[1]]
		if !ok {
			skip("accounts", reasonUnknownType, 1)

			continue
		}

		j.types[row[0]], j.created[row[0]] = kind, row[2]
		expect(tableAccounts, row[0], kind.String(), row[2])

		if kind != splitspb.AccountType_ACCOUNT_TYPE_USER {
			expect(tableFollowed, row[0], kind.String(), row[2], splitspb.OracleKind_ORACLE_KIND_UNSPECIFIED.String())
		}
	}

	j.contractRows("basic_contracts", nil)
	j.splits()
	j.liquidSplits()
	j.members()
	j.waterfalls()
	j.vestings()
	j.swappers()
	j.wallets()
	j.oracles()
	j.amounts()

	for address, parent := range j.parents {
		if _, isAccount := j.types[address]; isAccount {
			expect(tableParents, address, parent.String())
		}
	}

	for _, row := range c.rows["tokens"] {
		expect(tableTokens, row...)
	}

	for key, count := range c.events {
		// An event is listed only where the page of the address's kind of
		// account shows it.
		if eventType, ok := activity.TypeOf(key.kind); ok && !activity.Shown(j.types[key.account], eventType) {
			skip(tableEventRows, reasonNotListed, count)

			continue
		}

		expect(tableEvents, key.account, key.kind.String(), strconv.FormatInt(count, 10))
	}
}

func (j *joined) splits() {
	recipients := make(map[string][]member, len(j.chain.rows["splits"]))

	for _, row := range j.chain.rows["split_recipients"] {
		recipients[row[0]] = append(recipients[row[0]], member{account: row[1], index: row[2], share: row[3]})
	}

	// The split a liquid split pays out through names it in turn.
	liquidOf := make(map[string]string, 16)
	for _, row := range j.chain.rows["liquid_splits"] {
		if row[1] == row[0] {
			liquidOf[row[4]] = row[0]
		}
	}

	j.contractRows("splits", func(address string, row []string) {
		direction, ok := directions[row[4]]
		if !ok {
			j.skip("splits", reasonUnknownType, 1)
			delete(j.contracts, address)

			return
		}

		total := new(big.Int)
		for _, recipient := range recipients[address] {
			total.Add(total, amount(recipient.share))
		}

		liquid := "0x"
		if named, ok := liquidOf[address]; ok {
			liquid = named
		}

		j.expect(tableSplits, address, row[0], row[1], row[2], row[3], direction.String(), row[5],
			total.String(), liquid)

		if row[0] != zeroAddress {
			j.relation(row[0], address, splitspb.Role_ROLE_CONTROLLER, "0", "0", "0")
		}

		if row[1] != zeroAddress {
			j.relation(row[1], address, splitspb.Role_ROLE_PENDING_CONTROLLER, "0", "0", "0")
		}

		j.shares[address] = recipients[address]

		for _, recipient := range recipients[address] {
			j.relation(recipient.account, address, splitspb.Role_ROLE_RECIPIENT, recipient.index,
				recipient.share, total.String())
		}
	})

	for address, rows := range recipients {
		if j.contracts[address] != "splits" {
			j.skip("split_recipients", reasonNoParent, int64(len(rows)))
		}
	}
}

func (j *joined) liquidSplits() {
	holders := make(map[string][]member, 16)

	for _, row := range j.chain.rows["holders"] {
		holders[row[0]] = append(holders[row[0]], member{account: row[1], index: "0", share: row[2]})
	}

	j.contractRows("liquid_splits", func(address string, row []string) {
		j.expect(tableLiquidSplits, address, row[0], row[1], row[2])

		total := new(big.Int)
		for _, holder := range holders[address] {
			total.Add(total, amount(holder.share))
		}

		j.shares[address] = holders[address]

		for _, holder := range holders[address] {
			j.relation(holder.account, address, splitspb.Role_ROLE_HOLDER, "0", holder.share, total.String())
		}
	})

	for address, rows := range holders {
		if j.contracts[address] != "liquid_splits" {
			j.skip("holders", reasonNoParent, int64(len(rows)))
		}
	}
}

func isSplit(kind splitspb.AccountType) bool {
	switch kind {
	case splitspb.AccountType_ACCOUNT_TYPE_SPLIT, splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1, splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2:
		return true
	default:
		return false
	}
}

// members gives the members of every split and liquid split: the current
// ones, and those that earned from the contract and are members no more.
// A liquid split carries what addresses earned from the split behind it.
func (j *joined) members() {
	behind := make(map[string][]string, 16)

	for _, row := range j.chain.rows["liquid_splits"] {
		if j.contracts[row[0]] == "liquid_splits" {
			behind[row[4]] = append(behind[row[4]], row[0])
		}
	}

	earners := make(map[string]map[string]bool, 1024)

	for _, row := range j.chain.rows["contract_account_earnings"] {
		contract, account := row[0], row[1]
		if isRecipientID(account) || !isSplit(j.types[contract]) {
			continue
		}

		for _, holder := range append([]string{contract}, behind[contract]...) {
			j.expect(tableEarned, holder, account, row[2], row[3])

			if earners[holder] == nil {
				earners[holder] = make(map[string]bool, 4)
			}

			earners[holder][account] = true
		}
	}

	for contract, current := range j.shares {
		for _, entry := range current {
			j.expect(tableMembers, contract, entry.account, j.typeName(entry.account), entry.index,
				entry.share, "f")

			delete(earners[contract], entry.account)
		}
	}

	for contract, former := range earners {
		for account := range former {
			j.expect(tableMembers, contract, account, j.typeName(account), "0", "0", "t")
		}
	}
}

func (j *joined) waterfalls() {
	type tranche struct {
		position uint64
		values   []string
	}

	tranches := make(map[string][]tranche, 16)

	for _, row := range j.chain.rows["waterfall_tranches"] {
		position, err := strconv.ParseUint(strings.TrimPrefix(row[0], row[1]+"-"), 10, 32)
		if err != nil {
			j.skip("waterfall_tranches", "id does not have the expected form", 1)

			continue
		}

		tranches[row[1]] = append(tranches[row[1]], tranche{position: position, values: row[2:]})
	}

	j.contractRows("waterfall_modules", func(address string, row []string) {
		j.expect(tableWaterfalls, address, row[0], row[1], row[2])

		if row[2] != zeroAddress {
			j.relation(row[2], address, splitspb.Role_ROLE_NON_WATERFALL_RECIPIENT, "0", "0", "0")
		}

		own := tranches[address]
		sort.Slice(own, func(a, b int) bool { return own[a].position < own[b].position })

		// The store numbers the tranches by their place in the list.
		for place, entry := range own {
			recipient := entry.values[3]
			j.expect(tableTranches, address, strconv.Itoa(place), entry.values[0], entry.values[1],
				entry.values[2], recipient, j.typeName(recipient))
			j.relation(recipient, address, splitspb.Role_ROLE_TRANCHE_RECIPIENT, strconv.Itoa(place), "0", "0")
		}
	})

	for address, rows := range tranches {
		if j.contracts[address] != "waterfall_modules" {
			j.skip("waterfall_tranches", reasonNoParent, int64(len(rows)))
		}
	}
}

func (j *joined) vestings() {
	j.contractRows("vesting_modules", func(address string, row []string) {
		j.expect(tableVestings, address, row[0], row[1], j.typeName(row[1]))
		j.relation(row[1], address, splitspb.Role_ROLE_BENEFICIARY, "0", "0", "0")
	})

	for _, row := range j.chain.rows["vesting_streams"] {
		if j.contracts[row[0]] != "vesting_modules" {
			j.skip("vesting_streams", reasonNoParent, 1)

			continue
		}

		j.expect(tableStreams, row...)
	}
}

func (j *joined) swappers() {
	j.contractRows("swappers", func(address string, row []string) {
		j.expect(tableSwappers, address, row[0], row[1], row[2], row[3], row[4], row[5])

		if row[0] != zeroAddress {
			j.relation(row[0], address, splitspb.Role_ROLE_OWNER, "0", "0", "0")
		}

		j.relation(row[2], address, splitspb.Role_ROLE_BENEFICIARY, "0", "0", "0")
	})

	for _, row := range j.chain.rows["swapper_pair_overrides"] {
		if j.contracts[row[0]] != "swappers" {
			j.skip("swapper_pair_overrides", reasonNoParent, 1)

			continue
		}

		j.expect(tableOverrides, row...)
	}

	inputs := make(map[[2]string]*big.Int, 64)

	for _, row := range j.chain.rows["swap_balances"] {
		if j.contracts[row[0]] != "swappers" {
			j.skip("swap_balances", reasonNoParent, 1)

			continue
		}

		j.expect(tableSwapOutputs, row[0], row[1], row[3], row[4])

		key := [2]string{row[0], row[1]}
		if inputs[key] == nil {
			inputs[key] = new(big.Int)
		}

		inputs[key].Add(inputs[key], amount(row[2]))
	}

	for key, sum := range inputs {
		j.expect(tableSwapInputs, key[0], key[1], sum.String())
	}
}

func (j *joined) wallets() {
	j.contractRows("pass_through_wallets", func(address string, row []string) {
		j.expect(tableWallets, address, row[0], row[1], row[2], j.typeName(row[2]))

		if row[0] != zeroAddress {
			j.relation(row[0], address, splitspb.Role_ROLE_OWNER, "0", "0", "0")
		}

		j.relation(row[2], address, splitspb.Role_ROLE_PASS_THROUGH, "0", "0", "0")
	})

	// A swap balance of a wallet is named by its id, "{wallet}-{token}".
	balances := make(map[string][2]string, 64)

	for _, row := range j.chain.rows["pass_through_wallet_swap_balances"] {
		if j.contracts[row[1]] != "pass_through_wallets" {
			j.skip("pass_through_wallet_swap_balances", reasonNoParent, 1)

			continue
		}

		balances[row[0]] = [2]string{row[1], row[2]}
		j.expect(tableSwapInputs, row[1], row[2], row[3])
	}

	for _, row := range j.chain.rows["pass_through_wallet_swap_balance_outputs"] {
		balance, ok := balances[row[0]]
		if !ok {
			j.skip("pass_through_wallet_swap_balance_outputs", reasonNoParent, 1)

			continue
		}

		j.expect(tableSwapOutputs, balance[0], balance[1], row[1], row[2])
	}
}

func (j *joined) oracles() {
	real := make(map[string]bool, 8)

	oracle := func(address string, kind splitspb.OracleKind, created string, values ...string) {
		j.expect(tableOracles, append([]string{address, kind.String()}, values...)...)

		// An address that is an account of the protocol keeps its account
		// part; any other oracle gets one of its own.
		if _, isAccount := j.types[address]; !isAccount {
			j.expect(tableOracleAccounts, address, orZero(created))
		}

		if kind != splitspb.OracleKind_ORACLE_KIND_UNKNOWN && !isFollowed(j.types[address]) {
			j.expect(tableFollowed, address, splitspb.AccountType_ACCOUNT_TYPE_ORACLE.String(), orZero(created),
				kind.String())
		}
	}

	for _, row := range j.chain.rows["uniswap_v3twap_oracles"] {
		if row[1] != "uniswapV3TWAP" {
			j.skip("uniswap_v3twap_oracles", reasonUnknownType, 1)

			continue
		}

		real[row[0]] = true
		oracle(row[0], splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP, row[2], row[3], row[4], row[5], null)
	}

	for _, row := range j.chain.rows["uniswap_v3twap_pair_details"] {
		if !real[row[0]] {
			j.skip("uniswap_v3twap_pair_details", reasonNoParent, 1)

			continue
		}

		j.expect(tableOraclePairs, row[0], row[1], row[2], bytea(row[3]), row[4], row[5], "f")
	}

	for _, row := range j.chain.rows["chainlink_oracles"] {
		if row[1] != "chainlink" {
			j.skip("chainlink_oracles", reasonUnknownType, 1)

			continue
		}

		real[row[0]] = true
		oracle(row[0], splitspb.OracleKind_ORACLE_KIND_CHAINLINK, row[2], row[3], row[4], null, bytea(row[5]))
	}

	pairs := make(map[string][]string, 16)

	for _, row := range j.chain.rows["chainlink_pair_details"] {
		if !real[row[1]] {
			j.skip("chainlink_pair_details", reasonNoParent, 1)

			continue
		}

		pairs[row[0]] = row[1:4]
		j.expect(tableOraclePairs, row[1], row[2], row[3], "0x", "0", "0", row[4])
	}

	for _, row := range j.chain.rows["chainlink_feeds"] {
		pair, ok := pairs[row[0]]
		if !ok {
			j.skip("chainlink_feeds", reasonNoParent, 1)

			continue
		}

		j.expect(tableOracleFeeds, pair[0], pair[1], pair[2], bytea(row[1]), row[2], row[3], row[4])
	}

	for _, row := range j.chain.rows["unknown_oracles"] {
		switch {
		case row[1] != "unknown":
			j.skip("unknown_oracles", reasonUnknownType, 1)
		case real[row[0]]:
			j.skip("unknown_oracles", reasonOtherOracle, 1)
		default:
			oracle(row[0], splitspb.OracleKind_ORACLE_KIND_UNKNOWN, row[2], null, null, null, null)
		}
	}
}

func isFollowed(kind splitspb.AccountType) bool {
	return kind != splitspb.AccountType_ACCOUNT_TYPE_UNSPECIFIED && kind != splitspb.AccountType_ACCOUNT_TYPE_USER
}

// balanceContracts returns the two contracts balances are kept in. A chain
// without configuration has its warehouse where every chain has it, and its
// SplitMain is the one other contract its balance rows name.
func (j *joined) balanceContracts() (splitMain, warehouse string) {
	if cfg, err := chain.LoadConfig(j.chain.info.Name); err == nil {
		if address, _, ok := cfg.Address(chain.SourceSplitMain); ok {
			splitMain = hexOf(address)
		}

		if address, _, ok := cfg.Address(warehouseSource); ok {
			warehouse = hexOf(address)
		}

		return splitMain, warehouse
	}

	names, _ := chain.ConfigNames()
	for _, name := range names {
		if cfg, err := chain.LoadConfig(name); err == nil {
			if address, _, ok := cfg.Address(warehouseSource); ok {
				warehouse = hexOf(address)
			}
		}
	}

	others := make(map[string]bool, 2)

	for _, row := range j.chain.rows["contract_account_balances"] {
		if row[0] != warehouse {
			others[row[0]] = true
		}
	}

	if len(others) == 1 {
		for contract := range others {
			splitMain = contract
		}
	}

	return splitMain, warehouse
}

// amounts sums the totals of every address and gives them to expect.
func (j *joined) amounts() {
	add := func(table string, pick func(*sums) *big.Int) {
		for _, row := range j.chain.rows[table] {
			if isRecipientID(row[1]) {
				j.skip(table, reasonRecipientID, 1)

				continue
			}

			sum := pick(j.sums(row[1], row[2]))
			sum.Add(sum, amount(row[3]))
		}
	}

	add("contract_account_earnings", func(s *sums) *big.Int { return &s.earned })
	add("contract_account_withdrawals", func(s *sums) *big.Int { return &s.withdrawn })

	splitMain, warehouse := j.balanceContracts()

	for _, row := range j.chain.rows["contract_account_balances"] {
		switch {
		case isRecipientID(row[1]):
			j.skip("contract_account_balances", reasonRecipientID, 1)
		case row[0] == splitMain:
			sum := &j.sums(row[1], row[2]).splitMain
			sum.Add(sum, amount(row[3]))
		case row[0] == warehouse:
			sum := &j.sums(row[1], row[2]).warehouse
			sum.Add(sum, amount(row[3]))
		default:
			j.skip("contract_account_balances", reasonOtherBalance, 1)
		}
	}

	distributed := make(map[string][][]string, 256)

	for _, row := range j.chain.rows["token_distributions"] {
		sum := &j.sums(row[0], row[1]).distributed
		sum.Add(sum, amount(row[2]))

		distributed[row[0]] = append(distributed[row[0]], row)
	}

	// A liquid split carries what the split behind it distributed.
	for _, row := range j.chain.rows["liquid_splits"] {
		if j.contracts[row[0]] != "liquid_splits" {
			continue
		}

		for _, behind := range distributed[row[4]] {
			sum := &j.sums(row[0], behind[1]).distributed
			sum.Add(sum, amount(behind[2]))
		}
	}

	for address, perToken := range j.totals {
		for token, entry := range perToken {
			j.expect(tableTotals, address, token, entry.earned.String(), entry.withdrawn.String(),
				entry.splitMain.String(), entry.warehouse.String(), entry.distributed.String())
		}
	}
}
