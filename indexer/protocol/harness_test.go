package protocol

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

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

// memory is a store in memory: the files by key.
type memory struct {
	objects map[string][]byte
	sealed  map[string]bool
}

var _ ledger.Reader = (*memory)(nil)

func (m *memory) Read(_ context.Context, key string) ([]byte, bool, error) {
	file, found := m.objects[key]

	return file, found, nil
}

// savedEvent is an event a handler saved, as the test saw it when the log
// was done: with its id and with the events of the log linked to it.
type savedEvent struct {
	*activity.Event

	id         string
	upstreamID string
}

// testEnv is a store plus what outlives a batch in the engine: the followed
// contracts and what is known about tokens.
type testEnv struct {
	t       *testing.T
	store   *memory
	chain   *testChain
	tracked map[string]chain.Kind
	// catalog holds the contracts as they were tracked: account type and
	// created block.
	catalog map[string]*splitspb.Contract
	tokens  map[string]*splitspb.Token
	// touched holds every address a batch asked for.
	touched map[string]struct{}
	batch   uint64
	// calls holds the answers of contract reads, by callKey; a read without
	// an answer reverts.
	calls map[string][]byte
	// writes holds, per committed batch, which accounts were written.
	writes []batchWrites
	// saved holds the events the handlers saved in steps run through
	// applyStep, by id and in the order they were saved.
	saved      map[string]*savedEvent
	savedOrder []*savedEvent
}

var _ ledger.TokenSource = (*testEnv)(nil)

var (
	testSplitMain = addr("0x2ed6c4b5da6378c7897ac67ba9e43102feb694ee")
	testWarehouse = addr("0x8fb66f38cf86a3d5e8768f8f1754a24a6c661fb8")
)

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()

	return &testEnv{
		t:     t,
		store: &memory{objects: make(map[string][]byte, 64), sealed: make(map[string]bool, 4)},
		chain: &testChain{
			id: 100,
			sources: map[string]chain.Source{
				string(testSplitMain): chain.SourceSplitMain,
				string(testWarehouse): chain.SourceSplitsWarehouse,
			},
			features: map[chain.Feature]bool{chain.FeatureSplitsV2: true},
		},
		tracked: make(map[string]chain.Kind, 4),
		catalog: make(map[string]*splitspb.Contract, 4),
		tokens:  make(map[string]*splitspb.Token, 4),
		touched: make(map[string]struct{}, 16),
		calls:   make(map[string][]byte, 4),
		saved:   make(map[string]*savedEvent, 16),
	}
}

// Token is what the files say about a token: what the batch views learned.
func (e *testEnv) Token(_ context.Context, address []byte) (*splitspb.Token, error) {
	if token, ok := e.tokens[string(address)]; ok {
		return token, nil
	}

	return &splitspb.Token{Address: address}, nil
}

// testTxn is the batch view of a testEnv: a protocol.Txn over the files in
// memory.
type testTxn struct {
	env      *testEnv
	accounts map[string]*ledger.Account
	scratch  map[string]*TxScratch
	memory   *Batch
	// tokenReads counts the tokens the batch asked for.
	tokenReads []string
	// block selects the answers of contract reads recorded for a block;
	// answers recorded for block 0 serve every block.
	block uint64
}

var _ Txn = (*testTxn)(nil)

func (x *testTxn) Chain() chain.Contracts { return x.env.chain }
func (x *testTxn) Batch() *Batch          { return x.memory }

func (x *testTxn) Account(ctx context.Context, address []byte) (*ledger.Account, error) {
	if len(address) != 20 {
		return nil, errors.New("test txn: address is not 20 bytes")
	}

	if account, ok := x.accounts[string(address)]; ok {
		return account, nil
	}

	x.env.touched[string(address)] = struct{}{}

	account, err := ledger.Load(ctx, x.env.store, x.env.chain.id, address)
	if err != nil {
		return nil, err
	}

	x.accounts[string(address)] = account

	return account, nil
}

func (x *testTxn) Tracked(address []byte) (chain.Kind, bool) {
	kind, ok := x.env.tracked[string(address)]

	return kind, ok
}

