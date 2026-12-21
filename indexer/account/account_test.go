package account

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math/big"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

const testChain = 1

var testAddress = addr(0xaa)

func addr(n uint32) []byte {
	out := make([]byte, 20)
	binary.BigEndian.PutUint32(out[16:], n)

	return out
}

func newStore(t *testing.T) store.Store {
	t.Helper()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	return st
}

func event(n int) *spxpb.Event {
	return &spxpb.Event{
		Type:      spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTION,
		Block:     uint64(1000 + n),
		Timestamp: uint64(1_700_000_000 + n),
		TxHash:    append(make([]byte, 28), byte(n>>24), byte(n>>16), byte(n>>8), byte(n)),
		LogIndex:  uint64(n % 300),
		IdPrefix:  "de",
		Data: []*spxpb.KeyValue{
			{Key: "token", Value: "0x0000000000000000000000000000000000000000"},
			{Key: "amount", Value: fmt.Sprint(n * 1_000_003)},
		},
	}
}

// commit applies the file's mutations to the store and returns the result.
func commit(t *testing.T, st store.Store, file *File, batch uint64) *Result {
	t.Helper()

	result, err := file.Commit(batch)
	require.NoError(t, err)

	for _, m := range result.Mutations {
		require.NoError(t, journal.Apply(context.Background(), st, m, batch))
	}

	return result
}

func load(t *testing.T, st store.Store, limits Limits) *File {
	t.Helper()

	file, err := Load(context.Background(), st, limits, testChain, testAddress)
	require.NoError(t, err)

	return file
}

func read(t *testing.T, st store.Store) *Snapshot {
	t.Helper()

	snap, err := Read(context.Background(), st, testChain, testAddress)
	require.NoError(t, err)

	return snap
}

func allEvents(t *testing.T, snap *Snapshot) []*spxpb.Event {
	t.Helper()

	out := make([]*spxpb.Event, 0, snap.EventCount())

	require.NoError(t, snap.Events(context.Background(), func(e *spxpb.Event) error {
		out = append(out, e)

		return nil
	}))

	return out
}

func requireEvents(t *testing.T, snap *Snapshot, count int) {
	t.Helper()

	events := allEvents(t, snap)
	require.Len(t, events, count)
	require.Equal(t, uint64(count), snap.EventCount())

	for i, got := range events {
		if !proto.Equal(event(i), got) {
			require.Failf(t, "event differs", "event %d: %v", i, got)
		}
	}
}

func keysOf(t *testing.T, st store.Store) []string {
	t.Helper()

	keys := make([]string, 0, 8)

	require.NoError(t, st.List(context.Background(), "", func(key string) error {
		keys = append(keys, key)

		return nil
	}))

	return keys
}

// An account driven to 5,000 events yields 5 sealed chunks and a head under
// the target size, and reads back identical. The same
// must hold whether the events arrive at once or over many batches.
func TestEventThresholds(t *testing.T) {
	tests := []struct {
		name      string
		perBatch  int
		wantHeads int
	}{
		{name: "one commit", perBatch: 5000},
		{name: "batches of 700", perBatch: 700},
		{name: "batches of 1", perBatch: 1},
		{name: "batches of 1000", perBatch: 1000},
	}

	limits := DefaultLimits()

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := newStore(t)
			batch := uint64(0)

			for done := 0; done < 5000; {
				batch++
				file := load(t, st, limits)

				for i := 0; i < tt.perBatch && done < 5000; i++ {
					require.NoError(t, file.Emit(event(done)))
					done++
				}

				result := commit(t, st, file, batch)
				assert.LessOrEqual(t, result.HeadBytes, limits.HeadTargetBytes)
				assert.False(t, result.OverHardCap)
			}

			snap := read(t, st)
			assert.Equal(t, uint32(5), snap.EventChunks())
			assert.Equal(t, batch, snap.Header.LastBatch)
			assert.LessOrEqual(t, snap.HeadBytes, limits.HeadTargetBytes)
			requireEvents(t, snap, 5000)

			head := spx.HeadKey(testChain, testAddress)
			assert.Equal(t, []string{
				head, head + "/e/000000", head + "/e/000001", head + "/e/000002",
				head + "/e/000003", head + "/e/000004",
			}, keysOf(t, st))

			latest, err := snap.LatestEvents(context.Background(), 1500)
			require.NoError(t, err)
			require.Len(t, latest, 1500)
			assert.True(t, proto.Equal(event(4999), latest[0]))
			assert.True(t, proto.Equal(event(3500), latest[1499]))
		})
	}
}

