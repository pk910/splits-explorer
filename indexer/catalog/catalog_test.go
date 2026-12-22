package catalog

import (
	"context"
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

type memory map[string][]byte

func (m memory) Read(_ context.Context, key string) ([]byte, bool, error) {
	file, found := m[key]

	return file, found, nil
}

func (m memory) apply(outputs []ledger.Output) []string {
	keys := make([]string, 0, len(outputs))

	for _, output := range outputs {
		m[output.Key] = output.Body
		keys = append(keys, output.Key)
	}

	return keys
}

func addr(n uint32) []byte {
	out := make([]byte, 20)
	binary.BigEndian.PutUint32(out[16:], n)

	return out
}

func TestCatalog(t *testing.T) {
	ctx := context.Background()
	store := memory{}
	catalog := New(10)

	assert.False(t, catalog.Changed())

	outputs, err := catalog.Files()
	require.NoError(t, err)
	assert.Empty(t, outputs)

	for n := uint32(0); n < ChunkEntries+3; n++ {
		catalog.AddContract(&splitspb.Contract{
			Address: addr(n), Type: splitspb.AccountType_ACCOUNT_TYPE_SPLIT, CreatedBlock: uint64(n),
		})
	}

	symbol := "DAI"
	catalog.SetToken(&splitspb.Token{Address: addr(900), Symbol: &symbol})
	catalog.SetToken(&splitspb.Token{Address: addr(901)})

	assert.True(t, catalog.Changed())
	assert.Equal(t, Size{ContractChunks: 2, TokenChunks: 1}, catalog.Size())

	outputs, err = catalog.Files()
	require.NoError(t, err)
	assert.Equal(t, []string{files.ContractsKey(10, 0), files.ContractsKey(10, 1), files.TokensKey(10, 0)}, store.apply(outputs))
	assert.False(t, catalog.Changed())

	for _, output := range outputs {
		assert.True(t, files.IsPrivate(output.Key))
	}

	// One more contract and a token that became known: the open chunks.
	loaded, err := Load(ctx, store, 10, catalog.Size())
	require.NoError(t, err)
	assert.Len(t, loaded.Contracts(), ChunkEntries+3)

	loaded.AddContract(&splitspb.Contract{Address: addr(7), Type: splitspb.AccountType_ACCOUNT_TYPE_SPLIT, CreatedBlock: 7})
	assert.False(t, loaded.Changed(), "the same entry again")

	loaded.AddContract(&splitspb.Contract{Address: addr(50_000), Oracle: splitspb.OracleKind_ORACLE_KIND_CHAINLINK})

	decimals := int32(6)
	loaded.SetToken(&splitspb.Token{Address: addr(901), Decimals: &decimals})

	outputs, err = loaded.Files()
	require.NoError(t, err)
	assert.Equal(t, []string{files.ContractsKey(10, 1), files.TokensKey(10, 0)}, store.apply(outputs))

	again, err := Load(ctx, store, 10, loaded.Size())
	require.NoError(t, err)

	contract, ok := again.Contract(addr(50_000))
	require.True(t, ok)
	assert.Equal(t, splitspb.OracleKind_ORACLE_KIND_CHAINLINK, contract.GetOracle())

	token, ok := again.Token(addr(901))
	require.True(t, ok)
	assert.Equal(t, int32(6), token.GetDecimals(), "the later entry replaces the earlier one")

	_, ok = again.Token(addr(902))
	assert.False(t, ok)

	// The chain's own currency is the zero address; nothing is stored for
	// it.
	_, ok = again.Token(make([]byte, 20))
	assert.False(t, ok)

	again.SetNative("xDAI", 18)

	native, ok := again.Token(make([]byte, 20))
	require.True(t, ok)
	assert.Equal(t, "xDAI", native.GetSymbol())
	assert.Equal(t, int32(18), native.GetDecimals())
	assert.False(t, again.Changed())

	_, err = Load(ctx, store, 10, Size{ContractChunks: 3})
	require.ErrorContains(t, err, "is missing")
}
