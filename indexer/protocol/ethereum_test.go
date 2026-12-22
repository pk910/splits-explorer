package protocol

import (
	"bytes"
	"context"
	"fmt"
	"math/big"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// mainnetTxn is a testTxn that also returns transactions and their logs,
// from what a test has prepared. A transaction nobody prepared is an error.
type mainnetTxn struct {
	*testTxn

	transactions map[string]*chain.Transaction
	receipts     map[string][]chain.Log
	// inputReads counts the transactions that were read.
	inputReads *int
}

var (
	_ Txn                    = (*mainnetTxn)(nil)
	_ TransactionInputReader = (*mainnetTxn)(nil)
	_ TransactionLogReader   = (*mainnetTxn)(nil)
)

func (x *mainnetTxn) TransactionInput(_ context.Context, txHash []byte) (*chain.Transaction, error) {
	transaction, known := x.transactions[string(txHash)]
	if !known {
		return nil, fmt.Errorf("mainnet txn: no transaction %s", hexAddress(txHash))
	}

	if x.inputReads != nil {
		*x.inputReads++
	}

	return transaction, nil
}

func (x *mainnetTxn) TransactionLogs(_ context.Context, txHash []byte) ([]chain.Log, error) {
	logs, known := x.receipts[string(txHash)]
	if !known {
		return nil, fmt.Errorf("mainnet txn: no logs of %s", hexAddress(txHash))
	}

	return logs, nil
}

// mainnetEnv is a testEnv of a chain with the ethereum feature.
type mainnetEnv struct {
	*testEnv

	transactions map[string]*chain.Transaction
	receipts     map[string][]chain.Log
	inputReads   int
}

var (
	testSwapperFactory = addr("0xa244bbe019cf1ba177ee5a532250be2663fb55ca")
	testWalletFactory  = addr("0xf5acc1568706fbf9a55a77ddbe8df907da95dd6b")
	testRecoup         = addr("0xcbb386b801ec72a5ab02aeb723decd12f96ede41")

	// Addresses of the mainnet scenarios.
	ethSplit   = a(0x51)
	ethSplit2  = a(0x52)
	ethAlice   = a(0xa1)
	ethBob     = a(0xb1)
	ethCarol   = a(0xca)
	ethSender  = a(0xf0)
	ethControl = a(0xc1)
	ethToken   = a(0xee)
	ethLiquid  = a(0x15)
	ethSafe    = a(0x5a)
)

func newMainnetEnv(t *testing.T) *mainnetEnv {
	t.Helper()

	env := newTestEnv(t)
	env.chain.id = 1
	env.chain.features[chain.FeatureEthereum] = true
	env.chain.sources[string(testSwapperFactory)] = chain.SourceSwapperFactory
	env.chain.sources[string(testWalletFactory)] = chain.SourcePassThroughWalletFactory
	env.chain.sources[string(testRecoup)] = chain.SourceRecoup

	return &mainnetEnv{
		testEnv:      env,
		transactions: make(map[string]*chain.Transaction, 4),
		receipts:     make(map[string][]chain.Log, 1),
	}
}

func testTxHash(tx byte) []byte {
	hash := make([]byte, 32)
	hash[31] = tx

	return hash
}

// transaction prepares a transaction of ethSender.
func (m *mainnetEnv) transaction(tx byte, to, input []byte) {
	m.transactions[string(testTxHash(tx))] = &chain.Transaction{
		From: ethSender, To: to, Input: input,
	}
}

// begin starts a batch.
func (m *mainnetEnv) begin() *mainnetTxn {
	return &mainnetTxn{
		testTxn: m.testEnv.begin(), transactions: m.transactions, receipts: m.receipts,
		inputReads: &m.inputReads,
	}
}

// run applies steps in one batch and commits. It returns the batch view,
// whose scratch tells how the recipients were found.
func (m *mainnetEnv) run(steps ...step) *mainnetTxn {
	m.t.Helper()

	txn := m.begin()

	for _, s := range steps {
		require.NoError(m.t, applyStep(txn, s))
	}

	m.commit(txn.testTxn)

	return txn
}

// fails applies steps and returns the error of the last one.
func (m *mainnetEnv) fails(steps ...step) error {
	m.t.Helper()

	txn := m.begin()

	for i, s := range steps {
		err := applyStep(txn, s)
		if i == len(steps)-1 {
			return err
		}

		require.NoError(m.t, err)
	}

	return nil
}

// recoveries returns how a transaction's splits were recovered, as
// "<rung> verified" or "<rung> unverified".
func (x *mainnetTxn) recoveries(tx byte) []string {
	stored, ok := x.Tx(testTxHash(tx)).Get(scratchEthereum)
	if !ok {
		return nil
	}

	state, _ := stored.(*ethereumTx)
	out := make([]string, 0, len(state.recoveries))

	for _, recovery := range state.recoveries {
		switch {
		case recovery.rung == rungUnknown:
			out = append(out, recovery.rung.String())
		case recovery.verified:
			out = append(out, recovery.rung.String()+" verified")
		default:
			out = append(out, recovery.rung.String()+" unverified")
		}
	}

	return out
}

func ethFunctions(t *testing.T) *ethereumFunctions {
	t.Helper()

	functions, err := loadEthereumFunctions()
	require.NoError(t, err)

	return functions
}

func encodeCall(t *testing.T, function *abi.Function, values ...any) []byte {
	t.Helper()

	encoded, err := function.EncodeInput(values...)
	require.NoError(t, err)

	return encoded
}

// mainnetCall answers a read of SplitMain.
func (m *mainnetEnv) mainnetCall(signature string, splitAddress, answer []byte) {
	m.t.Helper()

	declared, err := abi.Embedded(abiEthereumSplitMain)
	require.NoError(m.t, err)

	function, ok := declared.Function(signature)
	require.True(m.t, ok)

	word := make([]byte, 32)
	copy(word[32-len(answer):], answer)

	m.calls[callKey(0, testSplitMain, encodeCall(m.t, function, splitAddress))] = word
}

// onChain sets what getHash and getController answer for a split.
func (m *mainnetEnv) onChain(splitAddress []byte, terms *splitTerms) {
	m.mainnetCall("getHash(address)", splitAddress, terms.hash())
	m.mainnetCall("getController(address)", splitAddress, terms.controller)
}

func termsOf(fee int64, controller []byte, shares ...any) *splitTerms {
	terms := &splitTerms{distributorFee: big.NewInt(fee), controller: controller}

	for i := 0; i+1 < len(shares); i += 2 {
		accountAddress, _ := shares[i].([]byte)
		allocation, _ := shares[i+1].(int)

		terms.accounts = append(terms.accounts, accountAddress)
		terms.allocations = append(terms.allocations, big.NewInt(int64(allocation)))
	}

	return terms
}

func (t *splitTerms) accountValues() []any { return addresses(t.accounts...) }

func (t *splitTerms) allocationValues() []any {
	out := make([]any, 0, len(t.allocations))
	for _, allocation := range t.allocations {
		out = append(out, allocation)
	}

	return out
}

func createInput(t *testing.T, terms *splitTerms) []byte {
	t.Helper()

	return encodeCall(t, ethFunctions(t).createSplit, terms.accountValues(),
		terms.allocationValues(), terms.distributorFee, terms.controller)
}

func updateInput(t *testing.T, splitAddress []byte, terms *splitTerms) []byte {
	t.Helper()

	return encodeCall(t, ethFunctions(t).updateSplit, splitAddress, terms.accountValues(),
		terms.allocationValues(), terms.distributorFee)
}

// embedded wraps calldata the way a Safe or a multicall carries it: behind
// a selector and some words, each call followed by padding.
func embedded(calls ...[]byte) []byte {
	out := []byte{0x6a, 0x76, 0x12, 0x02}
	out = append(out, make([]byte, 96)...)

	for _, call := range calls {
		out = append(out, call...)
		out = append(out, make([]byte, 28)...)
	}

	return out
}

// ethCreateStep is a CreateSplit event in block 100.
func ethCreateStep(tx byte, logIndex uint64, splitAddress []byte) step {
	return step{
		log:   testLog(testSplitMain, 100, tx, logIndex),
		apply: handleCreateSplitEthereum,
		args:  args("split", splitAddress),
	}
}

func ethUpdateStep(block uint64, tx byte, logIndex uint64, splitAddress []byte) step {
	return step{
		log:   testLog(testSplitMain, block, tx, logIndex),
		apply: handleUpdateSplitEthereum,
		args:  args("split", splitAddress),
	}
}

func ethDistributeStep(
	block uint64, tx byte, logIndex uint64,
	splitAddress, token []byte, amount int64, distributor []byte,
) step {
	if isZeroAddress(token) {
		return step{
			log:   testLog(testSplitMain, block, tx, logIndex),
			apply: handleDistributeETHEthereum,
			args: args("split", splitAddress, "amount", big.NewInt(amount),
				"distributorAddress", distributor),
		}
	}

	return step{
		log:   testLog(testSplitMain, block, tx, logIndex),
		apply: handleDistributeERC20Ethereum,
		args: args("split", splitAddress, "token", token, "amount", big.NewInt(amount),
			"distributorAddress", distributor),
	}
}

func ethWithdrawalStep(
	block uint64, tx byte, logIndex uint64,
	accountAddress []byte, eth int64, tokens []any, amounts []any,
) step {
	return step{
		log:   testLog(testSplitMain, block, tx, logIndex),
		apply: handleWithdrawalEthereum,
		args: args("account", accountAddress, "ethAmount", big.NewInt(eth),
			"tokens", tokens, "tokenAmounts", amounts),
	}
}

// recipients returns the current members of a stored split as
// "address=share", in the order of their positions.
func (m *mainnetEnv) recipients(splitAddress []byte) []string {
	m.t.Helper()

	require.NotNil(m.t, m.account(splitAddress).Split())

	current := make([]member, 0, 4)

	for _, entry := range m.members(splitAddress) {
		if !entry.Former {
			current = append(current, entry)
		}
	}

	sort.Slice(current, func(i, j int) bool { return current[i].Index < current[j].Index })

	out := make([]string, 0, len(current))
	for _, entry := range current {
		out = append(out, entry.Address[40:]+"="+entry.Share)
	}

	return out
}

// inSplitMain, withdrawn and distributed return one of the sums of an
// address in a token, "" if the address has no total of the token.
func (m *mainnetEnv) inSplitMain(address, token []byte) string {
	m.t.Helper()

	if stored := m.total(address, token); stored != nil {
		return stored.SplitMain
	}

	return ""
}

func (m *mainnetEnv) withdrawn(address, token []byte) string {
	m.t.Helper()

	if stored := m.total(address, token); stored != nil {
		return stored.Withdrawn
	}

	return ""
}

func (m *mainnetEnv) distributed(address, token []byte) string {
	m.t.Helper()

	if stored := m.total(address, token); stored != nil {
		return stored.Distributed
	}

	return ""
}

// createDirect creates ethSplit in block 100, transaction 1, log 5, through
// a transaction to SplitMain.
func (m *mainnetEnv) createDirect(terms *splitTerms) *mainnetTxn {
	m.t.Helper()

	m.transaction(1, testSplitMain, createInput(m.t, terms))
	m.onChain(ethSplit, terms)

	return m.run(ethCreateStep(1, 5, ethSplit))
}

const mainnetSampleHash = "0xdb8588977a42db0119e765f1384aa4945bbcd92e46fd84ed900a25845d7fb03b"

// The packed encoding of the hash, checked against a split of Ethereum
// mainnet: SplitMain.getHash(0xf50de78926d462748395f00694f95092d9f4d455) is
// the hash below (recorded 2026-12-21; the split has no controller), and its
// recipients are those of the Postgres dump.
func TestSplitTermsHash(t *testing.T) {
	terms := termsOf(0, zeroAddress,
		addr("0x8bd99381aa39832efb61d5d8efe407230147aac4"), 333000,
		addr("0xda8457bcc1096b4c66316b0a40c165d681bf244c"), 567000,
		addr("0xed650e40f7bd3812152d4bfa6740662f50e178df"), 100000,
	)

	require.True(t, terms.valid())
	assert.Equal(t, mainnetSampleHash, hexAddress(terms.hash()))

	terms.distributorFee = big.NewInt(1)
	assert.NotEqual(t, mainnetSampleHash, hexAddress(terms.hash()))
}

func TestSplitTermsValid(t *testing.T) {
	tests := []struct {
		name  string
		terms *splitTerms
		valid bool
	}{
		{"two recipients", termsOf(0, nil, ethAlice, 400000, ethBob, 600000), true},
		{"highest fee", termsOf(100000, nil, ethAlice, 400000, ethBob, 600000), true},
		{"fee too high", termsOf(100001, nil, ethAlice, 400000, ethBob, 600000), false},
		{"one recipient", termsOf(0, nil, ethAlice, 1000000), false},
		{"not sorted", termsOf(0, nil, ethBob, 400000, ethAlice, 600000), false},
		{"twice the same", termsOf(0, nil, ethAlice, 400000, ethAlice, 600000), false},
		{"sum too low", termsOf(0, nil, ethAlice, 400000, ethBob, 500000), false},
		{"sum too high", termsOf(0, nil, ethAlice, 500000, ethBob, 600000), false},
		{"zero share", termsOf(0, nil, ethAlice, 0, ethBob, 1000000), false},
		{"no fee", &splitTerms{
			accounts:    [][]byte{ethAlice, ethBob},
			allocations: []*big.Int{big.NewInt(1), big.NewInt(999999)},
		}, false},
		{"lengths differ", &splitTerms{
			accounts:    [][]byte{ethAlice, ethBob},
			allocations: []*big.Int{big.NewInt(1000000)}, distributorFee: new(big.Int),
		}, false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.valid, test.terms.valid())
		})
	}
}

