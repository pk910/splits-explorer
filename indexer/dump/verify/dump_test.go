package verify_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/dump/importer"
	"github.com/pk910/splits-explorer/indexer/dump/verify"
	"github.com/pk910/splits-explorer/indexer/feed"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// The tests in this file import a small hand-written dump that has every
// table and every irregularity found in the real one, and check that
// "verify dump" accepts the result and notices when either side changes.

func addr(n int) string { return fmt.Sprintf("0x%040x", n) }

func tx(n int) string { return fmt.Sprintf("0x%064x", n) }

const zero = "0x0000000000000000000000000000000000000000"

type dump struct {
	out bytes.Buffer
	vid int
}

// table writes one COPY block. Each row lists its values without vid,
// _gs_chain and _gs_gid; the chain is the row's first value.
func (d *dump) table(name, cols string, rows ...[]string) {
	fmt.Fprintf(&d.out, "COPY public.%s (vid, %s, _gs_chain, _gs_gid) FROM stdin;\n", name, cols)

	for _, row := range rows {
		d.vid++
		fmt.Fprintf(&d.out, "%d\t%s\t%s\tgid%d\n", d.vid, strings.Join(row[1:], "\t"), row[0], d.vid)
	}

	d.out.WriteString("\\.\n\n")
}

func r(values ...string) []string { return values }

const n = `\N`

// Addresses of the fixture.
var (
	user1, user2, user3 = addr(0x101), addr(0x102), addr(0x103)
	split1, split2      = addr(0x201), addr(0x202)
	waterfall1          = addr(0x301)
	lostWaterfall       = addr(0x302)
	vesting1            = addr(0x401)
	liquid1             = addr(0x501)
	swapper1            = addr(0x601)
	wallet1             = addr(0x701)
	uniOracle           = addr(0x801)
	clOracle            = addr(0x802)
	unknownOracle       = addr(0x803)
	splitMain           = addr(0x901)
	warehouse           = addr(0x902)
	token1, token2      = addr(0xa01), addr(0xa02)
)

