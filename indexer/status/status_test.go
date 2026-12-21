package status

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/catalog"
)

func TestStatus(t *testing.T) {
	encoded, err := Encode([]Chain{
		{ID: 10, Name: "optimism", Block: 5, BlockTime: 50, CommitTime: 60},
		{ID: 1, Name: "mainnet", Block: 7, BlockTime: 70, CommitTime: 80, Frozen: true},
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"version":1,"chains":[
		{"id":1,"name":"mainnet","block":7,"blockTime":70,"commitTime":80,"frozen":true},
		{"id":10,"name":"optimism","block":5,"blockTime":50,"commitTime":60,"frozen":false}]}`, string(encoded))

	decoded, err := Decode(encoded)
	require.NoError(t, err)
	assert.Equal(t, "mainnet", decoded.Chains[0].Name)

	_, err = Decode([]byte(`{"version":2}`))
	require.Error(t, err)
}

func TestCursor(t *testing.T) {
	encoded, err := EncodeCursor(&Cursor{
		Block: 9, BlockTime: 90, Batch: 3, Time: 100, Catalog: catalog.Size{ContractChunks: 2, TokenChunks: 1},
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"block":9,"blockTime":90,"batch":3,"time":100,"frozen":false,
		"catalog":{"contractChunks":2,"tokenChunks":1}}`, string(encoded))

	decoded, err := DecodeCursor(encoded)
	require.NoError(t, err)
	assert.Equal(t, uint32(2), decoded.Catalog.ContractChunks)
}
