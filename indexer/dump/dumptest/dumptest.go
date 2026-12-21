// Package dumptest builds dumps in the text form pg_restore writes, for the
// tests of the packages that read one.
package dumptest

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/pk910/splits-explorer/indexer/chain"
)

// Addr returns a made-up address.
func Addr(n int) string { return fmt.Sprintf("0x%040x", n) }

// Tx returns a made-up transaction hash.
func Tx(n int) string { return fmt.Sprintf("0x%064x", n) }

const (
	// Zero is the zero address.
	Zero = "0x0000000000000000000000000000000000000000"
	// Null is a NULL column.
	Null = `\N`
)

// Dump collects the COPY text of a dump.
type Dump struct {
	out bytes.Buffer
	vid int
}

// Table writes one COPY block of chain xdai. Rows list their values without
// vid, _gs_chain and _gs_gid.
func (d *Dump) Table(name, cols string, rows ...[]string) {
	fmt.Fprintf(&d.out, "COPY public.%s (vid, %s, _gs_chain, _gs_gid) FROM stdin;\n", name, cols)

	for _, row := range rows {
		d.vid++
		fmt.Fprintf(&d.out, "%d\t%s\txdai\tgid%d\n", d.vid, strings.Join(row, "\t"), d.vid)
	}

	d.out.WriteString("\\.\n\n")
}

// Row is one row of a table.
func Row(values ...string) []string { return values }

// The addresses of the dump Build returns.
var (
	User1         = Addr(0x101)
	User2         = Addr(0x102)
	User3         = Addr(0x103)
	Split1        = Addr(0x201)
	Split2        = Addr(0x202)
	Liquid1       = Addr(0x301)
	Waterfall1    = Addr(0x401)
	LostWaterfall = Addr(0x402)
	Vesting1      = Addr(0x501)
	Swapper1      = Addr(0x601)
	Wallet1       = Addr(0x701)
	Oracle1       = Addr(0x801)
	Oracle2       = Addr(0x802)
	Token1        = Addr(0xa01)
	Token2        = Addr(0xa02)
	Elsewhere     = Addr(0xb01)
)

