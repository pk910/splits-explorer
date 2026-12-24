package ledger

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"math/big"
	"math/rand"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

const testChain = 10

// memory is a store in memory.
type memory struct {
	objects map[string][]byte
	sealed  map[string]bool
	reads   map[string]int
}

func newMemory() *memory {
	return &memory{objects: map[string][]byte{}, sealed: map[string]bool{}, reads: map[string]int{}}
}

func (m *memory) Read(_ context.Context, key string) ([]byte, bool, error) {
	m.reads[key]++
	file, found := m.objects[key]

	return file, found, nil
}

// apply writes outputs and returns their keys in order.
func (m *memory) apply(t *testing.T, outputs []Output) []string {
	t.Helper()

	keys := make([]string, 0, len(outputs))

	for _, output := range outputs {
		require.False(t, m.sealed[output.Key], "%s was sealed and is written again", output.Key)

		keys = append(keys, strings.TrimPrefix(output.Key, files.HeadKey(testChain, addr(1))))

		if output.Remove {
			delete(m.objects, output.Key)

			continue
		}

		kind, err := files.KindOf(output.Body)
		require.NoError(t, err)
		require.Equal(t, output.Kind, kind)

		m.objects[output.Key] = output.Body
		m.sealed[output.Key] = output.Sealed
	}

	sort.Strings(keys)

	return keys
}

// symbols knows a symbol for every token.
type symbols struct{}

func (symbols) Token(_ context.Context, address []byte) (*splitspb.Token, error) {
	symbol := "T" + string(rune('A'+address[19]%26))
	decimals := int32(18)

	return &splitspb.Token{Address: address, Symbol: &symbol, Decimals: &decimals}, nil
}

func addr(n uint32) []byte {
	out := make([]byte, 20)
	binary.BigEndian.PutUint32(out[16:], n)

	return out
}

func amount(n int64) []byte { return big.NewInt(n).Bytes() }

func hash(n uint64) []byte {
	sum := sha256.Sum256(binary.BigEndian.AppendUint64(nil, n))

	return sum[:]
}

func save(t *testing.T, store *memory, account *Account) []string {
	t.Helper()

	outputs, err := account.Files(context.Background(), symbols{}, nil)
	require.NoError(t, err)

	return store.apply(t, outputs)
}

func load(t *testing.T, store *memory) *Account {
	t.Helper()

	account, err := Load(context.Background(), store, testChain, addr(1))
	require.NoError(t, err)

	return account
}

func readHead(t *testing.T, store *memory) *splitspb.Head {
	t.Helper()

	var head splitspb.Head
	require.NoError(t, files.Decode(files.KindHead, store.objects[files.HeadKey(testChain, addr(1))], &head))

	return &head
}

func line(account *Account, n uint64) *splitspb.Line {
	return &splitspb.Line{
		Kind: splitspb.EventKind_EVENT_KIND_DISTRIBUTION_RECEIVED, Block: 100 + n, Timestamp: 1_700_000_000 + n,
		TxHash: hash(n), LogIndex: uint32(n % 300), Contract: addr(uint32(7 + n%3)),
		ContractType: splitspb.AccountType_ACCOUNT_TYPE_SPLIT,
		Amounts:      []*splitspb.TokenAmount{{Token: account.Token(addr(uint32(900 + n%40))), Amount: amount(int64(n + 1))}},
	}
}

func TestEmptyAccount(t *testing.T) {
	store := newMemory()
	account := load(t, store)

	assert.False(t, account.Exists())
	assert.False(t, account.Dirty())
	assert.Nil(t, account.Info())

	assert.Empty(t, save(t, store, account))
	assert.Empty(t, store.objects)
}

