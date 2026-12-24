package verify

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/pk910/splits-explorer/indexer/catalog"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
)

// comparedChain is xdai: a chain the chain table knows.
const comparedChain = 100

type symbols map[string]string

func (s symbols) Token(_ context.Context, address []byte) (*splitspb.Token, error) {
	symbol, ok := s[string(address)]
	if !ok {
		return nil, nil //nolint:nilnil // nothing is known about the token
	}

	return &splitspb.Token{Address: address, Symbol: &symbol}, nil
}

// builtStore writes a small chain: a split with members, a user with
// totals, relations and a log, a feed, a catalog and the cursor. change
// alters the content before it is written.
type builtStore struct {
	t  *testing.T
	st store.Store
	// tokenOrder is the order in which the user's account meets its tokens.
	tokenOrder [][]byte
	lines      int
	relations  int
	members    []*splitspb.Member
	block      uint64
	symbol     string
	skipUser   bool
}

var (
	comparedSplit = testAddress("compared split")
	comparedUser  = testAddress("compared user")
	tokenA        = testAddress("token a")
	tokenB        = testAddress("token b")
)

func defaultStore(t *testing.T) *builtStore {
	t.Helper()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	return &builtStore{
		t: t, st: st, tokenOrder: [][]byte{tokenA, tokenB}, lines: 300, relations: 30, block: 900, symbol: "AAA",
		members: []*splitspb.Member{
			{Address: comparedUser, Type: splitspb.AccountType_ACCOUNT_TYPE_USER, Share: []byte{60}},
			{Address: testAddress("other member"), Share: []byte{40}, Index: 1},
		},
	}
}

func (b *builtStore) put(outputs []ledger.Output) {
	b.t.Helper()

	for _, output := range outputs {
		_, err := b.st.Put(context.Background(), output.Key, output.Body, store.PutOptions{})
		require.NoError(b.t, err)
	}
}

func (b *builtStore) write() store.Store {
	b.t.Helper()

	ctx := context.Background()
	tokens := symbols{string(tokenA): b.symbol}

	split := ledger.New(comparedChain, comparedSplit, Reader(b.st))
	split.SetInfo(&splitspb.Account{Type: splitspb.AccountType_ACCOUNT_TYPE_SPLIT, CreatedBlock: 5})
	split.SetContract(&splitspb.Split{DistributorFee: []byte{1}, TotalAllocation: []byte{100}})
	require.NoError(b.t, split.SetMembers(ctx, b.members))

	feed, err := ledger.LoadFeed(ctx, Reader(b.st), comparedChain)
	require.NoError(b.t, err)

	for n := range 120 {
		line := &splitspb.Line{
			Kind: splitspb.EventKind_EVENT_KIND_DISTRIBUTION, Block: uint64(10 + n), LogIndex: 1,
			Amounts: []*splitspb.TokenAmount{{Token: split.Token(tokenA), Amount: []byte{byte(n + 1)}}},
		}

		detail := &splitspb.Detail{Body: &splitspb.Detail_Distribution{Distribution: &splitspb.Distribution{
			Payments: []*splitspb.Distribution_Payment{{Recipient: comparedUser, Amount: []byte{byte(n + 1)}}},
		}}}

		_, err := split.Append(ctx, line, detail)
		require.NoError(b.t, err)
		require.NoError(b.t, feed.Append(ctx, split, line))
	}

	outputs, err := split.Files(ctx, tokens, nil)
	require.NoError(b.t, err)
	b.put(outputs)

	outputs, err = feed.Files(ctx, tokens)
	require.NoError(b.t, err)
	b.put(outputs)

	if !b.skipUser {
		user := ledger.New(comparedChain, comparedUser, Reader(b.st))

		for _, token := range b.tokenOrder {
			user.Token(token)
		}

		require.NoError(b.t, user.UpdateTotal(ctx, tokenA, 7, func(total *splitspb.Total) { total.Earned = []byte{9} }))
		require.NoError(b.t, user.UpdateTotal(ctx, tokenB, 8, func(total *splitspb.Total) {
			total.WarehouseBalance, total.WarehouseBalanceNegative = []byte{3}, true
		}))

		for n := range b.relations {
			user.AddRelation(&splitspb.Relation{
				Contract: testAddress("contract " + number(uint64(n))), Role: splitspb.Role_ROLE_RECIPIENT,
				SinceBlock: uint64(n), Share: []byte{1}, ShareTotal: []byte{2},
			})
		}

		for n := range b.lines {
			token := tokenA
			if n%2 == 1 {
				token = tokenB
			}

			_, err := user.Append(ctx, &splitspb.Line{
				Kind: splitspb.EventKind_EVENT_KIND_DISTRIBUTION_RECEIVED, Block: uint64(10 + n),
				Contract: comparedSplit,
				Amounts:  []*splitspb.TokenAmount{{Token: user.Token(token), Amount: []byte{byte(n%200 + 1)}}},
			}, nil)
			require.NoError(b.t, err)
		}

		outputs, err = user.Files(ctx, tokens, nil)
		require.NoError(b.t, err)
		b.put(outputs)
	}

	known := catalog.New(comparedChain)
	known.AddContract(&splitspb.Contract{
		Address: comparedSplit, Type: splitspb.AccountType_ACCOUNT_TYPE_SPLIT, CreatedBlock: 5,
	})
	known.SetToken(&splitspb.Token{Address: tokenA, Symbol: &b.symbol})

	outputs, err = known.Files()
	require.NoError(b.t, err)
	b.put(outputs)

	cursor, err := status.EncodeCursor(&status.Cursor{Block: b.block, Catalog: known.Size()})
	require.NoError(b.t, err)

	_, err = b.st.Put(ctx, files.CursorKey(comparedChain), cursor, store.PutOptions{})
	require.NoError(b.t, err)

	state, err := status.Encode([]status.Chain{{ID: comparedChain, Name: "xdai", Block: b.block}})
	require.NoError(b.t, err)

	_, err = b.st.Put(ctx, files.StatusKey, state, store.PutOptions{})
	require.NoError(b.t, err)

	return b.st
}

