package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/protocol"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

const testChainID = 8453

var (
	testInfo  = chain.Info{Name: "base", ID: testChainID}
	fixedTime = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	// testLimits make accounts seal after a handful of events.
	testLimits = account.Limits{EventsPerChunk: 8}
)

// testDir returns an empty directory for a test. It never sits under /tmp,
// which is RAM-backed on the machines this is developed on: if the default
// temporary directory is there, the directory is made under the module's
// git-ignored .work/ instead.
func testDir(t *testing.T) string {
	t.Helper()

	base := filepath.Clean(os.TempDir())
	if base != "/tmp" && !strings.HasPrefix(base, "/tmp/") {
		return t.TempDir()
	}

	work, err := filepath.Abs(filepath.Join("..", ".work"))
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(work, 0o755))

	dir, err := os.MkdirTemp(work, "indexer-test-")
	require.NoError(t, err)

	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	return dir
}

func newStore(t *testing.T) store.Store {
	t.Helper()

	st, err := store.NewFS(testDir(t))
	require.NoError(t, err)

	return st
}

func quietLog() logrus.FieldLogger {
	log := logrus.New()
	log.SetOutput(io.Discard)

	return log
}

func addr(n uint32) []byte {
	out := make([]byte, 20)
	binary.BigEndian.PutUint32(out[16:], n)

	return out
}

// dump reads every object of a store.
func dump(t *testing.T, st store.Store) map[string][]byte {
	t.Helper()

	ctx := context.Background()
	out := make(map[string][]byte, 64)

	require.NoError(t, st.List(ctx, "", func(key string) error {
		data, _, err := st.Get(ctx, key)
		if err != nil {
			return err
		}

		out[key] = data

		return nil
	}))

	return out
}

// requireSameStore compares two stores key by key, byte for byte.
func requireSameStore(t *testing.T, want, got map[string][]byte) {
	t.Helper()

	keys := func(objects map[string][]byte) []string {
		out := make([]string, 0, len(objects))
		for key := range objects {
			out = append(out, key)
		}

		slices.Sort(out)

		return out
	}

	require.Equal(t, keys(want), keys(got), "the stores hold different keys")

	for key, data := range want {
		require.Equal(t, data, got[key], "object %s differs", key)
	}
}

// journals decodes every journal of the test chain, in batch order.
func journals(t *testing.T, st store.Store) []*journal.Batch {
	t.Helper()

	ctx := context.Background()
	out := make([]*journal.Batch, 0, 16)

	require.NoError(t, st.List(ctx, fmt.Sprintf("v1/%d/j/", testChainID), func(key string) error {
		object, _, err := st.Get(ctx, key)
		if err != nil {
			return err
		}

		batch, err := journal.Decode(object)
		if err != nil {
			return err
		}

		out = append(out, batch)

		return nil
	}))

	return out
}

func readCursor(t *testing.T, st store.Store) *registry.Cursor {
	t.Helper()

	cursor, err := registry.ReadCursor(context.Background(), st, testChainID)
	require.NoError(t, err)

	return cursor
}

// seed writes what an import leaves behind: a few accounts, a registry with
// one contract, and the cursor of batch 0 at block 100.
func seed(t *testing.T, st store.Store) {
	t.Helper()

	ctx := context.Background()

	for n := uint32(1); n <= 4; n++ {
		file := account.New(testChainID, addr(n), testLimits)
		file.SetAccount(&spxpb.Account{Type: spxpb.AccountType_ACCOUNT_TYPE_USER, CreatedBlock: 1})

		result, err := file.Commit(0)
		require.NoError(t, err)

		for _, m := range result.Mutations {
			require.NoError(t, journal.Apply(ctx, st, m, 0))
		}
	}

	reg := registry.New(testChainID, 0)
	require.NoError(t, reg.AddContract(&spxpb.Contract{
		Address: addr(0x900), Type: spxpb.AccountType_ACCOUNT_TYPE_SWAPPER, CreatedBlock: 5,
	}))

	mutations, err := reg.Commit(0)
	require.NoError(t, err)

	for _, m := range mutations {
		require.NoError(t, journal.Apply(ctx, st, m, 0))
	}

	require.NoError(t, registry.WriteCursor(ctx, st, testChainID,
		&registry.Cursor{Block: 100, Batch: 0, Time: fixedTime}))
}

