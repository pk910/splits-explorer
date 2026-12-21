package verify

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/catalog"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/rpc"
	"github.com/pk910/splits-explorer/indexer/rpc/rpctest"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
)

const (
	checkedChainID = 100
	testCursor     = 1_000
	testLatest     = 1_950
)

// testAddress returns a made-up address. The first byte varies so that the
// accounts spread over the key prefixes the sampler reads.
func testAddress(name string) []byte {
	return abi.Keccak256([]byte(name))[:20]
}

var (
	testSplitMain = testAddress("SplitMain")
	testWarehouse = testAddress("SplitsWarehouse")
	testToken     = testAddress("token")
	testETH       = make([]byte, 20)
)

type fakeContracts struct {
	ethereum bool
}

func (fakeContracts) ChainID() uint64 { return checkedChainID }

func (fakeContracts) Source([]byte) (chain.Source, bool) { return "", false }

func (fakeContracts) Address(source chain.Source) ([]byte, uint64, bool) {
	switch source {
	case chain.SourceSplitMain:
		return testSplitMain, 1, true
	case chain.SourceSplitsWarehouse:
		return testWarehouse, 1, true
	default:
		return nil, 0, false
	}
}

func (c fakeContracts) Feature(feature chain.Feature) bool {
	return feature == chain.FeatureEthereum && c.ethereum
}

// world is a store and the chain it is compared with.
type world struct {
	t     *testing.T
	st    store.Store
	known *catalog.Catalog

	mu sync.Mutex
	// history tells whether the node answers reads at the cursor block.
	history bool
	// maxRange is the widest eth_getLogs range the node accepts.
	maxRange uint64
	// latest and cursor hold the answers of eth_call by "to|data" at the two
	// blocks; a read without an entry at the cursor has the latest value.
	latest map[string][]byte
	cursor map[string][]byte
	logs   []map[string]any
}

func newWorld(t *testing.T) *world {
	t.Helper()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	return &world{
		t: t, st: st, known: catalog.New(checkedChainID),
		history: true, maxRange: 10_000,
		latest: make(map[string][]byte, 16), cursor: make(map[string][]byte, 16),
	}
}

type noTokens struct{}

func (noTokens) Token(context.Context, []byte) (*splitspb.Token, error) { return nil, nil } //nolint:nilnil // nothing is known

func (w *world) put(outputs []ledger.Output) {
	w.t.Helper()

	for _, output := range outputs {
		_, err := w.st.Put(context.Background(), output.Key, output.Body, store.PutOptions{})
		require.NoError(w.t, err)
	}
}

// account writes the files of one address into the store.
func (w *world) account(address []byte, typ splitspb.AccountType, fill func(file *ledger.Account)) {
	w.t.Helper()

	file := ledger.New(checkedChainID, address, Reader(w.st))
	file.SetInfo(&splitspb.Account{Type: typ, CreatedBlock: 10})

	if fill != nil {
		fill(file)
	}

	outputs, err := file.Files(context.Background(), noTokens{})
	require.NoError(w.t, err)
	w.put(outputs)

	if typ != splitspb.AccountType_ACCOUNT_TYPE_USER {
		w.known.AddContract(&splitspb.Contract{Address: address, Type: typ, CreatedBlock: 10})
	}
}

// seal writes the catalog and the cursor.
func (w *world) seal() {
	w.t.Helper()

	outputs, err := w.known.Files()
	require.NoError(w.t, err)
	w.put(outputs)

	cursor, err := status.EncodeCursor(&status.Cursor{Block: testCursor, Catalog: w.known.Size()})
	require.NoError(w.t, err)

	_, err = w.st.Put(context.Background(), files.CursorKey(checkedChainID), cursor, store.PutOptions{})
	require.NoError(w.t, err)
}

// setSplit gives a split its settings and members.
func setSplit(t *testing.T, file *ledger.Account, split *storedSplit) {
	t.Helper()

	file.SetContract(split.settings())
	require.NoError(t, file.SetMembers(context.Background(), split.Recipients))
}

func readKey(to, data []byte) string {
	return hex.EncodeToString(to) + "|" + hex.EncodeToString(data)
}