func buildDump() *dump {
	d := &dump{}
	d.out.WriteString("--\n-- PostgreSQL database dump\n--\n\nSET statement_timeout = 0;\n\n")

	// Derived events sorted before and after their upstream event on purpose.
	sse, de, we, ct := "sse-"+tx(1)+"-5", "de-"+tx(2)+"-7", "we-"+tx(3)+"-9-"+user1, "ct-"+tx(4)+"-2"
	wte, ptfe, osdfe := "wte-"+tx(5)+"-1", "ptfe-"+tx(6)+"-3", "osdfe-"+tx(7)+"-4"
	wece, rnwfe := "wece-"+tx(8)+"-6", "rnwfe-"+tx(9)+"-8"
	recRnwfe := "rec-" + rnwfe + "-" + user2
	swapBalanceID := osdfe + "-" + swapper1 + "-" + token1 + "-" + token2

	events := make([][]string, 0, 64)
	events = append(events, [][]string{
		r("xdai", "[100,)", sse, "setSplitEvent", split1, "1700000100", n, n, "5", tx(1), `{"type":"create"}`),
		r("xdai", "[100,)", "add-"+sse+"-"+user1+"-0", "recipientAddedEvent", user1, "1700000100",
			split1, sse, "5", tx(1), `{"ownership":"600000","totalAllocation":"1000000","idx":"0"}`),
		r("xdai", "[100,)", "add-"+sse+"-"+user2+"-1", "recipientAddedEvent", user2, "1700000100",
			split1, sse, "5", tx(1), `{"ownership":"400000","totalAllocation":"1000000","idx":"1"}`),
		r("xdai", "[110,)", de, "distributionEvent", split1, "1700000110", zero, n, "7", tx(2),
			`{"token":"`+token1+`","amount":"1000","distributor":"`+zero+`"}`),
		r("xdai", "[110,)", "rec-"+de+"-"+user1, "receiveDistributionEvent", user1, "1700000110",
			split1, de, "7", tx(2), `{"token":"`+token1+`","amount":"600"}`),
		r("xdai", "[110,)", "rec-"+de+"-"+user2, "receiveDistributionEvent", user2, "1700000110",
			split1, de, "7", tx(2), `{"token":"`+token1+`","amount":"400"}`),
		r("xdai", "[110,)", "d-"+de+"-"+user3, "distributeDistributionEvent", user3, "1700000110",
			split1, de, "7", tx(2), `{"token":"`+token1+`","amount":"0"}`),
		r("xdai", "[120,)", we, "withdrawalEvent", user1, "1700000120", n, n, "9", tx(3), n),
		r("xdai", "[120,)", "t-"+we+"-"+token1, "tokenWithdrawalEvent", user1, "1700000120", n, we,
			"9", tx(3), `{"token":"`+token1+`","amount":"600"}`),
		r("xdai", "[120,)", "t-"+we+"-"+token2, "tokenWithdrawalEvent", user1, "1700000120", n, we,
			"9", tx(3), `{"token":"`+token2+`","amount":"7"}`),
		r("xdai", "[130,)", ct, "controlTransferEvent", split1, "1700000130", n, n, "2", tx(4),
			`{"type":"transfer"}`),
		r("xdai", "[130,)", "fu-"+ct+"-"+user1, "fromUserControlTransferEvent", user1, "1700000130",
			split1, ct, "2", tx(4), n),
		r("xdai", "[130,)", "tu-"+ct+"-"+user2, "toUserControlTransferEvent", user2, "1700000130",
			split1, ct, "2", tx(4), n),
		// Dropped by the default event policy, with their derived event.
		r("xdai", "[140,)", wte, "warehouseTransferEvent", user1, "1700000140", n, n, "1", tx(5),
			`{"caller":"`+user1+`","amount":"5"}`),
		r("xdai", "[140,)", "wrte-"+tx(5)+"-1", "warehouseReceivedTransferEvent", user2, "1700000140",
			n, wte, "1", n, n),
		r("xdai", "[150,)", ptfe, "passThroughFundsEvent", wallet1, "1700000150", n, n, "3", tx(6), n),
		r("xdai", "[150,)", "rec-"+ptfe, "receivePassThroughFundsEvent", user3, "1700000150", wallet1,
			ptfe, "3", tx(6), n),
		r("xdai", "[160,)", osdfe, "ownerSwapDiversifierFundsEvent", wallet1, "1700000160", n, n, "4",
			tx(7), n),
		r("xdai", "[160,)", "rec-"+swapBalanceID, "receiveOwnerSwappedDiversifierFundsEvent", user2,
			"1700000160", wallet1, n, "4", n, `{"swapDiversifierFundsBalance":"`+swapBalanceID+`"}`),
		r("xdai", "[170,)", wece, "walletExecCallEvent", split2, "1700000170", user1, n, "6", tx(8), n),
		// A pair that names each other as upstream event.
		r("xdai", "[180,)", rnwfe, "recoverNonWaterfallFundsEvent", waterfall1, "1700000180", user2,
			recRnwfe, "8", tx(9), `{"amount":"5","nonWaterfallToken":"`+token2+`"}`),
		r("xdai", "[180,)", recRnwfe, "receiveNonWaterfallFundsEvent", user2, "1700000180",
			waterfall1, rnwfe, "8", tx(9), n),
		// Irregular rows: an id that is not in parts, data that is not a
		// flat object of strings, an empty object, an upstream event the
		// dump does not have, and a log index that is not the id's number.
		r("xdai", "[190,)", "legacy-event-1", "setSplitEvent", split2, "1700000190", n, n, "0", tx(10),
			`{"type": "create", "n": 1}`),
		r("xdai", "[191,)", "dpe-"+tx(11)+"-1", "distributionPausedEvent", split2, "1700000191", n, n,
			"1", tx(11), `{}`),
		r("xdai", "[192,)", "rec-de-"+tx(12)+"-4-"+user3, "receiveDistributionEvent", user3,
			"1700000192", split2, "de-"+tx(12)+"-4", "4", tx(12), `{"token":"`+zero+`","amount":"1"}`),
		r("xdai", "[193,)", "dfe-"+tx(13)+"-3", "distributionFeeUpdatedEvent", split2, "1700000193",
			user1, n, "33", tx(14), `{"distributorFee":"0"}`),
		// Another chain: must not mix with the first.
		r("bsc", "[5,)", "sse-"+tx(1)+"-5", "setSplitEvent", split1, "1700000005", n, n, "5", tx(1),
			`{"type":"create"}`),
	}...)

	// Enough plain events on one account to fill several chunks when the
	// chunk size is small.
	for i := range 25 {
		events = append(events, r("xdai", fmt.Sprintf("[%d,)", 300+i),
			fmt.Sprintf("dfe-%s-%d", tx(100+i), i), "distributionFeeUpdatedEvent", split1,
			fmt.Sprint(1700000300+i), user1, n, fmt.Sprint(i), tx(100+i),
			fmt.Sprintf(`{"distributorFee":"%d"}`, i)))
	}

	d.table("account_events",
		`block_range, id, event_type, account, "timestamp", upstream_account, upstream_event_id, `+
			`log_index, transaction, data`, events...)

	accounts := [][]string{
		r("xdai", "[1,)", user1, "user", "1", "190", "1700000190"),
		r("xdai", "[1,)", user2, "user", "1", "180", "1700000180"),
		r("xdai", "[2,)", user3, "user", "2", "192", "1700000192"),
		r("xdai", "[100,)", split1, "split", "100", "324", "1700000324"),
		r("xdai", "[90,95)", split1, "user", "90", "90", "1700000090"),
		r("xdai", "[170,)", split2, "splitV2o2", "170", "193", "1700000193"),
		r("xdai", "[50,)", waterfall1, "waterfall", "50", "180", "1700000180"),
		r("xdai", "[51,)", vesting1, "vesting", "51", "51", "1700000051"),
		r("xdai", "[52,)", liquid1, "liquidSplit", "52", "52", "1700000052"),
		r("xdai", "[53,)", swapper1, "swapper", "53", "53", "1700000053"),
		r("xdai", "[54,)", wallet1, "passThroughWallet", "54", "160", "1700000160"),
		r("bsc", "[5,)", split1, "split", "5", "5", "1700000005"),
		r("bsc", "[5,)", user1, "user", "5", "5", "1700000005"),
	}
	d.table("accounts", "block_range, id, type, created_block, latest_block, latest_activity",
		accounts...)

	d.table("basic_contracts", "block_range, id, account, parent_entity_type",
		r("xdai", "[10,)", splitMain, splitMain, n),
		r("xdai", "[11,)", warehouse, warehouse, "recoup"))

	d.table("calls", `block, id, "to", data, value, event`,
		r("xdai", "170", tx(8)+"-"+token1+"-0", `\\x`+token1[2:], `\\xa9059cbb00`, "0", wece),
		r("xdai", "170", tx(8)+"-"+token2+"-1", `\\x`+token2[2:], `\\x`, "12", wece))

	d.table("chainlink_feeds",
		"block_range, id, chainlink_pair_detail, aggregator_v3, decimals, stale_after, mul",
		r("xdai", "[60,)", clOracle+"-"+token1+"-"+token2+"-"+addr(0xb01),
			clOracle+"-"+token1+"-"+token2, `\\x`+addr(0xb01)[2:], "8", "3600", "t"),
		r("xdai", "[60,)", clOracle+"-"+token1+"-"+token2+"-"+addr(0xb02),
			clOracle+"-"+token1+"-"+token2, `\\x`+addr(0xb02)[2:], "18", "86400", "f"))

	d.table("chainlink_oracles",
		"block_range, id, type, created_block, latest_block, latest_activity, owner, paused, sequencer_feed",
		r("xdai", "[60,)", clOracle, "chainlink", "60", "60", "1700000060", user1, "f", `\\x`+addr(0xb03)[2:]),
		r("xdai", "[61,)", addr(0x804), "chainlink", n, n, n, n, n, n))

	d.table("chainlink_pair_details", "block_range, id, oracle, base, quote, inverted",
		r("xdai", "[60,)", clOracle+"-"+token1+"-"+token2, clOracle, token1, token2, "t"))

	d.table("contract_account_balances", "block_range, id, token, amount, account, contract",
		r("xdai", "[110,)", "b-"+splitMain+"-"+token1+"-"+user1, token1, "600", user1, splitMain),
		r("xdai", "[110,)", "b-"+splitMain+"-"+token1+"-"+user2, token1, "0", user2, splitMain),
		// The subgraph lets the zero address's warehouse balance go negative.
		r("xdai", "[140,)", "b-"+warehouse+"-"+token1+"-"+zero, token1, "-123456789012345678901234567890",
			zero, warehouse))

	d.table("contract_account_deposits", "block_range, id, token, amount, account, contract",
		r("xdai", "[141,)", "d-"+warehouse+"-"+token1+"-"+user1, token1, "5", user1, warehouse))

	// The subgraph files the earnings of push-split recipients under the
	// recipient entity's id instead of an address.
	rawAccount := split2 + "-" + user3 + "-0"
	d.table("contract_account_earnings", "block_range, id, token, amount, account, contract",
		r("xdai", "[110,)", "e-"+split1+"-"+token1+"-"+user1, token1, "600", user1, split1),
		r("xdai", "[171,)", "e-"+split2+"-"+token1+"-"+rawAccount, token1, "9", rawAccount, split2),
		r("xdai", "[171,)", "e-"+split2+"-"+token1+"-"+user3, token1, "1", user3, split2))

	d.table("contract_account_withdrawals", "block_range, id, token, amount, account, contract",
		r("xdai", "[120,)", "w-"+splitMain+"-"+token1+"-"+user1, token1, "600", user1, splitMain),
		r("xdai", "[171,)", "w-"+split2+"-"+token1+"-"+rawAccount, token1, "9", rawAccount, split2))

	d.table("holders", "block_range, id, liquid_split, account, ownership",
		r("xdai", "[52,)", liquid1+"-"+user1, liquid1, user1, "980000"),
		r("xdai", "[52,)", liquid1+"-"+user2, liquid1, user2, "20000"),
		r("xdai", "[52,60)", liquid1+"-"+user3, liquid1, user3, "1"))

	d.table("liquid_splits",
		"block_range, id, account, parent_entity_type, distributor_fee, split, is_factory_generated",
		r("xdai", "[52,)", liquid1, liquid1, n, "10000", split1, "t"))

	d.table("pass_through_funds_balances", "block, id, token, amount, pass_through_funds_event",
		r("xdai", "150", ptfe+"-"+token1, token1, "77", ptfe),
		r("xdai", "150", ptfe+"-"+token2, token2, "0", ptfe))

	d.table("pass_through_wallet_swap_balance_outputs",
		"block_range, id, token, amount, pass_through_wallet_swap_balance",
		r("xdai", "[160,)", wallet1+"-"+token1+"-"+token2, token2, "33", wallet1+"-"+token1))

	d.table("pass_through_wallet_swap_balances",
		"block_range, id, input_token, input_amount, pass_through_wallet",
		r("xdai", "[160,)", wallet1+"-"+token1, token1, "44", wallet1))

	d.table("pass_through_wallets",
		"block_range, id, account, parent_entity_type, owner, paused, pass_through_account",
		r("xdai", "[54,)", wallet1, wallet1, "diversifier", user1, "f", user3))

	recipients := [][]string{
		r("xdai", "[100,)", split1+"-"+user1+"-0", split1, "0", user1, "600000"),
		r("xdai", "[100,)", split1+"-"+user2+"-1", split1, "1", user2, "400000"),
		r("xdai", "[100,105)", split1+"-"+user3+"-2", split1, "2", user3, "1"),
		r("xdai", "[170,)", split2+"-"+user3+"-0", split2, "0", user3, "1000000"),
		r("bsc", "[5,)", split1+"-"+user1+"-0", split1, "0", user1, "1000000"),
		// The dump has no splits row for this split.
		r("xdai", "[200,)", addr(0x2ff)+"-"+user1+"-0", addr(0x2ff), "0", user1, "1000000"),
	}
	d.table("split_recipients", "block_range, id, split, idx, account, ownership", recipients...)

	d.table("splits",
		"block_range, id, account, parent_entity_type, controller, distributor_fee, "+
			"new_potential_controller, distributions_paused, distribute_direction, creator, salt",
		r("xdai", "[130,)", split1, split1, n, user2, "10000", user3, "f", "pull", zero, n),
		r("xdai", "[170,)", split2, split2, "liquidSplit", zero, "0", zero, "t", "push", user1, tx(0xabc)),
		r("bsc", "[5,)", split1, split1, n, zero, "0", zero, "f", "pull", zero, n))

	d.table("swap_balances",
		"block_range, id, swapper, input_token, input_amount, output_token, output_amount",
		r("xdai", "[53,)", swapper1+"-"+token1+"-"+token2, swapper1, token1, "10", token2, "9"))

	d.table("swap_diversifier_funds_balances",
		"block, id, input_token, input_amount, output_token, output_amount, "+
			"owner_swap_diversifier_funds_event",
		r("xdai", "160", swapBalanceID, token1, "100", token2, "99", osdfe))

	d.table("swapper_pair_overrides", "block_range, id, swapper, base, quote, scaled_offer_factor",
		r("xdai", "[53,)", swapper1+"-"+token1+"-"+token2, swapper1, token1, token2, "990000"))

	d.table("swappers",
		"block_range, id, account, parent_entity_type, owner, paused, beneficiary, "+
			"token_to_beneficiary, default_scaled_offer_factor, oracle",
		r("xdai", "[53,)", swapper1, swapper1, n, user1, "f", user2, token2, "990000", uniOracle))

	d.table("token_distributions", "block_range, id, amount, token, account",
		r("xdai", "[110,)", "d-"+split1+"-"+token1, "1000", token1, split1))

	d.table("tokens", "block, id, symbol, decimals",
		r("xdai", "100", token1, "TKN", "18"),
		r("xdai", "101", token2, n, n),
		r("bsc", "5", token1, "Tab\\tbed", "6"))

	d.table("transactions", "block, id, distribution_events, set_split_events, withdraw_events",
		r("xdai", "100", tx(1), "{}", "{"+sse+"}", "{}"),
		r("xdai", "999", tx(2), "{"+de+"}", "{}", "{}"))

	d.table("uniswap_v3twap_oracles",
		"block_range, id, type, created_block, latest_block, latest_activity, owner, paused, default_period",
		r("xdai", "[55,)", uniOracle, "uniswapV3TWAP", "55", "55", "1700000055", user1, "f", "1800"))

	d.table("uniswap_v3twap_pair_details", "block_range, id, oracle, base, quote, pool, fee, period",
		r("xdai", "[55,)", uniOracle+"-"+token1+"-"+token2, uniOracle, token1, token2,
			`\\x`+addr(0xc01)[2:], "500", "0"))

	d.table("unknown_oracles",
		"block_range, id, type, created_block, latest_block, latest_activity",
		r("xdai", "[56,)", unknownOracle, "unknown", n, n, n))

	d.table("vesting_modules", "block_range, id, account, parent_entity_type, vesting_period, beneficiary",
		r("xdai", "[51,)", vesting1, vesting1, n, "31536000", user1))

	d.table("vesting_streams",
		"block_range, id, stream_id, token, total_amount, start_time, account, claimed_amount",
		r("xdai", "[51,)", vesting1+"-1", "1", token1, "1000", "1700000051", vesting1, "10"),
		r("xdai", "[51,)", vesting1+"-0", "0", token2, "5", "1700000050", vesting1, "0"))

	d.table("warehouse_withdraw_configs", "block_range, id, account, incentive, paused",
		r("xdai", "[142,)", user1, user1, "25", "t"))

	d.table("waterfall_modules",
		"block_range, id, account, parent_entity_type, token, total_claimed_amount, non_waterfall_recipient",
		r("xdai", "[50,)", waterfall1, waterfall1, n, token1, "70", user2))

	d.table("waterfall_tranches", "block_range, id, account, start_amount, size, claimed_amount, recipient",
		r("xdai", "[50,)", waterfall1+"-0", waterfall1, "0", "100", "70", user1),
		r("xdai", "[50,)", waterfall1+"-1", waterfall1, "100", n, "0", user3),
		// The dump has no waterfall_modules row for this module.
		r("xdai", "[70,)", lostWaterfall+"-0", lostWaterfall, "0", n, "0", user1))

	return d
}