func TestHeadRoundTrip(t *testing.T) {
	ctx := context.Background()
	store := newMemory()
	account := load(t, store)

	account.SetInfo(&splitspb.Account{
		Type: splitspb.AccountType_ACCOUNT_TYPE_WATERFALL, Parent: splitspb.ParentKind_PARENT_KIND_RECOUP, CreatedBlock: 5,
	})
	account.SetContract(&splitspb.Waterfall{
		Token: account.Token(addr(901)), TotalClaimed: amount(9), NonWaterfallRecipient: addr(3),
		Tranches: []*splitspb.Tranche{{Start: nil, Size: amount(100), Recipient: addr(4)}, {Start: amount(100), Recipient: addr(5)}},
	})
	account.AddRelation(&splitspb.Relation{
		Contract: addr(50), ContractType: splitspb.AccountType_ACCOUNT_TYPE_SPLIT,
		Role: splitspb.Role_ROLE_RECIPIENT, Share: amount(5), ShareTotal: amount(10), SinceBlock: 3,
	})
	require.NoError(t, account.UpdateTotal(ctx, addr(902), 8, func(total *splitspb.Total) {
		total.Earned = amount(77)
		total.WarehouseBalance, total.WarehouseBalanceNegative = Unsigned(big.NewInt(-4))
	}))

	seq, err := account.Append(ctx, line(account, 0), nil)
	require.NoError(t, err)
	assert.Zero(t, seq)

	detail := &splitspb.Detail{Body: &splitspb.Detail_Amounts{Amounts: &splitspb.Amounts{
		Amounts: []*splitspb.TokenAmount{{Token: account.Token(addr(903)), Amount: amount(1)}},
	}}}
	seq, err = account.Append(ctx, line(account, 1), detail)
	require.NoError(t, err)
	assert.Equal(t, uint64(1), seq)

	assert.Equal(t, []string{"", "/d/1"}, save(t, store, account))
	assert.False(t, account.Dirty())
	assert.True(t, account.Exists())
	assert.Empty(t, save(t, store, account), "nothing changed")

	// The head names exactly the tokens it mentions, each with its symbol.
	head := readHead(t, store)
	require.Len(t, head.GetTokens(), 3)
	assert.Equal(t, addr(901), head.GetTokens()[head.GetWaterfall().GetToken()].GetAddress())
	assert.Equal(t, addr(902), head.GetTokens()[head.GetTotals().GetRows()[0].GetToken()].GetAddress())
	assert.Equal(t, "TE", head.GetTokens()[head.GetTotals().GetRows()[0].GetToken()].GetSymbol())
	assert.Equal(t, uint32(1), head.GetTotals().GetCount())
	assert.Zero(t, head.GetTotals().GetPages())
	assert.Nil(t, head.GetMembers())
	assert.Equal(t, uint32(1), head.GetRelations().GetCount())
	assert.Equal(t, uint64(2), head.GetActivity().GetNext())
	require.Len(t, head.GetActivity().GetLines(), 2)
	assert.Equal(t, uint64(1), head.GetActivity().GetLines()[0].GetSeq(), "the newest first")
	assert.True(t, head.GetActivity().GetLines()[0].GetDetail())
	assert.False(t, head.GetActivity().GetLines()[1].GetDetail())

	// The detail has a table of its own.
	var stored splitspb.Detail
	require.NoError(t, files.Decode(files.KindDetail, store.objects[files.DetailKey(testChain, addr(1), 1)], &stored))
	require.Len(t, stored.GetTokens(), 1)
	assert.Equal(t, addr(903), stored.GetTokens()[0].GetAddress())
	assert.Zero(t, stored.GetAmounts().GetAmounts()[0].GetToken())
	assert.True(t, store.sealed[files.DetailKey(testChain, addr(1), 1)])

	// Loaded again, the account says the same.
	again := load(t, store)
	assert.True(t, again.Exists())
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_WATERFALL, again.Type())
	assert.Equal(t, addr(901), again.TokenAddress(again.Waterfall().GetToken()))
	assert.Nil(t, again.Split())

	total, err := again.Total(ctx, addr(902))
	require.NoError(t, err)
	assert.Equal(t, big.NewInt(-4), Signed(total.GetWarehouseBalance(), total.GetWarehouseBalanceNegative()))
	assert.Equal(t, uint64(8), total.GetChangedBlock())

	lines, err := again.Lines(ctx)
	require.NoError(t, err)
	require.Len(t, lines, 2)
	assert.Equal(t, addr(901), again.TokenAddress(lines[1].GetAmounts()[0].GetToken()))

	read, err := again.Detail(ctx, lines[1])
	require.NoError(t, err)
	assert.Equal(t, addr(903), again.TokenAddress(read.GetAmounts().GetAmounts()[0].GetToken()))

	// Writing it again without a change gives the same head.
	before := store.objects[files.HeadKey(testChain, addr(1))]
	again.SetInfo(&splitspb.Account{Type: splitspb.AccountType_ACCOUNT_TYPE_USER})
	again.SetInfo(&splitspb.Account{
		Type: splitspb.AccountType_ACCOUNT_TYPE_WATERFALL, Parent: splitspb.ParentKind_PARENT_KIND_RECOUP, CreatedBlock: 5,
	})
	save(t, store, again)
	assert.Equal(t, before, store.objects[files.HeadKey(testChain, addr(1))])
}

