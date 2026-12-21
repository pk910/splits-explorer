package protocol

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// The fixtures of swappers, oracles, pass-through wallets and diversifiers
// live in testdata/swapper. They are fixtures like those of fixture_test.go
// with what this area needs on top: the logs of the transactions whose
// ExecCalls handlers read the receipt, the results of the contract reads
// (made at the latest block when the fixture was recorded), oracles that
// exist before the first log, and the dump rows of the area's tables.
type areaFixture struct {
	fixture

	// SeedOracles are oracles created before the scenario, by oracle type
	// name. Without them a swapper that names one would file it as unknown.
	SeedOracles map[string]string `json:"seedOracles"`
	// Receipts holds all logs of a transaction, by transaction hash.
	Receipts map[string][]fixtureLog `json:"receipts"`
	// EthCalls are the recorded contract reads. A nil result is a revert.
	EthCalls []areaFixtureCall `json:"ethCalls"`
	Expect   areaExpect        `json:"expect"`
}

type areaFixtureCall struct {
	To     string  `json:"to"`
	Data   string  `json:"data"`
	Result *string `json:"result"`
}

// areaExpect holds dump rows. Rows of tables with a block_range carry the
// lower bound of the range as their block.
type areaExpect struct {
	fixtureExpect

	// Balances are the pass_through_funds_balances rows of the events and
	// SwapDiversifierBalances their swap_diversifier_funds_balances rows.
	Balances                []fundsBalanceRow `json:"balances"`
	SwapDiversifierBalances []swapFundsRow    `json:"swapDiversifierBalances"`

	// The rows of the scenario's swappers and all rows of their children.
	Swappers      []swapperRow      `json:"swappers"`
	PairOverrides []pairOverrideRow `json:"pairOverrides"`
	SwapBalances  []swapBalanceRow  `json:"swapBalances"`

	Wallets                  []walletRow        `json:"wallets"`
	WalletSwapBalances       []walletBalanceRow `json:"walletSwapBalances"`
	WalletSwapBalanceOutputs []walletOutputRow  `json:"walletSwapBalanceOutputs"`

	UniOracles           []oracleRow        `json:"uniOracles"`
	UniPairDetails       []uniPairRow       `json:"uniPairDetails"`
	ChainlinkOracles     []oracleRow        `json:"chainlinkOracles"`
	ChainlinkPairDetails []chainlinkPairRow `json:"chainlinkPairDetails"`
	ChainlinkFeeds       []chainlinkFeedRow `json:"chainlinkFeeds"`

	// UnknownOracles are the ids of the unknown_oracles rows among the
	// oracles the scenario's swappers have named.
	UnknownOracles []string `json:"unknownOracles"`
}

type fundsBalanceRow struct {
	Event  string `json:"event"`
	Token  string `json:"token"`
	Amount string `json:"amount"`
	Block  uint64 `json:"block"`
}

type swapFundsRow struct {
	ID           string `json:"id"`
	Event        string `json:"event"`
	InputToken   string `json:"inputToken"`
	InputAmount  string `json:"inputAmount"`
	OutputToken  string `json:"outputToken"`
	OutputAmount string `json:"outputAmount"`
	Block        uint64 `json:"block"`
}

type swapperRow struct {
	ID                       string  `json:"id"`
	Block                    uint64  `json:"block"`
	Parent                   *string `json:"parent"`
	Owner                    string  `json:"owner"`
	Paused                   bool    `json:"paused"`
	Beneficiary              string  `json:"beneficiary"`
	TokenToBeneficiary       string  `json:"tokenToBeneficiary"`
	DefaultScaledOfferFactor string  `json:"defaultScaledOfferFactor"`
	Oracle                   string  `json:"oracle"`
}

type pairOverrideRow struct {
	Swapper           string `json:"swapper"`
	Base              string `json:"base"`
	Quote             string `json:"quote"`
	ScaledOfferFactor string `json:"scaledOfferFactor"`
}

