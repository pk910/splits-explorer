package registry

import (
	"context"
	"encoding/binary"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

func addr(n uint32) []byte {
	out := make([]byte, 20)
	binary.BigEndian.PutUint32(out[16:], n)

	return out
}

func apply(t *testing.T, st store.Store, reg *Registry, batch uint64) []journal.Mutation {
	t.Helper()

	mutations, err := reg.Commit(batch)
	require.NoError(t, err)

	for _, m := range mutations {
		assert.True(t, m.Public, "registries are read by browsers")
		require.NoError(t, journal.Apply(context.Background(), st, m, batch))
	}

	return mutations
}

func TestRegistryAppendSealAndReload(t *testing.T) {
	ctx := context.Background()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	const perChunk = 100

	reg, err := Load(ctx, st, 8453, perChunk)
	require.NoError(t, err)
	assert.Zero(t, reg.ContractCount())

	// 250 contracts at once: two sealed chunks, 50 in the head.
	for i := range 250 {
		require.NoError(t, reg.AddContract(&spxpb.Contract{
			Address: addr(uint32(i)), Type: spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
			CreatedBlock: uint64(i),
		}))
	}

	symbol := "USDC"
	decimals := int32(6)

	require.NoError(t, reg.AddToken(&spxpb.Token{Address: addr(1), Symbol: &symbol, Decimals: &decimals}))
	require.NoError(t, reg.AddToken(&spxpb.Token{Address: addr(2)}))

	mutations := apply(t, st, reg, 1)
	require.Len(t, mutations, 4)
	assert.Equal(t, spx.ContractsKey(8453)+"/000000", mutations[0].Key)
	assert.Equal(t, store.CacheImmutable, mutations[0].CacheControl)
	assert.Equal(t, spx.ContractsKey(8453), mutations[2].Key)
	assert.Equal(t, store.CacheHead, mutations[2].CacheControl)

	// A few more are appended to the head.
	reg, err = Load(ctx, st, 8453, perChunk)
	require.NoError(t, err)
	assert.Equal(t, 250, reg.ContractCount())
	assert.Equal(t, 2, reg.TokenCount())

	require.NoError(t, reg.AddContract(&spxpb.Contract{
		Address: addr(1000), Type: spxpb.AccountType_ACCOUNT_TYPE_SWAPPER, CreatedBlock: 9,
	}))

	// A second record for a known address replaces the first.
	require.NoError(t, reg.AddContract(&spxpb.Contract{
		Address: addr(7), Type: spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2, CreatedBlock: 7,
	}))

	mutations = apply(t, st, reg, 2)
	require.Len(t, mutations, 1)
	assert.Equal(t, journal.OpAppend, mutations[0].Op)

	// Many small batches: the head is folded and sealed along the way.
	for batch := uint64(3); batch < 103; batch++ {
		reg, err = Load(ctx, st, 8453, perChunk)
		require.NoError(t, err)
		require.NoError(t, reg.AddContract(&spxpb.Contract{
			Address: addr(uint32(2000 + batch)), Type: spxpb.AccountType_ACCOUNT_TYPE_VESTING,
		}))
		apply(t, st, reg, batch)
	}

	reg, err = Load(ctx, st, 8453, perChunk)
	require.NoError(t, err)
	assert.Equal(t, 351, reg.ContractCount())

	contract, ok := reg.Contract(addr(7))
	require.True(t, ok)
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2, contract.GetType())

	contract, ok = reg.Contract(addr(249))
	require.True(t, ok)
	assert.Equal(t, uint64(249), contract.GetCreatedBlock())

	_, ok = reg.Contract(addr(999))
	assert.False(t, ok)

	token, ok := reg.Token(addr(1))
	require.True(t, ok)
	assert.Equal(t, "USDC", token.GetSymbol())
	assert.Equal(t, int32(6), token.GetDecimals())

	token, ok = reg.Token(addr(2))
	require.True(t, ok)
	assert.Nil(t, token.Symbol, "a token without symbol keeps having none")

	count := 0

	reg.EachContract(func(*spxpb.Contract) { count++ })
	assert.Equal(t, 351, count)

	tokens := 0

	reg.EachToken(func(tok *spxpb.Token) {
		tokens++

		got, found := reg.Token(tok.GetAddress())
		assert.True(t, found)
		assert.True(t, proto.Equal(tok, got))
	})
	assert.Equal(t, 2, tokens)

	object, _, err := st.Get(ctx, spx.ContractsKey(8453))
	require.NoError(t, err)

	header, err := spx.ParseHeader(object)
	require.NoError(t, err)
	assert.Equal(t, spx.KindRegistry, header.Kind)

	// Another chain is untouched.
	other, err := Load(ctx, st, 1, perChunk)
	require.NoError(t, err)
	assert.Zero(t, other.ContractCount())

	nothing, err := other.Commit(1)
	require.NoError(t, err)
	assert.Empty(t, nothing)
}

func TestCursorAndManifest(t *testing.T) {
	ctx := context.Background()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	_, err = ReadCursor(ctx, st, 1)
	require.ErrorIs(t, err, store.ErrNotFound)

	want := &Cursor{Block: 26637819, BlockTime: 1797369563, Batch: 0, Time: time.Unix(1_797_000_000, 0).UTC(), Frozen: true}
	require.NoError(t, WriteCursor(ctx, st, 1, want))

	got, err := ReadCursor(ctx, st, 1)
	require.NoError(t, err)
	assert.Equal(t, want, got)

	raw, _, err := st.Get(ctx, spx.CursorKey(1))
	require.NoError(t, err)
	assert.JSONEq(t, `{"block":26637819,"blockTime":1797369563,"batch":0,"time":"2026-12-11T14:40:00Z","frozen":true}`,
		string(raw))

	manifest, err := ReadManifest(ctx, st)
	require.NoError(t, err)
	assert.Empty(t, manifest.Chains)

	manifest.SetChain(ManifestChain{ID: 8453, Name: "base"})
	manifest.SetChain(ManifestChain{ID: 1, Name: "mainnet"})
	manifest.SetChain(ManifestChain{ID: 8453, Name: "base", Frozen: true})
	require.NoError(t, WriteManifest(ctx, st, manifest))

	manifest, err = ReadManifest(ctx, st)
	require.NoError(t, err)
	assert.Equal(t, spx.FormatVersion, manifest.FormatVersion)
	assert.Equal(t, []ManifestChain{
		{ID: 1, Name: "mainnet"},
		{ID: 8453, Name: "base", Frozen: true},
	}, manifest.Chains)
}