func TestEthereumCreateSplit(t *testing.T) {
	m := newMainnetEnv(t)
	terms := termsOf(10000, ethControl, ethAlice, 500000, ethBob, 300000, ethCarol, 200000)
	txn := m.createDirect(terms)

	assert.Equal(t, []string{"1 direct call verified"}, txn.recoveries(1))

	account := m.account(ethSplit)
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, account.Type())
	assert.Equal(t, uint64(100), account.Info().GetCreatedBlock())

	split := account.Split()
	require.NotNil(t, split)
	assert.Equal(t, ethControl, split.GetController())
	assert.Equal(t, zeroAddress, split.GetPendingController())
	assert.Equal(t, zeroAddress, split.GetCreator())
	assert.Equal(t, "10000", amountOf(split.GetDistributorFee()).String())
	assert.Equal(t, splitspb.Direction_DIRECTION_PULL, split.GetDirection())
	assert.False(t, split.GetRecipientsUnknown())
	assert.Zero(t, account.Info().GetParent())
	assert.Equal(t, []string{"a1=500000", "b1=300000", "ca=200000"}, m.recipients(ethSplit))

	// The split is a contract of the catalog, the others are users.
	require.NotNil(t, m.catalog[string(ethSplit)])
	assert.Equal(t, typeUser, m.typeOf(ethControl))
	assert.Equal(t, typeUser, m.typeOf(ethBob))

	sse := "sse-" + txHex(1) + "-5"
	assert.Equal(t, []string{sse}, m.eventIDs(ethSplit))
	assert.Equal(t, "type=create", dataOf(m.event(ethSplit, sse)))
	assert.Len(t, m.childIDs(sse), 3)
	assert.Equal(t, uint32(3), m.storedLine(m.event(ethSplit, sse).Event).GetCount())

	added := m.event(ethBob, "add-"+sse+"-"+hexAddress(ethBob)+"-1")
	assert.Equal(t, "idx=1 ownership=300000 totalAllocation=1000000", dataOf(added))
	assert.Equal(t, sse, added.upstreamID)
	assert.Same(t, m.event(ethSplit, sse).Event, added.Upstream)

	assert.Equal(t, []relation{
		{Role: roleRecipient, Contract: hexAddress(ethSplit), Since: 100, Idx: 1, Share: "300000"},
	}, m.relations(ethBob))
	assert.Equal(t, []relation{
		{Role: roleControl, Contract: hexAddress(ethSplit), Since: 100, Share: "0"},
	}, m.relations(ethControl))

	// One transaction read, one getHash.
	assert.Equal(t, 1, m.inputReads)
}