type swapBalanceRow struct {
	Swapper      string `json:"swapper"`
	InputToken   string `json:"inputToken"`
	InputAmount  string `json:"inputAmount"`
	OutputToken  string `json:"outputToken"`
	OutputAmount string `json:"outputAmount"`
}

type walletRow struct {
	ID                 string  `json:"id"`
	Block              uint64  `json:"block"`
	Parent             *string `json:"parent"`
	Owner              string  `json:"owner"`
	Paused             bool    `json:"paused"`
	PassThroughAccount string  `json:"passThroughAccount"`
}

type walletBalanceRow struct {
	Wallet      string `json:"wallet"`
	InputToken  string `json:"inputToken"`
	InputAmount string `json:"inputAmount"`
}

type walletOutputRow struct {
	Wallet     string `json:"wallet"`
	InputToken string `json:"inputToken"`
	Token      string `json:"token"`
	Amount     string `json:"amount"`
}

// oracleRow is a row of uniswap_v3twap_oracles or chainlink_oracles.
type oracleRow struct {
	ID             string `json:"id"`
	Type           string `json:"type"`
	CreatedBlock   uint64 `json:"createdBlock"`
	LatestBlock    uint64 `json:"latestBlock"`
	LatestActivity uint64 `json:"latestActivity"`
	Owner          string `json:"owner"`
	Paused         bool   `json:"paused"`
	// DefaultPeriod is set for Uniswap oracles, SequencerFeed for Chainlink
	// oracles that have one.
	DefaultPeriod *string `json:"defaultPeriod,omitempty"`
	SequencerFeed *string `json:"sequencerFeed,omitempty"`
}

type uniPairRow struct {
	Oracle string `json:"oracle"`
	Base   string `json:"base"`
	Quote  string `json:"quote"`
	Pool   string `json:"pool"`
	Fee    uint32 `json:"fee"`
	Period string `json:"period"`
}

type chainlinkPairRow struct {
	Oracle   string `json:"oracle"`
	Base     string `json:"base"`
	Quote    string `json:"quote"`
	Inverted bool   `json:"inverted"`
}

type chainlinkFeedRow struct {
	Oracle       string `json:"oracle"`
	Base         string `json:"base"`
	Quote        string `json:"quote"`
	ID           string `json:"id"`
	AggregatorV3 string `json:"aggregatorV3"`
	Decimals     string `json:"decimals"`
	StaleAfter   string `json:"staleAfter"`
	Mul          bool   `json:"mul"`
}

// chainTxn is a testTxn that answers contract reads and returns the logs of
// transactions, both from what a test has prepared. A read or a transaction
// nobody prepared is an error, not a revert: a test must not depend on a
// read it does not know about.
type chainTxn struct {
	*testTxn

	// reads maps "to|data" to the return data; nil is a revert.
	reads map[string][]byte
	// receipts maps a transaction hash to its logs.
	receipts map[string][]chain.Log
	// made lists the reads in the order they were made.
	made *[]string
}

var (
	_ Txn                  = (*chainTxn)(nil)
	_ TransactionLogReader = (*chainTxn)(nil)
)

func readKey(to, data []byte) string { return hexAddress(to) + "|" + hexAddress(data) }

func (x *chainTxn) Call(_ context.Context, to, data []byte) ([]byte, error) {
	key := readKey(to, data)

	result, known := x.reads[key]
	if !known {
		return nil, fmt.Errorf("chain txn: no recorded read %s", key)
	}

	if x.made != nil {
		*x.made = append(*x.made, key)
	}

	if result == nil {
		return nil, chain.ErrReverted
	}

	return result, nil
}

func (x *chainTxn) TransactionLogs(_ context.Context, txHash []byte) ([]chain.Log, error) {
	logs, known := x.receipts[string(txHash)]
	if !known {
		return nil, fmt.Errorf("chain txn: no recorded logs of %s", hexAddress(txHash))
	}

	return logs, nil
}

