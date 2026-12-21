package verify

// TableEventOrder holds one row per account with events: the address, the
// number of events and their ids in stored order. Rows of account_events are
// compared as a set; this table is what notices the same events in another
// order, which a reader of the store sees.
const TableEventOrder = "(event order)"

// TableTokens is the table of the token registry.
const TableTokens = "tokens"

// Columns names, per table, the values of a row in the order the row
// decoder emits them. The names are those of the Splits dump; the tables in
// parentheses have no counterpart there.
var Columns = map[string][]string{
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
	TableTokens:                    {"id", "symbol", "decimals"},
	TableEvents: {
		"id", "event_type", "account", "timestamp", "upstream_account", "upstream_event_id",
		"log_index", "transaction", "data", "block",
	},
	"calls":                       {"id", "to", "data", "value", "event", "block"},
	"pass_through_funds_balances": {"id", "token", "amount", "pass_through_funds_event", "block"},
	"swap_diversifier_funds_balances": {
		"id", "input_token", "input_amount", "output_token", "output_amount",
		"owner_swap_diversifier_funds_event", "block",
	},
	TableRelations:  {"address", "role", "contract", "idx", "ownership", "since_block"},
	TableContracts:  {"address", "type", "created_block"},
	TableEventOrder: {"account", "events", "ids"},
	TableFeed:       {"contract", "account_type", "timestamp", "log_index", "event"},
}

// keyColumns is the number of leading columns that identify a row of a
// table. Two rows with the same key that differ elsewhere are one changed
// row rather than a missing and an extra one.
func keyColumns(table string) int {
	switch table {
	case TableRelations:
		// A relation is keyed by address, role, contract and index.
		return 4
	case TableEvents:
		// An event id is unique per account, not per chain: both sides of a
		// transfer can carry the same id.
		return 3
	default:
		return 1
	}
}

// columnIndex returns the position of a column in a table's rows.
func columnIndex(table, column string) (int, bool) {
	for i, name := range Columns[table] {
		if name == column {
			return i, true
		}
	}

	return 0, false
}