func quietLog() logrus.FieldLogger {
	log := logrus.New()
	log.SetOutput(io.Discard)

	return log
}

type fixture struct {
	st     store.Store
	report *importer.Report
	policy account.EventPolicy
}

func importDump(t *testing.T, text []byte, limits account.Limits, policy account.EventPolicy) *fixture {
	t.Helper()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	cfg := &importer.Config{
		WorkDir: t.TempDir(), Limits: limits, Events: policy, Workers: 4,
		SortMemoryBytes: 2048, RegistryRecordsPerChunk: 3,
	}

	report, err := importer.New(quietLog(), cfg, st).Run(context.Background(), bytes.NewReader(text))
	require.NoError(t, err)

	return &fixture{st: st, report: report, policy: policy}
}

func (f *fixture) verify(t *testing.T, text []byte, chains ...string) *verify.DumpResult {
	t.Helper()

	verifier := verify.New(quietLog(), &verify.Config{Events: f.policy, Chains: chains, Workers: 4}, f.st)

	result, err := verifier.Dump(context.Background(), bytes.NewReader(text))
	require.NoError(t, err)

	return result
}

func describe(result *verify.DumpResult) string {
	var out bytes.Buffer

	if err := result.WriteText(&out); err != nil {
		return err.Error()
	}

	return out.String()
}