func compare(t *testing.T, a, b store.Store, chains ...string) *StoresResult {
	t.Helper()

	log := logrus.New()
	log.SetOutput(io.Discard)

	result, err := NewComparer(log, &StoresConfig{Chains: chains, Workers: 3, Samples: 2}, a, b).
		Compare(context.Background())
	require.NoError(t, err)

	return result
}

func partOf(t *testing.T, result *StoresResult, name string) *Part {
	t.Helper()

	require.Len(t, result.Chains, 1)

	for _, part := range result.Chains[0].Parts {
		if part.Name == name {
			return part
		}
	}

	require.Fail(t, "no part "+name)

	return nil
}

func TestStoresWithTheSameContentAreEqual(t *testing.T) {
	a := defaultStore(t).write()

	// The same content with the tokens met in another order.
	other := defaultStore(t)
	other.tokenOrder = [][]byte{tokenB, tokenA}
	b := other.write()

	result := compare(t, a, b)
	require.True(t, result.OK())

	chain := result.Chains[0]
	assert.Equal(t, "xdai", chain.Chain)
	assert.Equal(t, int64(2), chain.AddressesA)
	assert.True(t, chain.CursorOK())

	want := map[string]int64{
		PartAccount: 1, PartSettings: 1, PartTotals: 2, PartMembers: 2, PartRelations: 30,
		PartLines: 420, PartDetails: 120, PartFeed: 120, PartContracts: 1, PartTokens: 1,
	}

	require.Len(t, chain.Parts, len(want))

	for _, part := range chain.Parts {
		assert.Equal(t, want[part.Name], part.Equal, part.Name)
		assert.Zero(t, part.Different(), part.Name)
	}

	var out bytes.Buffer
	require.NoError(t, result.WriteText(&out))
	assert.Contains(t, out.String(), "== xdai (chain 100): PASS ==")
	assert.Contains(t, out.String(), "lines               420")
}

func TestStoresDifferences(t *testing.T) {
	reference := defaultStore(t).write()

	tests := []struct {
		name   string
		change func(b *builtStore)
		part   string
		want   Part
		sample string
	}{
		{
			name: "a line less", change: func(b *builtStore) { b.lines = 299 }, part: PartLines,
			want: Part{Equal: 419, OnlyB: 1}, sample: "only in b: " + HexAddr(comparedUser) + " line 299",
		},
		{
			name: "a relation more", change: func(b *builtStore) { b.relations = 31 }, part: PartRelations,
			want: Part{Equal: 30, OnlyA: 1}, sample: "only in a: " + HexAddr(comparedUser) + " relation 30",
		},
		{
			name: "another share", change: func(b *builtStore) { b.members[1].Share = []byte{41} },
			part: PartMembers, want: Part{Equal: 1, Changed: 1}, sample: "share=0x29",
		},
		{
			name: "an address less", change: func(b *builtStore) { b.skipUser = true }, part: PartTotals,
			want: Part{OnlyB: 2}, sample: "token " + HexAddr(tokenA),
		},
		{
			name: "another symbol", change: func(b *builtStore) { b.symbol = "BBB" }, part: PartTokens,
			want: Part{Changed: 1}, sample: `symbol="BBB"`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			changed := defaultStore(t)
			test.change(changed)

			result := compare(t, changed.write(), reference, "xdai")
			require.False(t, result.OK())

			part := partOf(t, result, test.part)
			assert.Equal(t, test.want.Equal, part.Equal)
			assert.Equal(t, test.want.Changed, part.Changed)
			assert.Equal(t, test.want.OnlyA, part.OnlyA)
			assert.Equal(t, test.want.OnlyB, part.OnlyB)
			require.NotEmpty(t, part.Samples)
			assert.LessOrEqual(t, len(part.Samples), 2)
			assert.Contains(t, part.Samples[0], test.sample)

			var out bytes.Buffer
			require.NoError(t, result.WriteText(&out))
			assert.Contains(t, out.String(), "== xdai (chain 100): FAIL ==")
		})
	}
}

