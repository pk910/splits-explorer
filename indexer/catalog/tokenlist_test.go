package catalog

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/store"
)

const listChain = 8453

var warehouseNative = bytes.Repeat([]byte{0xee}, 20)

func listToken(n uint32) *splitspb.Token {
	address := make([]byte, 20)
	binary.BigEndian.PutUint32(address[:4], n*2654435761)
	binary.BigEndian.PutUint32(address[16:], n)

	symbol := fmt.Sprintf("T%d", n)
	decimals := int32(18)

	return &splitspb.Token{Address: address, Symbol: &symbol, Decimals: &decimals}
}

// writes counts the writes of a store.
type writes struct {
	store.Store
	keys []string
}

func (w *writes) Put(ctx context.Context, key string, data []byte, opts store.PutOptions) (string, error) {
	w.keys = append(w.keys, key)

	return w.Store.Put(ctx, key, data, opts)
}

func readList(t *testing.T, st store.Store, key string) *splitspb.Tokens {
	t.Helper()

	body, _, err := st.Get(context.Background(), key)
	require.NoError(t, err)

	var out splitspb.Tokens
	require.NoError(t, files.Decode(files.KindTokenList, body, &out))

	return &out
}

func TestTokenList(t *testing.T) {
	ctx := context.Background()

	backing, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	st := &writes{Store: backing}

	// A chain that knows no token has no list.
	empty := New(listChain)
	require.NoError(t, empty.SyncTokenList(ctx, st))
	assert.Empty(t, st.keys)

	known := New(listChain)
	known.SetNative("ETH", 18)

	for n := uint32(1); n <= 3; n++ {
		known.SetToken(listToken(n))
	}

	// The warehouse's id of the native token carries the native token's
	// symbol and decimals, whatever the registry holds for it.
	known.SetToken(&splitspb.Token{Address: warehouseNative})

	// A symbol of any length is listed by its beginning.
	long := listToken(2)
	symbol := strings.Repeat("π", 5000)
	long.Symbol = &symbol
	known.SetToken(long)

	require.NoError(t, known.SyncTokenList(ctx, st))
	assert.Equal(t, []string{files.TokenListKey(listChain)}, st.keys)

	for _, token := range readList(t, st, files.TokenListKey(listChain)).GetTokens() {
		if bytes.Equal(token.GetAddress(), long.GetAddress()) {
			assert.Equal(t, strings.Repeat("π", 32)+"…", token.GetSymbol())
		}

		if bytes.Equal(token.GetAddress(), warehouseNative) {
			assert.Equal(t, "ETH", token.GetSymbol())
			assert.Equal(t, int32(18), token.GetDecimals())
		}
	}

	list := readList(t, st, files.TokenListKey(listChain))
	assert.Zero(t, list.GetPageBits())
	assert.Equal(t, uint32(5), list.GetCount())
	require.Len(t, list.GetTokens(), 5)
	assert.Equal(t, "ETH", list.GetTokens()[0].GetSymbol(), "the native token is the zero address, first in order")

	for i := 1; i < len(list.GetTokens()); i++ {
		assert.Negative(t, bytes.Compare(list.GetTokens()[i-1].GetAddress(), list.GetTokens()[i].GetAddress()))
	}

	// Nothing new, nothing written; nor by another process that finds the
	// list as it should be.
	require.NoError(t, known.SyncTokenList(ctx, st))

	again := New(listChain)
	again.SetNative("ETH", 18)

	for n := uint32(1); n <= 3; n++ {
		again.SetToken(listToken(n))
	}

	again.SetToken(long)
	again.SetToken(&splitspb.Token{Address: warehouseNative})

	require.NoError(t, again.SyncTokenList(ctx, st))
	assert.Len(t, st.keys, 1)

	// More tokens than one file takes: pages by the first bits of the
	// address, written before the file that names them.
	for n := uint32(4); n <= 9000; n++ {
		known.SetToken(listToken(n))
	}

	st.keys = nil
	require.NoError(t, known.SyncTokenList(ctx, st))

	first := readList(t, st, files.TokenListKey(listChain))
	bits := first.GetPageBits()
	require.NotZero(t, bits)
	assert.Empty(t, first.GetTokens())
	assert.Equal(t, uint32(9002), first.GetCount())
	require.Len(t, st.keys, 1<<bits+1)
	assert.Equal(t, files.TokenListKey(listChain), st.keys[len(st.keys)-1])

	listed := 0
	target := files.LimitOf(files.KindTokenList).Target

	for n := uint32(0); n < 1<<bits; n++ {
		body, _, err := st.Get(ctx, files.TokenListPageKey(listChain, n))
		require.NoError(t, err)
		assert.LessOrEqual(t, len(body), target)

		page := readList(t, st, files.TokenListPageKey(listChain, n))
		assert.Equal(t, uint32(9002), page.GetCount())
		assert.Zero(t, page.GetPageBits())

		for _, token := range page.GetTokens() {
			assert.Equal(t, n, files.AddressPage(token.GetAddress(), bits))
		}

		listed += len(page.GetTokens())
	}

	assert.Equal(t, 9002, listed)

	// One more token rewrites every file: each carries the count.
	st.keys = nil
	known.SetToken(listToken(9001))
	require.NoError(t, known.SyncTokenList(ctx, st))
	require.Len(t, st.keys, 1<<bits+1)
	assert.Equal(t, files.TokenListKey(listChain), st.keys[len(st.keys)-1])
	assert.Equal(t, uint32(9003), readList(t, st, files.TokenListPageKey(listChain, 0)).GetCount())
}