func loadAreaFixture(t *testing.T, file string) *areaFixture {
	t.Helper()

	raw, err := os.ReadFile(file)
	require.NoError(t, err)

	fx := &areaFixture{}
	require.NoError(t, json.Unmarshal(raw, fx), file)
	require.NotEmpty(t, fx.Logs, file)

	// The shared checks read the rows they know from the plain fixture.
	fx.fixture.Expect = fx.Expect.fixtureExpect

	return fx
}

// chainData returns the fixture's recorded reads and receipts in the form
// chainTxn wants them.
func (fx *areaFixture) chainData(t *testing.T) (reads map[string][]byte, receipts map[string][]chain.Log) {
	t.Helper()

	reads = make(map[string][]byte, len(fx.EthCalls))

	for _, call := range fx.EthCalls {
		var result []byte
		if call.Result != nil {
			result = unhex(t, *call.Result)
		}

		reads[readKey(unhex(t, call.To), unhex(t, call.Data))] = result
	}

	receipts = make(map[string][]chain.Log, len(fx.Receipts))

	for hash, list := range fx.Receipts {
		logs := make([]chain.Log, 0, len(list))

		for _, raw := range list {
			log := chain.Log{
				Address: unhex(t, raw.Address), Data: unhex(t, raw.Data),
				TxHash: unhex(t, hash), LogIndex: raw.LogIndex,
			}

			for _, topic := range raw.Topics {
				log.Topics = append(log.Topics, unhex(t, topic))
			}

			logs = append(logs, log)
		}

		receipts[string(unhex(t, hash))] = logs
	}

	return reads, receipts
}

// seedOracles stores the oracles that exist before the fixture's first log.
func (fx *areaFixture) seedOracles(t *testing.T, env *testEnv) {
	t.Helper()

	if len(fx.SeedOracles) == 0 {
		return
	}

	txn := env.begin()

	for address, typeName := range fx.SeedOracles {
		file, err := txn.Account(t.Context(), unhex(t, address))
		require.NoError(t, err)

		base := &spxpb.OracleBase{Type: spxpb.OracleTypeFromName(typeName)}

		switch base.GetType() {
		case spxpb.OracleType_ORACLE_TYPE_UNISWAP_V3_TWAP:
			file.Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_Univ3Oracle{
				Univ3Oracle: &spxpb.UniV3Oracle{Base: base},
			}})
		case spxpb.OracleType_ORACLE_TYPE_CHAINLINK:
			file.Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_ChainlinkOracle{
				ChainlinkOracle: &spxpb.ChainlinkOracle{Base: base},
			}})
		default:
			require.Failf(t, "seed oracle", "%s has type %q", address, typeName)
		}
	}

	env.commit(txn)
}

// relationsOf returns every relation that points at a contract, on any
// address the handlers touched, as "holder role since" lines.
func relationsOf(env *testEnv, contract string) []string {
	out := make([]string, 0, 4)

	for address := range env.touched {
		for _, rel := range env.relations([]byte(address)) {
			if rel.Contract == contract {
				out = append(out, strings.Join([]string{
					hexAddress([]byte(address)), rel.Role.String(),
					strconv.FormatUint(rel.Since, 10),
				}, " "))
			}
		}
	}

	sort.Strings(out)

	return out
}

// wantRelations builds the lines relationsOf returns from a row's columns,
// the way the importer derives relations from a row.
func wantRelations(block uint64, owner string, role spxpb.Role, holder string) []string {
	line := func(address string, role spxpb.Role) string {
		return strings.Join([]string{address, role.String(), strconv.FormatUint(block, 10)}, " ")
	}

	out := []string{line(holder, role)}
	if owner != hexAddress(zeroAddress) {
		out = append(out, line(owner, spxpb.Role_ROLE_OWNER))
	}

	sort.Strings(out)

	return out
}