// --- fakes of the chain side ---

type fakeContracts struct{ id uint64 }

func (f fakeContracts) ChainID() uint64                           { return f.id }
func (fakeContracts) Source([]byte) (chain.Source, bool)          { return "", false }
func (fakeContracts) Address(chain.Source) ([]byte, uint64, bool) { return nil, 0, false }
func (fakeContracts) Feature(chain.Feature) bool                  { return false }

type fakeHead struct {
	mu    sync.Mutex
	block uint64
	err   error
	calls int
	// onCall runs on every call, before the answer.
	onCall func()
}

func (f *fakeHead) FinalizedBlock(context.Context) (uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.calls++

	if f.onCall != nil {
		f.onCall()
	}

	return f.block, f.err
}

type fetchCall struct {
	from, to uint64
	// followed are the split wallets the fetcher was told to follow.
	followed [][]byte
}

type fakeFetcher struct {
	mu    sync.Mutex
	logs  []chain.Log
	err   error
	calls []fetchCall
	// onCall runs on every call, before the answer.
	onCall func()
}

func (f *fakeFetcher) Fetch(ctx context.Context, from, to uint64, tracked chain.Tracked) ([]chain.Log, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	f.calls = append(f.calls, fetchCall{
		from: from, to: to,
		followed: slices.Clone(tracked.Addresses(chain.KindSplitWalletV2)),
	})

	if f.onCall != nil {
		f.onCall()
	}

	if f.err != nil {
		return nil, f.err
	}

	out := make([]chain.Log, 0, 16)

	for _, log := range f.logs {
		if log.Block >= from && log.Block <= to {
			out = append(out, log)
		}
	}

	return out, nil
}

func (f *fakeFetcher) recorded() []fetchCall {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.calls)
}

// fakeCaller answers eth_call from a table keyed by address and calldata.
type fakeCaller struct {
	mu      sync.Mutex
	answers map[string][]byte
	errs    map[string]error
	calls   int
}

func callKey(to, data []byte) string { return string(to) + "|" + string(data) }

func (f *fakeCaller) Call(_ context.Context, to, data []byte) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.calls++

	if err, ok := f.errs[callKey(to, data)]; ok {
		return nil, err
	}

	if out, ok := f.answers[callKey(to, data)]; ok {
		return out, nil
	}

	return nil, chain.ErrReverted
}

func abiString(s string) []byte {
	out := make([]byte, 64, 96)
	out[31] = 32
	binary.BigEndian.PutUint64(out[56:], uint64(len(s)))
	out = append(out, s...)

	for len(out)%32 != 0 {
		out = append(out, 0)
	}

	return out
}

func abiNumber(n uint64) []byte {
	out := make([]byte, 32)
	binary.BigEndian.PutUint64(out[24:], n)

	return out
}

// tokenCaller knows one well-behaved token and treats every other address as
// one whose calls revert.
func tokenCaller(token []byte, symbol string, decimals uint64) *fakeCaller {
	return &fakeCaller{answers: map[string][]byte{
		callKey(token, symbolCall):   abiString(symbol),
		callKey(token, decimalsCall): abiNumber(decimals),
	}}
}

// --- a toy protocol ---
//
// The handlers under test are not the real ones (they are built by another
// stream). toyDispatch uses everything the batch view offers; the first byte
// of a log's first topic selects what it does. Amounts accumulate, so that a
// batch computed twice, or computed over half-applied state, changes the
// result.

const (
	opTransfer = 1 // log.Address pays the account in topic 1
	opCreate   = 2 // creates the v2 split wallet in topic 1
	opToken    = 3 // looks up the token in topic 1
	opOracle   = 4 // creates the oracle in topic 1 (no account type)
	opIgnored  = 5 // nobody handles this
	opFollowed = 6 // handled only if log.Address is a followed contract
	opFail     = 7 // the handler fails
)

var (
	toyContract = addr(0x50)
	toyToken    = addr(0x70)
)

