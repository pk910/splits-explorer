package protocol

import (
	"context"
	"encoding/hex"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/copies"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
	"github.com/pk910/splits-explorer/indexer/verify"
)

// testDir returns a directory for a test's store. /tmp is RAM-backed on the
// build machine and must not be written to: if the system's temporary
// directory is there, the directory is made under .work/ in the module root
// (git-ignored) instead.
func testDir(t *testing.T) string {
	t.Helper()

	tmp := filepath.Clean(os.TempDir())
	if tmp != "/tmp" && !strings.HasPrefix(tmp, "/tmp/") {
		return t.TempDir()
	}

	root, err := filepath.Abs(filepath.Join("..", ".work"))
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(root, 0o755))

	dir, err := os.MkdirTemp(root, "protocol-test-")
	require.NoError(t, err)

	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	return dir
}

// addr parses a hex address, with or without 0x.
func addr(s string) []byte {
	out, err := hex.DecodeString(strings.TrimPrefix(s, "0x"))
	if err != nil || len(out) != 20 {
		panic("bad test address " + s)
	}

	return out
}

// a returns a short test address: 19 zero bytes and n.
func a(n byte) []byte {
	out := make([]byte, 20)
	out[19] = n

	return out
}

func big10(s string) *big.Int {
	value, ok := new(big.Int).SetString(s, 10)
	if !ok {
		panic("bad test number " + s)
	}

	return value
}

// testChain is a chain.Contracts for tests.
type testChain struct {
	id       uint64
	sources  map[string]chain.Source
	features map[chain.Feature]bool
}

var _ chain.Contracts = (*testChain)(nil)

func (c *testChain) ChainID() uint64 { return c.id }

func (c *testChain) Source(address []byte) (chain.Source, bool) {
	source, ok := c.sources[string(address)]

	return source, ok
}

func (c *testChain) Address(source chain.Source) ([]byte, uint64, bool) {
	for address, candidate := range c.sources {
		if candidate == source {
			return []byte(address), 0, true
		}
	}

	return nil, 0, false
}

func (c *testChain) Feature(feature chain.Feature) bool { return c.features[feature] }

// testEnv is a store plus what outlives a batch in the engine: the followed
// contracts and the token registry.
type testEnv struct {
	t       *testing.T
	st      store.Store
	chain   *testChain
	policy  account.EventPolicy
	tracked map[string]chain.Kind
	// registry is the contract registry: the account type and the created
	// block each contract was tracked with.
	registry map[string]*spxpb.Contract
	tokens   map[string]*spxpb.Token
	// touched holds every address a batch asked for.
	touched map[string]struct{}
	batch   uint64
	// calls holds the answers of contract reads, by callKey; a read without
	// an answer reverts.
	calls map[string][]byte
	// writes holds, per committed batch, which accounts were written.
	writes []batchWrites
	// unreachable, if set, reports that the store is in a state no chain
	// leads the handlers to, so that its copies need not equal their
	// originals. The copies are not checked then.
	unreachable func() bool
}

var (
	testSplitMain = addr("0x2ed6c4b5da6378c7897ac67ba9e43102feb694ee")
	testWarehouse = addr("0x8fb66f38cf86a3d5e8768f8f1754a24a6c661fb8")
)

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()

	st, err := store.NewFS(testDir(t))
	require.NoError(t, err)

	return &testEnv{
		t:  t,
		st: st,
		chain: &testChain{
			id: 100,
			sources: map[string]chain.Source{
				string(testSplitMain): chain.SourceSplitMain,
				string(testWarehouse): chain.SourceSplitsWarehouse,
			},
			features: map[chain.Feature]bool{chain.FeatureSplitsV2: true},
		},
		policy:   account.DefaultEventPolicy(),
		tracked:  make(map[string]chain.Kind, 4),
		registry: make(map[string]*spxpb.Contract, 4),
		tokens:   make(map[string]*spxpb.Token, 4),
		touched:  make(map[string]struct{}, 16),
		calls:    make(map[string][]byte, 4),
	}
}