func parentName(parent spxpb.ParentEntityType) *string {
	return optional(parent.SubgraphName(), parent != 0)
}

func checkEventBalances(t *testing.T, env *testEnv, fx *areaFixture) {
	t.Helper()

	_, top := storedEvents(t, env)

	balances := make([]fundsBalanceRow, 0, len(fx.Expect.Balances))
	swapped := make([]swapFundsRow, 0, len(fx.Expect.SwapDiversifierBalances))
	swappedByID := make(map[string]*spxpb.SwapDiversifierBalance, len(fx.Expect.SwapDiversifierBalances))

	const (
		ownerSwap = spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_OWNER_SWAP_DIVERSIFIER_FUNDS
		received  = spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_OWNER_SWAPPED_DIVERSIFIER_FUNDS
	)

	for id, event := range top {
		tokens := make([]string, 0, len(event.GetBalances()))

		for _, balance := range event.GetBalances() {
			tokens = append(tokens, hexAddress(balance.GetToken()))
			balances = append(balances, fundsBalanceRow{
				Event: id, Token: hexAddress(balance.GetToken()),
				Amount: amountOf(balance.GetAmount()).String(), Block: event.GetBlock(),
			})
		}

		assert.True(t, sort.StringsAreSorted(tokens), "balances of %s are ordered by token", id)

		if event.GetType() != ownerSwap {
			if event.GetType() != received {
				assert.Empty(t, event.GetSwapBalances(), "event %s", id)
			}

			continue
		}

		ids := make([]string, 0, len(event.GetSwapBalances()))

		for _, balance := range event.GetSwapBalances() {
			require.Empty(t, balance.GetRawId())

			balanceID := jointID(id, hexAddress(balance.GetAccount()),
				hexAddress(balance.GetInputToken()), hexAddress(balance.GetOutputToken()))
			ids = append(ids, balanceID)
			swappedByID[balanceID] = balance
			swapped = append(swapped, swapFundsRow{
				ID: balanceID, Event: id,
				InputToken:   hexAddress(balance.GetInputToken()),
				InputAmount:  amountOf(balance.GetInputAmount()).String(),
				OutputToken:  hexAddress(balance.GetOutputToken()),
				OutputAmount: amountOf(balance.GetOutputAmount()).String(),
				Block:        event.GetBlock(),
			})
		}

		assert.True(t, sort.StringsAreSorted(ids), "swap balances of %s are ordered by id", id)
	}

	sort.Slice(balances, func(i, j int) bool {
		if balances[i].Event != balances[j].Event {
			return balances[i].Event < balances[j].Event
		}

		return balances[i].Token < balances[j].Token
	})
	sort.Slice(swapped, func(i, j int) bool { return swapped[i].ID < swapped[j].ID })

	assert.Equal(t, append([]fundsBalanceRow{}, fx.Expect.Balances...), balances,
		"pass_through_funds_balances")
	assert.Equal(t, append([]swapFundsRow{}, fx.Expect.SwapDiversifierBalances...), swapped,
		"swap_diversifier_funds_balances")

	// A receive event carries a copy of the swapped amount it names.
	for id, event := range top {
		if event.GetType() != received {
			continue
		}

		ref, ok := event.DataValue("swapDiversifierFundsBalance")
		require.True(t, ok, "event %s", id)
		require.Len(t, event.GetSwapBalances(), 1, "event %s", id)
		require.Contains(t, swappedByID, ref, "event %s", id)
		assert.True(t, proto.Equal(swappedByID[ref], event.GetSwapBalances()[0]), "event %s", id)
		assert.Equal(t, "rec-"+ref, id)
	}
}

