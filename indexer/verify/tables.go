// Package verify checks a store: against the dump it was imported from,
// against another store, and against the chain (indexer-v1.md step 9).
package verify

// null stands for a NULL column in a row. No column value can equal it.
const null = "\x00NULL"

// Pseudo-tables: things the store holds that are not a table of the dump but
// follow from its rows.
const (
	// TableRelations holds one row per reverse lookup the dump answered with
	// a secondary index: address, role, contract, index, ownership, since
	// block.
	TableRelations = "(relations)"
	// TableContracts holds one row per tracked contract: address, type,
	// created block.
	TableContracts = "(contract registry)"
)

// columns lists, per table, the columns that the store keeps, in the order
// rows are compared in. Everything else is dropped by design
// (architecture.md 5.6): vid, _gs_gid, _gs_chain (the chain is in the key),
// block_range (rows with a closed range are not imported; the lower bound of
// an event's range is its block), and the block column of tokens.
var columns = map[string][]string{
	"accounts":        {"id", "type", "created_block", "latest_block", "latest_activity"},
	"basic_contracts": {"id", "account", "parent_entity_type"},
	"splits": {
		"id", "account", "parent_entity_type", "controller", "distributor_fee",
		"new_potential_controller", "distributions_paused", "distribute_direction", "creator", "salt",
	},
	"split_recipients": {"id", "split", "idx", "account", "ownership"},
	"waterfall_modules": {
		"id", "account", "parent_entity_type", "token", "total_claimed_amount",
		"non_waterfall_recipient",
	},
	"waterfall_tranches": {"id", "account", "start_amount", "size", "claimed_amount", "recipient"},
	"vesting_modules":    {"id", "account", "parent_entity_type", "vesting_period", "beneficiary"},
	"vesting_streams": {
		"id", "stream_id", "token", "total_amount", "start_time", "account", "claimed_amount",
	},
	"liquid_splits": {
		"id", "account", "parent_entity_type", "distributor_fee", "split", "is_factory_generated",
	},
	"holders": {"id", "liquid_split", "account", "ownership"},
	"swappers": {
		"id", "account", "parent_entity_type", "owner", "paused", "beneficiary",
		"token_to_beneficiary", "default_scaled_offer_factor", "oracle",
	},
	"swapper_pair_overrides": {"id", "swapper", "base", "quote", "scaled_offer_factor"},
	"swap_balances": {
		"id", "swapper", "input_token", "input_amount", "output_token", "output_amount",
	},
	"pass_through_wallets": {
		"id", "account", "parent_entity_type", "owner", "paused", "pass_through_account",
	},
	"pass_through_wallet_swap_balances": {"id", "input_token", "input_amount", "pass_through_wallet"},
	"pass_through_wallet_swap_balance_outputs": {
		"id", "token", "amount", "pass_through_wallet_swap_balance",
	},
	"uniswap_v3twap_oracles": {
		"id", "type", "created_block", "latest_block", "latest_activity", "owner", "paused",
		"default_period",
	},
	"uniswap_v3twap_pair_details": {"id", "oracle", "base", "quote", "pool", "fee", "period"},
	"chainlink_oracles": {
		"id", "type", "created_block", "latest_block", "latest_activity", "owner", "paused",
		"sequencer_feed",
	},
	"chainlink_pair_details": {"id", "oracle", "base", "quote", "inverted"},
	"chainlink_feeds": {
		"id", "chainlink_pair_detail", "aggregator_v3", "decimals", "stale_after", "mul",
	},
	"unknown_oracles":              {"id", "type", "created_block", "latest_block", "latest_activity"},
	"contract_account_balances":    {"id", "token", "amount", "account", "contract"},
	"contract_account_earnings":    {"id", "token", "amount", "account", "contract"},
	"contract_account_withdrawals": {"id", "token", "amount", "account", "contract"},
	"contract_account_deposits":    {"id", "token", "amount", "account", "contract"},
	"token_distributions":          {"id", "amount", "token", "account"},
	"warehouse_withdraw_configs":   {"id", "account", "incentive", "paused"},
	"tokens":                       {"id", "symbol", "decimals"},
	// The last column of account_events is the lower bound of block_range.
	"account_events": {
		"id", "event_type", "account", "timestamp", "upstream_account", "upstream_event_id",
		"log_index", "transaction", "data",
	},
	"calls":                       {"id", "to", "data", "value", "event", "block"},
	"pass_through_funds_balances": {"id", "token", "amount", "pass_through_funds_event", "block"},
	"swap_diversifier_funds_balances": {
		"id", "input_token", "input_amount", "output_token", "output_amount",
		"owner_swap_diversifier_funds_event", "block",
	},
}

// Classes of dump rows that the store does not hold by design.
const (
	ClassTableNotImported = "table is not imported"
	ClassClosedRange      = "closed block_range (row was replaced or removed)"
	ClassEventDropped     = "event type is not stored (decision D14)"
	// ClassOrphan is for child rows whose parent row the dump itself does
	// not have (as an open row): recipients of a split without a splits row,
	// tranches of a waterfall without a waterfall_modules row. The store
	// keeps child rows inside their parent, so there is nowhere to put them.
	ClassOrphan = "parent row is missing from the dump"
)

// ClassRecipientID is for earnings and withdrawals that the subgraph filed
// under a recipient entity's id, "{split}-{recipient}-{idx}", instead of an
// address. No query of the old explorer could return them, so they are not
// ported (architecture.md, principle 5).
const ClassRecipientID = "account is a recipient id, not an address (never readable)"

// parentRef names the row a child row belongs to.
type parentRef struct {
	table string
	id    string
}

// parentOf lists, per child table, the table of its parent rows and the
// column that holds the parent's id.
var parentOf = map[string]struct{ table, column string }{
	"split_recipients":                         {"splits", "split"},
	"waterfall_tranches":                       {"waterfall_modules", "account"},
	"vesting_streams":                          {"vesting_modules", "account"},
	"holders":                                  {"liquid_splits", "liquid_split"},
	"swapper_pair_overrides":                   {"swappers", "swapper"},
	"swap_balances":                            {"swappers", "swapper"},
	"pass_through_wallet_swap_balances":        {"pass_through_wallets", "pass_through_wallet"},
	"pass_through_wallet_swap_balance_outputs": {"pass_through_wallet_swap_balances", "pass_through_wallet_swap_balance"},
	"uniswap_v3twap_pair_details":              {"uniswap_v3twap_oracles", "oracle"},
	"chainlink_pair_details":                   {"chainlink_oracles", "oracle"},
	"chainlink_feeds":                          {"chainlink_pair_details", "chainlink_pair_detail"},
}

// isParentTable reports whether rows of a table can be parents.
func isParentTable(table string) bool {
	for _, parent := range parentOf {
		if parent.table == table {
			return true
		}
	}

	return false
}

const tableEvents = "account_events"