// testTxn is the batch view of a testEnv: a protocol.Txn on a filesystem
// store.
type testTxn struct {
	env     *testEnv
	files   map[string]*account.File
	scratch map[string]*TxScratch
	// tokenReads counts the tokens the batch asked for.
	tokenReads []string
	// block selects the answers of contract reads recorded for a block;
	// answers recorded for block 0 serve every block.
	block uint64
}

var (
	_ Txn          = (*testTxn)(nil)
	_ copies.Files = (*testTxn)(nil)
)

func (x *testTxn) Chain() chain.Contracts      { return x.env.chain }
func (x *testTxn) Policy() account.EventPolicy { return x.env.policy }

func (x *testTxn) Account(ctx context.Context, address []byte) (*account.File, error) {
	if len(address) != 20 {
		return nil, errors.New("test txn: address is not 20 bytes")
	}

	if file, ok := x.files[string(address)]; ok {
		return file, nil
	}

	x.env.touched[string(address)] = struct{}{}

	file, err := account.Load(ctx, x.env.st, account.DefaultLimits(), x.env.chain.id, address)
	if err != nil {
		return nil, err
	}

	x.files[string(address)] = file

	return file, nil
}

func (x *testTxn) Tracked(address []byte) (chain.Kind, bool) {
	kind, ok := x.env.tracked[string(address)]

	return kind, ok
}

func (x *testTxn) Track(contract chain.NewContract, typ spxpb.AccountType, created uint64) error {
	if typ == typeUser {
		return errors.New("test txn: a user is not a contract")
	}

	if contract.Kind != chain.KindUnknown {
		x.env.tracked[string(contract.Address)] = contract.Kind
	}

	x.env.registry[string(contract.Address)] = &spxpb.Contract{
		Address: contract.Address, Type: typ, CreatedBlock: created,
	}

	return nil
}

func (x *testTxn) Token(_ context.Context, address []byte) (*spxpb.Token, error) {
	x.tokenReads = append(x.tokenReads, hexAddress(address))

	token, ok := x.env.tokens[string(address)]
	if !ok {
		token = &spxpb.Token{Address: address}
		x.env.tokens[string(address)] = token
	}

	return token, nil
}

func (x *testTxn) Tx(hash []byte) *TxScratch {
	if x.scratch[string(hash)] == nil {
		x.scratch[string(hash)] = &TxScratch{}
	}

	return x.scratch[string(hash)]
}

func (x *testTxn) Call(_ context.Context, to, data []byte) ([]byte, error) {
	for _, block := range []uint64{x.block, 0} {
		if answer, ok := x.env.calls[callKey(block, to, data)]; ok {
			return answer, nil
		}
	}

	return nil, chain.ErrReverted
}

// callKey is the key of a contract read's answer in testEnv.calls.
func callKey(block uint64, to, data []byte) string {
	return strconv.FormatUint(block, 10) + " " + hexAddress(to) + " " + hex.EncodeToString(data)
}

// begin starts a batch.
func (e *testEnv) begin() *testTxn {
	e.batch++

	return &testTxn{
		env:     e,
		files:   make(map[string]*account.File, 16),
		scratch: make(map[string]*TxScratch, 4),
	}
}

// Loaded returns the files the batch has loaded so far.
func (x *testTxn) Loaded() []*account.File {
	out := make([]*account.File, 0, len(x.files))
	for _, file := range x.files {
		out = append(out, file)
	}

	return out
}

// Contracts returns the contract accounts of the registry.
func (x *testTxn) Contracts() [][]byte {
	out := make([][]byte, 0, len(x.env.registry))

	for address, contract := range x.env.registry {
		if contract.GetType() != spxpb.AccountType_ACCOUNT_TYPE_UNSPECIFIED {
			out = append(out, []byte(address))
		}
	}

	return out
}

// batchWrites says which accounts one batch wrote.
type batchWrites struct {
	// events are the types of the events the handlers emitted.
	events map[spxpb.AccountEventType]struct{}
	// byHandlers are the accounts the handlers changed, byCopies the ones
	// that were changed once the copies were brought up to date.
	byHandlers, byCopies []string
}