// The files of a log depend on its events alone, not on how the events were
// grouped into writes.
func TestActivityFilesDoNotDependOnGrouping(t *testing.T) {
	ctx := context.Background()

	const events = 1300

	write := func(group int) *memory {
		store := newMemory()
		account := load(t, store)

		for n := uint64(0); n < events; n++ {
			_, err := account.Append(ctx, line(account, n), nil)
			require.NoError(t, err)

			if group > 0 && int(n)%group == group-1 {
				save(t, store, account)

				account = load(t, store)
			}
		}

		save(t, store, account)

		return store
	}

	once := write(0)

	for _, group := range []int{1, 7, 64, 333} {
		assert.Equal(t, once.objects, write(group).objects, "groups of %d", group)
	}

	head := readHead(t, once)
	assert.Equal(t, uint64(events), head.GetActivity().GetNext())
	assert.GreaterOrEqual(t, len(head.GetActivity().GetLines()), HeadLinesKept)
	assert.LessOrEqual(t, len(head.GetActivity().GetLines()), HeadLinesMax)

	chunks := head.GetActivity().GetChunks()
	require.Greater(t, chunks, uint32(4))

	var index splitspb.ActivityIndex
	require.NoError(t, files.Decode(files.KindActivityIndex, once.objects[files.ActivityIndexKey(testChain, addr(1))], &index))
	require.Len(t, index.GetChunks(), int(chunks))

	next := uint64(0)

	for n := uint32(0); n < chunks; n++ {
		key := files.ActivityChunkKey(testChain, addr(1), n)

		var chunk splitspb.ActivityChunk
		require.NoError(t, files.Decode(files.KindActivityChunk, once.objects[key], &chunk))
		require.NotEmpty(t, chunk.GetLines())
		assert.LessOrEqual(t, len(chunk.GetLines()), ChunkLines)
		assert.Equal(t, n < chunks-1, once.sealed[key], "every chunk but the last is sealed")
		assert.LessOrEqual(t, len(once.objects[key]), files.LimitOf(files.KindActivityChunk).Target)

		first := chunk.GetLines()[len(chunk.GetLines())-1]
		assert.Equal(t, next, first.GetSeq(), "the newest first, the oldest last")
		assert.Equal(t, first.GetSeq(), index.GetChunks()[n].GetFirstSeq())
		assert.Equal(t, first.GetTimestamp(), index.GetChunks()[n].GetFirstTimestamp())

		// The chunk names the tokens of its own lines only.
		used := map[uint32]bool{}
		for _, line := range chunk.GetLines() {
			used[line.GetAmounts()[0].GetToken()] = true
		}

		assert.Len(t, chunk.GetTokens(), len(used))

		next += uint64(len(chunk.GetLines()))
	}

	oldest := head.GetActivity().GetLines()[len(head.GetActivity().GetLines())-1]
	assert.Equal(t, next, oldest.GetSeq(), "the head continues where the last chunk ends")

	account := load(t, once)
	lines, err := account.Lines(ctx)
	require.NoError(t, err)
	require.Len(t, lines, events)

	for n, stored := range lines {
		require.Equal(t, uint64(n), stored.GetSeq())
		require.Equal(t, addr(uint32(900+n%40)), account.TokenAddress(stored.GetAmounts()[0].GetToken()))
	}
}

// One more event writes the head, and the open chunk only when lines move.
func TestAppendWritesOnlyWhatChanges(t *testing.T) {
	ctx := context.Background()
	store := newMemory()
	account := load(t, store)

	for n := uint64(0); n < 400; n++ {
		_, err := account.Append(ctx, line(account, n), nil)
		require.NoError(t, err)
	}

	save(t, store, account)

	account = load(t, store)
	_, err := account.Append(ctx, line(account, 400), nil)
	require.NoError(t, err)
	assert.Equal(t, []string{""}, save(t, store, account))

	store.reads = map[string]int{}
	account = load(t, store)

	for n := uint64(401); len(account.HeadLines()) >= HeadLinesKept+1; n++ {
		_, err := account.Append(ctx, line(account, n), nil)
		require.NoError(t, err)
	}

	keys := save(t, store, account)
	assert.Contains(t, keys, "")
	assert.Len(t, keys, 2, "the head and the open chunk: %v", keys)
	assert.Len(t, store.reads, 2, "the head and the open chunk were read: %v", store.reads)
}

func relation(contract uint32, block uint64) *splitspb.Relation {
	return &splitspb.Relation{
		Contract: addr(contract), ContractType: splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
		Role: splitspb.Role_ROLE_RECIPIENT, Share: amount(1), ShareTotal: amount(4), SinceBlock: block,
	}
}