func TestEthereumUpdateSplit(t *testing.T) {
	m := newMainnetEnv(t)
	m.createDirect(termsOf(10000, ethControl, ethAlice, 500000, ethBob, 300000, ethCarol, 200000))

	next := termsOf(0, nil, ethAlice, 500000, ethBob, 500000)
	m.transaction(2, testSplitMain, updateInput(t, ethSplit, next))
	m.onChain(ethSplit, next)

	txn := m.run(ethUpdateStep(110, 2, 9, ethSplit))
	assert.Equal(t, []string{"1 direct call verified"}, txn.recoveries(2))

	split := m.account(ethSplit).Split()
	assert.Equal(t, "0", amountOf(split.GetDistributorFee()).String())
	assert.Equal(t, ethControl, split.GetController())
	assert.Equal(t, []string{"a1=500000", "b1=500000"}, m.recipients(ethSplit))

	// Bob's id is the same, so he gets no event although his share
	// changed; Carol is removed.
	sse := "sse-" + txHex(2) + "-9"
	assert.Equal(t, "type=update", dataOf(m.event(ethSplit, sse)))
	assert.Len(t, m.eventIDs(ethBob), 1)
	assert.Equal(t, "idx=2", dataOf(m.event(ethCarol, "rem-"+sse+"-"+hexAddress(ethCarol)+"-2")))
	assert.Empty(t, m.relations(ethCarol))

	// Bob's role began with the split; only its share is another.
	assert.Equal(t, []relation{
		{Role: roleRecipient, Contract: hexAddress(ethSplit), Since: 100, Idx: 1, Share: "500000"},
	}, m.relations(ethBob))
}

// seedLiquidSplit stores a liquid split of the factory with holders
// ("account, share" pairs) and a distributor fee. It names ethSplit as the
// split behind it.
func (m *mainnetEnv) seedLiquidSplit(address []byte, fee int64, shares ...any) {
	m.t.Helper()

	ctx := context.Background()
	txn := m.testEnv.begin()
	log := testLog(address, 90, 0x70, 1)
	run := newLogRun(txn, &log)

	list := &holders{}

	for i := 0; i+1 < len(shares); i += 2 {
		accountAddress, _ := shares[i].([]byte)
		share, _ := shares[i+1].(int)

		list.entries = append(list.entries, &holder{
			account: accountAddress, ownership: big.NewInt(int64(share)),
		})
	}

	require.NoError(m.t, run.createAccount(ctx, address, splitspb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT))

	account, err := run.account(ctx, address)
	require.NoError(m.t, err)
	require.NoError(m.t, run.setSettings(ctx, account, &splitspb.LiquidSplit{
		DistributorFee: amountBytes(big.NewInt(fee)), FactoryCreated: true, Split: ethSplit,
	}))
	require.NoError(m.t, run.saveHolders(ctx, address, list))
	require.NoError(m.t, run.finish(ctx))
	m.commit(txn)
}

// TestEthereumLadder runs one CreateSplit or UpdateSplit event per case
// through the ladder.
func TestEthereumLadder(t *testing.T) {
	two := termsOf(0, ethControl, ethAlice, 400000, ethBob, 600000)
	immutable := termsOf(0, zeroAddress, ethAlice, 400000, ethBob, 600000)
	three := termsOf(20000, ethControl, ethAlice, 100000, ethBob, 300000, ethCarol, 600000)
	other := termsOf(0, ethControl, ethAlice, 900000, ethCarol, 100000)
	placeholder := termsOf(0, ethLiquid, zeroAddress, 500000, a(1), 500000)
	functions := ethFunctions(t)

	// thirdParty is the input of a factory nobody knows: a function with
	// the two arrays among other arguments.
	thirdParty := append([]byte{0xde, 0xef, 0xe1, 0xfa}, createInput(t, three)[4:]...)
	thirdParty = append(make([]byte, 0, 64+len(thirdParty)), thirdParty[:4]...)
	thirdParty = append(thirdParty, make([]byte, 64)...)
	thirdParty = append(thirdParty, createInput(t, three)[4:]...)

	recoupInput := encodeCall(t, functions.createRecoup, zeroAddress, zeroAddress, big.NewInt(1),
		[]any{
			[]any{addresses(ethSender), numbers(1000000), zeroAddress, big.NewInt(0)},
			[]any{three.accountValues(), three.allocationValues(), ethControl, three.distributorFee},
		}, numbers(5))

	swapperOne, swapperTwo, wallet := a(0x31), a(0x32), a(0x3f)
	diversified := termsOf(0, wallet, swapperOne, 10000, swapperTwo, 240000, ethCarol, 750000)
	noOverrides := []any{zeroAddress, zeroAddress, big.NewInt(0), []any{}}
	diversifierInput := encodeCall(t, functions.createDiversifier, []any{
		ethSender, false, []any{a(0x77), []any{zeroAddress, []byte{}}},
		[]any{
			[]any{ethCarol, noOverrides, big.NewInt(750000)},
			[]any{zeroAddress, noOverrides, big.NewInt(240000)},
			[]any{zeroAddress, noOverrides, big.NewInt(10000)},
		},
	})
	diversifierLogs := []chain.Log{
		{Address: testWalletFactory, Topics: [][]byte{topicCreatePassThroughWallet, pad32(wallet)}, LogIndex: 1},
		// The second recipient's swapper is created first.
		{Address: testSwapperFactory, Topics: [][]byte{topicCreateSwapper, pad32(swapperTwo)}, LogIndex: 2},
		{Address: testSwapperFactory, Topics: [][]byte{topicCreateSwapper, pad32(swapperOne)}, LogIndex: 3},
		{Address: testSplitMain, Topics: [][]byte{topicCreateSplitEthereum, pad32(ethSplit)}, LogIndex: 5},
		{Address: testSwapperFactory, Topics: [][]byte{topicCreateSwapper, pad32(a(0x33))}, LogIndex: 6},
	}

	holders := termsOf(30000, nil, ethAlice, 250000, ethCarol, 750000)

	tests := []struct {
		name string
		// update makes the event an UpdateSplit of a split that two
		// created (controlled by controller if set).
		update     bool
		controller []byte
		to         []byte
		input      []byte
		logs       []chain.Log
		// chain is what getHash answers; nil for a hash nobody has.
		chain      *splitTerms
		want       string
		recipients []string
	}{
		{
			name: "rung 1, create", to: testSplitMain, input: createInput(t, two), chain: two,
			want: "1 direct call verified", recipients: []string{"a1=400000", "b1=600000"},
		},
		{
			name: "rung 1, update", update: true, to: testSplitMain,
			input: updateInput(t, ethSplit, three), chain: three,
			want:       "1 direct call verified",
			recipients: []string{"a1=100000", "b1=300000", "ca=600000"},
		},
		{
			name: "rung 1, updateAndDistributeETH", update: true, to: testSplitMain,
			input: encodeCall(t, functions.updateAndDistributeETH, ethSplit, three.accountValues(),
				three.allocationValues(), three.distributorFee, ethSender),
			chain: three, want: "1 direct call verified",
			recipients: []string{"a1=100000", "b1=300000", "ca=600000"},
		},
		{
			name: "rung 1, updateAndDistributeERC20", update: true, to: testSplitMain,
			input: encodeCall(t, functions.updateAndDistributeERC20, ethSplit, ethToken,
				three.accountValues(), three.allocationValues(), three.distributorFee, ethSender),
			chain: three, want: "1 direct call verified",
			recipients: []string{"a1=100000", "b1=300000", "ca=600000"},
		},
		{
			name: "rung 1, the split was changed again later: accepted on its form",
			to:   testSplitMain, input: createInput(t, two), chain: other,
			want: "1 direct call unverified", recipients: []string{"a1=400000", "b1=600000"},
		},
		{
			name: "rung 1, a split without controller cannot have changed: not accepted",
			to:   testSplitMain, input: createInput(t, immutable), chain: other,
			want: "4 unknown", recipients: []string{},
		},
		{
			name: "the same calldata sent to another contract is embedded calldata",
			to:   ethSafe, input: createInput(t, two), chain: two,
			want: "2 embedded calldata verified", recipients: []string{"a1=400000", "b1=600000"},
		},
		{
			name: "rung 2, create inside a Safe transaction", to: ethSafe,
			input: embedded(createInput(t, two)), chain: two,
			want: "2 embedded calldata verified", recipients: []string{"a1=400000", "b1=600000"},
		},
		{
			name: "rung 2, update: the call for another split is not taken", update: true, to: ethSafe,
			input: embedded(updateInput(t, ethSplit2, other), updateInput(t, ethSplit, three)),
			chain: three, want: "2 embedded calldata verified",
			recipients: []string{"a1=100000", "b1=300000", "ca=600000"},
		},
		{
			name: "rung 2, changed again later: accepted on its form", update: true, to: ethSafe,
			input: embedded(updateInput(t, ethSplit, three)), chain: other,
			want:       "2 embedded calldata unverified",
			recipients: []string{"a1=100000", "b1=300000", "ca=600000"},
		},
		{
			name: "a selector that is followed by no calldata is not a call", to: ethSafe,
			input: embedded(functions.createSplit.Selector, createInput(t, two)[:40]), chain: two,
			want: "4 unknown", recipients: []string{},
		},
		{
			name: "calldata SplitMain would refuse is not a call", to: ethSafe,
			input: embedded(createInput(t, termsOf(0, ethControl, ethBob, 400000, ethAlice, 600000))),
			chain: two, want: "4 unknown", recipients: []string{},
		},
		{
			name: "rung 3, liquid split: the placeholder recipients", to: ethLiquid,
			input: []byte{0xd6, 0x21, 0xfa, 0xa9}, chain: placeholder,
			want: "3 known factory verified", recipients: []string{"00=500000", "01=500000"},
		},
		{
			name: "rung 3, liquid split: its holders, whoever called distributeFunds", update: true,
			controller: ethLiquid, to: a(0x44), input: []byte{1, 2, 3, 4}, chain: holders,
			want: "3 known factory verified", recipients: []string{"a1=250000", "ca=750000"},
		},
		{
			name: "rung 3, liquid split: holders changed since, the hash differs", update: true,
			controller: ethLiquid, to: ethLiquid, input: []byte{0xd3, 0x56, 0x1e, 0xcd}, chain: other,
			want: "4 unknown", recipients: []string{},
		},
		{
			name: "rung 3, Recoup: a tranche of createRecoup", to: testRecoup, input: recoupInput,
			chain: three, want: "3 known factory verified",
			recipients: []string{"a1=100000", "b1=300000", "ca=600000"},
		},
		{
			name: "rung 3, diversifier: accounts and the swappers created for it",
			to:   a(0x78), input: diversifierInput, logs: diversifierLogs, chain: diversified,
			want:       "3 known factory verified",
			recipients: []string{"31=10000", "32=240000", "ca=750000"},
		},
		{
			name: "rung 3, a factory of somebody else: the arrays in its input", to: a(0x44),
			input: thirdParty, chain: three, want: "3 arrays in the input verified",
			recipients: []string{"a1=100000", "b1=300000", "ca=600000"},
		},
		{
			name: "rung 3 is never accepted without the hash", to: a(0x44), input: thirdParty,
			chain: other, want: "4 unknown", recipients: []string{},
		},
		{
			name: "rung 4, create", to: a(0x44), input: []byte{1, 2, 3, 4}, chain: two,
			want: "4 unknown", recipients: []string{},
		},
		{
			name: "rung 4, update", update: true, to: a(0x44), input: []byte{}, chain: three,
			want: "4 unknown", recipients: []string{},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			m := newMainnetEnv(t)
			m.seedLiquidSplit(ethLiquid, 30000, ethAlice, 250000, ethBob, 0, ethCarol, 750000)

			tx := byte(1)

			if test.update {
				first := *two
				if test.controller != nil {
					first.controller = test.controller
				}

				m.createDirect(&first)

				tx = 2
			}

			m.transaction(tx, test.to, test.input)
			m.receipts[string(testTxHash(tx))] = test.logs
			m.onChain(ethSplit, test.chain)

			var txn *mainnetTxn
			if test.update {
				txn = m.run(ethUpdateStep(110, tx, 5, ethSplit))
			} else {
				txn = m.run(ethCreateStep(tx, 5, ethSplit))
			}

			assert.Equal(t, []string{test.want}, txn.recoveries(tx))
			assert.Equal(t, test.recipients, m.recipients(ethSplit))

			split := m.account(ethSplit).Split()
			assert.Equal(t, test.want == "4 unknown", split.GetRecipientsUnknown())

			// No relation outlives its recipient.
			if len(test.recipients) == 0 {
				for _, holder := range [][]byte{ethAlice, ethBob} {
					for _, rel := range m.relations(holder) {
						assert.NotEqual(t, roleRecipient, rel.Role)
					}
				}
			}
		})
	}
}