func tableOf(t *testing.T, result *verify.DumpResult, table string) *verify.TableResult {
	t.Helper()

	const chainName = "xdai"

	for _, c := range result.Chains {
		if c.Chain != chainName {
			continue
		}

		for _, tr := range c.Tables {
			if tr.Table == table {
				return tr
			}
		}
	}

	require.Failf(t, "no such table in the result", "%s %s", chainName, table)

	return nil
}

func TestImportThenVerify(t *testing.T) {
	text := buildDump().out.Bytes()

	tests := []struct {
		name   string
		limits account.Limits
		policy account.EventPolicy
	}{
		{name: "default limits and policy", limits: account.DefaultLimits(),
			policy: account.DefaultEventPolicy()},
		{name: "tiny chunks", limits: account.Limits{EventsPerChunk: 3, RelationsPerChunk: 2,
			LargeStateBytes: 200, HeadTargetBytes: 600}, policy: account.DefaultEventPolicy()},
		{name: "everything stored as the dump has it", limits: account.DefaultLimits(),
			policy: account.EventPolicy{}},
		{name: "more types embedded only", limits: account.DefaultLimits(),
			policy: account.EventPolicy{EmbedOnly: []spxpb.AccountEventType{
				spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_TOKEN_WITHDRAWAL,
				spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECIPIENT_ADDED,
				spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_DISTRIBUTION,
			}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := importDump(t, text, tt.limits, tt.policy)
			result := f.verify(t, text)

			require.True(t, result.OK(), describe(result))
			require.Len(t, result.Chains, 2)

			for _, c := range result.Chains {
				assert.Zero(t, c.BadCopies)
				assert.Zero(t, c.UnpairedLinks)
				assert.Zero(t, c.Unreferenced)
			}

			// The two orphaned child rows are a class of their own, with the
			// relation each would have produced.
			assert.Equal(t, int64(1),
				tableOf(t, result, "split_recipients").NotStored[verify.ClassOrphan])
			assert.Equal(t, int64(1),
				tableOf(t, result, "waterfall_tranches").NotStored[verify.ClassOrphan])
			assert.Equal(t, int64(2),
				tableOf(t, result, verify.TableRelations).NotStored[verify.ClassOrphan])
			assert.Equal(t, int64(2),
				tableOf(t, result, "transactions").NotStored[verify.ClassTableNotImported])
			assert.Equal(t, int64(1),
				tableOf(t, result, "holders").NotStored[verify.ClassClosedRange])
			assert.Equal(t, int64(1),
				tableOf(t, result, "contract_account_earnings").NotStored[verify.ClassRecipientID])
			assert.Equal(t, int64(1),
				tableOf(t, result, "contract_account_withdrawals").NotStored[verify.ClassRecipientID])

			// The highest block of xdai sits in the transactions table.
			assert.Equal(t, uint64(999), result.Chains[1].CursorBlock)
			assert.Equal(t, uint64(5), result.Chains[0].CursorBlock)
		})
	}
}