func TestRelationsFilesDoNotDependOnGroupingOrOrder(t *testing.T) {
	ctx := context.Background()

	const count = 1300

	// Three relations begin in every block.
	write := func(group int, shuffle bool) *memory {
		store := newMemory()
		account := load(t, store)

		for block := uint64(0); block < count/3+1; block++ {
			inBlock := []uint32{uint32(block*3 + 1000), uint32(block*3 + 1001), uint32(block*3 + 1002)}
			if shuffle {
				inBlock[0], inBlock[2] = inBlock[2], inBlock[0]
			}

			for _, contract := range inBlock {
				if contract-1000 < count {
					account.AddRelation(relation(contract, block))
				}
			}

			if group > 0 && int(block)%group == group-1 {
				save(t, store, account)

				account = load(t, store)
			}
		}

		save(t, store, account)

		return store
	}

	once := write(0, false)
	assert.Equal(t, once.objects, write(1, true).objects)
	assert.Equal(t, once.objects, write(40, true).objects)

	head := readHead(t, once)
	assert.Equal(t, uint32(count), head.GetRelations().GetCount())
	assert.Equal(t, uint32(3), head.GetRelations().GetChunks())
	require.Len(t, head.GetRelations().GetRows(), HeadRelations)
	assert.Equal(t, addr(1000+count-1), head.GetRelations().GetRows()[0].GetContract(), "the newest first")

	var chunk splitspb.RelationsChunk
	require.NoError(t, files.Decode(files.KindRelationsChunk,
		once.objects[files.RelationsChunkKey(testChain, addr(1), 1)], &chunk))
	require.Len(t, chunk.GetRows(), RelationsPerChunk)
	assert.Equal(t, addr(1000+2*RelationsPerChunk-1), chunk.GetRows()[0].GetContract())
	assert.Equal(t, addr(1000+RelationsPerChunk), chunk.GetRows()[RelationsPerChunk-1].GetContract())

	// A role in an old chunk ends: that chunk is written, and the head for
	// nothing but being the head.
	account := load(t, once)
	once.reads = map[string]int{}

	found, err := account.EndRelation(ctx, splitspb.Role_ROLE_RECIPIENT, addr(1000+600), 0)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, []string{"", "/r/1"}, save(t, once, account))
	assert.Len(t, once.reads, 2, "the newest chunk and the one that has it: %v", once.reads)

	account = load(t, once)

	found, err = account.EndRelation(ctx, splitspb.Role_ROLE_RECIPIENT, addr(1000+600), 0)
	require.NoError(t, err)
	assert.False(t, found, "it has ended")

	// A role of the head changes its share: only the head is written.
	found, err = account.UpdateRelation(ctx, splitspb.Role_ROLE_RECIPIENT, addr(1000+count-2), 0,
		func(relation *splitspb.Relation) { relation.Share = amount(3) })
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, []string{""}, save(t, once, account))

	// One more relation moves the oldest of the head into the open chunk.
	account = load(t, once)
	account.AddRelation(relation(5000, 9999))
	assert.Equal(t, []string{"", "/r/2"}, save(t, once, account))

	account = load(t, once)
	all, err := account.Relations(ctx)
	require.NoError(t, err)
	require.Len(t, all, count+1)
	assert.Equal(t, addr(1000), all[0].GetContract())
	assert.True(t, all[600].GetEnded())
	assert.Equal(t, amount(3), all[count-2].GetShare())
	assert.Equal(t, addr(5000), all[count].GetContract())
}

func TestTotalsPages(t *testing.T) {
	ctx := context.Background()
	store := newMemory()
	account := load(t, store)

	set := func(account *Account, token uint32, block uint64, earned int64) {
		require.NoError(t, account.UpdateTotal(ctx, addr(token), block, func(total *splitspb.Total) {
			total.Earned = amount(earned)
		}))
	}

	for n := uint32(0); n < HeadTotals; n++ {
		set(account, 2000-n, uint64(n), 1)
	}

	assert.Equal(t, []string{""}, save(t, store, account), "fifty totals fit the head")

	account = load(t, store)
	set(account, 3000, 100, 1)
	assert.Equal(t, []string{"", "/t/0"}, save(t, store, account))

	head := readHead(t, store)
	assert.Equal(t, uint32(51), head.GetTotals().GetCount())
	assert.Equal(t, uint32(1), head.GetTotals().GetPages())
	require.Len(t, head.GetTotals().GetRows(), HeadTotals)
	assert.Equal(t, addr(3000), head.GetTokens()[head.GetTotals().GetRows()[0].GetToken()].GetAddress(),
		"the most recently changed first")
	assert.Len(t, head.GetTokens(), HeadTotals)

	var page splitspb.TotalsPage
	require.NoError(t, files.Decode(files.KindTotalsPage, store.objects[files.TotalsPageKey(testChain, addr(1), 0)], &page))
	require.Len(t, page.GetRows(), 51)
	assert.Equal(t, addr(1951), page.GetTokens()[page.GetRows()[0].GetToken()].GetAddress(), "ordered by token address")

	// A total outside the head changes: it comes to the front of the head.
	account = load(t, store)

	old, err := account.Total(ctx, addr(2000))
	require.NoError(t, err)
	require.NotNil(t, old, "read from the page")

	set(account, 2000, 200, 5)
	assert.Equal(t, []string{"", "/t/0"}, save(t, store, account))
	assert.Equal(t, addr(2000), readHead(t, store).GetTokens()[readHead(t, store).GetTotals().GetRows()[0].GetToken()].GetAddress())

	// A change that changes nothing writes nothing.
	account = load(t, store)
	set(account, 2000, 300, 5)
	assert.False(t, account.Dirty())

	// More totals than a page holds.
	account = load(t, store)
	for n := uint32(0); n < TotalsPerPage; n++ {
		set(account, 10_000+n, 400, 2)
	}

	assert.Equal(t, []string{"", "/t/0", "/t/1"}, save(t, store, account))

	all, err := load(t, store).Totals(ctx)
	require.NoError(t, err)
	assert.Len(t, all, 51+TotalsPerPage)
}