func TestHeadKeepsRecentEventsBetweenSeals(t *testing.T) {
	st := newStore(t)
	file := load(t, st, DefaultLimits())

	for i := range 1234 {
		require.NoError(t, file.Emit(event(i)))
	}

	result := commit(t, st, file, 1)
	assert.True(t, result.Rewritten)
	assert.Equal(t, 1, result.SealedChunks)

	snap := read(t, st)
	assert.Equal(t, uint32(1), snap.EventChunks())
	assert.Len(t, snap.headEvents, 234)
	requireEvents(t, snap, 1234)

	// The next small batch is a plain append: one mutation, no rewrite.
	file = load(t, st, DefaultLimits())
	require.NoError(t, file.Emit(event(1234)))

	result = commit(t, st, file, 2)
	require.Len(t, result.Mutations, 1)
	assert.Equal(t, journal.OpAppend, result.Mutations[0].Op)
	assert.Equal(t, store.CacheHead, result.Mutations[0].CacheControl)
	assert.False(t, result.Rewritten)
	requireEvents(t, read(t, st), 1235)
}

func TestMutationsCarryCacheClasses(t *testing.T) {
	file := New(testChain, testAddress, DefaultLimits())

	for i := range 1000 {
		require.NoError(t, file.Emit(event(i)))
	}

	result, err := file.Commit(1)
	require.NoError(t, err)
	require.Len(t, result.Mutations, 2)
	assert.Equal(t, store.CacheImmutable, result.Mutations[0].CacheControl, "sealed chunk")
	assert.Equal(t, store.CacheHead, result.Mutations[1].CacheControl, "head")
	assert.Equal(t, spx.HeadKey(testChain, testAddress), result.Mutations[1].Key)
}

// A head whose events are large is sealed before it has a full chunk, so
// that it stays under the target size.
func TestLargeEventsSealEarly(t *testing.T) {
	st := newStore(t)
	limits := DefaultLimits()
	want := make([]*spxpb.Event, 0, 40)

	for batch := range 40 {
		file := load(t, st, limits)
		big := event(batch)

		// 300 children with distinct addresses: about 9 KiB that deflate
		// cannot shrink much.
		for i := range 300 {
			child := event(batch*1000 + i)
			sum := sha256.Sum256(fmt.Appendf(nil, "child/%d/%d", batch, i))
			child.Account = sum[:20]
			child.TxHash = sum[:]
			big.Children = append(big.Children, child)
		}

		want = append(want, big)
		require.NoError(t, file.Emit(big))

		result := commit(t, st, file, uint64(batch+1))
		assert.LessOrEqual(t, result.HeadBytes, limits.HeadTargetBytes, "batch %d", batch)
	}

	snap := read(t, st)
	assert.Greater(t, snap.EventChunks(), uint32(1))
	assert.Less(t, snap.EventChunks(), uint32(40))

	got := allEvents(t, snap)
	require.Len(t, got, len(want))

	for i := range want {
		require.True(t, proto.Equal(want[i], got[i]), "event %d", i)
	}
}