func topicAddress(log *chain.Log) []byte { return log.Topics[1][12:] }

func toyEvent(log *chain.Log, data ...*spxpb.KeyValue) *spxpb.Event {
	return &spxpb.Event{
		Type:      spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTION,
		Block:     log.Block,
		Timestamp: log.Timestamp,
		TxHash:    log.TxHash,
		LogIndex:  log.LogIndex,
		IdPrefix:  "de",
		Data:      data,
	}
}

func toyDispatch(ctx context.Context, txn protocol.Txn, log *chain.Log) (bool, error) {
	// Count the logs of the transaction, across handlers.
	scratch := txn.Tx(log.TxHash)
	seen, _ := scratch.Get("logs")
	count, _ := seen.(int)
	count++
	scratch.Set("logs", count)

	switch log.Topics[0][0] {
	case opTransfer:
		from, err := txn.Account(ctx, log.Address)
		if err != nil {
			return false, err
		}

		to, err := txn.Account(ctx, topicAddress(log))
		if err != nil {
			return false, err
		}

		if to.State().Account() == nil {
			to.SetAccount(&spxpb.Account{
				Type: spxpb.AccountType_ACCOUNT_TYPE_USER, CreatedBlock: log.Block,
			})
			to.AddRelation(&spxpb.Relation{
				Role: spxpb.Role_ROLE_RECIPIENT, Contract: log.Address, SinceBlock: log.Block,
			})
		}

		amount := big.NewInt(int64(log.LogIndex) + 1)
		from.AddAmount(spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_WITHDRAWN, toyContract, toyToken, amount)
		total := to.AddAmount(spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_BALANCE, toyContract, toyToken, amount)

		data := []*spxpb.KeyValue{
			{Key: "total", Value: total.String()},
			{Key: "logsInTx", Value: fmt.Sprint(count)},
		}

		if err := from.Emit(toyEvent(log, data...)); err != nil {
			return false, err
		}

		return true, to.Emit(toyEvent(log, data...))
	case opCreate:
		created := topicAddress(log)

		err := txn.Track(chain.NewContract{Address: created, Kind: chain.KindSplitWalletV2},
			spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2, log.Block)
		if err != nil {
			return false, err
		}

		file, err := txn.Account(ctx, created)
		if err != nil {
			return false, err
		}

		file.SetAccount(&spxpb.Account{
			Type: spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2, CreatedBlock: log.Block,
		})

		return true, nil
	case opToken:
		token, err := txn.Token(ctx, topicAddress(log))
		if err != nil {
			return false, err
		}

		file, err := txn.Account(ctx, log.Address)
		if err != nil {
			return false, err
		}

		return true, file.Emit(toyEvent(log,
			&spxpb.KeyValue{Key: "symbol", Value: token.GetSymbol()},
			&spxpb.KeyValue{Key: "decimals", Value: fmt.Sprint(token.GetDecimals())}))
	case opOracle:
		return true, txn.Track(
			chain.NewContract{Address: topicAddress(log), Kind: chain.KindUniV3Oracle},
			spxpb.AccountType_ACCOUNT_TYPE_UNSPECIFIED, log.Block)
	case opFollowed:
		kind, ok := txn.Tracked(log.Address)
		if !ok {
			return false, nil
		}

		file, err := txn.Account(ctx, log.Address)
		if err != nil {
			return false, err
		}

		return true, file.Emit(toyEvent(log, &spxpb.KeyValue{Key: "kind", Value: kind.String()}))
	case opFail:
		return false, errors.New("toy handler failed")
	default:
		return false, nil
	}
}

// toyLog builds a log. The transaction hash derives from the block and tx.
func toyLog(block, logIndex uint64, tx uint32, op byte, address, subject []byte) chain.Log {
	topic0 := make([]byte, 32)
	topic0[0] = op

	topic1 := make([]byte, 32)
	copy(topic1[12:], subject)

	hash := make([]byte, 32)
	binary.BigEndian.PutUint64(hash[16:], block)
	binary.BigEndian.PutUint32(hash[28:], tx)

	return chain.Log{
		Address:   address,
		Topics:    [][]byte{topic0, topic1},
		Block:     block,
		Timestamp: 1_800_000_000 + block*2,
		TxHash:    hash,
		TxIndex:   tx,
		LogIndex:  logIndex,
	}
}