func member(n uint32, share int64) *splitspb.Member {
	return &splitspb.Member{
		Address: addr(n), Type: splitspb.AccountType_ACCOUNT_TYPE_USER, Share: amount(share), Index: n,
	}
}

func TestMembers(t *testing.T) {
	ctx := context.Background()
	store := newMemory()
	account := load(t, store)

	current := make([]*splitspb.Member, 0, HeadMembers)
	for n := uint32(0); n < HeadMembers; n++ {
		current = append(current, member(100+n, int64(n+1)))
	}

	require.NoError(t, account.SetMembers(ctx, current))
	require.NoError(t, account.UpdateTotal(ctx, addr(900), 5, func(total *splitspb.Total) { total.Distributed = amount(30) }))
	require.NoError(t, account.AddEarned(ctx, addr(100), addr(900), splitspb.AccountType_ACCOUNT_TYPE_USER, big.NewInt(10)))
	require.NoError(t, account.AddEarned(ctx, addr(100), addr(900), splitspb.AccountType_ACCOUNT_TYPE_USER, big.NewInt(5)))
	assert.Equal(t, []string{""}, save(t, store, account), "ten members fit the head")

	head := readHead(t, store)
	assert.Equal(t, uint32(HeadMembers), head.GetMembers().GetCount())
	assert.Zero(t, head.GetMembers().GetPages())
	assert.Equal(t, addr(109), head.GetMembers().GetRows()[0].GetAddress(), "the largest share first")
	require.Len(t, head.GetMembers().GetRows()[9].GetEarned(), 1)
	assert.Equal(t, amount(15), head.GetMembers().GetRows()[9].GetEarned()[0].GetAmount())

	// An eleventh member: pages hold all of them.
	account = load(t, store)
	require.NoError(t, account.SetMembers(ctx, append(current, member(200, 50))))
	assert.Equal(t, []string{"", "/m/0"}, save(t, store, account))

	head = readHead(t, store)
	assert.Equal(t, uint32(11), head.GetMembers().GetCount())
	assert.Equal(t, uint32(1), head.GetMembers().GetPages())
	require.Len(t, head.GetMembers().GetRows(), HeadMembers)
	assert.Equal(t, addr(200), head.GetMembers().GetRows()[0].GetAddress())

	account = load(t, store)
	all, err := account.Members(ctx)
	require.NoError(t, err)
	require.Len(t, all, 11)
	assert.Equal(t, addr(100), all[10].GetAddress())
	assert.Equal(t, amount(15), all[10].GetEarned()[0].GetAmount(), "the earnings stayed with the address")

	// The member that earned and one that did not are left out: the first
	// stays as a former member, the second is gone, and the page is no
	// longer needed.
	require.NoError(t, account.SetMembers(ctx, current[2:]))
	assert.Equal(t, []string{"", "/m/0"}, save(t, store, account))
	assert.NotContains(t, store.objects, files.MembersPageKey(testChain, addr(1), 0), "removed")

	head = readHead(t, store)
	assert.Equal(t, uint32(8), head.GetMembers().GetCount())
	assert.Equal(t, amount(3+4+5+6+7+8+9+10), head.GetMembers().GetTotalShare(), "of the current members")
	assert.Equal(t, uint32(9), head.GetMembers().GetEntries())
	assert.Zero(t, head.GetMembers().GetPages())

	last := head.GetMembers().GetRows()[8]
	assert.Equal(t, addr(100), last.GetAddress())
	assert.True(t, last.GetFormer())
	assert.Empty(t, last.GetShare())

	// It comes back: one entry again, with what it earned.
	account = load(t, store)
	require.NoError(t, account.SetMembers(ctx, current))
	require.NoError(t, account.SetMemberType(ctx, addr(105), splitspb.AccountType_ACCOUNT_TYPE_SPLIT))
	save(t, store, account)

	head = readHead(t, store)
	assert.Equal(t, uint32(10), head.GetMembers().GetEntries())
	assert.Equal(t, amount(15), head.GetMembers().GetRows()[9].GetEarned()[0].GetAmount())
	assert.Equal(t, splitspb.AccountType_ACCOUNT_TYPE_SPLIT, head.GetMembers().GetRows()[4].GetType())

	// Setting the same members again changes nothing.
	current[5].Type = splitspb.AccountType_ACCOUNT_TYPE_SPLIT
	account = load(t, store)
	require.NoError(t, account.SetMembers(ctx, current))
	require.NoError(t, account.SetMemberType(ctx, addr(105), splitspb.AccountType_ACCOUNT_TYPE_SPLIT))
	assert.False(t, account.Dirty())
}