func checkSwappers(t *testing.T, env *testEnv, fx *areaFixture) {
	t.Helper()

	for _, row := range fx.Expect.Swappers {
		swapper := env.snapshot(unhex(t, row.ID)).State.Swapper()
		require.NotNil(t, swapper, "swapper %s", row.ID)

		assert.Equal(t, row, swapperRow{
			ID: row.ID, Block: row.Block, Parent: parentName(swapper.GetParent()),
			Owner: hexAddress(swapper.GetOwner()), Paused: swapper.GetPaused(),
			Beneficiary:              hexAddress(swapper.GetBeneficiary()),
			TokenToBeneficiary:       hexAddress(swapper.GetTokenToBeneficiary()),
			DefaultScaledOfferFactor: amountOf(swapper.GetDefaultScaledOfferFactor()).String(),
			Oracle:                   hexAddress(swapper.GetOracle()),
		})

		overrides := make([]pairOverrideRow, 0, len(swapper.GetOverrides()))
		for _, override := range swapper.GetOverrides() {
			overrides = append(overrides, pairOverrideRow{
				Swapper: row.ID, Base: hexAddress(override.GetBase()),
				Quote:             hexAddress(override.GetQuote()),
				ScaledOfferFactor: amountOf(override.GetScaledOfferFactor()).String(),
			})
		}

		wantOverrides := make([]pairOverrideRow, 0, len(fx.Expect.PairOverrides))
		for _, override := range fx.Expect.PairOverrides {
			if override.Swapper == row.ID {
				wantOverrides = append(wantOverrides, override)
			}
		}

		// The rows are recorded in the importer's order.
		assert.Equal(t, wantOverrides, overrides, "pair overrides of %s", row.ID)

		balances := make([]swapBalanceRow, 0, len(swapper.GetSwapBalances()))
		for _, balance := range swapper.GetSwapBalances() {
			balances = append(balances, swapBalanceRow{
				Swapper: row.ID, InputToken: hexAddress(balance.GetInputToken()),
				InputAmount:  amountOf(balance.GetInputAmount()).String(),
				OutputToken:  hexAddress(balance.GetOutputToken()),
				OutputAmount: amountOf(balance.GetOutputAmount()).String(),
			})
		}

		wantBalances := make([]swapBalanceRow, 0, len(fx.Expect.SwapBalances))
		for _, balance := range fx.Expect.SwapBalances {
			if balance.Swapper == row.ID {
				wantBalances = append(wantBalances, balance)
			}
		}

		assert.Equal(t, wantBalances, balances, "swap balances of %s", row.ID)

		assert.Equal(t,
			wantRelations(row.Block, row.Owner, spxpb.Role_ROLE_BENEFICIARY, row.Beneficiary),
			relationsOf(env, row.ID), "relations of %s", row.ID)
	}
}

func checkWallets(t *testing.T, env *testEnv, fx *areaFixture) {
	t.Helper()

	for _, row := range fx.Expect.Wallets {
		wallet := env.snapshot(unhex(t, row.ID)).State.PassThroughWallet()
		require.NotNil(t, wallet, "wallet %s", row.ID)

		assert.Equal(t, row, walletRow{
			ID: row.ID, Block: row.Block, Parent: parentName(wallet.GetParent()),
			Owner: hexAddress(wallet.GetOwner()), Paused: wallet.GetPaused(),
			PassThroughAccount: hexAddress(wallet.GetPassThroughAccount()),
		})

		balances := make([]walletBalanceRow, 0, len(wallet.GetSwapBalances()))
		outputs := make([]walletOutputRow, 0, len(wallet.GetSwapBalances()))

		for _, balance := range wallet.GetSwapBalances() {
			input := hexAddress(balance.GetInputToken())
			balances = append(balances, walletBalanceRow{
				Wallet: row.ID, InputToken: input,
				InputAmount: amountOf(balance.GetInputAmount()).String(),
			})

			for _, output := range balance.GetOutputs() {
				outputs = append(outputs, walletOutputRow{
					Wallet: row.ID, InputToken: input, Token: hexAddress(output.GetToken()),
					Amount: amountOf(output.GetAmount()).String(),
				})
			}
		}

		wantBalances := make([]walletBalanceRow, 0, len(fx.Expect.WalletSwapBalances))
		for _, balance := range fx.Expect.WalletSwapBalances {
			if balance.Wallet == row.ID {
				wantBalances = append(wantBalances, balance)
			}
		}

		wantOutputs := make([]walletOutputRow, 0, len(fx.Expect.WalletSwapBalanceOutputs))
		for _, output := range fx.Expect.WalletSwapBalanceOutputs {
			if output.Wallet == row.ID {
				wantOutputs = append(wantOutputs, output)
			}
		}

		assert.Equal(t, wantBalances, balances, "swap balances of %s", row.ID)
		assert.Equal(t, wantOutputs, outputs, "swap balance outputs of %s", row.ID)

		assert.Equal(t,
			wantRelations(row.Block, row.Owner, spxpb.Role_ROLE_PASS_THROUGH, row.PassThroughAccount),
			relationsOf(env, row.ID), "relations of %s", row.ID)
	}
}