func pad32(address []byte) []byte {
	word := make([]byte, 32)
	copy(word[32-len(address):], address)

	return word
}

// The payout split of a liquid split of the factory that has distributed
// before the indexer gets to the split's creation: the hash is no longer the
// placeholder's.
func TestEthereumPayoutSplit(t *testing.T) {
	later := termsOf(30000, ethLiquid, ethAlice, 250000, ethCarol, 750000)

	tests := []struct {
		name string
		// split is the split CreateSplit names; the liquid split's payout
		// split is ethSplit.
		split      []byte
		controller []byte
		factory    bool
		want       string
	}{
		{"the liquid split's payout split", ethSplit, ethLiquid, true, "3 known factory unverified"},
		{"another split the liquid split controls", ethSplit2, ethLiquid, true, "4 unknown"},
		{"a liquid split that is not the factory's", ethSplit, ethLiquid, false, "4 unknown"},
		{"a controller that is no liquid split", ethSplit, ethControl, true, "4 unknown"},
		{"no controller", ethSplit, zeroAddress, true, "4 unknown"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			m := newMainnetEnv(t)
			m.seedLiquidSplit(ethLiquid, 30000, ethAlice, 250000, ethCarol, 750000)

			if !test.factory {
				ctx := context.Background()
				txn := m.testEnv.begin()
				log := testLog(ethLiquid, 91, 0x71, 1)
				run := newLogRun(txn, &log)

				account, err := run.account(ctx, ethLiquid)
				require.NoError(t, err)

				changed := clone(account.LiquidSplit())
				changed.FactoryCreated = false
				require.NoError(t, run.setSettings(ctx, account, changed))
				require.NoError(t, run.finish(ctx))
				m.commit(txn)
			}

			// The clone's initializer built the call: nothing in the input.
			m.transaction(1, a(0x44), []byte{0xd6, 0x21, 0xfa, 0xa9})

			chain := *later
			chain.controller = test.controller
			m.onChain(test.split, &chain)

			txn := m.run(ethCreateStep(1, 5, test.split))
			assert.Equal(t, []string{test.want}, txn.recoveries(1))

			split := m.account(test.split).Split()
			assert.Equal(t, test.controller, split.GetController())

			if test.want == "4 unknown" {
				assert.True(t, split.GetRecipientsUnknown())

				return
			}

			assert.Equal(t, []string{"00=500000", "01=500000"}, m.recipients(test.split))
			assert.Equal(t, splitspb.ParentKind_PARENT_KIND_LIQUID_SPLIT,
				m.account(test.split).Info().GetParent())
			assert.Empty(t, split.GetDistributorFee())
			assert.Equal(t, ethLiquid, split.GetLiquidSplit(), "linked with the liquid split that waited")
		})
	}
}