func dirtyFiles(files map[string]*account.File) []string {
	out := make([]string, 0, len(files))

	for address, file := range files {
		if file.Dirty() {
			out = append(out, hexAddress([]byte(address)))
		}
	}

	sort.Strings(out)

	return out
}

// commit writes a batch to the store, as the engine does: the copies are
// brought up to date first.
func (e *testEnv) commit(txn *testTxn) {
	e.t.Helper()

	written := batchWrites{
		events:     make(map[spxpb.AccountEventType]struct{}, 4),
		byHandlers: dirtyFiles(txn.files),
	}

	for _, file := range txn.files {
		for _, encoded := range file.PendingEvents() {
			event := &spxpb.Event{}
			require.NoError(e.t, proto.Unmarshal(encoded, event))

			written.events[event.GetType()] = struct{}{}
		}
	}

	require.NoError(e.t, copies.Finish(context.Background(), txn))

	written.byCopies = dirtyFiles(txn.files)
	e.writes = append(e.writes, written)

	addresses := make([]string, 0, len(txn.files))
	for address := range txn.files {
		addresses = append(addresses, address)
	}

	sort.Strings(addresses)

	for _, address := range addresses {
		result, err := txn.files[address].Commit(e.batch)
		require.NoError(e.t, err)

		for _, m := range result.Mutations {
			require.NoError(e.t, journal.Apply(context.Background(), e.st, m, e.batch))
		}
	}

	e.checkCopies()
}

// checkCopies verifies, as "verify" does for a whole chain, that every copy
// in the store equals its original. The accounts of the store are the
// addresses the batches asked for.
func (e *testEnv) checkCopies() {
	e.t.Helper()

	if e.unreachable != nil && e.unreachable() {
		return
	}

	check := verify.NewCopies()

	for address := range e.touched {
		if !e.exists([]byte(address)) {
			continue
		}

		activity := make(copies.Activity, 2)
		for _, event := range e.events([]byte(address)) {
			activity.Note(event)
		}

		check.Account(e.snapshot([]byte(address)), activity)
	}

	count, samples := check.Differences(10)
	require.Zero(e.t, count, "copies that differ from their original:\n%s",
		strings.Join(samples, "\n"))
}

// step is one decoded event of a test scenario.
type step struct {
	log   chain.Log
	apply applyFunc
	args  abi.Args
}

// applyStep runs one handler on hand-built arguments, as Dispatch does after
// decoding.
func applyStep(txn Txn, s step) error {
	run := newLogRun(txn, &s.log)

	if err := s.apply(context.Background(), run, s.args); err != nil {
		return err
	}

	return run.events.flush(context.Background(), txn)
}

// run applies steps, each batch of steps in its own batch, and commits.
func (e *testEnv) run(steps ...step) {
	e.t.Helper()

	txn := e.begin()

	for _, s := range steps {
		require.NoError(e.t, applyStep(txn, s))
	}

	e.commit(txn)
}

// testLog builds a log of a contract. The transaction hash is 31 zero bytes
// and tx.
func testLog(address []byte, block uint64, tx byte, logIndex uint64) chain.Log {
	hash := make([]byte, 32)
	hash[31] = tx

	return chain.Log{
		Address:   address,
		Block:     block,
		Timestamp: 1_700_000_000 + block,
		TxHash:    hash,
		LogIndex:  logIndex,
	}
}

func txHex(tx byte) string {
	return "0x" + strings.Repeat("0", 62) + hex.EncodeToString([]byte{tx})
}

func args(pairs ...any) abi.Args {
	names := make([]string, 0, len(pairs)/2)
	values := make([]any, 0, len(pairs)/2)

	for i := 0; i+1 < len(pairs); i += 2 {
		name, ok := pairs[i].(string)
		if !ok {
			panic("argument name is not a string")
		}

		names = append(names, name)
		values = append(values, pairs[i+1])
	}

	return abi.NewArgs(names, values)
}

