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
	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/rpc"
	"github.com/pk910/splits-explorer/indexer/rpc/rpctest"
	"github.com/pk910/splits-explorer/indexer/spxpb"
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
	t   *testing.T
	st  store.Store
	reg *registry.Registry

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
		t: t, st: st, reg: registry.New(checkedChainID, 0),
		history: true, maxRange: 10_000,
		latest: make(map[string][]byte, 16), cursor: make(map[string][]byte, 16),
	}
}

// account writes one account into the store.
func (w *world) account(address []byte, typ spxpb.AccountType, fill func(file *account.File)) {
	w.t.Helper()

	file := account.New(checkedChainID, address, account.DefaultLimits())
	file.SetAccount(&spxpb.Account{Type: typ, CreatedBlock: 10})

	if fill != nil {
		fill(file)
	}

	result, err := file.Commit(0)
	require.NoError(w.t, err)

	for _, mutation := range result.Mutations {
		require.NoError(w.t, journal.Apply(context.Background(), w.st, mutation, 0))
	}

	if typ != spxpb.AccountType_ACCOUNT_TYPE_USER {
		require.NoError(w.t, w.reg.AddContract(&spxpb.Contract{Address: address, Type: typ, CreatedBlock: 10}))
	}
}

// seal writes the registry and the cursor.
func (w *world) seal() {
	w.t.Helper()

	mutations, err := w.reg.Commit(0)
	require.NoError(w.t, err)

	for _, mutation := range mutations {
		require.NoError(w.t, journal.Apply(context.Background(), w.st, mutation, 0))
	}

	require.NoError(w.t, registry.WriteCursor(context.Background(), w.st, checkedChainID,
		&registry.Cursor{Block: testCursor}))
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

func recipients(accounts ...[]byte) []*spxpb.Recipient {
	// SplitMain wants ascending accounts.
	sorted := append([][]byte(nil), accounts...)
	for i := range sorted {
		for j := i + 1; j < len(sorted); j++ {
			if bytes.Compare(sorted[j], sorted[i]) < 0 {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}

	out := make([]*spxpb.Recipient, 0, len(sorted))
	for i, address := range sorted {
		out = append(out, &spxpb.Recipient{
			Account: address, Idx: uint32(i), Ownership: account.AmountBytes(big.NewInt(1_000_000 / int64(len(sorted)))),
		})
	}

	return out
}

func balanceOf(file *account.File, contract, token []byte, amount int64) {
	file.SetAmount(spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_BALANCE, contract, token, big.NewInt(amount))
}

func hashV1(t *testing.T, split *spxpb.Split) []byte {
	t.Helper()

	hash, err := HashSplitV1(split)
	require.NoError(t, err)

	return hash
}

func hashV2(t *testing.T, split *spxpb.Split) []byte {
	t.Helper()

	hash, err := HashSplitV2(split)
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

func pairs(values ...string) []*spxpb.KeyValue {
	out := make([]*spxpb.KeyValue, 0, len(values)/2)
	for i := 0; i+1 < len(values); i += 2 {
		out = append(out, &spxpb.KeyValue{Key: values[i], Value: values[i+1]})
	}

	return out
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
	plain := &spxpb.Split{Recipients: recipients(userEqual, userPaid, other)}
	w.account(splitEqual, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, func(file *account.File) {
		file.SetSplit(plain)
		// The split's own balance in SplitMain is not comparable.
		balanceOf(file, testSplitMain, testETH, 1)
	})
	w.answer(testSplitMain, fnGetHash, []any{splitEqual}, hashV1(t, plain), nil)

	before := &spxpb.Split{Recipients: recipients(userEqual, other), DistributorFee: []byte{0x27, 0x10}}
	after := &spxpb.Split{Recipients: recipients(userEqual, userWrong)}
	w.account(splitUpdated, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, func(file *account.File) {
		file.SetSplit(before)
	})
	w.answer(testSplitMain, fnGetHash, []any{splitUpdated}, hashV1(t, after), hashV1(t, before))
	w.emit(testCursor+5, testSplitMain, nil, topicsSplitV1[3], addressTopic(splitUpdated))

	w.account(splitUnknown, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, func(file *account.File) {
		file.SetSplit(&spxpb.Split{RecipientsUnknown: true})
	})

	w.account(splitWrong, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, func(file *account.File) {
		file.SetSplit(&spxpb.Split{Recipients: recipients(userEqual, other)})
	})
	w.answer(testSplitMain, fnGetHash, []any{splitWrong}, hashV1(t, after), nil)
	// An update of another split must not explain this one.
	w.emit(testCursor+6, testSplitMain, nil, topicsSplitV1[1], addressTopic(other))

	// Splits v2.
	pull := &spxpb.Split{Recipients: recipients(userEqual, other), DistributorFee: []byte{0x64}}
	w.account(walletEqual, spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2, func(file *account.File) {
		file.SetSplit(pull)
	})
	w.answer(walletEqual, fnSplitHash, nil, hashV2(t, pull), nil)

	w.account(walletUpdated, spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2, func(file *account.File) {
		file.SetSplit(pull)
	})
	w.answer(walletUpdated, fnSplitHash, nil, hashV2(t, after), hashV2(t, pull))
	w.emit(testLatest, walletUpdated, nil, topicSplitUpdated)

	// Balances in SplitMain.
	w.account(userEqual, spxpb.AccountType_ACCOUNT_TYPE_USER, func(file *account.File) {
		balanceOf(file, testSplitMain, testETH, 500)
		balanceOf(file, testSplitMain, testToken, 1)
		balanceOf(file, testWarehouse, testToken, 77)
	})
	w.splitMainBalance(userEqual, testETH, wordOf(500), nil)
	w.splitMainBalance(userEqual, testToken, wordOf(1), nil)
	w.warehouseBalance(userEqual, testToken, wordOf(77), nil)

	w.account(userWithdrew, spxpb.AccountType_ACCOUNT_TYPE_USER, func(file *account.File) {
		balanceOf(file, testSplitMain, testETH, 40)
		balanceOf(file, testSplitMain, testToken, 900)
	})
	w.splitMainBalance(userWithdrew, testETH, wordOf(40), nil)
	w.splitMainBalance(userWithdrew, testToken, wordOf(1), wordOf(900))
	w.emit(testCursor+1, testSplitMain, withdrawalData(0, [][]byte{testToken}, []int64{899}),
		eventWithdrawal.Topic, addressTopic(userWithdrew))

	w.account(userPaid, spxpb.AccountType_ACCOUNT_TYPE_USER, func(file *account.File) {
		balanceOf(file, testSplitMain, testToken, 10)
		file.AddRelation(&spxpb.Relation{
			Role: spxpb.Role_ROLE_RECIPIENT, Contract: splitEqual, SinceBlock: 10, Idx: 1,
			Ownership: []byte{1},
		})
	})
	w.splitMainBalance(userPaid, testToken, wordOf(60), wordOf(10))
	w.emit(testCursor+300, testSplitMain, wordOf(150), topicDistributeERC20,
		addressTopic(splitEqual), addressTopic(testToken), addressTopic(other))

	w.account(userFee, spxpb.AccountType_ACCOUNT_TYPE_USER, func(file *account.File) {
		balanceOf(file, testSplitMain, testETH, 3)
	})
	w.splitMainBalance(userFee, testETH, wordOf(8), wordOf(3))
	w.emit(testCursor+400, testSplitMain, wordOf(500), topicDistributeETH,
		addressTopic(splitUpdated), addressTopic(userFee))

	// The subgraph set the ETH balance to 1 on a withdrawal of the token
	// only; SplitMain still holds what the two distributions paid.
	w.account(userQuirk, spxpb.AccountType_ACCOUNT_TYPE_USER, func(file *account.File) {
		balanceOf(file, testSplitMain, testETH, 31)

		events := []*spxpb.Event{
			{
				Type: spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_DISTRIBUTION, Block: 20,
				UpstreamAccount: splitEqual, Data: pairs("token", HexAddr(testETH), "amount", "70"),
			},
			{
				// A v2 split pays into the warehouse, not into SplitMain.
				Type: spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_DISTRIBUTION, Block: 21,
				UpstreamAccount: walletEqual, Data: pairs("token", HexAddr(testETH), "amount", "5000"),
			},
			{
				Type: spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WITHDRAWAL, Block: 30,
				Children: []*spxpb.Event{
					{Data: pairs("token", HexAddr(testETH), "amount", "0")},
					{Data: pairs("token", HexAddr(testToken), "amount", "12")},
				},
			},
			{
				Type: spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTE_DISTRIBUTION, Block: 40,
				UpstreamAccount: splitEqual, Data: pairs("token", HexAddr(testETH), "amount", "30"),
			},
		}

		for _, event := range events {
			require.NoError(t, file.Emit(event))
		}
	})
	w.splitMainBalance(userQuirk, testETH, wordOf(100), nil)

	w.account(userWrong, spxpb.AccountType_ACCOUNT_TYPE_USER, func(file *account.File) {
		balanceOf(file, testSplitMain, testETH, 5)
	})
	w.splitMainBalance(userWrong, testETH, wordOf(7), nil)

	// Balances in the warehouse.
	w.account(userTransfer, spxpb.AccountType_ACCOUNT_TYPE_USER, func(file *account.File) {
		balanceOf(file, testWarehouse, testToken, 20)
		balanceOf(file, testWarehouse, testETH, 9)
	})
	w.warehouseBalance(userTransfer, testToken, wordOf(45), wordOf(20))
	w.warehouseBalance(userTransfer, testETH, wordOf(9), nil)
	w.emit(testCursor+700, testWarehouse, wordOf(25), topicWarehouseXfr,
		addressTopic(other), addressTopic(userTransfer), addressTopic(testToken))

	w.account(userWrongHouse, spxpb.AccountType_ACCOUNT_TYPE_USER, func(file *account.File) {
		balanceOf(file, testWarehouse, testToken, 20)
	})
	w.warehouseBalance(userWrongHouse, testToken, wordOf(19), nil)
	// A transfer of another token must not explain it.
	w.emit(testCursor+2, testWarehouse, wordOf(1), topicWarehouseXfr,
		addressTopic(userWrongHouse), addressTopic(other), addressTopic(testETH))

	// The zero address's warehouse entry is the negated supply.
	w.account(testETH, spxpb.AccountType_ACCOUNT_TYPE_USER, func(file *account.File) {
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
			assert.Contains(t, item.Note, "a replay of the account's stored events gives the chain's value")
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
	require.ErrorIs(t, err, store.ErrNotFound)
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

// A split of the registry without a usable split record has no hash; it is
// reported, never passed.
func TestChainSplitWithoutHash(t *testing.T) {
	w := newWorld(t)

	missing := testAddress("registered, no account")
	impossible := testAddress("recipient with a short address")

	require.NoError(t, w.reg.AddContract(&spxpb.Contract{
		Address: missing, Type: spxpb.AccountType_ACCOUNT_TYPE_SPLIT,
	}))
	w.account(impossible, spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2, func(file *account.File) {
		file.SetSplit(&spxpb.Split{Recipients: []*spxpb.Recipient{{Account: []byte{1, 2}}}})
	})
	w.answer(testSplitMain, fnGetHash, []any{missing}, wordOf(0), nil)
	w.answer(impossible, fnSplitHash, nil, wordOf(99), nil)
	w.seal()

	report, _ := w.check(ChainOptions{Seed: 1}, fakeContracts{})

	assert.Equal(t, 2, report.Unexplained())
	require.Len(t, report.Cases, 2)

	for _, item := range report.Cases {
		if bytes.Equal(item.Address, missing) {
			assert.Equal(t, "(no split record)", item.Stored)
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

	record := &spxpb.Split{Recipients: recipients(tooLow, elsewhere)}
	w.account(split, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, func(file *account.File) {
		file.SetSplit(record)
	})
	w.answer(testSplitMain, fnGetHash, []any{split}, hashV1(t, record), nil)

	w.account(notUpdated, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, func(file *account.File) {
		file.SetSplit(record)
	})
	w.answer(testSplitMain, fnGetHash, []any{notUpdated}, wordOf(5), nil)
	w.emit(700, testSplitMain, nil, topicsSplitV1[1], addressTopic(notUpdated))

	w.account(tooHigh, spxpb.AccountType_ACCOUNT_TYPE_USER, func(file *account.File) {
		balanceOf(file, testSplitMain, testETH, 900)
	})
	w.splitMainBalance(tooHigh, testETH, wordOf(1), nil)
	w.emit(510, testSplitMain, withdrawalData(899, nil, nil),
		eventWithdrawal.Topic, addressTopic(tooHigh))

	w.account(tooLow, spxpb.AccountType_ACCOUNT_TYPE_USER, func(file *account.File) {
		balanceOf(file, testSplitMain, testToken, 10)
		file.AddRelation(&spxpb.Relation{
			Role: spxpb.Role_ROLE_RECIPIENT, Contract: split, SinceBlock: 10, Ownership: []byte{1},
		})
	})
	w.splitMainBalance(tooLow, testToken, wordOf(60), nil)
	w.emit(600, testSplitMain, wordOf(100), topicDistributeERC20,
		addressTopic(split), addressTopic(testToken), addressTopic(testETH))

	// A withdrawal outside the lost blocks explains nothing.
	w.account(elsewhere, spxpb.AccountType_ACCOUNT_TYPE_USER, func(file *account.File) {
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