// A split nobody knows the recipients of: what is stored, and how a later
// update that can be read makes it known again.
func TestEthereumRecipientsUnknown(t *testing.T) {
	m := newMainnetEnv(t)
	onChain := termsOf(10000, ethControl, ethAlice, 400000, ethBob, 600000)

	m.transaction(1, a(0x44), []byte{9, 9, 9, 9})
	m.onChain(ethSplit, onChain)
	m.run(ethCreateStep(1, 5, ethSplit))

	split := m.account(ethSplit).Split()
	require.NotNil(t, split)
	assert.True(t, split.GetRecipientsUnknown())
	assert.Empty(t, m.members(ethSplit), "such a split has no members")
	assert.Empty(t, split.GetTotalAllocation())
	// The controller is read from SplitMain; the fee cannot be.
	assert.Equal(t, ethControl, split.GetController())
	assert.Empty(t, split.GetDistributorFee())
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, m.typeOf(ethSplit))
	assert.Equal(t, []string{"sse-" + txHex(1) + "-5"}, m.eventIDs(ethSplit))
	assert.Empty(t, m.childIDs("sse-"+txHex(1)+"-5"))
	assert.Equal(t, []relation{
		{Role: roleControl, Contract: hexAddress(ethSplit), Since: 100, Share: "0"},
	}, m.relations(ethControl))

	// A distribution credits nobody but is counted on the split.
	m.transaction(2, a(0x44), nil)
	m.run(ethDistributeStep(105, 2, 1, ethSplit, zeroAddress, 1000, ethAlice))
	assert.Equal(t, "1000", m.distributed(ethSplit, zeroAddress))
	assert.Empty(t, m.inSplitMain(ethBob, zeroAddress))

	// The next update is a call of SplitMain.
	next := termsOf(0, nil, ethAlice, 500000, ethBob, 500000)
	m.transaction(3, testSplitMain, updateInput(t, ethSplit, next))
	m.onChain(ethSplit, next)
	m.run(ethUpdateStep(110, 3, 2, ethSplit))

	split = m.account(ethSplit).Split()
	assert.False(t, split.GetRecipientsUnknown())
	assert.Equal(t, []string{"a1=500000", "b1=500000"}, m.recipients(ethSplit))
	assert.Len(t, m.childIDs("sse-"+txHex(3)+"-2"), 2)

	// And an update nobody can read takes the recipients away again.
	m.transaction(4, a(0x44), nil)
	m.run(ethUpdateStep(120, 4, 2, ethSplit))

	split = m.account(ethSplit).Split()
	assert.True(t, split.GetRecipientsUnknown())
	assert.Empty(t, m.members(ethSplit))
	assert.Empty(t, m.relations(ethAlice))
	assert.Empty(t, m.childIDs("sse-"+txHex(4)+"-2"))

	// The roles that ended stay in the list of the address.
	require.Len(t, m.storedRelations(ethAlice), 1)
	assert.True(t, m.storedRelations(ethAlice)[0].GetEnded())
}

// Several calls in one input: each event takes the call of its position.
func TestEthereumSeveralCalls(t *testing.T) {
	first := termsOf(0, ethControl, ethAlice, 400000, ethBob, 600000)
	second := termsOf(0, zeroAddress, ethAlice, 100000, ethCarol, 900000)
	third := termsOf(5000, nil, ethBob, 500000, ethCarol, 500000)

	t.Run("two splits created by a multicall", func(t *testing.T) {
		m := newMainnetEnv(t)
		m.transaction(1, ethSafe, embedded(createInput(t, first), createInput(t, second)))
		m.onChain(ethSplit, first)
		m.onChain(ethSplit2, second)

		txn := m.run(ethCreateStep(1, 5, ethSplit), ethCreateStep(1, 6, ethSplit2))

		assert.Equal(t, []string{"2 embedded calldata verified", "2 embedded calldata verified"},
			txn.recoveries(1))
		assert.Equal(t, []string{"a1=400000", "b1=600000"}, m.recipients(ethSplit))
		assert.Equal(t, []string{"a1=100000", "ca=900000"}, m.recipients(ethSplit2))
		assert.Equal(t, ethControl, m.account(ethSplit).Split().GetController())
		assert.Equal(t, 1, m.inputReads, "the transaction is read once")
	})

	t.Run("a call that failed inside the multicall has no event", func(t *testing.T) {
		m := newMainnetEnv(t)
		m.transaction(1, ethSafe, embedded(createInput(t, first), createInput(t, second)))
		m.onChain(ethSplit2, second)

		txn := m.run(ethCreateStep(1, 6, ethSplit2))

		assert.Equal(t, []string{"2 embedded calldata verified"}, txn.recoveries(1))
		assert.Equal(t, []string{"a1=100000", "ca=900000"}, m.recipients(ethSplit2))
	})

	t.Run("a split updated twice in one transaction", func(t *testing.T) {
		m := newMainnetEnv(t)
		m.createDirect(first)

		m.transaction(2, ethSafe, embedded(updateInput(t, ethSplit, second), updateInput(t, ethSplit, third)))
		// Only the last update has the hash of the latest block.
		m.onChain(ethSplit, third)

		txn := m.run(ethUpdateStep(110, 2, 3, ethSplit), ethUpdateStep(110, 2, 8, ethSplit))

		assert.Equal(t, []string{"2 embedded calldata unverified", "2 embedded calldata verified"},
			txn.recoveries(2))
		assert.Equal(t, []string{"b1=500000", "ca=500000"}, m.recipients(ethSplit))
		assert.Equal(t, "5000", amountOf(m.account(ethSplit).Split().GetDistributorFee()).String())

		// Both call handlers found the transaction's first setSplitEvent:
		// all recipient events carry its id and log index. The second
		// event has none.
		sse := "sse-" + txHex(2) + "-3"
		assert.Equal(t, []string{
			"sse-" + txHex(1) + "-5", sse, "sse-" + txHex(2) + "-8",
		}, m.eventIDs(ethSplit))
		assert.Zero(t, m.storedLine(m.event(ethSplit, "sse-"+txHex(2)+"-8").Event).GetCount())

		// Carol: added by the first update at idx 1, moved to idx 1 again.
		// Bob: removed at idx 1 by the first, added at idx 0 by the second.
		// What the second call handler saved stands under the first
		// event's log index, without that event: its line was written
		// when its own log was done.
		addedLater := m.event(ethBob, "add-"+sse+"-"+hexAddress(ethBob)+"-0")
		assert.Equal(t, uint32(3), addedLater.LogIndex)
		assert.Nil(t, addedLater.Upstream)
		assert.Equal(t, sse, addedLater.upstreamID)
		assert.Equal(t, uint32(3), m.storedLine(addedLater.Event).GetLogIndex())
		assert.Equal(t, uint32(1), m.storedLine(m.event(ethSplit, sse).Event).GetCount(),
			"the first event's line counts what its own log added")
		assert.Equal(t, "idx=1", dataOf(m.event(ethBob, "rem-"+sse+"-"+hexAddress(ethBob)+"-1")))
		assert.Equal(t, "idx=0", dataOf(m.event(ethAlice, "rem-"+sse+"-"+hexAddress(ethAlice)+"-0")))
		assert.Len(t, m.eventIDs(ethCarol), 1, "the same id is saved once")
	})
}

func TestEthereumLiquidSplitParent(t *testing.T) {
	m := newMainnetEnv(t)
	m.seedLiquidSplit(ethLiquid, 30000, ethAlice, 1000000)

	// The factory announces its clone before the clone creates its split.
	m.createDirect(termsOf(0, ethLiquid, zeroAddress, 500000, a(1), 500000))

	assert.Equal(t, splitspb.ParentKind_PARENT_KIND_LIQUID_SPLIT, m.account(ethSplit).Info().GetParent())
	assert.Equal(t, ethLiquid, m.account(ethSplit).Split().GetLiquidSplit())

	// An update of the liquid split's split saves no recipient events, and
	// its distribution goes to the liquid split's log.
	next := termsOf(30000, nil, ethAlice, 250000, ethCarol, 750000)
	m.transaction(2, testSplitMain, updateInput(t, ethSplit, next))
	m.onChain(ethSplit, next)
	m.run(ethUpdateStep(110, 2, 3, ethSplit), ethDistributeStep(110, 2, 4, ethSplit, zeroAddress, 1000, ethBob))

	assert.Empty(t, m.eventIDs(ethCarol)[:0])
	assert.Empty(t, m.childIDs("sse-"+txHex(2)+"-3"))
	// The distribution is recorded for the liquid split too, but a liquid
	// split's log does not list distributions.
	assert.Empty(t, m.eventIDs(ethLiquid))
	assert.Equal(t, ethSplit, m.event(ethLiquid, "de-"+txHex(2)+"-4").UpstreamAccount)

	// The liquid split carries what the split distributed and what its
	// recipients earned from it.
	assert.Equal(t, "1000", m.distributed(ethLiquid, zeroAddress))
	assert.Equal(t, m.earnedFrom(ethSplit, ethCarol, zeroAddress), m.earnedFrom(ethLiquid, ethCarol, zeroAddress))
	assert.NotEmpty(t, m.earnedFrom(ethLiquid, ethCarol, zeroAddress))
}