// The head shows what members earned only in the tokens of its totals. If
// that leaves an amount out, pages hold everything.
func TestMembersEarnedOutsideTheHeadTotals(t *testing.T) {
	ctx := context.Background()
	store := newMemory()
	account := load(t, store)

	require.NoError(t, account.SetMembers(ctx, []*splitspb.Member{member(100, 1), member(101, 1)}))

	for n := uint32(0); n <= HeadTotals; n++ {
		token := addr(900 + n)

		require.NoError(t, account.UpdateTotal(ctx, token, uint64(n), func(total *splitspb.Total) {
			total.Distributed = amount(2)
		}))
		require.NoError(t, account.AddEarned(ctx, addr(100), token, splitspb.AccountType_ACCOUNT_TYPE_USER, big.NewInt(1)))
	}

	assert.Equal(t, []string{"", "/m/0", "/t/0"}, save(t, store, account))

	head := readHead(t, store)
	assert.Equal(t, uint32(1), head.GetMembers().GetPages())
	assert.Len(t, head.GetMembers().GetRows()[0].GetEarned(), HeadTotals)

	var page splitspb.MembersPage
	require.NoError(t, files.Decode(files.KindMembersPage, store.objects[files.MembersPageKey(testChain, addr(1), 0)], &page))
	require.Len(t, page.GetRows(), 2)
	assert.Len(t, page.GetRows()[0].GetEarned(), HeadTotals+1)
	assert.Len(t, page.GetTokens(), HeadTotals+1)

	// Another total changes; the members did not. The head's rows follow
	// the totals it now shows, read from the page.
	account = load(t, store)
	require.NoError(t, account.UpdateTotal(ctx, addr(900), 500, func(total *splitspb.Total) {
		total.Distributed = amount(3)
	}))
	assert.Equal(t, []string{"", "/t/0"}, save(t, store, account))

	head = readHead(t, store)
	shown := map[string]bool{}

	for _, earned := range head.GetMembers().GetRows()[0].GetEarned() {
		shown[string(head.GetTokens()[earned.GetToken()].GetAddress())] = true
	}

	assert.True(t, shown[string(addr(900))])
	assert.False(t, shown[string(addr(901))], "the oldest total left the head")
}

func TestMembersPagesBySize(t *testing.T) {
	ctx := context.Background()
	store := newMemory()
	account := load(t, store)

	current := make([]*splitspb.Member, 0, 600)
	for n := uint32(0); n < 600; n++ {
		current = append(current, member(100+n, int64(rand.New(rand.NewSource(int64(n))).Intn(1000)+1)))
	}

	require.NoError(t, account.SetMembers(ctx, current))
	assert.Equal(t, []string{"", "/m/0", "/m/1", "/m/2"}, save(t, store, account))

	all, err := load(t, store).Members(ctx)
	require.NoError(t, err)
	require.Len(t, all, 600)

	for i := 1; i < len(all); i++ {
		require.GreaterOrEqual(t, compareAmounts(all[i-1].GetShare(), all[i].GetShare()), 0)
	}
}

// A head that grows beyond the size a head should have is written all the
// same: a chain that cannot write a batch stands still.
func TestFileAboveItsLimitIsWritten(t *testing.T) {
	account := load(t, newMemory())

	settings := &splitspb.Vesting{Beneficiary: addr(2)}
	for n := uint64(0); n < 4000; n++ {
		settings.Streams = append(settings.Streams, &splitspb.VestingStream{
			Id: n, Token: account.Token(addr(900)), Total: hash(n), Claimed: hash(n + 1<<32),
		})
	}

	account.SetContract(settings)

	outputs, err := account.Files(context.Background(), symbols{}, nil)
	require.NoError(t, err)
	require.Len(t, outputs, 1)
	assert.Equal(t, files.HeadKey(testChain, addr(1)), outputs[0].Key)
	assert.True(t, files.Oversized(outputs[0].Kind, len(outputs[0].Body)))
}

func TestAmounts(t *testing.T) {
	value, negative := Add(amount(5), false, big.NewInt(-7))
	assert.Equal(t, amount(2), value)
	assert.True(t, negative)

	value, negative = Add(value, negative, big.NewInt(2))
	assert.Empty(t, value)
	assert.False(t, negative, "zero is not negative")

	assert.Positive(t, compareAmounts(amount(256), amount(255)))
	assert.Zero(t, compareAmounts(nil, []byte{0}))
	assert.True(t, bytes.Equal(amount(0), nil))
}

