package protocol

import (
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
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

// The names the subgraph gives the kinds of oracle, as the rows carry them.
var oracleKindNames = map[splitspb.OracleKind]string{
	splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP: "uniswapV3TWAP",
	splitspb.OracleKind_ORACLE_KIND_CHAINLINK:       "chainlink",
	splitspb.OracleKind_ORACLE_KIND_UNKNOWN:         "unknown",
}

// seedOracles stores the oracles that exist before the fixture's first log:
// a head that says what kind of oracle the address is.
func (fx *areaFixture) seedOracles(t *testing.T, env *testEnv) {
	t.Helper()

	if len(fx.SeedOracles) == 0 {
		return
	}

	txn := env.begin()

	for address, typeName := range fx.SeedOracles {
		account, err := txn.Account(t.Context(), unhex(t, address))
		require.NoError(t, err)

		kind := splitspb.OracleKind_ORACLE_KIND_UNSPECIFIED

		for candidate, name := range oracleKindNames {
			if name == typeName && candidate != splitspb.OracleKind_ORACLE_KIND_UNKNOWN {
				kind = candidate
			}
		}

		require.NotZero(t, kind, "seed oracle %s has type %q", address, typeName)

		account.SetInfo(&splitspb.Account{Type: typeOracle})
		account.SetContract(&splitspb.Oracle{Kind: kind})
	}

	env.commit(txn)
}

// completeAreaEvents gives the expected events the amounts their rows do
// not hold, which are rows of their own: a pass-through event the tokens
// and amounts passed on, a diversifier's event its swaps, and the event of
// each address a swap paid that one swap.
func completeAreaEvents(t *testing.T, fx *areaFixture, events map[string]*activity.Event) {
	t.Helper()

	for _, row := range fx.Expect.Balances {
		event, ok := events[row.Event]
		require.True(t, ok, "event %s of a balance", row.Event)

		event.Balances = append(event.Balances, activity.TokenValue{
			Token: unhex(t, row.Token), Amount: amountBytes(big10(row.Amount)),
		})
	}

	for _, row := range fx.Expect.SwapDiversifierBalances {
		event, ok := events[row.Event]
		require.True(t, ok, "event %s of a swapped amount", row.Event)

		// The id of a swapped amount is its event's id, the address paid
		// and the two tokens.
		parts := strings.Split(strings.TrimPrefix(row.ID, row.Event+idSeparator), idSeparator)
		require.Len(t, parts, 3, "id %s", row.ID)
		require.Equal(t, []string{row.InputToken, row.OutputToken}, parts[1:], "id %s", row.ID)

		swap := activity.Swap{
			Account:    unhex(t, parts[0]),
			InputToken: unhex(t, row.InputToken), InputAmount: amountBytes(big10(row.InputAmount)),
			OutputToken: unhex(t, row.OutputToken), OutputAmount: amountBytes(big10(row.OutputAmount)),
		}
		event.Swaps = append(event.Swaps, swap)

		received, ok := events[jointID(prefixReceive, row.ID)]
		require.True(t, ok, "receive event of %s", row.ID)
		require.Equal(t, row.ID, received.Data["swapDiversifierFundsBalance"])

		received.Swaps = []activity.Swap{swap}
	}
}

// ownedRoles returns the roles a swapper or wallet gives, as roleText
// renders them: the owner, unless it is the zero address, and one other
// address. latest maps each to the block of the row they come from: a role
// began no later than its contract's row last changed.
func ownedRoles(block uint64, owner string, role splitspb.Role, holder string) ([]string, map[string]uint64) {
	roles := []string{roleText(holder, role, 0, "0", "0")}
	if owner != hexAddress(zeroAddress) {
		roles = append(roles, roleText(owner, splitspb.Role_ROLE_OWNER, 0, "0", "0"))
	}

	sort.Strings(roles)

	latest := make(map[string]uint64, len(roles))
	for _, text := range roles {
		latest[text] = block
	}

	return roles, latest
}

// swapTotalRow is a swap total for comparisons: the input token with its
// amount, and the amount of each output token.
type swapTotalRow struct {
	InputToken  string
	InputAmount string
	Outputs     map[string]string
}

// storedSwapTotals returns the swap totals of a swapper or wallet in their
// stored order.
func storedSwapTotals(account *ledger.Account, totals []*splitspb.SwapTotal) []swapTotalRow {
	out := make([]swapTotalRow, 0, len(totals))

	for _, total := range totals {
		row := swapTotalRow{
			InputToken:  hexAddress(account.TokenAddress(total.GetInputToken())),
			InputAmount: amountOf(total.GetInputAmount()).String(),
			Outputs:     make(map[string]string, len(total.GetOutputs())),
		}

		for _, output := range total.GetOutputs() {
			row.Outputs[hexAddress(account.TokenAddress(output.GetToken()))] = signed(
				output.GetAmount(), output.GetNegative())
		}

		out = append(out, row)
	}

	return out
}

// swapTotalRows collects swap totals from rows, ordered by input token.
type swapTotalRows struct {
	inputs map[string]*big.Int
	rows   map[string]*swapTotalRow
}

func newSwapTotalRows() *swapTotalRows {
	return &swapTotalRows{inputs: make(map[string]*big.Int, 4), rows: make(map[string]*swapTotalRow, 4)}
}

func (s *swapTotalRows) row(input string) *swapTotalRow {
	if s.rows[input] == nil {
		s.rows[input] = &swapTotalRow{InputToken: input, Outputs: make(map[string]string, 2)}
		s.inputs[input] = new(big.Int)
	}

	return s.rows[input]
}

func (s *swapTotalRows) addInput(input, amount string) {
	s.row(input)
	s.inputs[input].Add(s.inputs[input], big10(amount))
}

func (s *swapTotalRows) sorted() []swapTotalRow {
	tokens := make([]string, 0, len(s.rows))
	for token := range s.rows {
		tokens = append(tokens, token)
	}

	sort.Strings(tokens)

	out := make([]swapTotalRow, 0, len(tokens))

	for _, token := range tokens {
		row := *s.rows[token]
		row.InputAmount = s.inputs[token].String()
		out = append(out, row)
	}

	return out
}

func checkSwappers(t *testing.T, env *testEnv, fx *areaFixture) {
	t.Helper()

	for _, row := range fx.Expect.Swappers {
		account := env.account(unhex(t, row.ID))

		swapper := account.Swapper()
		require.NotNil(t, swapper, "swapper %s", row.ID)

		assert.Equal(t, row, swapperRow{
			ID: row.ID, Block: row.Block, Parent: parentOf(account),
			Owner: hexAddress(swapper.GetOwner()), Paused: swapper.GetPaused(),
			Beneficiary:              hexAddress(swapper.GetBeneficiary()),
			TokenToBeneficiary:       hexAddress(account.TokenAddress(swapper.GetOutputToken())),
			DefaultScaledOfferFactor: amountOf(swapper.GetDefaultOfferFactor()).String(),
			Oracle:                   hexAddress(swapper.GetOracle()),
		})

		overrides := make([]pairOverrideRow, 0, len(swapper.GetOverrides()))
		for _, override := range swapper.GetOverrides() {
			overrides = append(overrides, pairOverrideRow{
				Swapper: row.ID, Base: hexAddress(account.TokenAddress(override.GetBase())),
				Quote:             hexAddress(account.TokenAddress(override.GetQuote())),
				ScaledOfferFactor: amountOf(override.GetOfferFactor()).String(),
			})
		}

		wantOverrides := make([]pairOverrideRow, 0, len(fx.Expect.PairOverrides))
		for _, override := range fx.Expect.PairOverrides {
			if override.Swapper == row.ID {
				wantOverrides = append(wantOverrides, override)
			}
		}

		// The rows are recorded ordered by base and quote token.
		assert.Equal(t, wantOverrides, overrides, "pair overrides of %s", row.ID)

		// A row is the balance of a pair of tokens. The swap total of an
		// input token holds the sum of the input amounts of its pairs and
		// the output amount of each.
		want := newSwapTotalRows()

		for _, balance := range fx.Expect.SwapBalances {
			if balance.Swapper != row.ID {
				continue
			}

			want.addInput(balance.InputToken, balance.InputAmount)
			want.row(balance.InputToken).Outputs[balance.OutputToken] = balance.OutputAmount
		}

		assert.Equal(t, want.sorted(), storedSwapTotals(account, swapper.GetSwapTotals()),
			"swap totals of %s", row.ID)

		roles, latest := ownedRoles(row.Block, row.Owner, splitspb.Role_ROLE_BENEFICIARY, row.Beneficiary)
		assert.Equal(t, roles, rolesIn(t, env, account.Address(), latest), "roles in %s", row.ID)
	}
}

func checkWallets(t *testing.T, env *testEnv, fx *areaFixture) {
	t.Helper()

	for _, row := range fx.Expect.Wallets {
		account := env.account(unhex(t, row.ID))

		wallet := account.PassThroughWallet()
		require.NotNil(t, wallet, "wallet %s", row.ID)

		assert.Equal(t, row, walletRow{
			ID: row.ID, Block: row.Block, Parent: parentOf(account),
			Owner: hexAddress(wallet.GetOwner()), Paused: wallet.GetPaused(),
			PassThroughAccount: hexAddress(wallet.GetPassThroughAccount()),
		})
		assert.Equal(t, env.typeOf(wallet.GetPassThroughAccount()), wallet.GetPassThroughAccountType(),
			"type of the pass-through account of %s", row.ID)

		want := newSwapTotalRows()

		for _, balance := range fx.Expect.WalletSwapBalances {
			if balance.Wallet == row.ID {
				want.addInput(balance.InputToken, balance.InputAmount)
			}
		}

		for _, output := range fx.Expect.WalletSwapBalanceOutputs {
			if output.Wallet == row.ID {
				want.row(output.InputToken).Outputs[output.Token] = output.Amount
			}
		}

		assert.Equal(t, want.sorted(), storedSwapTotals(account, wallet.GetSwapTotals()),
			"swap totals of %s", row.ID)

		roles, latest := ownedRoles(row.Block, row.Owner, splitspb.Role_ROLE_PASS_THROUGH,
			row.PassThroughAccount)
		assert.Equal(t, roles, rolesIn(t, env, account.Address(), latest), "roles in %s", row.ID)
	}
}

// storedOracle returns the oracle of a row with what every kind has in
// common compared: the kind, the head's account part, owner and pause
// state, the catalog entry and that the oracle is followed. latestBlock and
// latestActivity of the row are not kept.
func storedOracle(
	t *testing.T,
	env *testEnv,
	row oracleRow,
	kind splitspb.OracleKind,
	followed chain.Kind,
) (*ledger.Account, *splitspb.Oracle, oracleRow) {
	t.Helper()

	address := unhex(t, row.ID)
	account := env.account(address)

	oracle := account.Oracle()
	require.NotNil(t, oracle, "oracle %s", row.ID)
	require.Equal(t, kind, oracle.GetKind(), "oracle %s", row.ID)
	require.NotNil(t, oracle.Owner, "oracle %s", row.ID)
	require.NotNil(t, oracle.Paused, "oracle %s", row.ID)

	// An oracle is no account of the protocol: its head says "oracle".
	assert.Equal(t, typeOracle, account.Type(), "oracle %s", row.ID)

	contract := env.catalog[string(address)]
	require.NotNil(t, contract, "catalog entry of %s", row.ID)
	assert.Equal(t, typeOracle, contract.GetType())
	assert.Equal(t, row.CreatedBlock, contract.GetCreatedBlock())
	assert.Equal(t, followed, env.tracked[string(address)])

	return account, oracle, oracleRow{
		ID: row.ID, Type: oracleKindNames[oracle.GetKind()],
		CreatedBlock: account.Info().GetCreatedBlock(),
		LatestBlock:  row.LatestBlock, LatestActivity: row.LatestActivity,
		Owner: hexAddress(oracle.GetOwner()), Paused: oracle.GetPaused(),
	}
}

func checkUniOracles(t *testing.T, env *testEnv, fx *areaFixture) {
	t.Helper()

	for _, row := range fx.Expect.UniOracles {
		account, oracle, got := storedOracle(t, env, row,
			splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP, chain.KindUniV3Oracle)

		got.DefaultPeriod = optional(amountOf(oracle.GetDefaultPeriod()).String(),
			oracle.DefaultPeriod != nil)
		assert.Equal(t, row, got)
		assert.Nil(t, oracle.SequencerFeed)

		details := make([]uniPairRow, 0, len(oracle.GetPairs()))
		for _, detail := range oracle.GetPairs() {
			details = append(details, uniPairRow{
				Oracle: row.ID,
				Base:   hexAddress(account.TokenAddress(detail.GetBase())),
				Quote:  hexAddress(account.TokenAddress(detail.GetQuote())),
				Pool:   hexAddress(detail.GetPool()), Fee: detail.GetFee(),
				Period: amountOf(detail.GetPeriod()).String(),
			})
		}

		want := make([]uniPairRow, 0, len(fx.Expect.UniPairDetails))
		for _, detail := range fx.Expect.UniPairDetails {
			if detail.Oracle == row.ID {
				want = append(want, detail)
			}
		}

		assert.Equal(t, want, details, "pairs of %s", row.ID)
	}
}

func checkChainlinkOracles(t *testing.T, env *testEnv, fx *areaFixture) {
	t.Helper()

	for _, row := range fx.Expect.ChainlinkOracles {
		account, oracle, got := storedOracle(t, env, row,
			splitspb.OracleKind_ORACLE_KIND_CHAINLINK, chain.KindChainlinkOracle)

		got.SequencerFeed = optional(hexAddress(oracle.GetSequencerFeed()), oracle.SequencerFeed != nil)
		assert.Equal(t, row, got)
		assert.Nil(t, oracle.DefaultPeriod)

		details := make([]chainlinkPairRow, 0, len(oracle.GetPairs()))
		feeds := make([]chainlinkFeedRow, 0, 2*len(oracle.GetPairs()))

		for _, detail := range oracle.GetPairs() {
			base := hexAddress(account.TokenAddress(detail.GetBase()))
			quote := hexAddress(account.TokenAddress(detail.GetQuote()))
			details = append(details, chainlinkPairRow{
				Oracle: row.ID, Base: base, Quote: quote, Inverted: detail.GetInverted(),
			})

			for _, feed := range detail.GetFeeds() {
				feeds = append(feeds, chainlinkFeedRow{
					Oracle: row.ID, Base: base, Quote: quote,
					ID:           jointID(row.ID, base, quote, hexAddress(feed.GetAggregator())),
					AggregatorV3: hexAddress(feed.GetAggregator()),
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
		assert.Equal(t, wantDetails, details, "pairs of %s", row.ID)
		assert.Equal(t, wantFeeds, feeds, "feeds of %s", row.ID)
	}
}

func checkOracles(t *testing.T, env *testEnv, fx *areaFixture) {
	t.Helper()

	checkUniOracles(t, env, fx)
	checkChainlinkOracles(t, env, fx)

	// Unknown oracles: exactly the listed ones, with nothing but a kind,
	// and nobody follows them.
	unknown := make([]string, 0, len(fx.Expect.UnknownOracles))

	for address := range env.touched {
		if !env.exists([]byte(address)) {
			continue
		}

		oracle := env.account([]byte(address)).Oracle()
		if oracle.GetKind() != splitspb.OracleKind_ORACLE_KIND_UNKNOWN {
			continue
		}

		name := hexAddress([]byte(address))
		unknown = append(unknown, name)

		assert.True(t, proto.Equal(&splitspb.Oracle{Kind: splitspb.OracleKind_ORACLE_KIND_UNKNOWN}, oracle),
			"unknown oracle %s", name)
		assert.NotContains(t, env.catalog, address, "unknown oracle %s", name)
	}

	sort.Strings(unknown)
	assert.Equal(t, append([]string{}, fx.Expect.UnknownOracles...), unknown, "unknown oracles")
}

// dispatchAreaFixture runs a fixture's logs, one batch per block.
func dispatchAreaFixture(t *testing.T, fx *areaFixture) *testEnv {
	t.Helper()

	env := fixtureEnv(t, &fx.fixture)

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

	return env
}

// runAreaFixture runs a fixture's logs and compares the files with the
// fixture's rows.
func runAreaFixture(t *testing.T, fx *areaFixture) *testEnv {
	t.Helper()

	env := dispatchAreaFixture(t, fx)

	events := expectedEvents(t, fx.Expect.Events)
	completeEvents(t, env, &fx.fixture, events)
	completeAreaEvents(t, fx, events)
	checkLines(t, env, events)

	checkState(t, env, &fx.fixture)
	checkSwappers(t, env, fx)
	checkWallets(t, env, fx)
	checkOracles(t, env, fx)

	for _, row := range fx.Expect.Accounts {
		if row.Type == accountTypeNames[typeUser] {
			continue
		}

		contract := env.catalog[string(unhex(t, row.ID))]
		require.NotNil(t, contract, "catalog entry of %s", row.ID)
		assert.Equal(t, row.Type, accountTypeNames[contract.GetType()])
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
	for _, file := range areaFixtureFiles(t) {
		t.Run(strings.TrimSuffix(filepath.Base(file), ".json"), func(t *testing.T) {
			runAreaFixture(t, loadAreaFixture(t, file))
		})
	}
}

// TestAreaOrdinaryEventsWriteNoOtherAccount looks at the batches of the
// area's fixtures that wrote ordinary lines only (checkOrdinaryBatches): a
// swap writes to the swapper or wallet and to the heads of the addresses it
// paid, funds passed on to the wallet and the account they went to.
func TestAreaOrdinaryEventsWriteNoOtherAccount(t *testing.T) {
	seen := make(map[splitspb.EventKind]int, len(ordinaryKinds))
	batches := 0

	for _, file := range areaFixtureFiles(t) {
		batches += checkOrdinaryBatches(t, file, runAreaFixture(t, loadAreaFixture(t, file)), seen)
	}

	assert.GreaterOrEqual(t, batches, 5, "batches of ordinary events")

	for _, kind := range []splitspb.EventKind{
		splitspb.EventKind_EVENT_KIND_SWAP_FUNDS,
		splitspb.EventKind_EVENT_KIND_SWAPPED_FUNDS_RECEIVED,
		splitspb.EventKind_EVENT_KIND_PASS_THROUGH_FUNDS,
		splitspb.EventKind_EVENT_KIND_PASS_THROUGH_FUNDS_RECEIVED,
		splitspb.EventKind_EVENT_KIND_DIVERSIFIER_FUNDS_SWAPPED,
		splitspb.EventKind_EVENT_KIND_DIVERSIFIER_SWAPPED_FUNDS_RECEIVED,
	} {
		assert.Positive(t, seen[kind], "batches with %s", kind)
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