func TestEthereumDistribute(t *testing.T) {
	terms := termsOf(10000, ethControl, ethAlice, 500000, ethBob, 300000, ethCarol, 200000)
	functions := ethFunctions(t)

	distributeETH := func(t *testing.T, splitAddress, distributor []byte) []byte {
		return encodeCall(t, functions.distributeETH, splitAddress, terms.accountValues(),
			terms.allocationValues(), terms.distributorFee, distributor)
	}

	t.Run("distributor named by the call", func(t *testing.T) {
		m := newMainnetEnv(t)
		m.createDirect(terms)
		m.transaction(2, a(0x44), nil)
		m.run(ethDistributeStep(110, 2, 7, ethSplit, zeroAddress, 1_000_000, ethCarol))

		de := "de-" + txHex(2) + "-7"

		// The event names the transaction's sender, not the distributor.
		event := m.event(ethSplit, de)
		assert.Equal(t, "amount=1000000 distributor="+hexAddress(ethSender)+" token="+
			hexAddress(zeroAddress), dataOf(event))
		assert.Equal(t, ethSplit, event.UpstreamAccount)
		assert.Equal(t, ethSender, m.storedLine(event.Event).GetParty())

		// 1 % for the distributor, the rest by share.
		assert.Equal(t, "495000", m.inSplitMain(ethAlice, zeroAddress))
		assert.Equal(t, "495000", m.earnedFrom(ethSplit, ethAlice, zeroAddress))
		assert.Equal(t, "297000", m.inSplitMain(ethBob, zeroAddress))
		// Carol: 198000 as recipient and 10000 as distributor, which are
		// no earnings.
		assert.Equal(t, "208000", m.inSplitMain(ethCarol, zeroAddress))
		assert.Equal(t, "198000", m.earnedFrom(ethSplit, ethCarol, zeroAddress))
		assert.Equal(t, "amount=10000 token="+hexAddress(zeroAddress),
			dataOf(m.event(ethCarol, "d-"+de+"-"+hexAddress(ethCarol))))

		assert.Equal(t, "1", m.inSplitMain(ethSplit, zeroAddress))
		assert.Equal(t, "1000000", m.withdrawn(ethSplit, zeroAddress))
		assert.Equal(t, "1000000", m.distributed(ethSplit, zeroAddress))
		assert.Equal(t, uint64(110), m.total(ethSplit, zeroAddress).Changed)
		assert.Equal(t, typeUser, m.typeOf(testSplitMain))
		assert.Empty(t, m.inSplitMain(ethSender, zeroAddress))
	})

	t.Run("no distributor named, the transaction is the call: its sender", func(t *testing.T) {
		m := newMainnetEnv(t)
		m.createDirect(terms)
		m.transaction(2, testSplitMain, distributeETH(t, ethSplit, zeroAddress))
		m.run(ethDistributeStep(110, 2, 7, ethSplit, zeroAddress, 1_000_000, zeroAddress))

		assert.Equal(t, "10000", m.inSplitMain(ethSender, zeroAddress))
		assert.Equal(t, typeUser, m.typeOf(ethSender))
		assert.Equal(t, "495000", m.inSplitMain(ethAlice, zeroAddress))
	})

	t.Run("no distributor named, a contract made the call: nobody", func(t *testing.T) {
		tests := []struct {
			name  string
			to    []byte
			input []byte
			token []byte
		}{
			{"through a contract", ethSafe, embedded(distributeETH(t, ethSplit, zeroAddress)), zeroAddress},
			{"a call for another split", testSplitMain, distributeETH(t, ethSplit2, zeroAddress), zeroAddress},
			{"a call for ETH, the event for a token", testSplitMain,
				distributeETH(t, ethSplit, zeroAddress), ethToken},
			{"another function of SplitMain", testSplitMain, createInput(t, terms), zeroAddress},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				m := newMainnetEnv(t)
				m.createDirect(terms)
				m.transaction(2, test.to, test.input)
				m.run(ethDistributeStep(110, 2, 7, ethSplit, test.token, 1_000_000, zeroAddress))

				assert.False(t, m.exists(ethSender))
				// The fee is taken off all the same.
				assert.Equal(t, "495000", m.inSplitMain(ethAlice, test.token))
			})
		}
	})

	t.Run("ERC-20 through updateAndDistributeERC20", func(t *testing.T) {
		m := newMainnetEnv(t)
		m.createDirect(terms)

		next := termsOf(0, nil, ethAlice, 500000, ethBob, 500000)
		m.transaction(2, testSplitMain, encodeCall(t, functions.updateAndDistributeERC20, ethSplit,
			ethToken, next.accountValues(), next.allocationValues(), next.distributorFee, zeroAddress))
		m.onChain(ethSplit, next)
		txn := m.run(ethUpdateStep(110, 2, 3, ethSplit),
			ethDistributeStep(110, 2, 4, ethSplit, ethToken, 1000, zeroAddress))

		// The split is updated first: the new recipients and no fee.
		assert.Equal(t, "500", m.inSplitMain(ethAlice, ethToken))
		assert.Equal(t, "500", m.earnedFrom(ethSplit, ethBob, ethToken))
		assert.Empty(t, m.inSplitMain(ethCarol, ethToken))
		assert.Equal(t, []string{hexAddress(ethToken)}, txn.tokenReads)
	})

	t.Run("the same token of a split twice in one transaction", func(t *testing.T) {
		m := newMainnetEnv(t)
		m.createDirect(terms)
		m.transaction(2, a(0x44), nil)
		m.run(
			ethDistributeStep(110, 2, 7, ethSplit, ethToken, 1_000_000, zeroAddress),
			ethDistributeStep(110, 2, 9, ethSplit, zeroAddress, 500, zeroAddress),
			ethDistributeStep(110, 2, 11, ethSplit, ethToken, 2_000_000, zeroAddress),
		)

		first, second := "de-"+txHex(2)+"-7", "de-"+txHex(2)+"-11"

		// Both call handlers found the first event: its amount is
		// distributed twice, its receive events exist once, and the
		// second event has no receive events at all.
		assert.Equal(t, "990000", m.inSplitMain(ethAlice, ethToken))
		assert.Equal(t, "2000000", m.distributed(ethSplit, ethToken))
		assert.Equal(t, "amount=2000000 distributor="+hexAddress(ethSender)+" token="+
			hexAddress(ethToken), dataOf(m.event(ethSplit, second)))
		assert.Empty(t, m.childIDs(second))
		assert.Len(t, m.childIDs(first), 3)
		assert.Zero(t, m.storedLine(m.event(ethSplit, second).Event).GetCount())
		assert.Equal(t, []string{
			"add-sse-" + txHex(1) + "-5-" + hexAddress(ethAlice) + "-0",
			"rec-" + first + "-" + hexAddress(ethAlice),
			"rec-de-" + txHex(2) + "-9-" + hexAddress(ethAlice),
		}, m.eventIDs(ethAlice))
	})

	t.Run("a split distributed in the transaction that creates it", func(t *testing.T) {
		m := newMainnetEnv(t)
		m.seedLiquidSplit(ethLiquid, 0, ethAlice, 1000000)

		placeholder := termsOf(0, ethLiquid, zeroAddress, 500000, a(1), 500000)
		m.transaction(1, testSplitMain, createInput(t, placeholder))
		m.onChain(ethSplit, placeholder)
		m.run(ethCreateStep(1, 5, ethSplit),
			ethDistributeStep(100, 1, 6, ethSplit, zeroAddress, 1000, ethBob))

		// The split did not exist for the event handler, which therefore
		// did not look for a liquid split.
		assert.Contains(t, m.eventIDs(ethSplit), "de-"+txHex(1)+"-6")
		assert.Empty(t, m.eventIDs(ethLiquid))

		// In a later transaction it does.
		m.transaction(2, a(0x44), nil)
		m.run(ethDistributeStep(100, 2, 9, ethSplit, zeroAddress, 1000, ethBob))
		assert.Equal(t, ethSplit, m.event(ethLiquid, "de-"+txHex(2)+"-9").UpstreamAccount)
	})

	t.Run("a split that does not exist", func(t *testing.T) {
		m := newMainnetEnv(t)
		m.transaction(2, a(0x44), nil)

		err := m.fails(ethDistributeStep(110, 2, 7, ethSplit, zeroAddress, 1, zeroAddress))
		require.ErrorIs(t, err, ErrNoSplit)
	})
}