// Members that earned in many tokens fill a page through its token table
// too: the table counts when a page is cut.
func TestMembersPagesCountTheirTokens(t *testing.T) {
	ctx := context.Background()
	store := newMemory()
	account := load(t, store)

	current := make([]*splitspb.Member, 0, 40)
	for n := uint32(0); n < 40; n++ {
		current = append(current, member(100+n, int64(n+1)))
	}

	require.NoError(t, account.SetMembers(ctx, current))

	// Every member earned in 150 tokens of its own.
	for n := uint32(0); n < 40; n++ {
		for k := uint32(0); k < 150; k++ {
			require.NoError(t, account.AddEarned(ctx, addr(100+n), addr(10_000+n*150+k),
				splitspb.AccountType_ACCOUNT_TYPE_USER, big.NewInt(int64(k+1))))
		}
	}

	save(t, store, account)

	pages := readHead(t, store).GetMembers().GetPages()
	require.Greater(t, pages, uint32(3))

	for n := uint32(0); n < pages; n++ {
		var page splitspb.MembersPage

		file := store.objects[files.MembersPageKey(testChain, addr(1), n)]
		require.NoError(t, files.Decode(files.KindMembersPage, file, &page))
		assert.LessOrEqual(t, proto.Size(&page), MembersPageBytes+8*files.KiB, "page %d", n)
	}
}

// With packs, the details of a batch are one file and each line says where
// in it its detail is; no detail file of the address is written.
func TestDetailsInPacks(t *testing.T) {
	ctx := context.Background()
	store := newMemory()
	account := load(t, store)
	account.SetInfo(&splitspb.Account{Type: splitspb.AccountType_ACCOUNT_TYPE_SPLIT})

	detail := func(n int64) *splitspb.Detail {
		return &splitspb.Detail{Body: &splitspb.Detail_Amounts{Amounts: &splitspb.Amounts{
			Amounts: []*splitspb.TokenAmount{{Token: account.Token(addr(903)), Amount: amount(n)}},
		}}}
	}

	first, second, plain := line(account, 0), line(account, 1), line(account, 2)

	for _, entry := range []struct {
		line   *splitspb.Line
		detail *splitspb.Detail
	}{{first, detail(11)}, {plain, nil}, {second, detail(22)}} {
		_, err := account.Append(ctx, entry.line, entry.detail)
		require.NoError(t, err)
	}

	sized := lineSize(first)

	packs := NewDetailPacks(testChain, 7)

	outputs, err := account.Files(ctx, symbols{}, packs)
	require.NoError(t, err)

	for _, output := range outputs {
		assert.NotEqual(t, files.KindDetail, output.Kind, output.Key)
	}

	packed := packs.Files()
	require.Len(t, packed, 1)
	assert.Equal(t, files.DetailPackKey(testChain, 7, 0), packed[0].Key)
	assert.Equal(t, files.KindDetailPack, packed[0].Kind)
	assert.True(t, packed[0].Sealed)

	store.apply(t, append(packed, outputs...))

	// The lines of the head, the newest first.
	lines := readHead(t, store).GetActivity().GetLines()
	require.Len(t, lines, 3)

	for _, stored := range lines {
		assert.False(t, stored.GetDetail(), "a line names its detail in one way")
	}

	assert.Nil(t, lines[1].GetDetailAt())
	assert.False(t, HasDetail(lines[1]))

	at := lines[2].GetDetailAt()
	require.NotNil(t, at)
	assert.Equal(t, uint64(7), at.GetBatch())
	assert.Zero(t, at.GetPack())
	assert.Equal(t, uint32(4), at.GetOffset(), "the first detail follows the header of the pack")
	assert.Equal(t, at.GetOffset()+at.GetLength(), lines[0].GetDetailAt().GetOffset())
	assert.Len(t, packed[0].Body, int(lines[0].GetDetailAt().GetOffset()+lines[0].GetDetailAt().GetLength()))

	// The slice is a detail file.
	slice, err := files.PackSlice(packed[0].Body, at.GetOffset(), at.GetLength())
	require.NoError(t, err)

	var stored splitspb.Detail
	require.NoError(t, files.Decode(files.KindDetail, slice, &stored))
	assert.Equal(t, addr(903), stored.GetTokens()[0].GetAddress())
	assert.Equal(t, amount(11), stored.GetAmounts().GetAmounts()[0].GetAmount())

	// A line weighs the same wherever its detail is.
	assert.Equal(t, sized, lineSize(first))

	// Loaded again, the account finds both details.
	again := load(t, store)

	read, err := again.Detail(ctx, lines[0])
	require.NoError(t, err)
	assert.Equal(t, amount(22), read.GetAmounts().GetAmounts()[0].GetAmount())
	assert.Equal(t, addr(903), again.TokenAddress(read.GetAmounts().GetAmounts()[0].GetToken()))

	_, err = files.PackSlice(packed[0].Body, at.GetOffset(), uint32(len(packed[0].Body)))
	require.ErrorIs(t, err, files.ErrMalformed)
}

// A pack that is full is followed by the next one of the batch.
func TestDetailPacksStartANewPackAtTheLimit(t *testing.T) {
	packs := NewDetailPacks(testChain, 3)
	limit := files.LimitOf(files.KindDetailPack).Hard
	detail := make([]byte, limit/2)

	assert.Zero(t, packs.Add(detail).GetPack())

	second := packs.Add(detail)
	assert.Equal(t, uint32(1), second.GetPack())
	assert.Equal(t, uint32(4), second.GetOffset())

	out := packs.Files()
	require.Len(t, out, 2)
	assert.Equal(t, files.DetailPackKey(testChain, 3, 1), out[1].Key)
	assert.LessOrEqual(t, len(out[0].Body), limit)
	assert.Empty(t, NewDetailPacks(testChain, 4).Files())
}

