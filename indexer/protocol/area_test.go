package protocol

import (
	"context"
	"fmt"
	"math/big"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/chain"
)

// areaEnv is a testEnv whose batches can answer contract reads and return
// the logs of transactions (chainTxn).
type areaEnv struct {
	*testEnv

	reads    map[string][]byte
	receipts map[string][]chain.Log
	made     []string
}

func newAreaEnv(t *testing.T) *areaEnv {
	t.Helper()

	return &areaEnv{
		testEnv:  newTestEnv(t),
		reads:    make(map[string][]byte, 4),
		receipts: make(map[string][]chain.Log, 4),
	}
}

// apply runs steps in one batch. It commits the batch, or returns the first
// error and commits nothing.
func (e *areaEnv) apply(steps ...step) error {
	batch := e.begin()
	txn := &chainTxn{testTxn: batch, reads: e.reads, receipts: e.receipts, made: &e.made}

	for _, s := range steps {
		if err := applyStep(txn, s); err != nil {
			return err
		}
	}

	e.commit(batch)

	return nil
}

func (e *areaEnv) run(steps ...step) {
	e.t.Helper()
	require.NoError(e.t, e.apply(steps...))
}

// receipt sets the logs of test transaction 2, the one the ExecCalls tests
// put their log in.
func (e *areaEnv) receipt(logs ...chain.Log) {
	hash := make([]byte, 32)
	hash[31] = 2
	e.receipts[string(hash)] = logs
}

// relationsTo returns the relations of some addresses that point at a
// contract, as "holder role since" lines.
func (e *areaEnv) relationsTo(contract []byte, holders ...[]byte) []string {
	e.t.Helper()

	out := make([]string, 0, len(holders))

	for _, holder := range holders {
		for _, rel := range e.relations(holder) {
			if rel.Contract == hexAddress(contract) {
				out = append(out, hexAddress(holder)[40:]+" "+rel.Role.String()+" "+
					big.NewInt(int64(rel.Since)).String())
			}
		}
	}

	return out
}

func topicOf(address []byte) []byte {
	topic := make([]byte, 32)
	copy(topic[12:], address)

	return topic
}

func transferLog(token, from, to []byte, amount int64) chain.Log {
	return chain.Log{
		Address: token, Topics: [][]byte{topicTransfer, topicOf(from), topicOf(to)},
		Data: word(amount),
	}
}

func depositLog(weth, depositor []byte, amount int64) chain.Log {
	return chain.Log{
		Address: weth, Topics: [][]byte{topicWethDeposit, topicOf(depositor)}, Data: word(amount),
	}
}

func withdrawalLog(weth, recipient []byte, amount int64) chain.Log {
	return chain.Log{
		Address: weth, Topics: [][]byte{topicWethWithdrawal, topicOf(recipient)}, Data: word(amount),
	}
}

func list(items ...any) []any { return items }

func pairOverrideArg(base, quote []byte, factor int64) any {
	return []any{[]any{base, quote}, big.NewInt(factor)}
}

func createSwapperArgs(
	swapper, owner []byte,
	paused bool,
	beneficiary, token, oracle []byte,
	factor int64,
	overrides ...any,
) abi.Args {
	return args("swapper", swapper, "params", []any{
		owner, paused, beneficiary, token, oracle, big.NewInt(factor), list(overrides...),
	})
}

func callArg(to []byte, value int64) any {
	return []any{to, big.NewInt(value), []byte{}}
}

func quoteArg(base, quote []byte, amount int64) any {
	return []any{[]any{base, quote}, big.NewInt(amount), []byte{}}
}

func flashArgs(token []byte, excess int64, amounts []any, quotes ...any) abi.Args {
	return args("beneficiary", a(0), "trader", a(0), "quoteParams", list(quotes...),
		"tokenToBeneficiary", token, "amountsToBeneficiary", amounts,
		"excessToBeneficiary", big.NewInt(excess))
}

var (
	swapperA    = a(0x51)
	ownerA      = a(0x01)
	ownerB      = a(0x02)
	beneficiary = a(0x0b)
	otherPayee  = a(0x0c)
	oracleA     = a(0xa1)
	oracleB     = a(0xa2)
	tokenA      = a(0xe1)
	tokenB      = a(0xe2)
	tokenC      = a(0xe3)
	weth        = a(0xee)
	pool        = a(0x77)
)

// newSwapper creates swapperA in block 10: owner ownerA, beneficiary
// beneficiary, token tokenA, oracle oracleA, factor 990000.
func newSwapper(t *testing.T, overrides ...any) *areaEnv {
	t.Helper()

	env := newAreaEnv(t)
	env.run(step{
		log:   testLog(a(0xfa), 10, 1, 3),
		apply: handleCreateSwapper,
		args: createSwapperArgs(swapperA, ownerA, false, beneficiary, tokenA, oracleA, 990000,
			overrides...),
	})

	return env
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

// word is a 32-byte ABI word holding a number.
func word(n int64) []byte {
	out := make([]byte, 32)
	big10(strconv.FormatInt(n, 10)).FillBytes(out)

	return out
}

// addressWord is a 32-byte ABI word holding an address.
func addressWord(address []byte) []byte {
	return append(make([]byte, 12), address...)
}

// selector returns the calldata of a function of an embedded ABI.
func selector(t *testing.T, abiName, signature string, inputs ...any) []byte {
	t.Helper()

	declared, err := abi.Embedded(abiName)
	require.NoError(t, err)

	function, ok := declared.Function(signature)
	require.True(t, ok, signature)

	calldata, err := function.EncodeInput(inputs...)
	require.NoError(t, err)

	return calldata
}

// The log fetcher asks for the events of created contracts by signature, so
// every event the handlers know of such a contract must be in its list.
// Liquid splits are asked for by address and need none.
func TestFetcherAsksForEveryFollowedEvent(t *testing.T) {
	asked := make(map[string]bool, len(chain.FollowedContractEvents))
	for _, signature := range chain.FollowedContractEvents {
		asked[signature] = true
	}

	for _, row := range routes() {
		if row.kind == chain.KindUnknown || row.kind == chain.KindLiquidSplit {
			continue
		}

		require.True(t, asked[row.signature], "%s of %s is not asked for", row.signature, row.kind)
	}
}