func TestStateFoldAndCompaction(t *testing.T) {
	st := newStore(t)
	limits := DefaultLimits()
	contract, token := addr(1), addr(2)

	expected := new(big.Int)

	for batch := 1; batch <= 100; batch++ {
		file := load(t, st, limits)

		if batch == 1 {
			assert.False(t, file.Exists())
			file.SetAccount(&spxpb.Account{
				Type: spxpb.AccountType_ACCOUNT_TYPE_SPLIT, CreatedBlock: 5,
			})
			file.SetSplit(&spxpb.Split{Controller: addr(9), Paused: true})
		} else {
			assert.True(t, file.Exists())
		}

		delta := big.NewInt(int64(batch) * 1_000_000_007)
		expected.Add(expected, delta)

		got := file.AddAmount(spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_EARNINGS, contract, token, delta)
		assert.Equal(t, expected, got)

		account := proto.Clone(file.State().Account()).(*spxpb.Account)
		account.LatestBlock = uint64(batch)
		file.SetAccount(account)

		// A second amount that is created and deleted again in every batch.
		file.SetAmount(spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_BALANCE, contract, token,
			big.NewInt(1))
		file.Delete(&spxpb.StateKey{
			Record: recTokenAmount, Kind: spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_BALANCE,
			Contract: contract, Token: token,
		})

		commit(t, st, file, uint64(batch))
	}

	// 100 commits of one frame each: the head must have been folded along
	// the way, and the fold result is what a plain replay gives.
	object, _, err := st.Get(context.Background(), spx.HeadKey(testChain, testAddress))
	require.NoError(t, err)

	parsed, err := parseHead(object)
	require.NoError(t, err)
	assert.LessOrEqual(t, parsed.frames, limits.MaxHeadFrames)

	state := read(t, st).State
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, state.Type())
	assert.Equal(t, uint64(100), state.Account().GetLatestBlock())
	assert.Equal(t, uint64(5), state.Account().GetCreatedBlock())
	assert.True(t, state.Split().GetPaused())

	amount, ok := state.Amount(spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_EARNINGS, contract, token)
	assert.True(t, ok)
	assert.Equal(t, expected, amount)

	_, ok = state.Amount(spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_BALANCE, contract, token)
	assert.False(t, ok, "deleted key stays deleted through compaction")
	assert.Equal(t, 3, state.Len())
	assert.Len(t, state.Amounts(), 1)
}

func bigSplit(recipients int, seed uint32) *spxpb.Split {
	split := &spxpb.Split{Controller: addr(seed)}

	for i := range recipients {
		// Hashed addresses, as real ones are: deflate cannot shrink them.
		sum := sha256.Sum256(fmt.Appendf(nil, "%d/%d", seed, i))

		split.Recipients = append(split.Recipients, &spxpb.Recipient{
			Account:   sum[:20],
			Idx:       uint32(i),
			Ownership: sum[20:23],
		})
	}

	return split
}

// A state that folds to more than the large-state threshold moves into its
// own object, comes back into the head when it shrinks, and never reuses a
// key (the objects are cached as immutable).
func TestLargeStateSpillAndReturn(t *testing.T) {
	st := newStore(t)
	limits := DefaultLimits()
	head := spx.HeadKey(testChain, testAddress)

	file := load(t, st, limits)
	file.SetSplit(bigSplit(2000, 1))
	result := commit(t, st, file, 1)
	assert.Less(t, result.HeadBytes, 200)

	assert.Equal(t, []string{head, head + "/s/000000"}, keysOf(t, st))

	snap := read(t, st)
	assert.Equal(t, uint32(1), snap.Directory.GetLargeState())
	assert.Len(t, snap.State.Split().GetRecipients(), 2000)

	// A small change is appended to the head; the large object is untouched.
	file = load(t, st, limits)
	assert.Len(t, file.State().Split().GetRecipients(), 2000)
	file.SetAccount(&spxpb.Account{LatestBlock: 7})

	result = commit(t, st, file, 2)
	require.Len(t, result.Mutations, 1)
	assert.Equal(t, journal.OpAppend, result.Mutations[0].Op)

	// Events that force a rewrite while the state is unchanged in its large
	// object after the fold... the head state frame from batch 2 makes the
	// fold differ from generation 0, so a new generation is written.
	file = load(t, st, limits)

	for i := range 1000 {
		require.NoError(t, file.Emit(event(i)))
	}

	commit(t, st, file, 3)
	assert.Equal(t, []string{head, head + "/e/000000", head + "/s/000000", head + "/s/000001"},
		keysOf(t, st))

	snap = read(t, st)
	assert.Equal(t, uint32(2), snap.Directory.GetLargeState())
	assert.Equal(t, uint64(7), snap.State.Account().GetLatestBlock())
	assert.Len(t, snap.State.Split().GetRecipients(), 2000)

	// Another rewrite without any state change keeps generation 1.
	file = load(t, st, limits)

	for i := 1000; i < 2000; i++ {
		require.NoError(t, file.Emit(event(i)))
	}

	commit(t, st, file, 4)
	assert.Equal(t, uint32(2), read(t, st).Directory.GetLargeState())
	assert.NotContains(t, keysOf(t, st), head+"/s/000002")

	// The split shrinks: the state returns to the head.
	file = load(t, st, limits)
	file.SetSplit(bigSplit(3, 2))

	for i := 2000; i < 3000; i++ {
		require.NoError(t, file.Emit(event(i)))
	}

	commit(t, st, file, 5)

	snap = read(t, st)
	assert.Equal(t, uint32(0), snap.Directory.GetLargeState())
	assert.Equal(t, uint32(2), snap.Directory.GetStateGenerations())
	assert.Len(t, snap.State.Split().GetRecipients(), 3)
	assert.Equal(t, uint64(7), snap.State.Account().GetLatestBlock())

	// It grows again: generation 2, not a reused 0.
	file = load(t, st, limits)
	file.SetSplit(bigSplit(2000, 3))
	commit(t, st, file, 6)

	snap = read(t, st)
	assert.Equal(t, uint32(3), snap.Directory.GetLargeState())
	assert.Contains(t, keysOf(t, st), head+"/s/000002")
	assert.Equal(t, addr(3), snap.State.Split().GetController())
	requireEvents(t, snap, 3000)
}