func oracleRowOf(id string, base *spxpb.OracleBase) oracleRow {
	return oracleRow{
		ID: id, Type: base.GetType().SubgraphName(), CreatedBlock: base.GetCreatedBlock(),
		LatestBlock: base.GetLatestBlock(), LatestActivity: base.GetLatestActivity(),
		Owner: hexAddress(base.GetOwner()), Paused: base.GetPaused(),
	}
}

func checkOracles(t *testing.T, env *testEnv, fx *areaFixture) {
	t.Helper()

	for _, row := range fx.Expect.UniOracles {
		oracle := env.snapshot(unhex(t, row.ID)).State.UniV3Oracle()
		require.NotNil(t, oracle, "oracle %s", row.ID)

		base := oracle.GetBase()
		require.NotNil(t, base.CreatedBlock)
		require.NotNil(t, base.Paused)
		require.NotNil(t, base.Owner)

		got := oracleRowOf(row.ID, base)
		got.DefaultPeriod = optional(amountOf(oracle.GetDefaultPeriod()).String(),
			oracle.DefaultPeriod != nil)
		assert.Equal(t, row, got)

		details := make([]uniPairRow, 0, len(oracle.GetPairDetails()))
		for _, detail := range oracle.GetPairDetails() {
			details = append(details, uniPairRow{
				Oracle: row.ID, Base: hexAddress(detail.GetBase()), Quote: hexAddress(detail.GetQuote()),
				Pool: hexAddress(detail.GetPool()), Fee: detail.GetFee(),
				Period: amountOf(detail.GetPeriod()).String(),
			})
		}

		want := make([]uniPairRow, 0, len(fx.Expect.UniPairDetails))
		for _, detail := range fx.Expect.UniPairDetails {
			if detail.Oracle == row.ID {
				want = append(want, detail)
			}
		}

		assert.Equal(t, want, details, "pair details of %s", row.ID)

		// An oracle is not an account. The registry has it with the block
		// it was created in.
		assert.Nil(t, env.snapshot(unhex(t, row.ID)).State.Account())

		contract := env.registry[string(unhex(t, row.ID))]
		require.NotNil(t, contract, "registry entry of %s", row.ID)
		assert.Equal(t, row.CreatedBlock, contract.GetCreatedBlock())
		assert.Equal(t, chain.KindUniV3Oracle, env.tracked[string(unhex(t, row.ID))])
	}

	for _, row := range fx.Expect.ChainlinkOracles {
		oracle := env.snapshot(unhex(t, row.ID)).State.ChainlinkOracle()
		require.NotNil(t, oracle, "oracle %s", row.ID)

		got := oracleRowOf(row.ID, oracle.GetBase())
		got.SequencerFeed = optional(hexAddress(oracle.GetSequencerFeed()), oracle.SequencerFeed != nil)
		assert.Equal(t, row, got)

		details := make([]chainlinkPairRow, 0, len(oracle.GetPairDetails()))
		feeds := make([]chainlinkFeedRow, 0, 2*len(oracle.GetPairDetails()))

		for _, detail := range oracle.GetPairDetails() {
			base, quote := hexAddress(detail.GetBase()), hexAddress(detail.GetQuote())
			details = append(details, chainlinkPairRow{
				Oracle: row.ID, Base: base, Quote: quote, Inverted: detail.GetInverted(),
			})

			for _, feed := range detail.GetFeeds() {
				feeds = append(feeds, chainlinkFeedRow{
					Oracle: row.ID, Base: base, Quote: quote,
					ID:           jointID(row.ID, base, quote, hexAddress(feed.GetAggregatorV3())),
					AggregatorV3: hexAddress(feed.GetAggregatorV3()),
					Decimals:     amountOf(feed.GetDecimals()).String(),
					StaleAfter:   amountOf(feed.GetStaleAfter()).String(),
					Mul:          feed.GetMul(),
				})
			}
		}

		wantDetails := make([]chainlinkPairRow, 0, len(fx.Expect.ChainlinkPairDetails))
		for _, detail := range fx.Expect.ChainlinkPairDetails {
			if detail.Oracle == row.ID {
				wantDetails = append(wantDetails, detail)
			}
		}

		wantFeeds := make([]chainlinkFeedRow, 0, len(fx.Expect.ChainlinkFeeds))
		for _, feed := range fx.Expect.ChainlinkFeeds {
			if feed.Oracle == row.ID {
				wantFeeds = append(wantFeeds, feed)
			}
		}

		// The feeds of a pair are stored in the order of their ids, the
		// rows are recorded in the order of their ids: pairs are ordered
		// alike in both.
		assert.Equal(t, wantDetails, details, "pair details of %s", row.ID)
		assert.Equal(t, wantFeeds, feeds, "feeds of %s", row.ID)

		assert.Nil(t, env.snapshot(unhex(t, row.ID)).State.Account())

		contract := env.registry[string(unhex(t, row.ID))]
		require.NotNil(t, contract, "registry entry of %s", row.ID)
		assert.Equal(t, row.CreatedBlock, contract.GetCreatedBlock())
		assert.Equal(t, chain.KindChainlinkOracle, env.tracked[string(unhex(t, row.ID))])
	}

	// Unknown oracles: exactly the listed ones, with nothing but a type.
	unknown := make([]string, 0, len(fx.Expect.UnknownOracles))

	for address := range env.touched {
		if !env.exists([]byte(address)) {
			continue
		}

		record := env.snapshot([]byte(address)).State.UnknownOracle()
		if record == nil {
			continue
		}

		unknown = append(unknown, hexAddress([]byte(address)))

		assert.True(t, proto.Equal(&spxpb.UnknownOracle{
			Base: &spxpb.OracleBase{Type: spxpb.OracleType_ORACLE_TYPE_UNKNOWN},
		}, record), "unknown oracle %s", hexAddress([]byte(address)))
	}

	sort.Strings(unknown)
	assert.Equal(t, append([]string{}, fx.Expect.UnknownOracles...), unknown, "unknown oracles")
}