// Build returns the COPY text of a small dump of chain xdai that has every
// table and the irregularities of the real one.
func Build() ([]byte, error) {
	cfg, err := chain.LoadConfig("xdai")
	if err != nil {
		return nil, err
	}

	mainAddress, _, _ := cfg.Address(chain.SourceSplitMain)
	warehouseAddress, _, _ := cfg.Address(chain.SourceSplitsWarehouse)
	splitMain, warehouse := "0x"+hex.EncodeToString(mainAddress), "0x"+hex.EncodeToString(warehouseAddress)

	d := &Dump{}
	d.out.WriteString("--\n-- PostgreSQL database dump\n--\n\n")

	sse, de, we, ct := "sse-"+Tx(1)+"-5", "de-"+Tx(2)+"-7", "we-"+Tx(3)+"-9-"+User1, "ct-"+Tx(4)+"-2"
	wte := "wte-" + Tx(5) + "-1"

	d.Table("account_events",
		`block_range, id, event_type, account, "timestamp", upstream_account, upstream_event_id, log_index, transaction, data`,
		// Derived events stand before and after their upstream event.
		Row("[100,)", "add-"+sse+"-"+User1+"-0", "recipientAddedEvent", User1, "1700000100", Split1, sse, "5",
			Tx(1), `{"ownership":"600000","totalAllocation":"1000000","idx":"0"}`),
		Row("[100,)", sse, "setSplitEvent", Split1, "1700000100", Null, Null, "5", Tx(1), `{"type":"create"}`),
		Row("[100,)", "add-"+sse+"-"+User2+"-1", "recipientAddedEvent", User2, "1700000100", Split1, sse, "5",
			Tx(1), `{"ownership":"400000","totalAllocation":"1000000","idx":"1"}`),
		Row("[110,)", de, "distributionEvent", Split1, "1700000110", Null, Null, "7", Tx(2),
			`{"token":"`+Token1+`","amount":"1010","distributor":"`+User3+`"}`),
		Row("[110,)", "rec-"+de+"-"+User1, "receiveDistributionEvent", User1, "1700000110", Split1, de, "7",
			Tx(2), `{"token":"`+Token1+`","amount":"600"}`),
		Row("[110,)", "rec-"+de+"-"+User2, "receiveDistributionEvent", User2, "1700000110", Split1, de, "7",
			Tx(2), `{"token":"`+Token1+`","amount":"400"}`),
		Row("[110,)", "d-"+de+"-"+User3, "distributeDistributionEvent", User3, "1700000110", Split1, de, "7",
			Tx(2), `{"token":"`+Token1+`","amount":"10"}`),
		Row("[120,)", we, "withdrawalEvent", User1, "1700000120", Null, Null, "9", Tx(3), Null),
		Row("[120,)", "t-"+we+"-"+Token1, "tokenWithdrawalEvent", User1, "1700000120", Null, we, "9", Tx(3),
			`{"token":"`+Token1+`","amount":"600"}`),
		Row("[130,)", ct, "controlTransferEvent", Split1, "1700000130", Null, Null, "2", Tx(4),
			`{"type":"transfer"}`),
		Row("[130,)", "fu-"+ct+"-"+User1, "fromUserControlTransferEvent", User1, "1700000130", Split1, ct,
			"2", Tx(4), Null),
		Row("[130,)", "tu-"+ct+"-"+User2, "toUserControlTransferEvent", User2, "1700000130", Split1, ct, "2",
			Tx(4), Null),
		// Transfers inside the warehouse have no line.
		Row("[140,)", wte, "warehouseTransferEvent", User1, "1700000140", Null, Null, "1", Tx(5),
			`{"amount":"5"}`),
		Row("[140,)", "wrte-"+Tx(5)+"-1", "warehouseReceivedTransferEvent", User2, "1700000140", Null, wte,
			"1", Null, Null),
		Row("[150,)", "wfe-"+Tx(6)+"-3", "waterfallFundsEvent", Waterfall1, "1700000150", Null, Null, "3",
			Tx(6), `{"amount":"70"}`),
		Row("[155,)", "wfe-"+Tx(10)+"-3", "waterfallFundsEvent", LostWaterfall, "1700000155", Null, Null, "3",
			Tx(10), `{"amount":"1"}`),
		// A row that was removed, a type nobody knows, an upstream event
		// the dump does not have.
		Row("[150,160)", "dpe-"+Tx(7)+"-1", "distributionPausedEvent", Split1, "1700000150", Null, Null, "1",
			Tx(7), `{"paused":"true"}`),
		Row("[151,)", "x-"+Tx(8)+"-1", "somethingNewEvent", Split1, "1700000151", Null, Null, "1", Tx(8), Null),
		Row("[152,)", "rec-de-"+Tx(9)+"-4-"+User3, "receiveDistributionEvent", User3, "1700000152", Split2,
			"de-"+Tx(9)+"-4", "4", Tx(9), `{"token":"`+Zero+`","amount":"1"}`),
	)

	d.Table("accounts", "block_range, id, type, created_block, latest_block, latest_activity",
		Row("[100,)", User1, "user", "100", "130", "1700000130"),
		Row("[100,)", User2, "user", "100", "130", "1700000130"),
		Row("[110,)", User3, "user", "110", "152", "1700000152"),
		Row("[130,)", Split1, "split", "100", "130", "1700000130"),
		Row("[90,)", Split2, "splitV2", "90", "90", "1700000090"),
		Row("[90,)", Liquid1, "liquidSplit", "90", "90", "1700000090"),
		Row("[150,)", Waterfall1, "waterfall", "80", "150", "1700000150"),
		Row("[81,)", LostWaterfall, "waterfall", "81", "155", "1700000155"),
		Row("[70,)", Vesting1, "vesting", "70", "70", "1700000070"),
		Row("[60,)", Swapper1, "swapper", "60", "60", "1700000060"),
		Row("[50,)", Wallet1, "passThroughWallet", "50", "50", "1700000050"),
		Row("[40,)", Oracle2, "user", "40", "40", "1700000040"),
		Row("[40,)", Addr(0xfff), "robot", "40", "40", "1700000040"),
	)

	d.Table("splits",
		"block_range, id, account, parent_entity_type, controller, distributor_fee, new_potential_controller, "+
			"distributions_paused, distribute_direction, creator, salt",
		Row("[130,)", Split1, Split1, Null, User2, "10000", Zero, "f", "pull", User1, Null),
		Row("[90,)", Split2, Split2, "liquidSplit", Zero, "0", Zero, "f", "push", Liquid1, Null),
	)
	d.Table("split_recipients", "block_range, id, split, idx, account, ownership",
		Row("[100,)", Split1+"-"+User1+"-0", Split1, "0", User1, "600000"),
		Row("[100,)", Split1+"-"+User2+"-1", Split1, "1", User2, "400000"),
		Row("[95,100)", Split1+"-"+User3+"-1", Split1, "1", User3, "400000"),
		Row("[100,)", Elsewhere+"-"+User2+"-1", Elsewhere, "1", User2, "5"),
	)
	d.Table("liquid_splits",
		"block_range, id, account, parent_entity_type, distributor_fee, split, is_factory_generated",
		Row("[90,)", Liquid1, Liquid1, Null, "0", Split2, "t"),
	)
	d.Table("holders", "block_range, id, liquid_split, account, ownership",
		Row("[91,)", Liquid1+"-"+User1, Liquid1, User1, "1000"),
		Row("[92,)", Liquid1+"-"+User2, Liquid1, User2, "0"),
		Row("[91,93)", Liquid1+"-"+User3, Liquid1, User3, "7"),
	)
	d.Table("waterfall_modules",
		"block_range, id, account, parent_entity_type, token, total_claimed_amount, non_waterfall_recipient",
		Row("[150,)", Waterfall1, Waterfall1, "recoup", Token1, "70", User3),
		Row("[81,82)", LostWaterfall, LostWaterfall, Null, Token2, "0", Zero),
	)
	d.Table("waterfall_tranches", "block_range, id, account, start_amount, size, claimed_amount, recipient",
		Row("[150,)", Waterfall1+"-0", Waterfall1, "0", "100", "70", User1),
		Row("[80,)", Waterfall1+"-1", Waterfall1, "100", Null, "0", User2),
		Row("[81,)", LostWaterfall+"-0", LostWaterfall, "0", Null, "0", User2),
	)
	d.Table("vesting_modules", "block_range, id, account, parent_entity_type, vesting_period, beneficiary",
		Row("[70,)", Vesting1, Vesting1, Null, "3600", User1),
	)
	d.Table("vesting_streams",
		"block_range, id, stream_id, token, total_amount, start_time, account, claimed_amount",
		Row("[71,)", Vesting1+"-1", "1", Token2, "50", "1700000071", Vesting1, "5"),
		Row("[70,)", Vesting1+"-0", "0", Token1, "40", "1700000070", Vesting1, "0"),
	)
	d.Table("swappers",
		"block_range, id, account, parent_entity_type, owner, paused, beneficiary, token_to_beneficiary, "+
			"default_scaled_offer_factor, oracle",
		Row("[65,)", Swapper1, Swapper1, "diversifier", Wallet1, "f", User1, Token1, "990000", Oracle1),
	)
	d.Table("swapper_pair_overrides", "block_range, id, swapper, base, quote, scaled_offer_factor",
		Row("[60,)", Swapper1+"-"+Token2+"-"+Token1, Swapper1, Token2, Token1, "980000"),
	)
	d.Table("swap_balances", "block_range, id, swapper, input_token, input_amount, output_token, output_amount",
		Row("[61,)", Swapper1+"-"+Token2+"-"+Token1, Swapper1, Token2, "8", Token1, "16"),
		Row("[62,)", Swapper1+"-"+Token2+"-"+Zero, Swapper1, Token2, "2", Zero, "3"),
	)
	d.Table("pass_through_wallets", "block_range, id, account, parent_entity_type, owner, paused, pass_through_account",
		Row("[50,)", Wallet1, Wallet1, "diversifier", User2, "t", Split1),
	)
	d.Table("pass_through_wallet_swap_balances", "block_range, id, input_token, input_amount, pass_through_wallet",
		Row("[51,)", Wallet1+"-"+Token1, Token1, "9", Wallet1),
	)
	d.Table("pass_through_wallet_swap_balance_outputs",
		"block_range, id, token, amount, pass_through_wallet_swap_balance",
		Row("[51,)", Wallet1+"-"+Token1+"-"+Token2, Token2, "18", Wallet1+"-"+Token1),
	)
	d.Table("uniswap_v3twap_oracles",
		"block_range, id, type, created_block, latest_block, latest_activity, owner, paused, default_period",
		Row("[30,)", Oracle1, "uniswapV3TWAP", "30", "30", "1700000030", User1, "f", "1800"),
	)
	d.Table("uniswap_v3twap_pair_details", "block_range, id, oracle, base, quote, pool, fee, period",
		Row("[31,)", Oracle1+"-"+Token1+"-"+Token2, Oracle1, Token1, Token2, `\\x`+User3[2:], "500", "0"),
	)
	d.Table("unknown_oracles", "block_range, id, type, created_block, latest_block, latest_activity",
		Row("[32,)", Oracle1, "unknown", Null, Null, Null),
		Row("[33,)", Oracle2, "unknown", Null, Null, Null),
	)

	amounts := "block_range, id, token, amount, account, contract"
	amount := func(prefix, block, contract, token, account, value string) []string {
		return Row("["+block+",)", prefix+"-"+contract+"-"+token+"-"+account, token, value, account, contract)
	}

	d.Table("contract_account_earnings", amounts,
		amount("e", "110", Split1, Token1, User1, "600"),
		amount("e", "110", Split1, Token1, User2, "400"),
		amount("e", "96", Split1, Token2, User3, "-4"),
		amount("e", "150", Waterfall1, Token1, User1, "70"),
		amount("e", "93", Split2, Token1, User3, "9"),
		amount("e", "94", Split2, Token1, Split2+"-"+User1+"-0", "9"),
	)
	d.Table("contract_account_withdrawals", amounts,
		amount("w", "120", splitMain, Token1, User1, "600"),
	)
	d.Table("contract_account_balances", amounts,
		amount("b", "121", splitMain, Token1, User1, "0"),
		amount("b", "122", warehouse, Token2, User1, "44"),
		amount("b", "123", Elsewhere, Token2, User1, "1"),
	)
	d.Table("contract_account_deposits", amounts,
		amount("d", "124", warehouse, Token2, User1, "44"),
	)
	d.Table("token_distributions", "block_range, id, amount, token, account",
		Row("[110,)", "d-"+Split1+"-"+Token1, "1010", Token1, Split1),
		Row("[94,)", "d-"+Split2+"-"+Token1, "9", Token1, Split2),
	)
	d.Table("tokens", "block, id, symbol, decimals",
		Row("100", Token1, "ONE", "18"),
		Row("100", Token2, Null, Null),
	)
	d.Table("transactions", "block, id, distribution_events, set_split_events, withdraw_events",
		Row("200", Tx(1), Null, Null, Null),
	)

	return d.out.Bytes(), nil
}