func relation(contract uint32) *spxpb.Relation {
	return &spxpb.Relation{
		Role: spxpb.Role_ROLE_RECIPIENT, Contract: addr(contract),
		SinceBlock: uint64(contract), Ownership: []byte{1},
	}
}

func relationSet(relations []*spxpb.Relation) map[string]bool {
	out := make(map[string]bool, len(relations))
	for _, rel := range relations {
		out[fmt.Sprintf("%d/%x/%d", rel.GetRole(), rel.GetContract(), rel.GetIdx())] = true
	}

	return out
}

func TestRelationsSealAndTombstones(t *testing.T) {
	st := newStore(t)
	limits := DefaultLimits()
	head := spx.HeadKey(testChain, testAddress)

	// 4,500 relations: two sealed chunks of 2,000 and 500 in the head.
	file := load(t, st, limits)
	for i := range 4500 {
		file.AddRelation(relation(uint32(i)))
	}

	result := commit(t, st, file, 1)
	assert.Equal(t, 2, result.SealedChunks)
	assert.Equal(t, []string{head, head + "/r/000000", head + "/r/000001"}, keysOf(t, st))

	snap := read(t, st)
	assert.Equal(t, uint32(2), snap.RelationChunks())
	assert.Len(t, snap.Relations, 4500)

	// Remove one that is sealed and one that is still in the head; add one
	// and remove it again in the same batch; re-add a sealed one changed.
	file = load(t, st, limits)
	file.RemoveRelation(spxpb.Role_ROLE_RECIPIENT, addr(10), 0, 99)
	file.RemoveRelation(spxpb.Role_ROLE_RECIPIENT, addr(4400), 0, 99)
	file.AddRelation(relation(9000))
	file.RemoveRelation(spxpb.Role_ROLE_RECIPIENT, addr(9000), 0, 99)

	changed := relation(20)
	changed.Ownership = []byte{7}
	file.AddRelation(changed)

	result = commit(t, st, file, 2)
	assert.False(t, result.Rewritten, "removals are appended")

	check := func() {
		snap := read(t, st)
		set := relationSet(snap.Relations)

		assert.Len(t, snap.Relations, 4498)
		assert.False(t, set[fmt.Sprintf("1/%x/0", addr(10))], "sealed relation is hidden")
		assert.False(t, set[fmt.Sprintf("1/%x/0", addr(4400))])
		assert.False(t, set[fmt.Sprintf("1/%x/0", addr(9000))])
		assert.True(t, set[fmt.Sprintf("1/%x/0", addr(11))])

		for _, rel := range snap.Relations {
			if string(rel.GetContract()) == string(addr(20)) {
				assert.Equal(t, []byte{7}, rel.GetOwnership(), "re-added relation replaces")
			}
		}
	}

	check()

	// Force a rewrite. The tombstone of the sealed relation must survive it.
	file = load(t, st, limits)
	for i := range 1000 {
		require.NoError(t, file.Emit(event(i)))
	}

	result = commit(t, st, file, 3)
	assert.True(t, result.Rewritten)
	check()

	object, _, err := st.Get(context.Background(), head)
	require.NoError(t, err)

	parsed, err := parseHead(object)
	require.NoError(t, err)

	tombstones := 0

	for _, rel := range parsed.rel {
		if rel.GetRemoved() {
			tombstones++
		}
	}

	// Once sealed chunks exist the head cannot tell whether a removed key
	// also sits in one of them, so the last tombstone per key is kept: three
	// here, although only one hides a sealed relation.
	assert.Equal(t, 3, tombstones)

	// Re-adding the removed sealed relation drops its tombstone.
	file = load(t, st, limits)
	file.AddRelation(relation(10))

	for i := 1000; i < 2000; i++ {
		require.NoError(t, file.Emit(event(i)))
	}

	commit(t, st, file, 4)
	assert.Len(t, read(t, st).Relations, 4499)
}