func (x *testTxn) Track(contract chain.NewContract, typ splitspb.AccountType, created uint64) error {
	if typ == typeUser || typ == typeUnspecified {
		return errors.New("test txn: tracked without a contract's account type")
	}

	if contract.Kind != chain.KindUnknown {
		x.env.tracked[string(contract.Address)] = contract.Kind
	}

	x.env.catalog[string(contract.Address)] = &splitspb.Contract{
		Address: contract.Address, Type: typ, CreatedBlock: created,
	}

	return nil
}

func (x *testTxn) Token(_ context.Context, address []byte) (*splitspb.Token, error) {
	x.tokenReads = append(x.tokenReads, hexAddress(address))

	token, ok := x.env.tokens[string(address)]
	if !ok {
		token = &splitspb.Token{Address: address}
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

// begin starts a batch. Its accounts are loaded anew from the files.
func (e *testEnv) begin() *testTxn {
	e.batch++

	return &testTxn{
		env:      e,
		accounts: make(map[string]*ledger.Account, 16),
		scratch:  make(map[string]*TxScratch, 4),
		memory:   NewBatch(),
	}
}

// batchWrites says which accounts one batch wrote.
type batchWrites struct {
	// kinds are the kinds of the lines the batch wrote.
	kinds map[splitspb.EventKind]struct{}
	// byHandlers are the accounts the handlers changed, afterFinish those
	// that were changed once the batch was finished.
	byHandlers, afterFinish []string
	// keys are the files the batch wrote or removed.
	keys []string
}

func dirtyAccounts(accounts map[string]*ledger.Account) []string {
	out := make([]string, 0, len(accounts))

	for address, account := range accounts {
		if account.Dirty() {
			out = append(out, hexAddress([]byte(address)))
		}
	}

	sort.Strings(out)

	return out
}

// commit ends a batch as the engine does: the batch is finished, then every
// account gives its files, which are written.
func (e *testEnv) commit(txn *testTxn) {
	e.t.Helper()

	ctx := context.Background()
	written := batchWrites{
		kinds:      make(map[splitspb.EventKind]struct{}, 4),
		byHandlers: dirtyAccounts(txn.accounts),
	}

	for _, line := range txn.memory.lines {
		written.kinds[line.Line.GetKind()] = struct{}{}
	}

	require.NoError(e.t, Finish(ctx, txn))

	written.afterFinish = dirtyAccounts(txn.accounts)

	feed := txn.memory.FeedLines()
	for i := 1; i < len(feed); i++ {
		require.False(e.t, ledger.FeedLess(
			&splitspb.FeedLine{Contract: feed[i].Account.Address(), Line: feed[i].Line},
			&splitspb.FeedLine{Contract: feed[i-1].Account.Address(), Line: feed[i-1].Line},
		), "feed lines out of order")
	}

	addresses := make([]string, 0, len(txn.accounts))
	for address := range txn.accounts {
		addresses = append(addresses, address)
	}

	sort.Strings(addresses)

	for _, address := range addresses {
		outputs, err := txn.accounts[address].Files(ctx, e)
		require.NoError(e.t, err, "files of %s", hexAddress([]byte(address)))

		for _, output := range outputs {
			require.False(e.t, e.store.sealed[output.Key], "%s was sealed and is written again", output.Key)

			written.keys = append(written.keys, output.Key)

			if output.Remove {
				delete(e.store.objects, output.Key)

				continue
			}

			kind, err := files.KindOf(output.Body)
			require.NoError(e.t, err)
			require.Equal(e.t, output.Kind, kind)

			e.store.objects[output.Key] = output.Body
			e.store.sealed[output.Key] = output.Sealed
		}
	}

	e.writes = append(e.writes, written)
}

// step is one decoded event of a test scenario.
type step struct {
	log   chain.Log
	apply applyFunc
	args  abi.Args
}

// applyStep runs one handler on hand-built arguments, as Dispatch does after
// decoding, and remembers the events the handler saved.
func applyStep(txn Txn, s step) error {
	run := newLogRun(txn, &s.log)

	if err := s.apply(context.Background(), run, s.args); err != nil {
		return err
	}

	if err := run.finish(context.Background()); err != nil {
		return err
	}

	var env *testEnv

	switch view := txn.(type) {
	case *testTxn:
		env = view.env
	case interface{ testEnv() *testEnv }:
		env = view.testEnv()
	default:
		return nil
	}

	for _, event := range run.events.order {
		saved := &savedEvent{Event: event.event, id: event.id, upstreamID: event.upstreamID}

		if _, known := env.saved[event.id]; !known {
			env.savedOrder = append(env.savedOrder, saved)
		}

		env.saved[event.id] = saved
	}

	return nil
}

func (x *testTxn) testEnv() *testEnv { return x.env }

// run applies steps, each call in a batch of its own, and commits.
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

// exists reports whether an address has a head.
func (e *testEnv) exists(address []byte) bool {
	_, found := e.store.objects[files.HeadKey(e.chain.id, address)]

	return found
}

// account reads the files of an address back from the store.
func (e *testEnv) account(address []byte) *ledger.Account {
	e.t.Helper()

	account, err := ledger.Load(context.Background(), e.store, e.chain.id, address)
	require.NoError(e.t, err, "account %s", hexAddress(address))

	return account
}

// typeOf returns the stored account type of an address.
func (e *testEnv) typeOf(address []byte) splitspb.AccountType {
	e.t.Helper()

	return e.account(address).Type()
}

// signed is an amount field and its flag as a decimal number.
func signed(amount []byte, negative bool) string {
	return ledger.Signed(amount, negative).String()
}

// total is the sums of an address in a token, as decimal numbers.
type total struct {
	Earned, Withdrawn, SplitMain, Warehouse, Distributed string
	Changed                                              uint64
}

// total returns the stored sums of an address in a token, nil if it has
// none.
func (e *testEnv) total(address, token []byte) *total {
	e.t.Helper()

	stored, err := e.account(address).Total(context.Background(), token)
	require.NoError(e.t, err)

	if stored == nil {
		return nil
	}

	return &total{
		Earned:      signed(stored.GetEarned(), stored.GetEarnedNegative()),
		Withdrawn:   signed(stored.GetWithdrawn(), stored.GetWithdrawnNegative()),
		SplitMain:   signed(stored.GetSplitMainBalance(), stored.GetSplitMainBalanceNegative()),
		Warehouse:   signed(stored.GetWarehouseBalance(), stored.GetWarehouseBalanceNegative()),
		Distributed: signed(stored.GetDistributed(), false),
		Changed:     stored.GetChangedBlock(),
	}
}

// sums returns the stored sums of an address in a token as
// "earned withdrawn splitMain warehouse distributed", "" if it has none.
func (e *testEnv) sums(address, token []byte) string {
	e.t.Helper()

	stored := e.total(address, token)
	if stored == nil {
		return ""
	}

	return strings.Join([]string{
		stored.Earned, stored.Withdrawn, stored.SplitMain, stored.Warehouse, stored.Distributed,
	}, " ")
}

// member is an entry of a contract's member list for comparisons.
type member struct {
	Address string
	Type    splitspb.AccountType
	Share   string
	Index   uint32
	Former  bool
	// Earned is what the address earned from the contract, by token.
	Earned map[string]string
}

// members returns the stored member list of a contract in its order.
func (e *testEnv) members(address []byte) []member {
	e.t.Helper()

	account := e.account(address)

	stored, err := account.Members(context.Background())
	require.NoError(e.t, err)

	out := make([]member, 0, len(stored))

	for _, entry := range stored {
		row := member{
			Address: hexAddress(entry.GetAddress()), Type: entry.GetType(),
			Share: amountOf(entry.GetShare()).String(), Index: entry.GetIndex(), Former: entry.GetFormer(),
		}

		for _, earned := range entry.GetEarned() {
			if row.Earned == nil {
				row.Earned = make(map[string]string, len(entry.GetEarned()))
			}

			row.Earned[hexAddress(account.TokenAddress(earned.GetToken()))] = signed(
				earned.GetAmount(), earned.GetNegative())
		}

		out = append(out, row)
	}

	return out
}

// earnedFrom returns what a contract's member list says an address earned
// from it in a token, "" if it says nothing.
func (e *testEnv) earnedFrom(contract, address, token []byte) string {
	e.t.Helper()

	for _, entry := range e.members(contract) {
		if entry.Address == hexAddress(address) {
			if amount, ok := entry.Earned[hexAddress(token)]; ok {
				return amount
			}
		}
	}

	return ""
}

// relation describes a stored relation for comparisons.
type relation struct {
	Role     splitspb.Role
	Contract string
	Since    uint64
	Idx      uint32
	Share    string
}

func (e *testEnv) storedRelations(address []byte) []*splitspb.Relation {
	e.t.Helper()

	if !e.exists(address) {
		return nil
	}

	stored, err := e.account(address).Relations(context.Background())
	require.NoError(e.t, err)

	return stored
}

// relations returns the roles an address holds now, ordered by contract,
// role and idx. Ended ones are left out.
func (e *testEnv) relations(address []byte) []relation {
	e.t.Helper()

	stored := e.storedRelations(address)
	out := make([]relation, 0, len(stored))

	for _, rel := range stored {
		if rel.GetEnded() {
			continue
		}

		out = append(out, relation{
			Role:     rel.GetRole(),
			Contract: hexAddress(rel.GetContract()),
			Since:    rel.GetSinceBlock(),
			Idx:      rel.GetIndex(),
			Share:    amountOf(rel.GetShare()).String(),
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

// lines returns the stored log of an address, the oldest line first, with
// the account whose token table the lines point into.
func (e *testEnv) lines(address []byte) (*ledger.Account, []*splitspb.Line) {
	e.t.Helper()

	account := e.account(address)

	lines, err := account.Lines(context.Background())
	require.NoError(e.t, err)

	return account, lines
}

// lineKinds returns the stored log of an address as "log index, kind" of
// each line.
func (e *testEnv) lineKinds(address []byte) []string {
	e.t.Helper()

	_, lines := e.lines(address)
	out := make([]string, 0, len(lines))

	for _, line := range lines {
		out = append(out, strconv.FormatUint(uint64(line.GetLogIndex()), 10)+" "+
			strings.TrimPrefix(line.GetKind().String(), "EVENT_KIND_"))
	}

	return out
}

// storedResolver resolves the lines of an expected event against the files:
// tokens to the positions of the account that was read back, account types
// to those the store holds now.
type storedResolver struct {
	env     *testEnv
	account *ledger.Account
}

func (r storedResolver) Token(address []byte) uint32 { return r.account.Token(address) }

func (r storedResolver) AccountType(address []byte) splitspb.AccountType {
	if len(address) != 20 || !r.env.exists(address) {
		return typeUnspecified
	}

	return r.env.typeOf(address)
}

// untyped returns a line without its number and without the account types
// it shows. A line keeps the types of the time it was written, which an
// expectation built later cannot know.
func untyped(line *splitspb.Line) *splitspb.Line {
	copied, _ := proto.Clone(line).(*splitspb.Line)
	copied.Seq, copied.ContractType, copied.PartyType = 0, 0, 0

	return copied
}

func untypedDetail(detail *splitspb.Detail) *splitspb.Detail {
	copied, _ := proto.Clone(detail).(*splitspb.Detail)

	for _, payment := range copied.GetDistribution().GetPayments() {
		payment.RecipientType = 0
	}

	for _, entries := range [][]*splitspb.SplitChange_Entry{
		copied.GetSplitChange().GetAdded(), copied.GetSplitChange().GetRemoved(),
	} {
		for _, entry := range entries {
			entry.Type = 0
		}
	}

	return copied
}

// storedLine finds the stored line of an event in the log of the address
// the event stands under, and checks the detail behind it. It returns nil
// for an event that has no line.
func (e *testEnv) storedLine(event *activity.Event) *splitspb.Line {
	e.t.Helper()

	if _, ok := activity.KindOf(event.Type); !ok {
		return nil
	}

	account, lines := e.lines(event.Account)
	if !activity.Shown(account.Type(), event.Type) {
		return nil
	}

	want, detail, err := activity.Line(event, storedResolver{env: e, account: account})
	require.NoError(e.t, err)

	want.Detail = detail != nil

	for _, line := range lines {
		if !proto.Equal(untyped(line), untyped(want)) {
			continue
		}

		if detail != nil {
			stored, err := account.Detail(context.Background(), line.GetSeq())
			require.NoError(e.t, err)
			require.True(e.t, proto.Equal(untypedDetail(detail), untypedDetail(stored)),
				"detail of line %d of %s:\nwant %v\n got %v",
				line.GetSeq(), hexAddress(event.Account), detail, stored)
		}

		return line
	}

	require.Failf(e.t, "line not stored", "%s of %s in block %d, log %d: want %v\nstored: %v",
		event.Type, hexAddress(event.Account), event.Block, event.LogIndex, want, lines)

	return nil
}

// event returns the event a handler saved under an id for an address. The
// line of the event has to be in the stored log of the address, with its
// detail.
func (e *testEnv) event(address []byte, id string) *savedEvent {
	e.t.Helper()

	saved, ok := e.saved[id]
	require.True(e.t, ok, "no event %s", id)
	require.Equal(e.t, hexAddress(address), hexAddress(saved.Account), "account of event %s", id)

	e.storedLine(saved.Event)

	return saved
}

// eventIDs returns the ids of the events the handlers saved for an address
// that have a line, in the order of block, log and id. Each of them has to
// be stored, and the log of the address must hold no other line.
func (e *testEnv) eventIDs(address []byte) []string {
	e.t.Helper()

	events := make([]*savedEvent, 0, 4)

	for _, saved := range e.savedOrder {
		saved = e.saved[saved.id]

		if _, listed := activity.KindOf(saved.Type); listed && bytes.Equal(saved.Account, address) &&
			activity.Shown(e.accountType(address), saved.Type) {
			events = append(events, saved)
		}
	}

	sort.SliceStable(events, func(i, j int) bool {
		x, y := events[i], events[j]

		switch {
		case x.Block != y.Block:
			return x.Block < y.Block
		case x.LogIndex != y.LogIndex:
			return x.LogIndex < y.LogIndex
		default:
			return x.id < y.id
		}
	})

	ids := make([]string, 0, len(events))

	for _, saved := range events {
		e.storedLine(saved.Event)

		ids = append(ids, saved.id)
	}

	if e.exists(address) {
		_, lines := e.lines(address)
		require.Len(e.t, lines, len(ids), "lines of %s", hexAddress(address))

		for i, line := range lines {
			require.Equal(e.t, uint64(i), line.GetSeq(), "numbers of the lines of %s", hexAddress(address))
		}
	} else {
		require.Empty(e.t, ids)
	}

	return ids
}

// childIDs returns the ids of the saved events that name an event as their
// upstream event, in order.
func (e *testEnv) childIDs(id string) []string {
	out := make([]string, 0, 4)

	for _, saved := range e.saved {
		if saved.upstreamID == id {
			out = append(out, saved.id)
		}
	}

	sort.Strings(out)

	return out
}

// dataOf renders the named values of an event as "name=value" pairs in the
// order of the names.
func dataOf(event *savedEvent) string {
	names := make([]string, 0, len(event.Data))
	for name := range event.Data {
		names = append(names, name)
	}

	sort.Strings(names)

	pairs := make([]string, 0, len(names))
	for _, name := range names {
		pairs = append(pairs, name+"="+event.Data[name])
	}

	return strings.Join(pairs, " ")
}

// accountType returns the stored account type of an address; unspecified
// for one without files.
func (e *testEnv) accountType(address []byte) splitspb.AccountType {
	e.t.Helper()

	if !e.exists(address) {
		return splitspb.AccountType_ACCOUNT_TYPE_UNSPECIFIED
	}

	account, _ := e.lines(address)

	return account.Type()
}