// runAreaFixture runs a fixture's logs, one batch per block, and compares
// the store with the fixture's rows.
func runAreaFixture(t *testing.T, fx *areaFixture, policy account.EventPolicy) *testEnv {
	t.Helper()

	env := fixtureEnv(t, &fx.fixture)
	env.policy = policy

	fx.seedOracles(t, env)

	reads, receipts := fx.chainData(t)
	made := make([]string, 0, len(reads))
	discoverer := NewDiscoverer(env.chain)
	handled := 0

	for _, logs := range fixtureBlocks(t, &fx.fixture) {
		batch := env.begin()
		txn := &chainTxn{testTxn: batch, reads: reads, receipts: receipts, made: &made}

		// The discoverer names exactly the contracts the handlers start
		// to follow.
		before := len(env.tracked)
		discovered := 0
		createdAt := make(map[string]uint64, 1)

		for i := range logs {
			created, err := discoverer.Discover(&logs[i])
			require.NoError(t, err)

			for _, contract := range created {
				_, known := env.tracked[string(contract.Address)]
				require.False(t, known)

				createdAt[string(contract.Address)] = logs[i].LogIndex
				discovered++
			}
		}

		for i := range logs {
			ok, err := Dispatch(t.Context(), txn, &logs[i])
			require.NoError(t, err)

			// A log kept for a contract created later in the block is
			// reported as not handled when it arrives.
			if ok || logs[i].LogIndex < createdAt[string(logs[i].Address)] {
				handled++
			}
		}

		assert.Equal(t, discovered, len(env.tracked)-before, "discovered contracts")
		env.commit(batch)
	}

	assert.Equal(t, len(fx.Logs), handled, "handled logs")

	// Every recorded read was needed.
	needed := make(map[string]struct{}, len(made))
	for _, key := range made {
		needed[key] = struct{}{}
	}

	assert.Len(t, needed, len(reads), "recorded reads that were made")

	checkEvents(t, env, &fx.fixture)
	checkEventBalances(t, env, fx)
	checkState(t, env, &fx.fixture)
	checkSwappers(t, env, fx)
	checkWallets(t, env, fx)
	checkOracles(t, env, fx)

	for _, row := range fx.Expect.Accounts {
		if row.Type == typeUser.SubgraphName() {
			continue
		}

		contract := env.registry[string(unhex(t, row.ID))]
		require.NotNil(t, contract, "registry entry of %s", row.ID)
		assert.Equal(t, row.Type, contract.GetType().SubgraphName())
		assert.Equal(t, row.CreatedBlock, contract.GetCreatedBlock())
	}

	return env
}