func TestTombstoneWarning(t *testing.T) {
	st := newStore(t)
	limits := DefaultLimits()
	limits.RelationsPerChunk = 100
	limits.TombstoneWarn = 50

	file := load(t, st, limits)
	for i := range 100 {
		file.AddRelation(relation(uint32(i)))
	}

	commit(t, st, file, 1)

	file = load(t, st, limits)
	for i := range 60 {
		file.RemoveRelation(spxpb.Role_ROLE_RECIPIENT, addr(uint32(i)), 0, 5)
	}

	for i := range 1000 {
		require.NoError(t, file.Emit(event(i)))
	}

	result := commit(t, st, file, 2)
	assert.Equal(t, 60, result.Tombstones)
	assert.Len(t, read(t, st).Relations, 40)
}

// Applying the mutations of a batch a second time changes nothing: the
// property crash recovery rests on.
func TestMutationsAreIdempotent(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()

	file := load(t, st, DefaultLimits())
	require.NoError(t, file.Emit(event(0)))
	commit(t, st, file, 1)

	file = load(t, st, DefaultLimits())
	require.NoError(t, file.Emit(event(1)))
	file.SetAccount(&spxpb.Account{LatestBlock: 2})

	result, err := file.Commit(2)
	require.NoError(t, err)

	for range 3 {
		for _, m := range result.Mutations {
			require.NoError(t, journal.Apply(ctx, st, m, 2))
		}
	}

	requireEvents(t, read(t, st), 2)

	err = journal.Apply(ctx, st, journal.Mutation{Op: journal.OpAppend, Key: "v1/1/a/missing"}, 3)
	require.ErrorIs(t, err, journal.ErrAppendTarget)

	require.Error(t, journal.Apply(ctx, st, journal.Mutation{Key: "v1/x"}, 3))
}

func TestCommitEdgeCases(t *testing.T) {
	st := newStore(t)

	file := load(t, st, DefaultLimits())
	result, err := file.Commit(1)
	require.NoError(t, err)
	assert.Empty(t, result.Mutations, "nothing to write")

	_, err = file.Commit(1)
	require.Error(t, err, "a file commits once")

	_, err = Read(context.Background(), st, testChain, testAddress)
	require.ErrorIs(t, err, ErrNoAccount)

	assert.Equal(t, DefaultLimits(), Limits{}.WithDefaults())
	assert.Empty(t, AmountBytes(nil))
	assert.Empty(t, AmountBytes(big.NewInt(0)))
	assert.Equal(t, []byte{1, 0}, AmountBytes(big.NewInt(256)))
	assert.Equal(t, []byte{1, 0}, AmountBytes(big.NewInt(-256)), "the sign is stored separately")
}