// answer sets what a read returns at the latest block and, if atCursor is
// not nil, what it returned at the cursor block.
func (w *world) answer(to []byte, function *abi.Function, inputs []any, latest, atCursor []byte) {
	w.t.Helper()

	data, err := function.EncodeInput(inputs...)
	require.NoError(w.t, err)

	w.latest[readKey(to, data)] = latest
	if atCursor != nil {
		w.cursor[readKey(to, data)] = atCursor
	}
}

func wordOf(value int64) []byte {
	return big.NewInt(value).FillBytes(make([]byte, 32))
}

func (w *world) splitMainBalance(owner, token []byte, latest, atCursor []byte) {
	if isZero(token) {
		w.answer(testSplitMain, fnGetETHBalance, []any{owner}, latest, atCursor)

		return
	}

	w.answer(testSplitMain, fnGetERC20Balance, []any{owner, token}, latest, atCursor)
}

func (w *world) warehouseBalance(owner, token []byte, latest, atCursor []byte) {
	w.answer(testWarehouse, fnBalanceOf, []any{owner, tokenID(token)}, latest, atCursor)
}

// emit adds a log to the chain.
func (w *world) emit(block uint64, address []byte, data []byte, topics ...[]byte) {
	encoded := make([]string, 0, len(topics))
	for _, topic := range topics {
		encoded = append(encoded, "0x"+hex.EncodeToString(topic))
	}

	w.logs = append(w.logs, map[string]any{
		"address":          "0x" + hex.EncodeToString(address),
		"topics":           encoded,
		"data":             "0x" + hex.EncodeToString(data),
		"blockNumber":      rpctest.Quantity(block),
		"blockHash":        "0x" + strings.Repeat("11", 32),
		"transactionHash":  "0x" + strings.Repeat("22", 32),
		"transactionIndex": "0x0",
		"logIndex":         rpctest.Quantity(uint64(len(w.logs))),
	})
}

func parseQuantity(t *testing.T, text string) uint64 {
	t.Helper()

	value, err := strconv.ParseUint(strings.TrimPrefix(text, "0x"), 16, 64)
	require.NoError(t, err)

	return value
}

func (w *world) handle(method string, params []json.RawMessage) (any, *rpctest.Error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	switch method {
	case "eth_chainId":
		return rpctest.Quantity(checkedChainID), nil
	case "eth_getBlockByNumber":
		return map[string]any{
			"number": rpctest.Quantity(testLatest), "timestamp": "0x1",
			"hash": "0x" + strings.Repeat("11", 32), "parentHash": "0x" + strings.Repeat("10", 32),
		}, nil
	case "eth_call":
		var (
			message struct{ To, Input string }
			block   string
		)

		require.NoError(w.t, json.Unmarshal(params[0], &message))
		require.NoError(w.t, json.Unmarshal(params[1], &block))

		key := strings.TrimPrefix(message.To, "0x") + "|" + strings.TrimPrefix(message.Input, "0x")
		value := w.latest[key]

		if block != "latest" {
			if !w.history {
				return nil, &rpctest.Error{Code: -32000, Message: "missing trie node 0102 (path )"}
			}

			assert.Equal(w.t, uint64(testCursor), parseQuantity(w.t, block))

			if old, ok := w.cursor[key]; ok {
				value = old
			}
		}

		return "0x" + hex.EncodeToString(value), nil
	case "eth_getLogs":
		return w.filterLogs(params[0])
	default:
		return nil, &rpctest.Error{Code: -32601, Message: "method not found"}
	}
}

func (w *world) filterLogs(raw json.RawMessage) (any, *rpctest.Error) {
	var filter struct {
		FromBlock, ToBlock string
		Address            []string
		Topics             [][]string
	}

	require.NoError(w.t, json.Unmarshal(raw, &filter))

	from, to := parseQuantity(w.t, filter.FromBlock), parseQuantity(w.t, filter.ToBlock)
	if to-from+1 > w.maxRange {
		return nil, &rpctest.Error{Code: -32005, Message: "query exceeds limit of " +
			strconv.FormatUint(w.maxRange, 10) + " blocks"}
	}

	contains := func(list []string, value string) bool {
		for _, item := range list {
			if item == value {
				return true
			}
		}

		return false
	}

	out := make([]map[string]any, 0, len(w.logs))

	for _, log := range w.logs {
		block := parseQuantity(w.t, log["blockNumber"].(string))
		topics, _ := log["topics"].([]string)

		match := block >= from && block <= to && contains(filter.Address, log["address"].(string))

		for position, alternatives := range filter.Topics {
			if len(alternatives) == 0 {
				continue
			}

			if position >= len(topics) || !contains(alternatives, topics[position]) {
				match = false
			}
		}

		if match {
			out = append(out, log)
		}
	}

	return out, nil
}

