package chain

import (
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKnownChains(t *testing.T) {
	all := All()
	require.Len(t, all, 15)

	names := make(map[string]bool, len(all))
	frozen := make([]string, 0, 4)

	for i, info := range all {
		assert.False(t, names[info.Name], "duplicate name %s", info.Name)
		names[info.Name] = true

		if i > 0 {
			assert.Less(t, all[i-1].ID, info.ID)
		}

		if info.Frozen {
			frozen = append(frozen, info.Name)
		}

		byName, err := ByName(info.Name)
		require.NoError(t, err)
		assert.Equal(t, info, byName)

		byID, err := ByID(info.ID)
		require.NoError(t, err)
		assert.Equal(t, info, byID)
	}

	assert.Equal(t, []string{"holesky", "blast", "optimism-sepolia", "zora-sepolia"}, frozen)

	_, err := ByName("ethereum")
	require.Error(t, err)

	_, err = ByID(2)
	require.Error(t, err)
}

func TestIsTestnet(t *testing.T) {
	testnets := make([]string, 0, 6)

	for _, info := range All() {
		if info.Testnet {
			testnets = append(testnets, info.Name)
		}

		assert.Equal(t, info.Testnet, IsTestnet(info.ID), info.Name)
	}

	assert.Equal(t, []string{"holesky", "base-sepolia", "hoodi", "sepolia", "optimism-sepolia", "zora-sepolia"}, testnets)
	assert.False(t, IsTestnet(424242), "a chain that is not known")
}

func TestIsNativeAlias(t *testing.T) {
	address := func(text string) []byte {
		out, err := hex.DecodeString(text)
		require.NoError(t, err)

		return out
	}

	warehouse := address("eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee")
	legacy := address("deaddeaddeaddeaddeaddeaddeaddeaddead0000")
	polygon := address("0000000000000000000000000000000000001010")

	for _, info := range All() {
		assert.True(t, IsNativeAlias(info.ID, warehouse), info.Name)
		assert.False(t, IsNativeAlias(info.ID, make([]byte, 20)), "the zero address is the native token itself")
	}

	assert.True(t, IsNativeAlias(10, legacy))
	assert.True(t, IsNativeAlias(7777777, legacy))
	assert.False(t, IsNativeAlias(8453, legacy), "Base has no contract there")
	assert.False(t, IsNativeAlias(1, legacy))
	assert.True(t, IsNativeAlias(137, polygon))
	assert.False(t, IsNativeAlias(1, polygon))
}