// The subgraph lets balances go below zero. The sign must survive the fold.
func TestSignedAmounts(t *testing.T) {
	st := newStore(t)
	contract, token := addr(1), addr(2)
	kind := spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_BALANCE

	file := load(t, st, DefaultLimits())
	assert.Equal(t, big.NewInt(-3), file.AddAmount(kind, contract, token, big.NewInt(-3)))
	assert.Equal(t, big.NewInt(-8), file.AddAmount(kind, contract, token, big.NewInt(-5)))
	commit(t, st, file, 1)

	state := read(t, st).State
	amount, ok := state.Amount(kind, contract, token)
	require.True(t, ok)
	assert.Equal(t, big.NewInt(-8), amount)

	amounts := state.Amounts()
	require.Len(t, amounts, 1)
	assert.True(t, amounts[0].GetNegative())
	assert.Equal(t, []byte{8}, amounts[0].GetAmount())
	assert.Equal(t, big.NewInt(-8), SignedAmount(amounts[0]))

	// Back above zero.
	file = load(t, st, DefaultLimits())
	assert.Equal(t, big.NewInt(2), file.AddAmount(kind, contract, token, big.NewInt(10)))
	commit(t, st, file, 2)

	amounts = read(t, st).State.Amounts()
	require.Len(t, amounts, 1)
	assert.False(t, amounts[0].GetNegative())
	assert.Equal(t, []byte{2}, amounts[0].GetAmount())
}

// A rewrite by this version keeps frames of streams it does not know.
func TestRewriteKeepsUnknownStreams(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	head := spx.HeadKey(testChain, testAddress)

	file := load(t, st, DefaultLimits())
	require.NoError(t, file.Emit(event(0)))
	commit(t, st, file, 1)

	future, err := spx.EncodeFrame(nil, spx.Stream(77), [][]byte{[]byte("from a newer writer")})
	require.NoError(t, err)

	require.NoError(t, journal.Apply(ctx, st, journal.Mutation{
		Op: journal.OpAppend, Key: head, Data: future,
	}, 2))

	file = load(t, st, DefaultLimits())
	for i := 1; i < 1000; i++ {
		require.NoError(t, file.Emit(event(i)))
	}

	result := commit(t, st, file, 3)
	require.True(t, result.Rewritten)

	object, _, err := st.Get(ctx, head)
	require.NoError(t, err)

	found := false

	_, err = spx.ForEachRecord(object, nil, func(s spx.Stream, rec []byte) error {
		if s == spx.Stream(77) {
			found = string(rec) == "from a newer writer"
		}

		return nil
	})
	require.NoError(t, err)
	assert.True(t, found)
	requireEvents(t, read(t, st), 1000)
}

// A log of a contract that is created later in its block is handled after
// the log that creates it; its events still come first in the account.
func TestEventsAreStoredInChainOrder(t *testing.T) {
	at := func(block, logIndex uint64, prefix string) *spxpb.Event {
		return &spxpb.Event{
			Type:  spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTION,
			Block: block, Timestamp: block, LogIndex: logIndex, IdPrefix: prefix,
			TxHash: make([]byte, 32),
		}
	}

	st := newStore(t)
	file := load(t, st, DefaultLimits())

	// Emitted in the order of handling: log 8 creates the contract, the
	// contract's own log 7 runs after it; then the next block.
	for _, event := range []*spxpb.Event{
		at(10, 2, "a"), at(11, 8, "b"), at(11, 8, "c"), at(11, 7, "d"), at(11, 7, "e"), at(12, 0, "f"),
	} {
		require.NoError(t, file.Emit(event))
	}

	commit(t, st, file, 1)

	var got []string

	require.NoError(t, read(t, st).Events(context.Background(), func(event *spxpb.Event) error {
		got = append(got, event.GetIdPrefix())

		return nil
	}))

	assert.Equal(t, []string{"a", "d", "e", "b", "c", "f"}, got)
}