func addresses(list ...[]byte) []any {
	out := make([]any, 0, len(list))
	for _, item := range list {
		out = append(out, item)
	}

	return out
}

func numbers(list ...int64) []any {
	out := make([]any, 0, len(list))
	for _, item := range list {
		out = append(out, big.NewInt(item))
	}

	return out
}

// snapshot reads an account back from the store.
func (e *testEnv) snapshot(address []byte) *account.Snapshot {
	e.t.Helper()

	snap, err := account.Read(context.Background(), e.st, e.chain.id, address)
	require.NoError(e.t, err, "account %s", hexAddress(address))

	return snap
}

// exists reports whether an address has an object in the store.
func (e *testEnv) exists(address []byte) bool {
	e.t.Helper()

	_, err := account.Read(context.Background(), e.st, e.chain.id, address)
	if errors.Is(err, account.ErrNoAccount) {
		return false
	}

	require.NoError(e.t, err)

	return true
}

// events returns the stored events of an account, oldest first.
func (e *testEnv) events(address []byte) []*spxpb.Event {
	e.t.Helper()

	if !e.exists(address) {
		return nil
	}

	snap := e.snapshot(address)
	out := make([]*spxpb.Event, 0, snap.EventCount())

	require.NoError(e.t, snap.Events(context.Background(), func(event *spxpb.Event) error {
		out = append(out, event)

		return nil
	}))

	return out
}

// eventIDs returns the ids of an account's events in stored order.
func (e *testEnv) eventIDs(address []byte) []string {
	e.t.Helper()

	events := e.events(address)
	out := make([]string, 0, len(events))

	for _, event := range events {
		out = append(out, event.ID())
	}

	return out
}

// event returns the stored event of an account with an id.
func (e *testEnv) event(address []byte, id string) *spxpb.Event {
	e.t.Helper()

	for _, event := range e.events(address) {
		if event.ID() == id {
			return event
		}
	}

	require.Failf(e.t, "event not found", "%s in %s", id, hexAddress(address))

	return nil
}

// amount returns a stored amount as a decimal string, "" if there is no
// record.
func (e *testEnv) amount(
	address []byte,
	kind spxpb.TokenAmountKind,
	contract, token []byte,
) string {
	e.t.Helper()

	if !e.exists(address) {
		return ""
	}

	value, ok := e.snapshot(address).State.Amount(kind, contract, token)
	if !ok {
		return ""
	}

	return value.String()
}

// relation describes a stored relation for comparisons.
type relation struct {
	Role      spxpb.Role
	Contract  string
	Since     uint64
	Idx       uint32
	Ownership string
}

// relations returns the live relations of an account, ordered by contract,
// role and idx.
func (e *testEnv) relations(address []byte) []relation {
	e.t.Helper()

	if !e.exists(address) {
		return nil
	}

	stored := e.snapshot(address).Relations
	out := make([]relation, 0, len(stored))

	for _, rel := range stored {
		require.False(e.t, rel.GetRemoved())

		out = append(out, relation{
			Role:      rel.GetRole(),
			Contract:  hexAddress(rel.GetContract()),
			Since:     rel.GetSinceBlock(),
			Idx:       rel.GetIdx(),
			Ownership: amountOf(rel.GetOwnership()).String(),
		})
	}

	sort.Slice(out, func(i, j int) bool {
		x, y := out[i], out[j]

		switch {
		case x.Contract != y.Contract:
			return x.Contract < y.Contract
		case x.Role != y.Role:
			return x.Role < y.Role
		default:
			return x.Idx < y.Idx
		}
	})

	return out
}

const (
	kindBalance     = spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_BALANCE
	kindEarnings    = spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_EARNINGS
	kindWithdrawn   = spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_WITHDRAWN
	kindDeposited   = spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_DEPOSITED
	kindDistributed = spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_DISTRIBUTED

	typeUser = spxpb.AccountType_ACCOUNT_TYPE_USER
)

func dataOf(event *spxpb.Event) string {
	data, ok := event.DataString()
	if !ok {
		return "<none>"
	}

	return data
}