func TestImportReport(t *testing.T) {
	d := buildDump()
	f := importDump(t, d.out.Bytes(), account.DefaultLimits(), account.DefaultEventPolicy())
	report := f.report

	assert.Equal(t, int64(d.vid), report.RowsInDump)
	require.Len(t, report.Chains, 2)

	xdai := report.Chains[1]
	require.Equal(t, "xdai", xdai.Name)
	assert.Equal(t, uint64(100), xdai.ChainID)
	assert.False(t, xdai.Frozen)

	assert.Equal(t, map[string]int64{"event type is not stored (event policy)": 2},
		xdai.RowsSkipped["account_events"])
	assert.Equal(t, map[string]int64{
		"closed block_range (row was replaced or removed)": 1,
		"parent row is missing":                            1,
	}, xdai.RowsSkipped["split_recipients"])
	assert.Equal(t, map[string]int64{"parent row is missing": 1}, xdai.RowsSkipped["waterfall_tranches"])
	assert.Equal(t, map[string]int64{"table is not imported": 2}, xdai.RowsSkipped["transactions"])
	assert.Equal(t, map[string]int64{"closed block_range (row was replaced or removed)": 1},
		xdai.RowsSkipped["accounts"])

	// One id is kept verbatim because it has no parts, one because the
	// number in it is not the row's log index.
	assert.Equal(t, map[string]int64{"legacy-event-N": 1, "dfe-TX-N": 1}, xdai.EventIDFallbacks)
	assert.Equal(t, int64(2), xdai.EventDataFallbacks)
	assert.Equal(t, map[string]int64{"receiveDistributionEvent": 1}, xdai.MissingUpstream)

	// split, splitV2o2, waterfall, vesting, liquid split, swapper, wallet.
	assert.Equal(t, int64(7), xdai.Contracts)
	assert.Equal(t, int64(2), xdai.Tokens)
	assert.Positive(t, xdai.Objects[importer.KindHead].Count)
	assert.Equal(t, int64(1), xdai.Objects[importer.KindCursor].Count)
	assert.Equal(t, 3, xdai.MaxChildren)

	var text bytes.Buffer

	require.NoError(t, report.WriteText(&text))
	assert.Contains(t, text.String(), "== xdai (chain 100) ==")
	assert.Contains(t, text.String(), "negative amount (contract_account_balances): 1")
	assert.Contains(t, text.String(), "largest heads:")

	totals := report.Totals()
	assert.Equal(t, xdai.Events+report.Chains[0].Events, totals.Events)
}

// What the importer writes for one address, read the way a client would.
func TestImportedAccountContent(t *testing.T) {
	text := buildDump().out.Bytes()
	f := importDump(t, text, account.DefaultLimits(), account.DefaultEventPolicy())
	ctx := context.Background()

	read := func(hexAddress string) *account.Snapshot {
		var address []byte

		_, err := fmt.Sscanf(hexAddress, "0x%x", &address)
		require.NoError(t, err)

		snap, err := account.Read(ctx, f.st, 100, address)
		require.NoError(t, err)

		return snap
	}

	events := func(snap *account.Snapshot) map[string]*spxpb.Event {
		out := make(map[string]*spxpb.Event, 8)

		require.NoError(t, snap.Events(ctx, func(e *spxpb.Event) error {
			out[e.ID()] = e

			return nil
		}))

		return out
	}

	// The split carries its recipients, its events carry their derived
	// events, and the open row won over the closed one.
	split := read(split1)
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, split.State.Type())
	require.Len(t, split.State.Split().GetRecipients(), 2)
	assert.Equal(t, uint32(1), split.State.Split().GetRecipients()[1].GetIdx())

	splitEvents := events(split)
	sse := splitEvents["sse-"+tx(1)+"-5"]
	require.NotNil(t, sse)
	require.Len(t, sse.GetChildren(), 2)
	assert.Equal(t, "add-sse-"+tx(1)+"-5-"+user1+"-0", sse.GetChildren()[0].ID())
	assert.NotEmpty(t, sse.GetChildren()[0].GetAccount())
	assert.Nil(t, sse.GetChildren()[0].GetUpstreamEvent())
	assert.Empty(t, sse.GetAccount(), "a top-level event has no account of its own")

	de := splitEvents["de-"+tx(2)+"-7"]
	require.Len(t, de.GetChildren(), 3)

	// A recipient: its relation, and its event with a copy of the upstream.
	recipient := read(user1)
	roles := make(map[spxpb.Role]int, 4)

	for _, rel := range recipient.Relations {
		roles[rel.GetRole()]++
	}

	assert.Equal(t, map[spxpb.Role]int{
		spxpb.Role_ROLE_RECIPIENT: 1, spxpb.Role_ROLE_TRANCHE_RECIPIENT: 1, spxpb.Role_ROLE_HOLDER: 1,
		spxpb.Role_ROLE_BENEFICIARY: 1, spxpb.Role_ROLE_OWNER: 2,
	}, roles)

	userEvents := events(recipient)
	received := userEvents["rec-de-"+tx(2)+"-7-"+user1]
	require.NotNil(t, received)
	require.NotNil(t, received.GetUpstreamEvent())
	assert.Equal(t, "de-"+tx(2)+"-7", received.GetUpstreamEvent().ID())
	assert.Empty(t, received.GetUpstreamEvent().GetChildren(), "the copy has no children")
	assert.Empty(t, received.GetUpstreamRawId())

	// Token withdrawals exist only inside their withdrawal event.
	withdrawal := userEvents["we-"+tx(3)+"-9-"+user1]
	require.NotNil(t, withdrawal)
	require.Len(t, withdrawal.GetChildren(), 2)
	assert.True(t, withdrawal.GetNoTransaction() == false)

	for id := range userEvents {
		assert.NotContains(t, id, "t-we-", "embedded-only event stored as an entry")
		assert.NotContains(t, id, "wte-", "dropped event stored")
	}

	// The swap balance an event refers to travels with it.
	second := events(read(user2))

	var referring *spxpb.Event

	for id, event := range second {
		if strings.HasPrefix(id, "rec-osdfe-") {
			referring = event
		}
	}

	require.NotNil(t, referring)
	require.Len(t, referring.GetSwapBalances(), 1)
	assert.Equal(t, []byte{99}, referring.GetSwapBalances()[0].GetOutputAmount())
	assert.True(t, referring.GetNoTransaction())

	// The negative balance.
	zeroAccount := read(zero)
	require.Len(t, zeroAccount.State.Amounts(), 1)
	assert.True(t, zeroAccount.State.Amounts()[0].GetNegative())

	// The amounts the subgraph filed under a recipient id are not stored.
	for _, amount := range read(user3).State.Amounts() {
		assert.NotEqual(t, []byte{9}, amount.GetAmount())
	}

	// Cursor, manifest and registries.
	cursor, err := registry.ReadCursor(ctx, f.st, 100)
	require.NoError(t, err)
	assert.Equal(t, uint64(999), cursor.Block)
	assert.Equal(t, uint64(1700000324), cursor.BlockTime, "the chain's latest activity in the dump")
	assert.Zero(t, cursor.Batch)

	manifest, err := registry.ReadManifest(ctx, f.st)
	require.NoError(t, err)
	require.Len(t, manifest.Chains, 2)
	assert.Equal(t, "bsc", manifest.Chains[0].Name)

	reg, err := registry.Load(ctx, f.st, 100, 0)
	require.NoError(t, err)
	// Seven contract accounts and three followed oracles.
	assert.Equal(t, 10, reg.ContractCount())
	assert.Equal(t, 2, reg.TokenCount())

	_, _, err = f.st.Get(ctx, spx.ContractsKey(100)+"/000000")
	require.NoError(t, err, "the registry was sealed into chunks of 3")
}