// check runs the chain check against the world.
func (w *world) check(opts ChainOptions, contracts chain.Contracts) (*ChainReport, *rpctest.Server) {
	w.t.Helper()

	server := rpctest.NewServer(w.t, w.handle)

	log := logrus.New()
	log.SetOutput(io.Discard)

	client, err := rpc.NewClient(log, &rpc.Config{
		Endpoints: []rpc.Endpoint{rpc.Endpoint(server.URL())}, RequestsPerSecond: -1,
	})
	require.NoError(w.t, err)
	require.NoError(w.t, client.Start(context.Background()))

	w.t.Cleanup(func() { _ = client.Stop() })

	report, err := Chain(context.Background(), log, w.st,
		chain.Info{Name: "test", ID: checkedChainID}, contracts, client, opts)
	require.NoError(w.t, err)

	return report, server
}

func recipients(accounts ...[]byte) []*splitspb.Member {
	// SplitMain wants ascending accounts.
	sorted := append([][]byte(nil), accounts...)
	for i := range sorted {
		for j := i + 1; j < len(sorted); j++ {
			if bytes.Compare(sorted[j], sorted[i]) < 0 {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}

	out := make([]*splitspb.Member, 0, len(sorted))
	for i, address := range sorted {
		out = append(out, &splitspb.Member{
			Address: address, Index: uint32(i), Share: big.NewInt(1_000_000 / int64(len(sorted))).Bytes(),
		})
	}

	return out
}

// balanceOf sets what an address holds inside SplitMain or the warehouse.
func balanceOf(file *ledger.Account, contract, token []byte, amount int64) {
	_ = file.UpdateTotal(context.Background(), token, 10, func(total *splitspb.Total) {
		value, negative := ledger.Unsigned(big.NewInt(amount))

		if bytes.Equal(contract, testSplitMain) {
			total.SplitMainBalance, total.SplitMainBalanceNegative = value, negative
		} else {
			total.WarehouseBalance, total.WarehouseBalanceNegative = value, negative
		}
	})
}

func hashV1(t *testing.T, split *storedSplit) []byte {
	t.Helper()

	hash, err := storedV1(split)
	require.NoError(t, err)

	return hash
}

func hashV2(t *testing.T, split *storedSplit) []byte {
	t.Helper()

	hash, err := storedV2(split)
	require.NoError(t, err)

	return hash
}

// withdrawalData encodes the non-indexed part of a Withdrawal event.
func withdrawalData(ethAmount int64, tokens [][]byte, amounts []int64) []byte {
	out := make([]byte, 0, 32*(5+2*len(tokens)))
	out = append(out, wordOf(ethAmount)...)
	out = append(out, wordOf(0x60)...)
	out = append(out, wordOf(int64(0x60+32*(1+len(tokens))))...)
	out = append(out, wordOf(int64(len(tokens)))...)

	for _, token := range tokens {
		out = append(out, addressTopic(token)...)
	}

	out = append(out, wordOf(int64(len(amounts)))...)

	for _, amount := range amounts {
		out = append(out, wordOf(amount)...)
	}

	return out
}

// received returns a line of what an address received from a split.
func received(file *ledger.Account, kind splitspb.EventKind, block uint64, split, token []byte, amount int64) *splitspb.Line {
	return &splitspb.Line{
		Kind: kind, Block: block, Contract: split,
		Amounts: []*splitspb.TokenAmount{{Token: file.Token(token), Amount: big.NewInt(amount).Bytes()}},
	}
}

// The accounts of the standard world, by what is expected of them.
var (
	splitEqual     = testAddress("v1 split, equal")
	splitUpdated   = testAddress("v1 split, updated after the cursor")
	splitUnknown   = testAddress("v1 split, unknown recipients")
	splitWrong     = testAddress("v1 split, wrong recipients")
	walletEqual    = testAddress("v2 split, equal")
	walletUpdated  = testAddress("v2 split, updated after the cursor")
	userEqual      = testAddress("user, equal balances")
	userWithdrew   = testAddress("user, withdrew a token after the cursor")
	userPaid       = testAddress("user, paid by a distribution after the cursor")
	userFee        = testAddress("user, paid a distributor fee after the cursor")
	userQuirk      = testAddress("user, ETH balance reset by the subgraph")
	userWrong      = testAddress("user, wrong balance")
	userTransfer   = testAddress("user, warehouse transfer after the cursor")
	userWrongHouse = testAddress("user, wrong warehouse balance")
)

// standardWorld builds a store and a chain with one account per outcome.
func standardWorld(t *testing.T) *world {
	t.Helper()

	w := newWorld(t)
	other := testAddress("somebody")

	// Splits v1.
	plain := &storedSplit{Recipients: recipients(userEqual, userPaid, other)}
	w.account(splitEqual, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, func(file *ledger.Account) {
		setSplit(t, file, plain)
		// The split's own balance in SplitMain is not comparable.
		balanceOf(file, testSplitMain, testETH, 1)
	})
	w.answer(testSplitMain, fnGetHash, []any{splitEqual}, hashV1(t, plain), nil)

	before := &storedSplit{Recipients: recipients(userEqual, other), DistributorFee: []byte{0x27, 0x10}}
	after := &storedSplit{Recipients: recipients(userEqual, userWrong)}
	w.account(splitUpdated, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, func(file *ledger.Account) {
		setSplit(t, file, before)
	})
	w.answer(testSplitMain, fnGetHash, []any{splitUpdated}, hashV1(t, after), hashV1(t, before))
	w.emit(testCursor+5, testSplitMain, nil, topicsSplitV1[3], addressTopic(splitUpdated))

	w.account(splitUnknown, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, func(file *ledger.Account) {
		setSplit(t, file, &storedSplit{RecipientsUnknown: true})
	})

	w.account(splitWrong, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, func(file *ledger.Account) {
		setSplit(t, file, &storedSplit{Recipients: recipients(userEqual, other)})
	})
	w.answer(testSplitMain, fnGetHash, []any{splitWrong}, hashV1(t, after), nil)
	// An update of another split must not explain this one.
	w.emit(testCursor+6, testSplitMain, nil, topicsSplitV1[1], addressTopic(other))

	// Splits v2.
	pull := &storedSplit{Recipients: recipients(userEqual, other), DistributorFee: []byte{0x64}}
	w.account(walletEqual, splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2, func(file *ledger.Account) {
		setSplit(t, file, pull)
	})
	w.answer(walletEqual, fnSplitHash, nil, hashV2(t, pull), nil)

	w.account(walletUpdated, splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2, func(file *ledger.Account) {
		setSplit(t, file, pull)
	})
	w.answer(walletUpdated, fnSplitHash, nil, hashV2(t, after), hashV2(t, pull))
	w.emit(testLatest, walletUpdated, nil, topicSplitUpdated)

	// Balances in SplitMain.
	w.account(userEqual, splitspb.AccountType_ACCOUNT_TYPE_USER, func(file *ledger.Account) {
		balanceOf(file, testSplitMain, testETH, 500)
		balanceOf(file, testSplitMain, testToken, 1)
		balanceOf(file, testWarehouse, testToken, 77)
	})
	w.splitMainBalance(userEqual, testETH, wordOf(500), nil)
	w.splitMainBalance(userEqual, testToken, wordOf(1), nil)
	w.warehouseBalance(userEqual, testToken, wordOf(77), nil)

	w.account(userWithdrew, splitspb.AccountType_ACCOUNT_TYPE_USER, func(file *ledger.Account) {
		balanceOf(file, testSplitMain, testETH, 40)
		balanceOf(file, testSplitMain, testToken, 900)
	})
	w.splitMainBalance(userWithdrew, testETH, wordOf(40), nil)
	w.splitMainBalance(userWithdrew, testToken, wordOf(1), wordOf(900))
	w.emit(testCursor+1, testSplitMain, withdrawalData(0, [][]byte{testToken}, []int64{899}),
		eventWithdrawal.Topic, addressTopic(userWithdrew))

	w.account(userPaid, splitspb.AccountType_ACCOUNT_TYPE_USER, func(file *ledger.Account) {
		balanceOf(file, testSplitMain, testToken, 10)
		file.AddRelation(&splitspb.Relation{
			Role: splitspb.Role_ROLE_RECIPIENT, Contract: splitEqual, SinceBlock: 10, Index: 1,
			ContractType: splitspb.AccountType_ACCOUNT_TYPE_SPLIT, Share: []byte{1},
		})
	})
	w.splitMainBalance(userPaid, testToken, wordOf(60), wordOf(10))
	w.emit(testCursor+300, testSplitMain, wordOf(150), topicDistributeERC20,
		addressTopic(splitEqual), addressTopic(testToken), addressTopic(other))

	w.account(userFee, splitspb.AccountType_ACCOUNT_TYPE_USER, func(file *ledger.Account) {
		balanceOf(file, testSplitMain, testETH, 3)
	})
	w.splitMainBalance(userFee, testETH, wordOf(8), wordOf(3))
	w.emit(testCursor+400, testSplitMain, wordOf(500), topicDistributeETH,
		addressTopic(splitUpdated), addressTopic(userFee))

	// The subgraph set the ETH balance to 1 on a withdrawal of the token
	// only; SplitMain still holds what the two distributions paid.
	w.account(userQuirk, splitspb.AccountType_ACCOUNT_TYPE_USER, func(file *ledger.Account) {
		balanceOf(file, testSplitMain, testETH, 31)

		lines := []*splitspb.Line{
			received(file, splitspb.EventKind_EVENT_KIND_DISTRIBUTION_RECEIVED, 20, splitEqual, testETH, 70),
			// A v2 split pays into the warehouse, not into SplitMain.
			received(file, splitspb.EventKind_EVENT_KIND_DISTRIBUTION_RECEIVED, 21, walletEqual, testETH, 5000),
			{
				Kind: splitspb.EventKind_EVENT_KIND_WITHDRAWAL, Block: 30, Count: 2,
				Amounts: []*splitspb.TokenAmount{
					{Token: file.Token(testETH)},
					{Token: file.Token(testToken), Amount: []byte{12}},
				},
			},
			received(file, splitspb.EventKind_EVENT_KIND_DISTRIBUTION_FEE_RECEIVED, 40, splitEqual, testETH, 30),
		}

		for _, line := range lines {
			_, err := file.Append(context.Background(), line, nil)
			require.NoError(t, err)
		}
	})
	w.splitMainBalance(userQuirk, testETH, wordOf(100), nil)

	w.account(userWrong, splitspb.AccountType_ACCOUNT_TYPE_USER, func(file *ledger.Account) {
		balanceOf(file, testSplitMain, testETH, 5)
	})
	w.splitMainBalance(userWrong, testETH, wordOf(7), nil)

	// Balances in the warehouse.
	w.account(userTransfer, splitspb.AccountType_ACCOUNT_TYPE_USER, func(file *ledger.Account) {
		balanceOf(file, testWarehouse, testToken, 20)
		balanceOf(file, testWarehouse, testETH, 9)
	})
	w.warehouseBalance(userTransfer, testToken, wordOf(45), wordOf(20))
	w.warehouseBalance(userTransfer, testETH, wordOf(9), nil)
	w.emit(testCursor+700, testWarehouse, wordOf(25), topicWarehouseXfr,
		addressTopic(other), addressTopic(userTransfer), addressTopic(testToken))

	w.account(userWrongHouse, splitspb.AccountType_ACCOUNT_TYPE_USER, func(file *ledger.Account) {
		balanceOf(file, testWarehouse, testToken, 20)
	})
	w.warehouseBalance(userWrongHouse, testToken, wordOf(19), nil)
	// A transfer of another token must not explain it.
	w.emit(testCursor+2, testWarehouse, wordOf(1), topicWarehouseXfr,
		addressTopic(userWrongHouse), addressTopic(other), addressTopic(testETH))

	// The zero address's warehouse entry is the negated supply.
	w.account(testETH, splitspb.AccountType_ACCOUNT_TYPE_USER, func(file *ledger.Account) {
		balanceOf(file, testWarehouse, testToken, -161)
	})

	w.seal()

	return w
}

type expectedCase struct {
	check   string
	address []byte
	token   []byte
	outcome Outcome
}

var standardExpectations = []expectedCase{
	{CheckSplitV1, splitUpdated, nil, OutcomeChanged},
	{CheckSplitV1, splitWrong, nil, OutcomeUnexplained},
	{CheckSplitV2, walletUpdated, nil, OutcomeChanged},
	{CheckSplitMainBalance, userWithdrew, testToken, OutcomeChanged},
	{CheckSplitMainBalance, userPaid, testToken, OutcomeChanged},
	{CheckSplitMainBalance, userFee, testETH, OutcomeChanged},
	{CheckSplitMainBalance, userQuirk, testETH, OutcomeKnownDifference},
	{CheckSplitMainBalance, userWrong, testETH, OutcomeUnexplained},
	{CheckWarehouseBalance, userTransfer, testToken, OutcomeChanged},
	{CheckWarehouseBalance, userWrongHouse, testToken, OutcomeUnexplained},
}

var standardCounts = []CheckCounts{
	{Name: CheckSplitV1, Sampled: 4, Equal: 1, Changed: 1, UnknownRecipients: 1, Unexplained: 1},
	{Name: CheckSplitV2, Sampled: 2, Equal: 1, Changed: 1},
	{
		Name: CheckSplitMainBalance, Sampled: 8, Equal: 3, Changed: 3, KnownDifference: 1,
		Unexplained: 1, NotComparable: 1,
	},
	{Name: CheckWarehouseBalance, Sampled: 4, Equal: 2, Changed: 1, Unexplained: 1, NotComparable: 1},
}

func assertStandard(t *testing.T, report *ChainReport) {
	t.Helper()

	assert.Equal(t, uint64(testCursor), report.CursorBlock)
	assert.Equal(t, uint64(testLatest), report.LatestBlock)

	require.Len(t, report.Checks, len(standardCounts))

	for i, want := range standardCounts {
		assert.Equal(t, want, *report.Checks[i], want.Name)
	}

	assert.Equal(t, 3, report.Unexplained())
	require.Len(t, report.Cases, len(standardExpectations))

	for _, want := range standardExpectations {
		found := false

		for _, item := range report.Cases {
			if item.Check == want.check && bytes.Equal(item.Address, want.address) &&
				bytes.Equal(item.Token, want.token) {
				found = true

				assert.Equal(t, want.outcome, item.Outcome, "%s %s: %s", want.check, HexAddr(want.address), item.Note)
				assert.NotEqual(t, item.Stored, item.Chain)
			}
		}

		assert.True(t, found, "%s %s is not in the report", want.check, HexAddr(want.address))
	}

	// Unexplained cases come first.
	for i := range 3 {
		assert.Equal(t, OutcomeUnexplained, report.Cases[i].Outcome)
	}
}

// A node that keeps old state: every difference is settled by one read at
// the cursor block and no log is fetched.
func TestChainExplainedByState(t *testing.T) {
	w := standardWorld(t)

	report, server := w.check(ChainOptions{Sample: 50, Seed: 1}, fakeContracts{})

	assertStandard(t, report)
	assert.Equal(t, explainedByState, report.Explained)
	assert.Zero(t, server.Calls("eth_getLogs"))

	for _, item := range report.Cases {
		if item.Outcome == OutcomeChanged {
			assert.Equal(t, "equal at the cursor block", item.Note)
		}
	}
}

// A node without old state: the logs since the cursor explain the same
// differences, in ranges the node accepts.
func TestChainExplainedByLogs(t *testing.T) {
	w := standardWorld(t)
	w.history = false
	w.maxRange = 100

	report, server := w.check(ChainOptions{Sample: 50, Seed: 1, MaxLogRange: 1_000}, fakeContracts{})

	assertStandard(t, report)
	assert.Equal(t, explainedByLogs, report.Explained)
	assert.Positive(t, server.Calls("eth_getLogs"))

	for _, item := range report.Cases {
		if item.Outcome == OutcomeChanged {
			assert.Contains(t, item.Note, "in block ")
		}
	}
}

// On Ethereum the subgraph's withdrawal handler has no such flaw, so the
// same difference stays unexplained there.
func TestChainKnownDifferenceNotOnEthereum(t *testing.T) {
	w := standardWorld(t)

	report, _ := w.check(ChainOptions{Sample: 50, Seed: 1}, fakeContracts{ethereum: true})

	assert.Equal(t, 4, report.Unexplained())

	for _, item := range report.Cases {
		if bytes.Equal(item.Address, userQuirk) {
			assert.Equal(t, OutcomeUnexplained, item.Outcome)
			assert.Contains(t, item.Note, "a replay of the account's log gives the chain's value")
		}
	}
}

func TestChainSampleFollowsSeed(t *testing.T) {
	w := standardWorld(t)

	sampled := func(seed uint64) []string {
		report, _ := w.check(ChainOptions{Sample: 2, Seed: seed}, fakeContracts{})

		out := make([]string, 0, 8)

		for _, check := range report.Checks {
			assert.LessOrEqual(t, check.Sampled, 2, check.Name)
		}

		for _, item := range report.Cases {
			out = append(out, item.Check+" "+HexAddr(item.Address)+" "+HexAddr(item.Token))
		}

		return out
	}

	first := sampled(42)
	assert.Equal(t, first, sampled(42))

	different := false

	for seed := uint64(1); seed < 20 && !different; seed++ {
		different = !assert.ObjectsAreEqual(first, sampled(seed))
	}

	assert.True(t, different, "the seed does not change the sample")
}

func TestChainReadsAreBatched(t *testing.T) {
	w := standardWorld(t)

	_, server := w.check(ChainOptions{Sample: 50, Seed: 1}, fakeContracts{})

	// 17 reads at the latest block and 10 at the cursor block, in groups,
	// and the latest block.
	assert.Equal(t, 27, server.Calls("eth_call"))
	assert.Equal(t, 4+2+1, server.Requests())

	for _, size := range server.Batches() {
		assert.LessOrEqual(t, size, callGroup)
	}
}

func TestChainReportText(t *testing.T) {
	w := standardWorld(t)

	report, _ := w.check(ChainOptions{Sample: 50, Seed: 9}, fakeContracts{})

	var out bytes.Buffer

	require.NoError(t, report.Write(&out))

	// The header is a table whose column width depends on its rows.
	text := regexp.MustCompile(` {2,}`).ReplaceAllString(out.String(), "  ")
	assert.Contains(t, text, "seed  9")
	assert.Contains(t, text, "store cursor  block 1000")
	assert.Contains(t, text, "unexplained differences: 3")
	assert.Contains(t, text, "\nunexplained:\n")
	assert.Contains(t, text, "\nchanged after the cursor:\n")
	assert.Contains(t, text, "\nknown subgraph difference:\n")
	assert.Contains(t, text, "SplitMain balance "+HexAddr(userWrong)+" token "+HexAddr(testETH)+
		"\n  stored 5\n  chain  7\n")
	assert.Less(t, strings.Index(text, "\nunexplained:\n"), strings.Index(text, "\nchanged after the cursor:\n"))
}

// A store whose chain has no cursor cannot be checked.
func TestChainNeedsCursor(t *testing.T) {
	w := newWorld(t)

	log := logrus.New()
	log.SetOutput(io.Discard)

	_, err := Chain(context.Background(), log, w.st, chain.Info{Name: "test", ID: checkedChainID},
		fakeContracts{}, nil, ChainOptions{})
	require.ErrorIs(t, err, ErrNoCursor)
}

func TestWithdrew(t *testing.T) {
	other := testAddress("another token")

	tests := []struct {
		name  string
		data  []byte
		token []byte
		want  bool
	}{
		{"ETH taken", withdrawalData(5, nil, nil), testETH, true},
		{"ETH not taken", withdrawalData(0, [][]byte{testToken}, []int64{3}), testETH, false},
		{"token taken", withdrawalData(0, [][]byte{other, testToken}, []int64{3, 4}), testToken, true},
		{"another token taken", withdrawalData(5, [][]byte{other}, []int64{3}), testToken, false},
		{"undecodable counts as a change", []byte{1, 2, 3}, testToken, true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			log := &rpc.Log{
				Topics: [][]byte{eventWithdrawal.Topic, addressTopic(userEqual)},
				Data:   test.data,
			}

			assert.Equal(t, test.want, withdrew(log, test.token))
		})
	}
}

// A followed split without usable settings has no hash; it is reported,
// never passed.
func TestChainSplitWithoutHash(t *testing.T) {
	w := newWorld(t)

	missing := testAddress("registered, no account")
	impossible := testAddress("recipient with a short address")

	w.known.AddContract(&splitspb.Contract{Address: missing, Type: splitspb.AccountType_ACCOUNT_TYPE_SPLIT})
	w.account(impossible, splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2, func(file *ledger.Account) {
		setSplit(t, file, &storedSplit{Recipients: []*splitspb.Member{{Address: []byte{1, 2}}}})
	})
	w.answer(testSplitMain, fnGetHash, []any{missing}, wordOf(0), nil)
	w.answer(impossible, fnSplitHash, nil, wordOf(99), nil)
	w.seal()

	report, _ := w.check(ChainOptions{Seed: 1}, fakeContracts{})

	assert.Equal(t, 2, report.Unexplained())
	require.Len(t, report.Cases, 2)

	for _, item := range report.Cases {
		if bytes.Equal(item.Address, missing) {
			assert.Equal(t, "(no split settings)", item.Stored)
		} else {
			assert.Contains(t, item.Stored, "split cannot be hashed")
		}
	}
}

// Differences that go back to the blocks in which the Splits indexer lost
// its call handlers are a defect of the dump and are reported as such.
func TestChainDumpDefect(t *testing.T) {
	lostCallHandlers[checkedChainID] = []blockRange{{500, 600}, {700, 700}}

	t.Cleanup(func() { delete(lostCallHandlers, checkedChainID) })

	w := newWorld(t)
	w.maxRange = 50

	tooHigh := testAddress("withdrawal not deducted")
	tooLow := testAddress("distribution not credited")
	notUpdated := testAddress("update not seen")
	elsewhere := testAddress("wrong for another reason")
	split := testAddress("a split")

	record := &storedSplit{Recipients: recipients(tooLow, elsewhere)}
	w.account(split, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, func(file *ledger.Account) {
		setSplit(t, file, record)
	})
	w.answer(testSplitMain, fnGetHash, []any{split}, hashV1(t, record), nil)

	w.account(notUpdated, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, func(file *ledger.Account) {
		setSplit(t, file, record)
	})
	w.answer(testSplitMain, fnGetHash, []any{notUpdated}, wordOf(5), nil)
	w.emit(700, testSplitMain, nil, topicsSplitV1[1], addressTopic(notUpdated))

	w.account(tooHigh, splitspb.AccountType_ACCOUNT_TYPE_USER, func(file *ledger.Account) {
		balanceOf(file, testSplitMain, testETH, 900)
	})
	w.splitMainBalance(tooHigh, testETH, wordOf(1), nil)
	w.emit(510, testSplitMain, withdrawalData(899, nil, nil),
		eventWithdrawal.Topic, addressTopic(tooHigh))

	w.account(tooLow, splitspb.AccountType_ACCOUNT_TYPE_USER, func(file *ledger.Account) {
		balanceOf(file, testSplitMain, testToken, 10)
		file.AddRelation(&splitspb.Relation{
			Role: splitspb.Role_ROLE_RECIPIENT, Contract: split, SinceBlock: 10, Share: []byte{1},
			ContractType: splitspb.AccountType_ACCOUNT_TYPE_SPLIT,
		})
	})
	w.splitMainBalance(tooLow, testToken, wordOf(60), nil)
	w.emit(600, testSplitMain, wordOf(100), topicDistributeERC20,
		addressTopic(split), addressTopic(testToken), addressTopic(testETH))

	// A withdrawal outside the lost blocks explains nothing.
	w.account(elsewhere, splitspb.AccountType_ACCOUNT_TYPE_USER, func(file *ledger.Account) {
		balanceOf(file, testSplitMain, testETH, 900)
	})
	w.splitMainBalance(elsewhere, testETH, wordOf(1), nil)
	w.emit(650, testSplitMain, withdrawalData(899, nil, nil),
		eventWithdrawal.Topic, addressTopic(elsewhere))

	w.seal()

	report, _ := w.check(ChainOptions{Seed: 1}, fakeContracts{ethereum: true})

	assert.Equal(t, CheckCounts{Name: CheckSplitV1, Sampled: 2, Equal: 1, DumpDefect: 1}, *report.Checks[0])
	assert.Equal(t, CheckCounts{
		Name: CheckSplitMainBalance, Sampled: 3, DumpDefect: 2, Unexplained: 1,
	}, *report.Checks[2])
	require.Len(t, report.Cases, 4)
	assert.Equal(t, elsewhere, report.Cases[0].Address)

	for _, item := range report.Cases[1:] {
		assert.Equal(t, OutcomeDumpDefect, item.Outcome)
		assert.Contains(t, item.Note, "which the Splits indexer did not account")
	}

	var out bytes.Buffer

	require.NoError(t, report.Write(&out))
	assert.Contains(t, out.String(), "\ndump defect: lost call handlers:\n")
}