func areaFixtureFiles(t *testing.T) []string {
	t.Helper()

	files, err := filepath.Glob(filepath.Join("testdata", "swapper", "*.json"))
	require.NoError(t, err)
	require.NotEmpty(t, files)

	return files
}

func TestAreaFixtures(t *testing.T) {
	policies := []struct {
		name   string
		policy account.EventPolicy
	}{
		{"default policy", account.DefaultEventPolicy()},
		// Everything the dump has, each event an entry of its own.
		{"store everything", account.EventPolicy{}},
	}

	for _, file := range areaFixtureFiles(t) {
		name := strings.TrimSuffix(filepath.Base(file), ".json")

		for _, variant := range policies {
			t.Run(name+"/"+variant.name, func(t *testing.T) {
				runAreaFixture(t, loadAreaFixture(t, file), variant.policy)
			})
		}
	}
}

// TestAreaFixtureChains checks the fixtures' own description of their chain
// against the chain configuration the indexer runs with.
func TestAreaFixtureChains(t *testing.T) {
	for _, file := range areaFixtureFiles(t) {
		fx := loadAreaFixture(t, file)

		contracts, err := chain.LoadConfig(fx.Chain)
		require.NoError(t, err, file)
		assert.Equal(t, fx.ChainID, contracts.ChainID(), file)

		for source, address := range fx.Contracts {
			got, ok := contracts.Source(unhex(t, address))
			assert.True(t, ok, "%s: %s", file, source)
			assert.Equal(t, chain.Source(source), got, file)
		}

		for _, feature := range []chain.Feature{
			chain.FeatureEthereum, chain.FeatureSwapper, chain.FeatureSplitsV2,
			chain.FeatureSplitsV2o1, chain.FeatureSplitsV2o2,
		} {
			want := false

			for _, listed := range fx.Features {
				want = want || chain.Feature(listed) == feature
			}

			assert.Equal(t, want, contracts.Feature(feature), "%s: %s", file, feature)
		}
	}
}
