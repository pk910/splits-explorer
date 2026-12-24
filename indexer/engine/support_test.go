package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math/big"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/catalog"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
)

const testChainID = 8453

var (
	testInfo  = chain.Info{Name: "base", ID: testChainID}
	fixedTime = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	fixedUnix = uint64(fixedTime.Unix())
)

func newStore(t *testing.T) store.Store {
	t.Helper()

	st, err := store.NewFS(t.TempDir())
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

func readCursor(t *testing.T, st store.Store) *status.Cursor {
	t.Helper()

	cursor, err := journal.ReadCursor(context.Background(), st, testChainID)
	require.NoError(t, err)
	require.NotNil(t, cursor)

	return cursor
}

func readHead(t *testing.T, st store.Store, address []byte) *splitspb.Head {
	t.Helper()

	file, _, err := st.Get(context.Background(), files.HeadKey(testChainID, address))
	require.NoError(t, err)

	var head splitspb.Head
	require.NoError(t, files.Decode(files.KindHead, file, &head))

	return &head
}

func readFeed(t *testing.T, st store.Store, key string) *splitspb.Feed {
	t.Helper()

	file, _, err := st.Get(context.Background(), key)
	require.NoError(t, err)

	var feed splitspb.Feed
	require.NoError(t, files.Decode(files.KindFeed, file, &feed))

	return &feed
}

func readStatus(t *testing.T, st store.Store) []status.Chain {
	t.Helper()

	body, _, err := st.Get(context.Background(), files.StatusKey)
	require.NoError(t, err)

	decoded, err := status.Decode(body)
	require.NoError(t, err)

	return decoded.Chains
}

// noTokens knows nothing about any token.
type noTokens struct{}

func (noTokens) Token(context.Context, []byte) (*splitspb.Token, error) { return nil, nil }

func apply(t *testing.T, st store.Store, out []ledger.Output) {
	t.Helper()

	for i := range out {
		require.NoError(t, journal.Apply(context.Background(), st, &out[i]))
	}
}

// seedChain writes what an import leaves behind for a chain: a few
// accounts, a catalog with one swapper and the cursor of batch 0 at block
// 100.
func seedChain(t *testing.T, st store.Store, chainID uint64) *status.Cursor {
	t.Helper()

	ctx := context.Background()

	for n := uint32(1); n <= 4; n++ {
		account := ledger.New(chainID, addr(n), NewReader(st))
		account.SetInfo(&splitspb.Account{Type: splitspb.AccountType_ACCOUNT_TYPE_USER, CreatedBlock: 1})

		out, err := account.Files(ctx, noTokens{}, nil)
		require.NoError(t, err)
		apply(t, st, out)
	}

	account := ledger.New(chainID, swapper, NewReader(st))
	account.SetInfo(&splitspb.Account{Type: splitspb.AccountType_ACCOUNT_TYPE_SWAPPER, CreatedBlock: 5})

	out, err := account.Files(ctx, noTokens{}, nil)
	require.NoError(t, err)
	apply(t, st, out)

	contracts := catalog.New(chainID)
	contracts.AddContract(&splitspb.Contract{
		Address: swapper, Type: splitspb.AccountType_ACCOUNT_TYPE_SWAPPER, CreatedBlock: 5,
	})

	out, err = contracts.Files()
	require.NoError(t, err)
	apply(t, st, out)

	// The lists of the chain's contracts, as a start of the indexer leaves
	// them.
	require.NoError(t, contracts.SyncContractLists(ctx, st, func(_ context.Context, block uint64) (uint64, error) {
		return blockTime(block), nil
	}))

	cursor := &status.Cursor{
		Block: 100, BlockTime: blockTime(100), Time: fixedUnix, Catalog: contracts.Size(),
	}
	require.NoError(t, journal.WriteCursor(ctx, st, chainID, cursor))

	return cursor
}

// seed writes what an import leaves behind: the test chain, the status and
// the feed over all chains, which is empty.
func seed(t *testing.T, st store.Store) {
	t.Helper()

	ctx := context.Background()
	cursor := seedChain(t, st, testChainID)

	body, err := status.Encode([]status.Chain{{
		ID: testChainID, Name: testInfo.Name, Block: cursor.Block, BlockTime: cursor.BlockTime,
		CommitTime: cursor.Time,
	}})
	require.NoError(t, err)

	_, err = st.Put(ctx, files.StatusKey, body, store.PutOptions{})
	require.NoError(t, err)

	feed, err := ledger.GlobalFeed(ctx, nil, nil)
	require.NoError(t, err)

	_, err = st.Put(ctx, feed.Key, feed.Body, store.PutOptions{})
	require.NoError(t, err)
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

func (f *fakeHead) called() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.calls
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
	// blocks, if not zero, is how many blocks one call reaches at most.
	blocks uint64
}

func (f *fakeFetcher) Fetch(
	ctx context.Context,
	from, to uint64,
	_ int,
	tracked chain.Tracked,
) ([]chain.Log, uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}

	f.calls = append(f.calls, fetchCall{
		from: from, to: to,
		followed: slices.Clone(tracked.Addresses(chain.KindSplitWalletV2)),
	})

	if f.onCall != nil {
		f.onCall()
	}

	if f.err != nil {
		return nil, 0, f.err
	}

	if f.blocks > 0 && to-from >= f.blocks {
		to = from + f.blocks - 1
	}

	out := make([]chain.Log, 0, 16)

	for _, log := range f.logs {
		if log.Block >= from && log.Block <= to {
			out = append(out, log)
		}
	}

	return out, to, nil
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

func (f *fakeCaller) called() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.calls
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

// tokenCaller knows one well-behaved token, TOY with 18 decimals, and treats
// every other address as one whose calls revert.
func tokenCaller(token []byte) *fakeCaller {
	return &fakeCaller{answers: map[string][]byte{
		callKey(token, symbolCall):   abiString("TOY"),
		callKey(token, decimalsCall): abiNumber(18),
	}}
}

// blockTime is the time of a block of the fake chains.
func blockTime(block uint64) uint64 { return 1_800_000_000 + block*2 }

// fakeBlockTimes answers for the blocks that have no log.
type fakeBlockTimes struct{}

func (fakeBlockTimes) BlockTime(_ context.Context, block uint64) (uint64, error) {
	return blockTime(block), nil
}

// --- toy handlers ---
//
// The handlers under test are not those of the protocol. The toy ones use
// everything the batch view offers; the first byte of a log's first topic
// selects what they do. Sums accumulate and logs grow, so that a batch
// computed twice, or computed over a half-applied one, changes the result.

const (
	opTransfer = 1 // log.Address pays the account in topic 1
	opCreate   = 2 // creates the v2 split wallet in topic 1
	opToken    = 3 // looks up the token in topic 1
	opOracle   = 4 // creates the oracle in topic 1
	opIgnored  = 5 // nobody handles this
	opFollowed = 6 // handled only if log.Address is a followed contract
	opFail     = 7 // the handler fails
)

var toyToken = addr(0x70)

func topicAddress(log *chain.Log) []byte { return log.Topics[1][12:] }

type creation struct {
	creator, wallet []byte
	block           uint64
}

// toyBatch is the toy handlers' side of one batch.
type toyBatch struct {
	txn *Txn
	// logsInTx counts the logs of each transaction, across handlers.
	logsInTx map[string]uint32
	// before is the number of lines each account had when the batch first
	// used it.
	before map[string]uint64
	used   []*ledger.Account
	// created are the wallets the batch created; Finish gives their
	// creators a role in them.
	created  []creation
	finished int
}

func toyHandlers(txn *Txn) Batch {
	return &toyBatch{
		txn:      txn,
		logsInTx: make(map[string]uint32, 16),
		before:   make(map[string]uint64, 16),
	}
}

func (b *toyBatch) account(ctx context.Context, address []byte) (*ledger.Account, error) {
	account, err := b.txn.Account(ctx, address)
	if err != nil {
		return nil, err
	}

	if _, ok := b.before[string(address)]; !ok {
		b.before[string(address)] = account.NextSeq()
		b.used = append(b.used, account)
	}

	return account, nil
}

func toyLine(log *chain.Log, kind splitspb.EventKind) *splitspb.Line {
	return &splitspb.Line{
		Kind: kind, Block: log.Block, Timestamp: log.Timestamp, TxHash: log.TxHash,
		LogIndex: uint32(log.LogIndex),
	}
}

func add(amount []byte, delta *big.Int) []byte {
	sum, _ := ledger.Add(amount, false, delta)

	return sum
}

func (b *toyBatch) Dispatch(ctx context.Context, log *chain.Log) (bool, error) {
	b.logsInTx[string(log.TxHash)]++
	count := b.logsInTx[string(log.TxHash)]

	switch log.Topics[0][0] {
	case opTransfer:
		from, err := b.account(ctx, log.Address)
		if err != nil {
			return false, err
		}

		to, err := b.account(ctx, topicAddress(log))
		if err != nil {
			return false, err
		}

		if to.Info() == nil {
			to.SetInfo(&splitspb.Account{Type: splitspb.AccountType_ACCOUNT_TYPE_USER, CreatedBlock: log.Block})
			to.AddRelation(&splitspb.Relation{
				Role: splitspb.Role_ROLE_RECIPIENT, Contract: log.Address, SinceBlock: log.Block,
			})
		}

		amount := big.NewInt(int64(log.LogIndex) + 1)

		err = from.UpdateTotal(ctx, toyToken, log.Block, func(total *splitspb.Total) {
			total.Withdrawn = add(total.GetWithdrawn(), amount)
		})
		if err != nil {
			return false, err
		}

		err = to.UpdateTotal(ctx, toyToken, log.Block, func(total *splitspb.Total) {
			total.Earned = add(total.GetEarned(), amount)
		})
		if err != nil {
			return false, err
		}

		for _, account := range []*ledger.Account{from, to} {
			line := toyLine(log, splitspb.EventKind_EVENT_KIND_WITHDRAWAL)
			line.Count = count
			line.Amounts = []*splitspb.TokenAmount{{Token: account.Token(toyToken), Amount: amount.Bytes()}}

			if _, err := account.Append(ctx, line, nil); err != nil {
				return false, err
			}
		}

		return true, nil
	case opCreate:
		created := topicAddress(log)

		err := b.txn.Track(chain.NewContract{Address: created, Kind: chain.KindSplitWalletV2},
			splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2, log.Block)
		if err != nil {
			return false, err
		}

		account, err := b.account(ctx, created)
		if err != nil {
			return false, err
		}

		account.SetInfo(&splitspb.Account{
			Type: splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2, CreatedBlock: log.Block,
		})

		b.created = append(b.created, creation{creator: log.Address, wallet: created, block: log.Block})

		_, err = account.Append(ctx, toyLine(log, splitspb.EventKind_EVENT_KIND_SPLIT_SET), nil)

		return true, err
	case opToken:
		token, err := b.txn.Token(ctx, topicAddress(log))
		if err != nil {
			return false, err
		}

		account, err := b.account(ctx, log.Address)
		if err != nil {
			return false, err
		}

		line := toyLine(log, splitspb.EventKind_EVENT_KIND_SWAPPER_TOKEN_UPDATED)
		line.NewValue = []byte(token.GetSymbol())
		line.Count = uint32(token.GetDecimals())
		line.Amounts = []*splitspb.TokenAmount{{Token: account.Token(token.GetAddress())}}

		_, err = account.Append(ctx, line, nil)

		return true, err
	case opOracle:
		created := topicAddress(log)

		err := b.txn.Track(chain.NewContract{Address: created, Kind: chain.KindUniV3Oracle},
			splitspb.AccountType_ACCOUNT_TYPE_ORACLE, log.Block)
		if err != nil {
			return false, err
		}

		account, err := b.account(ctx, created)
		if err != nil {
			return false, err
		}

		account.SetInfo(&splitspb.Account{
			Type: splitspb.AccountType_ACCOUNT_TYPE_ORACLE, CreatedBlock: log.Block,
		})

		return true, nil
	case opFollowed:
		kind, ok := b.txn.Tracked(log.Address)
		if !ok {
			return false, nil
		}

		account, err := b.account(ctx, log.Address)
		if err != nil {
			return false, err
		}

		line := toyLine(log, splitspb.EventKind_EVENT_KIND_DISTRIBUTION_PAUSED)
		line.NewValue = []byte(kind.String())

		_, err = account.Append(ctx, line, nil)

		return true, err
	case opFail:
		return false, errors.New("toy handler failed")
	default:
		return false, nil
	}
}

// Finish gives the creator of every wallet of the batch a role in it. The
// creator's account may not have been used by any log.
func (b *toyBatch) Finish(ctx context.Context) error {
	b.finished++

	for _, made := range b.created {
		creator, err := b.account(ctx, made.creator)
		if err != nil {
			return err
		}

		creator.AddRelation(&splitspb.Relation{
			Role: splitspb.Role_ROLE_CONTROLLER, Contract: made.wallet,
			ContractType: splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2, SinceBlock: made.block,
		})
	}

	return nil
}

func isContract(accountType splitspb.AccountType) bool {
	return accountType >= splitspb.AccountType_ACCOUNT_TYPE_SPLIT &&
		accountType <= splitspb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET
}

// FeedLines returns the lines the batch appended to contract accounts. The
// toy batches are small: the new lines are still in the head.
func (b *toyBatch) FeedLines() []FeedLine {
	if b.finished != 1 {
		panic("FeedLines without exactly one Finish")
	}

	out := make([]FeedLine, 0, 16)

	for _, account := range b.used {
		if !isContract(account.Type()) {
			continue
		}

		for _, line := range account.HeadLines() {
			if line.GetSeq() >= b.before[string(account.Address())] {
				out = append(out, FeedLine{Account: account, Line: line})
			}
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		return ledger.FeedLess(
			&splitspb.FeedLine{Contract: out[i].Account.Address(), Line: out[i].Line},
			&splitspb.FeedLine{Contract: out[j].Account.Address(), Line: out[j].Line})
	})

	return out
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
		Timestamp: blockTime(block),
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

func testChain(h *harness) Chain {
	return Chain{
		Info:       testInfo,
		Contracts:  fakeContracts{id: testChainID},
		Fetcher:    h.fetcher,
		Head:       h.head,
		Caller:     h.caller,
		BlockTimes: fakeBlockTimes{},
	}
}

// newHarness builds a service for the test chain over st. Its clock stands
// still at fixedTime unless the test replaces svc.now; the status and the
// feed over all chains are written as soon as they differ from the store.
func newHarness(t *testing.T, st store.Store, cfg Config, logs []chain.Log, head uint64) *harness {
	t.Helper()

	h := &harness{
		store:   st,
		fetcher: &fakeFetcher{logs: logs},
		head:    &fakeHead{block: head},
		caller:  tokenCaller(goodCoin),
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

	svc, ok := NewService(quietLog(), cfg, st, []Chain{testChain(h)}, toyHandlers).(*service)
	require.True(t, ok)

	svc.now = func() time.Time { return fixedTime }
	svc.statusEvery, svc.feedEvery = time.Millisecond, time.Millisecond
	h.svc = svc

	return h
}

// run starts the service and waits for it to end by itself.
func (h *harness) run(t *testing.T) error {
	t.Helper()

	require.NoError(t, h.svc.Start(context.Background()))

	return waitFor(t, h.svc)
}

// runUntil starts the service, waits until reached says so and stops it.
func (h *harness) runUntil(t *testing.T, reached func() bool) {
	t.Helper()

	require.NoError(t, h.svc.Start(context.Background()))
	require.Eventually(t, reached, 30*time.Second, time.Millisecond)
	require.NoError(t, h.svc.Stop())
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

// write is one write or removal of an object.
type write struct {
	key    string
	opts   store.PutOptions
	remove bool
}

var errCrash = errors.New("injected crash")

// crashStore wraps a store. It records every write and removal and, once
// crashBefore says so for one of them, fails it and every operation after
// it, like a process that died at that point. It keeps the batches of the
// journals that pass through it.
type crashStore struct {
	store.Store

	mu sync.Mutex
	// crashBefore is asked before each write with the writes done so far.
	crashBefore func(next write, done []write) bool
	writes      []write
	batches     []*journal.Batch
	crashed     bool
}

func (c *crashStore) step(next write, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.crashed && c.crashBefore != nil && c.crashBefore(next, c.writes) {
		c.crashed = true
	}

	if c.crashed {
		return errCrash
	}

	c.writes = append(c.writes, next)

	if isJournalKey(next.key) && !next.remove {
		batch, err := journal.Decode(data)
		if err != nil {
			return err
		}

		c.batches = append(c.batches, batch)
	}

	return nil
}

func (c *crashStore) Get(ctx context.Context, key string) ([]byte, string, error) {
	if c.hasCrashed() {
		return nil, "", errCrash
	}

	return c.Store.Get(ctx, key)
}

func (c *crashStore) Put(ctx context.Context, key string, data []byte, opts store.PutOptions) (string, error) {
	if err := c.step(write{key: key, opts: opts}, data); err != nil {
		return "", err
	}

	return c.Store.Put(ctx, key, data, opts)
}

func (c *crashStore) Delete(ctx context.Context, key string) error {
	if err := c.step(write{key: key, remove: true}, nil); err != nil {
		return err
	}

	return c.Store.Delete(ctx, key)
}

// recorded returns the writes to the files of the test chain; the status
// and the feed over all chains are written whenever they are due.
func (c *crashStore) recorded() []write {
	c.mu.Lock()
	defer c.mu.Unlock()

	out := make([]write, 0, len(c.writes))

	for _, w := range c.writes {
		if strings.HasPrefix(w.key, "v1/8453/") {
			out = append(out, w)
		}
	}

	return out
}

// all returns every write.
func (c *crashStore) all() []write {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.writes)
}

func (c *crashStore) journals() []*journal.Batch {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.batches)
}

func (c *crashStore) hasCrashed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.crashed
}

func isJournalKey(key string) bool {
	return strings.HasPrefix(key, files.PrivatePrefix(testChainID)+"j/")
}

func isCursorKey(key string) bool { return key == files.CursorKey(testChainID) }

// isFileOf reports whether a write is one of the files of a batch.
func isFile(w write) bool {
	return strings.HasPrefix(w.key, "v1/8453/") && !isJournalKey(w.key) && !isCursorKey(w.key)
}

// writesSince returns the writes to the test chain that follow the journal
// of the given batch, or false if that journal is not written yet.
func writesSince(done []write, batch uint64) ([]write, bool) {
	key := files.JournalKey(testChainID, batch)

	for i, w := range done {
		if w.key != key || w.remove {
			continue
		}

		out := make([]write, 0, len(done)-i)

		for _, later := range done[i+1:] {
			if strings.HasPrefix(later.key, "v1/8453/") {
				out = append(out, later)
			}
		}

		return out, true
	}

	return nil, false
}