// A token listed on a visitor's report is a total without sums that says
// so, until an event of the address involves the token.
func TestHintToken(t *testing.T) {
	ctx := context.Background()
	store := newMemory()
	account := load(t, store)
	account.SetInfo(&splitspb.Account{Type: splitspb.AccountType_ACCOUNT_TYPE_SPLIT})

	require.NoError(t, account.UpdateTotal(ctx, addr(901), 10, func(total *splitspb.Total) {
		total.Distributed = amount(5)
	}))

	added, err := account.HintToken(ctx, addr(902), 20)
	require.NoError(t, err)
	assert.True(t, added)

	added, err = account.HintToken(ctx, addr(902), 30)
	require.NoError(t, err)
	assert.False(t, added, "listed already")

	added, err = account.HintToken(ctx, addr(901), 30)
	require.NoError(t, err)
	assert.False(t, added, "an event listed it")

	save(t, store, account)

	head := readHead(t, store)
	require.Len(t, head.GetTotals().GetRows(), 2)
	assert.Equal(t, uint32(2), head.GetTotals().GetCount())

	// The most recently changed first: the block the balance was read at.
	hinted := head.GetTotals().GetRows()[0]
	assert.Equal(t, addr(902), head.GetTokens()[hinted.GetToken()].GetAddress())
	assert.True(t, hinted.GetHinted())
	assert.Equal(t, uint64(20), hinted.GetChangedBlock())
	assert.Empty(t, hinted.GetDistributed())
	assert.Empty(t, hinted.GetEarned())
	assert.False(t, head.GetTotals().GetRows()[1].GetHinted())

	// An event that changes a sum makes it an ordinary total.
	again := load(t, store)
	require.NoError(t, again.UpdateTotal(ctx, addr(902), 40, func(total *splitspb.Total) {
		total.Distributed = amount(1)
	}))

	total, err := again.Total(ctx, addr(902))
	require.NoError(t, err)
	assert.False(t, total.GetHinted())
	assert.Equal(t, uint64(40), total.GetChangedBlock())

	// No more than the limit, and none replaces another.
	full := load(t, newMemory())

	for n := uint32(0); n < HintedTotalsMax; n++ {
		added, err := full.HintToken(ctx, addr(1000+n), 5)
		require.NoError(t, err)
		require.True(t, added)
	}

	added, err = full.HintToken(ctx, addr(5000), 5)
	require.NoError(t, err)
	assert.False(t, added)
}

// A hinted total that should not have been listed is taken back; nothing
// else of the address changes.
func TestDropHintedTotals(t *testing.T) {
	ctx := context.Background()
	store := newMemory()
	account := load(t, store)
	account.SetInfo(&splitspb.Account{Type: splitspb.AccountType_ACCOUNT_TYPE_SPLIT})

	// More totals than the head takes, so that there is a page, one of
	// them an event's total in the token to drop.
	for n := uint32(0); n < HeadTotals; n++ {
		require.NoError(t, account.UpdateTotal(ctx, addr(2000+n), 10, func(total *splitspb.Total) {
			total.Distributed = amount(5)
		}))
	}

	for _, token := range []uint32{901, 902} {
		added, err := account.HintToken(ctx, addr(token), 20)
		require.NoError(t, err)
		require.True(t, added)
	}

	save(t, store, account)
	require.Equal(t, uint32(1), readHead(t, store).GetTotals().GetPages())
	require.Contains(t, store.objects, files.TotalsPageKey(testChain, addr(1), 0))

	wrong := func(token []byte) bool {
		return bytes.Equal(token, addr(901)) || bytes.Equal(token, addr(902)) || bytes.Equal(token, addr(2000))
	}

	again := load(t, store)

	dropped, err := again.DropHintedTotals(ctx, wrong)
	require.NoError(t, err)
	assert.Equal(t, [][]byte{addr(901), addr(902)}, dropped, "not the total an event made")

	save(t, store, again)

	head := readHead(t, store)
	assert.Equal(t, uint32(HeadTotals), head.GetTotals().GetCount())
	assert.Zero(t, head.GetTotals().GetPages())
	assert.NotContains(t, store.objects, files.TotalsPageKey(testChain, addr(1), 0), "the page nothing fills any more")

	for _, row := range head.GetTotals().GetRows() {
		assert.False(t, row.GetHinted())
	}

	// A second pass finds nothing.
	clean := load(t, store)

	dropped, err = clean.DropHintedTotals(ctx, wrong)
	require.NoError(t, err)
	assert.Empty(t, dropped)
	assert.False(t, clean.Dirty())
}