// --- the service under test ---

type harness struct {
	store   store.Store
	fetcher *fakeFetcher
	head    *fakeHead
	caller  *fakeCaller
	svc     *service
}

// newHarness builds a service for the test chain over st. Its clock stands
// still at fixedTime unless the test replaces svc.now.
func newHarness(t *testing.T, st store.Store, cfg Config, logs []chain.Log, head uint64) *harness {
	t.Helper()

	h := &harness{
		store:   st,
		fetcher: &fakeFetcher{logs: logs},
		head:    &fakeHead{block: head},
		caller:  tokenCaller(addr(0x71), "TOY", 18),
	}

	if cfg.PollInterval == 0 {
		cfg.PollInterval = 2 * time.Millisecond
	}

	if cfg.RetryInterval == 0 {
		cfg.RetryInterval = 2 * time.Millisecond
	}

	if cfg.StallTimeout == 0 {
		cfg.StallTimeout = time.Minute
	}

	svc, ok := NewService(quietLog(), cfg, st, []Chain{{
		Info:      testInfo,
		Contracts: fakeContracts{id: testChainID},
		Fetcher:   h.fetcher,
		Head:      h.head,
		Caller:    h.caller,
	}}, testLimits, account.DefaultEventPolicy(), toyDispatch).(*service)
	require.True(t, ok)

	svc.now = func() time.Time { return fixedTime }
	h.svc = svc

	return h
}

// run starts the service and waits for it to end by itself.
func (h *harness) run(t *testing.T) error {
	t.Helper()

	require.NoError(t, h.svc.Start(context.Background()))

	return waitFor(t, h.svc)
}

func waitFor(t *testing.T, svc Service) error {
	t.Helper()

	done := make(chan error, 1)

	go func() { done <- svc.Wait() }()

	select {
	case err := <-done:
		return err
	case <-time.After(30 * time.Second):
		require.FailNow(t, "the service did not end")

		return nil
	}
}

// --- stores that misbehave ---

type put struct {
	key  string
	opts store.PutOptions
}

var errCrash = errors.New("injected crash")

// crashStore wraps a store. It records every write and, once crashBefore
// says so for a write, fails that write and every operation after it, like a
// process that died at that point.
type crashStore struct {
	store.Store

	mu sync.Mutex
	// crashBefore is asked before each write with the writes done so far.
	crashBefore func(key string, done []put) bool
	puts        []put
	crashed     bool
}

func (c *crashStore) Get(ctx context.Context, key string) ([]byte, string, error) {
	c.mu.Lock()
	crashed := c.crashed
	c.mu.Unlock()

	if crashed {
		return nil, "", errCrash
	}

	return c.Store.Get(ctx, key)
}

func (c *crashStore) Put(ctx context.Context, key string, data []byte, opts store.PutOptions) (string, error) {
	c.mu.Lock()

	if !c.crashed && c.crashBefore != nil && c.crashBefore(key, c.puts) {
		c.crashed = true
	}

	if c.crashed {
		c.mu.Unlock()

		return "", errCrash
	}

	c.puts = append(c.puts, put{key: key, opts: opts})
	c.mu.Unlock()

	return c.Store.Put(ctx, key, data, opts)
}

func (c *crashStore) recorded() []put {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.puts)
}

func (c *crashStore) hasCrashed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.crashed
}

func isJournalKey(key string) bool {
	return strings.HasPrefix(key, fmt.Sprintf("v1/%d/j/", testChainID))
}

func isCursorKey(key string) bool { return key == spx.CursorKey(testChainID) }

// putsSince returns the writes that follow the journal of the given batch,
// or false if that journal is not written yet.
func putsSince(done []put, batch uint64) ([]put, bool) {
	key := spx.JournalKey(testChainID, batch)

	for i, p := range done {
		if p.key == key {
			return done[i+1:], true
		}
	}

	return nil, false
}