// A symbol of any length is kept by its beginning, as it comes from the
// chain and as it comes from the store.
func TestSymbolsAreKeptShort(t *testing.T) {
	known := New(listChain)

	long := listToken(7)
	symbol := strings.Repeat("9", 15000)
	long.Symbol = &symbol
	known.SetToken(long)

	kept, ok := known.Token(long.GetAddress())
	require.True(t, ok)
	assert.Equal(t, strings.Repeat("9", MaxSymbol)+"…", kept.GetSymbol())
	assert.Equal(t, int32(18), kept.GetDecimals())

	// Setting it again changes nothing: one entry to store.
	known.SetToken(long)

	written, err := known.Files()
	require.NoError(t, err)
	require.Len(t, written, 1)
	assert.Less(t, len(written[0].Body), 200)

	short := listToken(8)
	known.SetToken(short)

	same, _ := known.Token(short.GetAddress())
	assert.Same(t, short, same)
}

// A token that changed its symbol is a list to write, though the number of
// tokens is the same.
func TestTokenListFollowsARename(t *testing.T) {
	ctx := context.Background()

	backing, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	st := &writes{Store: backing}
	known := New(listChain)
	token := listToken(1)
	known.SetToken(token)

	require.NoError(t, known.SyncTokenList(ctx, st))
	require.Len(t, st.keys, 1)
	assert.True(t, known.TokenDue(token.GetAddress()), "not read by this process yet")

	renamed := "NEW"
	known.SetToken(&splitspb.Token{Address: token.GetAddress(), Symbol: &renamed, Decimals: token.Decimals})
	known.TokenRead(token.GetAddress())
	assert.False(t, known.TokenDue(token.GetAddress()))
	assert.False(t, known.TokenDue(make([]byte, 20)), "the native token is never read")

	require.NoError(t, known.SyncTokenList(ctx, st))
	require.Len(t, st.keys, 2)

	list := readList(t, st, files.TokenListKey(listChain))
	require.Len(t, list.GetTokens(), 1)
	assert.Equal(t, "NEW", list.GetTokens()[0].GetSymbol())
	assert.Equal(t, uint32(1), list.GetCount())
}