func TestEthereumWithdrawal(t *testing.T) {
	functions := ethFunctions(t)
	terms := termsOf(0, ethControl, ethAlice, 500000, ethBob, 500000)
	tokenTwo := a(0xef)

	// funded gives Alice and Bob 500 of ETH and of each token.
	funded := func(t *testing.T) *mainnetEnv {
		t.Helper()

		m := newMainnetEnv(t)
		m.createDirect(terms)
		m.transaction(2, a(0x44), nil)
		m.run(
			ethDistributeStep(105, 2, 1, ethSplit, zeroAddress, 1000, ethBob),
			ethDistributeStep(105, 2, 2, ethSplit, ethToken, 1000, ethBob),
			ethDistributeStep(105, 2, 3, ethSplit, tokenTwo, 1000, ethBob),
		)

		return m
	}

	t.Run("ETH and a token", func(t *testing.T) {
		m := funded(t)
		// An amount above zero needs no transaction.
		m.run(ethWithdrawalStep(110, 3, 4, ethAlice, 499, addresses(ethToken), numbers(499)))

		we := "we-" + txHex(3) + "-4-" + hexAddress(ethAlice)
		event := m.event(ethAlice, we)
		assert.Empty(t, event.Data)

		children := m.childIDs(we)
		require.Len(t, children, 2)
		assert.Equal(t, "t-"+we+"-"+hexAddress(zeroAddress), children[0])
		assert.Equal(t, "amount=499 token="+hexAddress(ethToken), dataOf(m.event(ethAlice, children[1])))
		assert.Equal(t, uint32(2), m.storedLine(event.Event).GetCount())

		assert.Equal(t, "1", m.inSplitMain(ethAlice, zeroAddress))
		assert.Equal(t, "499", m.withdrawn(ethAlice, zeroAddress))
		assert.Equal(t, "1", m.inSplitMain(ethAlice, ethToken))
		assert.Equal(t, "499", m.withdrawn(ethAlice, ethToken))
		assert.Equal(t, "500", m.inSplitMain(ethAlice, tokenTwo))
		assert.Equal(t, 2, m.inputReads, "the creation and the distributions")
	})

	t.Run("an ETH amount of zero", func(t *testing.T) {
		withdraw := func(withdrawETH int64, accountAddress []byte, tokens ...[]byte) []byte {
			return encodeCall(t, functions.withdraw, accountAddress, big.NewInt(withdrawETH),
				addresses(tokens...))
		}

		tests := []struct {
			name   string
			to     []byte
			input  []byte
			tokens [][]byte
			asked  bool
		}{
			{"ETH was not asked for", testSplitMain, withdraw(0, ethAlice, ethToken),
				[][]byte{ethToken}, false},
			{"ETH was asked for, the balance was 1", testSplitMain, withdraw(1, ethAlice),
				nil, true},
			{"asked for through a Safe", ethSafe, embedded(withdraw(7, ethAlice)), nil, true},
			{"nothing asked for at all", testSplitMain, withdraw(0, ethAlice), nil, false},
			{"the call of another account", ethSafe, embedded(withdraw(1, ethBob)), nil, false},
			{"the call for other tokens", ethSafe, embedded(withdraw(1, ethAlice, tokenTwo)),
				[][]byte{ethToken}, false},
			{"a contract built the call", a(0x44), []byte{1, 2, 3, 4}, nil, false},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				m := funded(t)
				m.transaction(3, test.to, test.input)

				amounts := make([]any, 0, len(test.tokens))
				for range test.tokens {
					amounts = append(amounts, big.NewInt(499))
				}

				m.run(ethWithdrawalStep(110, 3, 4, ethAlice, 0, addresses(test.tokens...), amounts))

				// The ETH entry is always written.
				we := "we-" + txHex(3) + "-4-" + hexAddress(ethAlice)
				assert.Equal(t, "amount=0 token="+hexAddress(zeroAddress),
					dataOf(m.event(ethAlice, m.childIDs(we)[0])))

				if test.asked {
					assert.Equal(t, "1", m.inSplitMain(ethAlice, zeroAddress))
					assert.Equal(t, "0", m.withdrawn(ethAlice, zeroAddress))
				} else {
					assert.Equal(t, "500", m.inSplitMain(ethAlice, zeroAddress))
					assert.Equal(t, "0", m.withdrawn(ethAlice, zeroAddress))
					assert.Equal(t, uint64(105), m.total(ethAlice, zeroAddress).Changed,
						"the total did not change")
				}
			})
		}
	})

	t.Run("an account twice in one transaction", func(t *testing.T) {
		m := funded(t)
		m.run(
			ethWithdrawalStep(110, 3, 4, ethAlice, 499, addresses(ethToken), numbers(499)),
			ethWithdrawalStep(110, 3, 5, ethBob, 499, addresses(), numbers()),
			ethWithdrawalStep(110, 3, 6, ethAlice, 7, addresses(ethToken, tokenTwo), numbers(3, 499)),
		)

		// Both call handlers of Alice found her first event: its ETH and
		// token amounts count twice. tokenTwo is in the second event only.
		assert.Equal(t, "998", m.withdrawn(ethAlice, zeroAddress))
		assert.Equal(t, "998", m.withdrawn(ethAlice, ethToken))
		assert.Equal(t, "499", m.withdrawn(ethAlice, tokenTwo))
		assert.Equal(t, "499", m.withdrawn(ethBob, zeroAddress))

		// The events are the chain's.
		second := m.event(ethAlice, "we-"+txHex(3)+"-6-"+hexAddress(ethAlice))
		assert.Equal(t, "amount=7 token="+hexAddress(zeroAddress),
			dataOf(m.event(ethAlice, m.childIDs(second.id)[0])))
	})

	t.Run("a token listed twice", func(t *testing.T) {
		m := funded(t)
		m.run(ethWithdrawalStep(110, 3, 4, ethAlice, 499, addresses(ethToken, ethToken), numbers(499, 0)))

		// One tokenWithdrawalEvent, the last; the call handler read it
		// for both entries of the list.
		we := "we-" + txHex(3) + "-4-" + hexAddress(ethAlice)
		children := m.childIDs(we)
		require.Len(t, children, 2)
		assert.Equal(t, "amount=0 token="+hexAddress(ethToken), dataOf(m.event(ethAlice, children[1])))
		assert.Equal(t, "0", m.withdrawn(ethAlice, ethToken))
		assert.Equal(t, "1", m.inSplitMain(ethAlice, ethToken))
	})

	t.Run("a split withdraws for itself", func(t *testing.T) {
		m := funded(t)
		m.run(ethWithdrawalStep(120, 3, 4, ethSplit, 5, addresses(), numbers()))

		assert.Equal(t, "1005", m.withdrawn(ethSplit, zeroAddress))
	})

	t.Run("tokens and amounts must pair up", func(t *testing.T) {
		m := funded(t)
		err := m.fails(ethWithdrawalStep(110, 3, 4, ethAlice, 1, addresses(ethToken), numbers()))
		require.Error(t, err)
	})
}