func TestFileBaseAndPendingState(t *testing.T) {
	st := newStore(t)

	file := load(t, st, DefaultLimits())
	file.SetAccount(&spxpb.Account{Type: spxpb.AccountType_ACCOUNT_TYPE_USER, LatestBlock: 1})
	assert.Nil(t, file.Base().Account(), "a new account had no state")
	commit(t, st, file, 1)

	file = load(t, st, DefaultLimits())
	stored := file.State().Account()

	// The same key set three times, another key once and removed again.
	file.SetAccount(&spxpb.Account{Type: spxpb.AccountType_ACCOUNT_TYPE_USER, LatestBlock: 2})
	file.SetAccount(&spxpb.Account{Type: spxpb.AccountType_ACCOUNT_TYPE_SPLIT, LatestBlock: 3})
	file.SetAmount(spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_BALANCE, addr(1), addr(2), big.NewInt(5))
	file.Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_RecipientAmount{
		RecipientAmount: &spxpb.RecipientAmount{Recipient: addr(3), Token: addr(2), Earned: []byte{1}},
	}})
	file.Delete(RecipientAmountKey(addr(3), addr(2)))

	assert.Same(t, stored, file.Base().Account(), "the base is what the store holds")
	assert.Equal(t, uint64(3), file.State().Account().GetLatestBlock())
	assert.Len(t, file.PendingState(), 5)
	assert.Nil(t, file.State().RecipientAmount(addr(3), addr(2)))

	// What is written holds the last record of each key only.
	kept := lastPerKey(file.PendingState())
	require.Len(t, kept, 3)
	assert.Equal(t, uint64(3), kept[0].GetAccount().GetLatestBlock())
	assert.NotNil(t, kept[1].GetTokenAmount())
	assert.NotNil(t, kept[2].GetDelete())

	commit(t, st, file, 2)

	state := read(t, st).State
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SPLIT, state.Type())
	assert.Empty(t, state.RecipientAmounts())
	assert.Equal(t, 2, state.Len())
}

func TestFileRelationsWithSealedChunks(t *testing.T) {
	st := newStore(t)
	limits := DefaultLimits()
	limits.RelationsPerChunk = 4

	// Ten relations: two sealed chunks of four and two in the head.
	file := load(t, st, limits)
	for i := range 10 {
		file.AddRelation(relation(uint32(i)))
	}

	commit(t, st, file, 1)
	require.Equal(t, uint32(2), read(t, st).RelationChunks())

	file = load(t, st, limits)
	file.RemoveRelation(spxpb.Role_ROLE_RECIPIENT, addr(1), 0, 9)
	file.AddRelation(relation(20))

	changed := relation(2)
	changed.Ownership = []byte{7}
	file.AddRelation(changed)

	tests := []struct {
		name     string
		contract uint32
		want     []byte
	}{
		{name: "sealed", contract: 0, want: []byte{1}},
		{name: "sealed and removed in the batch", contract: 1},
		{name: "sealed and changed in the batch", contract: 2, want: []byte{7}},
		{name: "in the head", contract: 9, want: []byte{1}},
		{name: "added in the batch", contract: 20, want: []byte{1}},
		{name: "unknown", contract: 30},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rel, err := file.Relation(t.Context(), spxpb.Role_ROLE_RECIPIENT, addr(test.contract), 0)
			require.NoError(t, err)
			assert.Equal(t, test.want, rel.GetOwnership())
		})
	}

	all, err := file.Relations(t.Context())
	require.NoError(t, err)
	assert.Len(t, all, 10)
	assert.False(t, relationSet(all)[fmt.Sprintf("1/%x/0", addr(1))])
	assert.True(t, relationSet(all)[fmt.Sprintf("1/%x/0", addr(20))])

	// A file that is not in the store has nothing sealed to read.
	fresh := New(testChain, addr(0xbb), limits)
	fresh.AddRelation(relation(1))

	all, err = fresh.Relations(t.Context())
	require.NoError(t, err)
	assert.Len(t, all, 1)
}

func TestFilePendingUpstreams(t *testing.T) {
	file := New(testChain, testAddress, DefaultLimits())
	assert.Empty(t, file.PendingUpstreams())

	for _, item := range []struct {
		upstream  []byte
		timestamp uint64
	}{{addr(1), 50}, {addr(1), 70}, {addr(1), 60}, {addr(2), 10}, {nil, 99}} {
		derived := event(1)
		derived.UpstreamAccount, derived.Timestamp = item.upstream, item.timestamp
		require.NoError(t, file.Emit(derived))
	}

	assert.Equal(t, map[string]uint64{string(addr(1)): 70, string(addr(2)): 10}, file.PendingUpstreams())
}