func TestStoresAtDifferentBlocksDiffer(t *testing.T) {
	ahead := defaultStore(t)
	ahead.block = 901

	result := compare(t, ahead.write(), defaultStore(t).write())
	require.False(t, result.OK())
	assert.False(t, result.Chains[0].CursorOK())
	assert.Zero(t, partOf(t, result, PartLines).Different())
}

func TestStoresNeedACommonChain(t *testing.T) {
	a := defaultStore(t).write()

	empty, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	log := logrus.New()
	log.SetOutput(io.Discard)

	_, err = NewComparer(log, &StoresConfig{}, a, empty).Compare(context.Background())
	require.ErrorContains(t, err, "store b")

	_, err = NewComparer(log, &StoresConfig{Chains: []string{"xdai"}}, a, empty).Compare(context.Background())
	require.ErrorIs(t, err, ErrNoCursor)
}

// Every field that holds the position of a token is rendered as the token's
// address. A new field of the schema has to be put on one of the two lists.
func TestTextKnowsEveryTokenField(t *testing.T) {
	other := map[protoreflect.FullName]bool{
		"splits.v1.Line.log_index": true, "splits.v1.Line.count": true, "splits.v1.Line.index": true,
		"splits.v1.Totals.count": true, "splits.v1.Totals.pages": true,
		"splits.v1.Members.count": true, "splits.v1.Members.pages": true, "splits.v1.Members.entries": true,
		"splits.v1.Member.index": true, "splits.v1.Relations.count": true, "splits.v1.Relations.chunks": true,
		"splits.v1.Relation.index": true, "splits.v1.Activity.chunks": true, "splits.v1.OraclePair.fee": true,
		"splits.v1.SplitChange.Entry.index": true, "splits.v1.Feed.chunks": true,
		"splits.v1.ContractList.count": true, "splits.v1.ContractList.page_size": true,
		"splits.v1.ContractList.pages": true,
		"splits.v1.Tokens.count":       true, "splits.v1.Tokens.page_bits": true,
		"splits.v1.Price.age": true, "splits.v1.Prices.page_bits": true, "splits.v1.PriceState.Token.misses": true,
		"splits.v1.DetailRef.pack": true, "splits.v1.DetailRef.offset": true, "splits.v1.DetailRef.length": true,
	}

	var visit func(messages protoreflect.MessageDescriptors)

	visit = func(messages protoreflect.MessageDescriptors) {
		for i := range messages.Len() {
			message := messages.Get(i)
			visit(message.Messages())

			for n := range message.Fields().Len() {
				field := message.Fields().Get(n)
				if field.Kind() != protoreflect.Uint32Kind {
					continue
				}

				assert.NotEqual(t, tokenFields[field.Name()], other[field.FullName()],
					"%s is either a token position or not", field.FullName())
			}
		}
	}

	visit(splitspb.File_splits_v1_files_proto.Messages())
	visit(splitspb.File_splits_v1_state_proto.Messages())
}

func TestText(t *testing.T) {
	table := [][]byte{{0xaa}, {0xbb}}
	token := func(position uint32) []byte { return table[position] }

	line := &splitspb.Line{
		Seq: 3, Kind: splitspb.EventKind_EVENT_KIND_SWAP_FUNDS, Party: []byte{1, 2},
		Amounts: []*splitspb.TokenAmount{{Token: 0, Amount: []byte{5}}, {Token: 1, Negative: true}},
	}

	assert.Equal(t, "{seq=3 kind=EVENT_KIND_SWAP_FUNDS party=0x0102 "+
		"amounts=[{token=0xaa amount=0x05} {token=0xbb negative=true}]}", Text(line, token))
	assert.Empty(t, Text(nil, token))

	symbol := "X"
	assert.Equal(t, `{address=0x01 symbol="X"}`, Text(&splitspb.Token{Address: []byte{1}, Symbol: &symbol}, nil))
}