func TestVerifyNoticesDifferences(t *testing.T) {
	original := buildDump().out.Bytes()
	policy := account.DefaultEventPolicy()

	change := func(old, replacement string) []byte {
		require.Contains(t, string(original), old)

		return bytes.Replace(original, []byte(old), []byte(replacement), 1)
	}

	tests := []struct {
		name    string
		dump    []byte
		table   string
		missing int64
		extra   int64
	}{
		{name: "an amount", dump: change("\t600\t"+user1+"\t"+splitMain, "\t601\t"+user1+"\t"+splitMain),
			table: "contract_account_balances", missing: 1, extra: 1},
		{name: "the sign of an amount", dump: change("-123456789012345678901234567890",
			"123456789012345678901234567890"), table: "contract_account_balances", missing: 1, extra: 1},
		{name: "an event's data", dump: change(`{"type":"transfer"}`, `{"type":"cancel"}`),
			table: "account_events", missing: 1, extra: 1},
		{name: "an event's block", dump: change("[130,)\tct-", "[131,)\tct-"),
			table: "account_events", missing: 1, extra: 1},
		{name: "an embedded-only event", dump: change(`"amount":"7"}`, `"amount":"8"}`),
			table: "account_events", missing: 1, extra: 1},
		{name: "a token symbol", dump: change("\tTKN\t", "\tTKX\t"), table: "tokens", missing: 1, extra: 1},
		{name: "a call", dump: change(`\\xa9059cbb00`, `\\xa9059cbb01`), table: "calls", missing: 1, extra: 1},
		{name: "a recipient's share", dump: change("\t0\t"+user1+"\t600000", "\t0\t"+user1+"\t600001"),
			table: "split_recipients", missing: 1, extra: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := importDump(t, original, account.DefaultLimits(), policy)
			result := f.verify(t, tt.dump, "xdai")

			require.False(t, result.OK())
			require.Len(t, result.Chains, 1)

			table := tableOf(t, result, tt.table)
			assert.Equal(t, tt.missing, table.Missing, describe(result))
			assert.Equal(t, tt.extra, table.Extra, describe(result))
			assert.Len(t, table.MissingSamples, int(tt.missing))
			assert.Len(t, table.ExtraSamples, int(tt.extra))
			assert.Contains(t, describe(result), "only in store:")
		})
	}

	t.Run("a changed store", func(t *testing.T) {
		f := importDump(t, original, account.DefaultLimits(), policy)
		ctx := context.Background()

		var address []byte

		_, err := fmt.Sscanf(vesting1, "0x%x", &address)
		require.NoError(t, err)
		require.NoError(t, f.st.Delete(ctx, spx.HeadKey(100, address)))

		result := f.verify(t, original)
		require.False(t, result.OK())
		assert.Equal(t, int64(1), tableOf(t, result, "vesting_modules").Missing)
		assert.Equal(t, int64(2), tableOf(t, result, "vesting_streams").Missing)
		assert.True(t, result.Chains[0].OK(), "the other chain is untouched")
	})

	t.Run("a wrong cursor", func(t *testing.T) {
		f := importDump(t, original, account.DefaultLimits(), policy)
		require.NoError(t, registry.WriteCursor(context.Background(), f.st, 100, &registry.Cursor{Block: 1}))

		result := f.verify(t, original)
		require.False(t, result.OK())
		assert.Contains(t, describe(result), "cursor block 1 differs from the dump's highest block 999")
	})

	t.Run("a different event policy", func(t *testing.T) {
		f := importDump(t, original, account.DefaultLimits(), policy)
		f.policy = account.EventPolicy{}

		result := f.verify(t, original, "xdai")
		require.False(t, result.OK())
		// Read with a policy that stores everything, the two dropped events
		// are expected and absent, and the two token withdrawals inside
		// their withdrawal event are taken for copies, not for rows.
		assert.Equal(t, int64(4), tableOf(t, result, "account_events").Missing)
	})

	t.Run("an unknown chain", func(t *testing.T) {
		f := importDump(t, original, account.DefaultLimits(), policy)
		verifier := verify.New(quietLog(), &verify.Config{Events: policy, Chains: []string{"base"}}, f.st)

		_, err := verifier.Dump(context.Background(), bytes.NewReader(original))
		require.ErrorContains(t, err, "not in the store's manifest")
	})
}