// What the subgraph's event handlers of a transaction did not see of a
// split that a call handler of the same transaction creates.
func TestEthereumSplitCreatedInTransaction(t *testing.T) {
	terms := termsOf(0, ethControl, ethAlice, 500000, ethBob, 500000)

	t.Run("a control transfer finds the split", func(t *testing.T) {
		m := newMainnetEnv(t)
		m.transaction(1, testSplitMain, createInput(t, terms))
		m.onChain(ethSplit, terms)
		m.run(ethCreateStep(1, 5, ethSplit), step{
			log:   testLog(testSplitMain, 100, 1, 6),
			apply: handleInitiateControlTransfer,
			args:  args("split", ethSplit, "newPotentialController", ethCarol),
		})

		assert.Equal(t, ethCarol, m.account(ethSplit).Split().GetPendingController())
	})

	t.Run("the split is noted for the handlers of other contracts", func(t *testing.T) {
		m := newMainnetEnv(t)
		m.transaction(1, testSplitMain, createInput(t, terms))
		m.onChain(ethSplit, terms)

		txn := m.begin()
		require.NoError(t, applyStep(txn, ethCreateStep(1, 5, ethSplit)))

		same := testLog(testRecoup, 100, 1, 9)
		assert.True(t, newLogRun(txn, &same).splitCreatedByCall(ethSplit))

		next := testLog(testRecoup, 100, 2, 12)
		assert.False(t, newLogRun(txn, &next).splitCreatedByCall(ethSplit))

		// setSplitParentRecoup leaves the split of the same transaction
		// alone and marks it from a later one.
		require.NoError(t, newLogRun(txn, &same).setSplitParentRecoup(context.Background(), ethSplit))

		account, err := txn.Account(context.Background(), ethSplit)
		require.NoError(t, err)
		assert.Zero(t, account.Info().GetParent())

		require.NoError(t, newLogRun(txn, &next).setSplitParentRecoup(context.Background(), ethSplit))
		assert.Equal(t, splitspb.ParentKind_PARENT_KIND_RECOUP, account.Info().GetParent())
	})
}

func TestEthereumNeedsTransactions(t *testing.T) {
	m := newMainnetEnv(t)

	t.Run("a batch view without transactions", func(t *testing.T) {
		txn := m.testEnv.begin()

		for _, s := range []step{
			ethCreateStep(1, 5, ethSplit),
			ethDistributeStep(100, 1, 6, ethSplit, zeroAddress, 1, ethBob),
			ethWithdrawalStep(100, 1, 7, ethAlice, 0, addresses(), numbers()),
		} {
			require.ErrorIs(t, applyStep(txn, s), ErrNoTransactionInput)
		}
	})

	t.Run("a transaction the node does not return", func(t *testing.T) {
		err := m.fails(ethCreateStep(9, 5, ethSplit))
		require.Error(t, err)
		require.NotErrorIs(t, err, ErrNoTransactionInput)
	})

	t.Run("a diversifier without the transaction's logs", func(t *testing.T) {
		input := encodeCall(t, ethFunctions(t).createDiversifier, []any{
			ethSender, false, []any{a(0x77), []any{zeroAddress, []byte{}}}, []any{},
		})

		m.transaction(3, a(0x78), input)
		m.onChain(ethSplit, termsOf(0, nil, ethAlice, 500000, ethBob, 500000))

		err := m.fails(ethCreateStep(3, 5, ethSplit))
		require.Error(t, err)
	})

	t.Run("getHash must answer", func(t *testing.T) {
		m.transaction(4, testSplitMain,
			createInput(t, termsOf(0, zeroAddress, ethAlice, 500000, ethBob, 500000)))

		err := m.fails(ethCreateStep(4, 5, ethSplit2))
		require.ErrorIs(t, err, chain.ErrReverted)
	})
}

// The rows of ethereum.mapping.ts are in the dispatch table for chains with
// the ethereum feature only, and those of polygon.mapping.ts for the others.
func TestEthereumRoutes(t *testing.T) {
	routing, err := defaultTable()
	require.NoError(t, err)

	mainnet := newMainnetEnv(t).chain
	other := newTestEnv(t).chain
	from := emitter{source: chain.SourceSplitMain}

	topicOf := func(abiName, signature string) []byte {
		declared, err := abi.Embedded(abiName)
		require.NoError(t, err)

		event, ok := declared.Event(signature)
		require.True(t, ok, signature)

		return event.Topic
	}

	shared := []string{
		"DistributeETH(address,uint256,address)",
		"DistributeERC20(address,address,uint256,address)",
		"Withdrawal(address,uint256,address[],uint256[])",
		"InitiateControlTransfer(address,address)",
		"CancelControlTransfer(address)",
		"ControlTransfer(address,address,address)",
	}

	for _, signature := range shared {
		log := &chain.Log{Topics: [][]byte{topicOf(abiSplitMain, signature)}}

		onMainnet := routing.lookup(mainnet, from, log)
		elsewhere := routing.lookup(other, from, log)

		require.NotNil(t, onMainnet, signature)
		require.NotNil(t, elsewhere, signature)
		assert.Equal(t, abiEthereumSplitMain, onMainnet.abi, signature)
		assert.Equal(t, abiSplitMain, elsewhere.abi, signature)
	}

	for _, signature := range []string{"CreateSplit(address)", "UpdateSplit(address)"} {
		log := &chain.Log{Topics: [][]byte{topicOf(abiEthereumSplitMain, signature)}}

		assert.NotNil(t, routing.lookup(mainnet, from, log), signature)
		assert.Nil(t, routing.lookup(other, from, log), signature)
	}

	// The selectors of the four functions that create or update a split.
	functions := ethFunctions(t)
	for selector, function := range map[string]*abi.Function{
		"7601f782": functions.createSplit, "ecef0ace": functions.updateSplit,
		"a5e3909e": functions.updateAndDistributeETH, "77b1e4e9": functions.updateAndDistributeERC20,
	} {
		assert.Equal(t, selector, fmt.Sprintf("%x", function.Selector), function.Signature)
	}

	assert.True(t, bytes.Equal(topicCreateSplitEthereum,
		topicOf(abiEthereumSplitMain, "CreateSplit(address)")))
	assert.True(t, bytes.Equal(topicCreateSwapper, topicOf(abiSwapperFactory,
		"CreateSwapper(address,(address,bool,address,address,address,uint32,((address,address),uint32)[]))")))
	assert.True(t, bytes.Equal(topicCreatePassThroughWallet, topicOf(abiPassThroughWalletFactory,
		"CreatePassThroughWallet(address,(address,bool,address))")))
}

func TestArraysWithHash(t *testing.T) {
	terms := termsOf(574, nil, ethAlice, 100000, ethBob, 300000, ethCarol, 600000)

	word := func(value int64) []byte { return pad32(big.NewInt(value).Bytes()) }
	array := func(words ...[]byte) []byte {
		out := word(int64(len(words)))
		for _, item := range words {
			out = append(out, item...)
		}

		return out
	}

	accounts := array(pad32(ethAlice), pad32(ethBob), pad32(ethCarol))
	shares := array(word(100000), word(300000), word(600000))
	selector := []byte{1, 2, 3, 4}

	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

	tests := []struct {
		name  string
		input []byte
		found bool
	}{
		{"arrays next to each other, the fee elsewhere",
			join(selector, word(0x40), word(574), accounts, shares), true},
		{"allocations first, other words between",
			join(selector, shares, word(574), word(7), accounts), true},
		{"inside calldata inside calldata",
			join(selector, word(0x20), selector, selector, accounts, shares, word(574)), true},
		{"the fee is not in the input", join(selector, accounts, shares), false},
		{"other allocations", join(selector, word(574), accounts,
			array(word(100000), word(300001), word(599999))), false},
		{"a decoy array of the same length",
			join(selector, word(574), array(pad32(ethAlice), pad32(ethBob), pad32(a(0xcb))),
				accounts, shares), true},
		{"nothing", selector, false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := arraysWithHash(test.input, terms.hash())

			if !test.found {
				assert.Nil(t, got)

				return
			}

			require.NotNil(t, got)
			assert.Equal(t, terms.accounts, got.accounts)
			assert.Equal(t, "574", got.distributorFee.String())
			assert.True(t, got.valid())
		})
	}

	t.Run("a fee of zero needs no word", func(t *testing.T) {
		terms := termsOf(0, nil, ethAlice, 100000, ethBob, 300000, ethCarol, 600000)
		assert.NotNil(t, arraysWithHash(join(selector, accounts, shares), terms.hash()))
	})
}