// Importing over a chain that was already indexed would leave journals that
// recovery replays onto the fresh data, so the importer refuses.
func TestImportRefusesIndexedChain(t *testing.T) {
	text := buildDump().out.Bytes()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	_, err = st.Put(context.Background(), spx.JournalKey(100, 1), []byte("journal"), store.PutOptions{})
	require.NoError(t, err)

	cfg := &importer.Config{WorkDir: t.TempDir(), Workers: 2}

	_, err = importer.New(quietLog(), cfg, st).Run(context.Background(), bytes.NewReader(text))
	require.ErrorIs(t, err, importer.ErrJournalsPresent)

	// The chain before it in id order was imported; nothing of xdai was.
	_, err = registry.ReadCursor(context.Background(), st, 56)
	require.NoError(t, err)

	_, err = registry.ReadCursor(context.Background(), st, 100)
	require.ErrorIs(t, err, store.ErrNotFound)
}

// The cursors of an existing import can be brought up to date from the dump
// without importing again, as long as the indexer has not moved the chain.
func TestRewriteCursors(t *testing.T) {
	text := buildDump().out.Bytes()
	f := importDump(t, text, account.DefaultLimits(), account.DefaultEventPolicy())
	ctx := context.Background()

	// An import made before cursors had a block time.
	old := &registry.Cursor{Block: 999, Frozen: true}
	require.NoError(t, registry.WriteCursor(ctx, f.st, 100, old))

	before := 0
	require.NoError(t, f.st.List(ctx, "", func(string) error { before++; return nil }))

	cfg := &importer.Config{WorkDir: t.TempDir(), CursorsOnly: true}

	_, err := importer.New(quietLog(), cfg, f.st).Run(ctx, bytes.NewReader(text))
	require.NoError(t, err)

	cursor, err := registry.ReadCursor(ctx, f.st, 100)
	require.NoError(t, err)
	assert.Equal(t, uint64(1700000324), cursor.BlockTime)
	assert.Equal(t, uint64(999), cursor.Block)
	assert.True(t, cursor.Frozen, "everything else in the cursor is kept")

	after := 0
	require.NoError(t, f.st.List(ctx, "", func(string) error { after++; return nil }))
	assert.Equal(t, before, after, "no other object is written")
	assert.True(t, f.verify(t, text).OK())

	// A chain the indexer has moved on is refused.
	require.NoError(t, registry.WriteCursor(ctx, f.st, 100, &registry.Cursor{Block: 1500, Batch: 3}))

	_, err = importer.New(quietLog(), cfg, f.st).Run(ctx, bytes.NewReader(text))
	require.ErrorIs(t, err, importer.ErrChainIndexed)

	_, err = importer.New(quietLog(), cfg, f.st).Run(ctx, nil)
	require.Error(t, err)
}

// The import seeds each chain's activity feed with the newest events of its
// contract accounts, and --feed-only writes the same feed without touching
// anything else.
func TestFeedSeed(t *testing.T) {
	text := buildDump().out.Bytes()
	f := importDump(t, text, account.DefaultLimits(), account.DefaultEventPolicy())
	ctx := context.Background()

	entries, err := feed.Latest(ctx, f.st, 100, 1000)
	require.NoError(t, err)

	// Every top-level event filed under a contract account of xdai: 31 on
	// split1 (create, distribution, control transfer, 25 fee updates... ),
	// those on split2, the waterfall and the wallet; none of a user.
	require.NotEmpty(t, entries)

	contracts := map[string]spxpb.AccountType{
		split1: spxpb.AccountType_ACCOUNT_TYPE_SPLIT, split2: spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2,
		waterfall1: spxpb.AccountType_ACCOUNT_TYPE_WATERFALL,
		wallet1:    spxpb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET,
	}

	seen := make(map[string]int, 4)

	for i, entry := range entries {
		address := fmt.Sprintf("0x%x", entry.GetContract())

		want, ok := contracts[address]
		require.True(t, ok, "entry of %s, which is not a contract with events", address)
		assert.Equal(t, want, entry.GetAccountType())

		seen[address]++

		if i > 0 {
			assert.False(t, feed.Less(entries[i-1], entry), "newest first")
		}

		assert.NotContains(t, feed.EventID(entry), "t-we-")
		assert.NotContains(t, feed.EventID(entry), "wte-")
	}

	assert.Equal(t, 28, seen[split1], "create, distribution, control transfer and 25 fee updates")
	assert.Equal(t, 4, seen[split2])
	assert.Equal(t, 1, seen[waterfall1])
	assert.Equal(t, 2, seen[wallet1])

	// The newest entry is the last fee update, and it resolves to an event
	// of the contract it names.
	newest := entries[0]
	assert.Equal(t, uint64(1700000324), newest.GetTimestamp())

	// Seeding again with --feed-only gives the same objects and no others.
	before := make(map[string][]byte, 64)

	require.NoError(t, f.st.List(ctx, "", func(key string) error {
		data, _, err := f.st.Get(ctx, key)
		before[key] = data

		return err
	}))

	require.NoError(t, f.st.Delete(ctx, spx.FeedKey(100)))

	cfg := &importer.Config{WorkDir: t.TempDir(), FeedOnly: true, Events: account.DefaultEventPolicy()}

	_, err = importer.New(quietLog(), cfg, f.st).Run(ctx, bytes.NewReader(text))
	require.NoError(t, err)

	after := 0

	require.NoError(t, f.st.List(ctx, "", func(key string) error {
		data, _, err := f.st.Get(ctx, key)
		assert.Equal(t, before[key], data, key)

		after++

		return err
	}))
	assert.Equal(t, len(before), after)
	assert.True(t, f.verify(t, text).OK())

	// Not for a chain the indexer has moved on, and not both modes at once.
	require.NoError(t, registry.WriteCursor(ctx, f.st, 100, &registry.Cursor{Block: 1500, Batch: 3}))

	_, err = importer.New(quietLog(), cfg, f.st).Run(ctx, bytes.NewReader(text))
	require.ErrorIs(t, err, importer.ErrChainIndexed)

	cfg.CursorsOnly = true

	_, err = importer.New(quietLog(), cfg, f.st).Run(ctx, bytes.NewReader(text))
	require.Error(t, err)
}

// The import writes the copies a page needs about other addresses: in the
// contract's records, in the relations and on derived events.
func TestImportedCopies(t *testing.T) {
	text := buildDump().out.Bytes()
	f := importDump(t, text, account.DefaultLimits(), account.DefaultEventPolicy())
	ctx := context.Background()

	read := func(hexAddress string) *account.Snapshot {
		var address []byte

		_, err := fmt.Sscanf(hexAddress, "0x%x", &address)
		require.NoError(t, err)

		snap, err := account.Read(ctx, f.st, 100, address)
		require.NoError(t, err)

		return snap
	}

	// The split names its recipients' types, its controller's type and its
	// liquid split, and carries what its recipients earned.
	split := read(split1)
	record := split.State.Split()
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_USER, record.GetRecipients()[0].GetAccountType())
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_USER, record.GetControllerType())
	assert.Equal(t, uint64(130), record.GetChangedBlock())
	assert.Equal(t, uint64(100), record.GetRecipients()[0].GetSinceBlock())
	assert.Equal(t, liquid1, fmt.Sprintf("0x%x", record.GetLiquidSplit()))

	amounts := split.State.RecipientAmounts()
	require.Len(t, amounts, 1)
	assert.Equal(t, user1, fmt.Sprintf("0x%x", amounts[0].GetRecipient()))
	assert.Equal(t, []byte{0x02, 0x58}, amounts[0].GetEarned(), "600")

	// The liquid split carries the same amounts and the split's
	// distributions, and its holders' types.
	liquid := read(liquid1)
	require.Len(t, liquid.State.RecipientAmounts(), 1)
	require.Len(t, liquid.State.LiquidSplit().GetSplitDistributions(), 1)
	assert.Equal(t, []byte{0x03, 0xe8}, liquid.State.LiquidSplit().GetSplitDistributions()[0].GetAmount())
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_USER,
		liquid.State.LiquidSplit().GetHolders()[0].GetAccountType())

	// The vesting module's beneficiary is a user; the wallet's pass-through
	// account too.
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_USER, read(vesting1).State.Vesting().GetBeneficiaryType())
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_USER,
		read(wallet1).State.PassThroughWallet().GetPassThroughAccountType())

	// The swapper carries its oracle's type and pair.
	swapper := read(swapper1).State.Swapper()
	assert.Equal(t, spxpb.OracleType_ORACLE_TYPE_UNISWAP_V3_TWAP, swapper.GetOracleType())
	require.Len(t, swapper.GetOraclePairs(), 1)
	assert.Equal(t, token1, fmt.Sprintf("0x%x", swapper.GetOraclePairs()[0].GetBase()))

	// A recipient's relation carries the split's facts.
	user := read(user1)

	var recipient, holder *spxpb.Relation

	for _, rel := range user.Relations {
		switch rel.GetRole() {
		case spxpb.Role_ROLE_RECIPIENT:
			recipient = rel
		case spxpb.Role_ROLE_HOLDER:
			holder = rel
		}
	}

	require.NotNil(t, recipient)
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, recipient.GetContractType())
	// The user's last event that came from the split is its side of the
	// control transfer; the split's own later events do not count.
	assert.Equal(t, uint64(1700000130), recipient.GetLatestActivity())
	assert.Equal(t, []byte{0x09, 0x27, 0xc0}, recipient.GetOwnership(), "600000")
	assert.Equal(t, []byte{0x0f, 0x42, 0x40}, recipient.GetTotalOwnership(), "1000000")
	assert.Equal(t, []byte{0x27, 0x10}, recipient.GetDistributorFee(), "10000")
	assert.Equal(t, spxpb.DistributeDirection_DISTRIBUTE_DIRECTION_PULL, recipient.GetDirection())
	assert.False(t, recipient.GetPaused())

	require.NotNil(t, holder)
	assert.Equal(t, split1, fmt.Sprintf("0x%x", holder.GetSplit()))
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT, holder.GetContractType())

	// The oracle's address has the reverse link to the swapper.
	oracle := read(uniOracle)
	require.Len(t, oracle.Relations, 1)
	assert.Equal(t, spxpb.Role_ROLE_ORACLE, oracle.Relations[0].GetRole())

	// Derived events: the distributing split's kind, and the other party of
	// a control transfer.
	var received, fromUser *spxpb.Event

	require.NoError(t, user.Events(ctx, func(e *spxpb.Event) error {
		switch e.GetType() {
		case spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_DISTRIBUTION:
			received = e
		case spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_FROM_USER_CONTROL_TRANSFER:
			fromUser = e
		}

		return nil
	}))

	require.NotNil(t, received)
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, received.GetUpstreamAccountType())

	require.NotNil(t, fromUser)
	assert.Equal(t, user2, fmt.Sprintf("0x%x", fromUser.GetCounterparty()), "the new controller")

	// The same on the copy inside the control transfer event.
	var transfer *spxpb.Event

	require.NoError(t, split.Events(ctx, func(e *spxpb.Event) error {
		if e.GetType() == spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_CONTROL_TRANSFER {
			transfer = e
		}

		return nil
	}))

	require.NotNil(t, transfer)
	require.Len(t, transfer.GetChildren(), 2)
	assert.Equal(t, user2, fmt.Sprintf("0x%x", transfer.GetChildren()[0].GetCounterparty()))
	assert.Equal(t, user1, fmt.Sprintf("0x%x", transfer.GetChildren()[1].GetCounterparty()))
}
