package chain

import (
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEmbeddedConfigs(t *testing.T) {
	names, err := ConfigNames()
	require.NoError(t, err)
	assert.Equal(t, []string{
		"arbitrum-one", "base", "base-sepolia", "bsc", "hoodi", "mainnet", "matic", "optimism", "sepolia", "xdai", "zora",
	}, names)

	// Every chain that is followed has a configuration, and only those.
	for _, info := range All() {
		cfg, err := LoadConfig(info.Name)

		if info.Frozen {
			require.Error(t, err, info.Name)

			continue
		}

		require.NoError(t, err, info.Name)
		assert.Equal(t, info.Name, cfg.Name)
		assert.Equal(t, info.ID, cfg.ChainID())
		assert.Equal(t, FinalityFinalized, cfg.Finality.Mode)
		assert.Equal(t, uint8(18), cfg.NativeToken.Decimals)
		assert.NotEmpty(t, cfg.NativeToken.Symbol)

		assert.NotZero(t, cfg.FirstBlock())

		// Hoodi has the contracts of Splits v2 only.
		v1 := info.Name != "hoodi"

		// SplitMain is on every other chain, at the same address but on
		// BSC and Sepolia (deployments/README.md of 0xSplits/protocol).
		address, start, ok := cfg.Address(SourceSplitMain)
		require.Equal(t, v1, ok, info.Name)

		if v1 {
			assert.NotZero(t, start)
			assert.LessOrEqual(t, cfg.FirstBlock(), start)
		}

		if v1 && info.Name != "bsc" && info.Name != "sepolia" {
			assert.Equal(t, "2ed6c4b5da6378c7897ac67ba9e43102feb694ee", hex.EncodeToString(address))
		}

		// Address and Source are each other's inverse.
		for _, source := range cfg.Sources() {
			address, _, ok := cfg.Address(source)
			require.True(t, ok)

			found, ok := cfg.Source(address)
			require.True(t, ok)
			assert.Equal(t, source, found)
		}

		// The contracts a feature switches on are there exactly if it is on.
		byFeature := map[Feature][]Source{
			FeatureEthereum: {SourceChaos},
			FeatureSwapper: {
				SourceUniV3OracleFactory, SourceChainlinkOracleFactory, SourceSwapperFactory,
				SourcePassThroughWalletFactory, SourceDiversifierFactory,
			},
			FeatureSplitsV2:   {SourceSplitsWarehouse, SourcePullSplitFactory, SourcePushSplitFactory},
			FeatureSplitsV2o1: {SourcePullSplitFactoryV2o1, SourcePushSplitFactoryV2o1},
			FeatureSplitsV2o2: {SourcePullSplitFactoryV2o2, SourcePushSplitFactoryV2o2},
		}

		for feature, sources := range byFeature {
			for _, source := range sources {
				_, _, ok := cfg.Address(source)
				assert.Equal(t, cfg.Feature(feature), ok, "%s: %s", info.Name, source)
			}
		}

		for _, always := range []Source{
			SourceVestingModuleFactory, SourceWaterfallModuleFactory, SourceLiquidSplitFactory, SourceRecoup,
		} {
			_, _, ok := cfg.Address(always)
			assert.Equal(t, v1, ok, "%s: %s", info.Name, always)
		}
	}

	_, err = LoadConfig("ethereum")
	require.Error(t, err)
}

func TestConfigValues(t *testing.T) {
	mainnet, err := LoadConfig("mainnet")
	require.NoError(t, err)

	// Values of config/mainnet.json of the subgraph.
	assert.True(t, mainnet.Feature(FeatureEthereum))
	assert.True(t, mainnet.Feature(FeatureSwapper))
	assert.Len(t, mainnet.Contracts, 18)
	assert.Equal(t, uint64(14206768), mainnet.FirstBlock())
	assert.Equal(t, "ETH", mainnet.NativeToken.Symbol)

	warehouse, start, ok := mainnet.Address(SourceSplitsWarehouse)
	require.True(t, ok)
	assert.Equal(t, "8fb66f38cf86a3d5e8768f8f1754a24a6c661fb8", hex.EncodeToString(warehouse))
	assert.Equal(t, uint64(19451953), start)

	chaos, start, ok := mainnet.Address(SourceChaos)
	require.True(t, ok)
	assert.Equal(t, "8427e46826a520b1264b55f31fcb5ddfdc31e349", hex.EncodeToString(chaos))
	assert.Equal(t, uint64(14891074), start)

	// The result of Address is the caller's own.
	chaos[0] = 0

	again, _, _ := mainnet.Address(SourceChaos)
	assert.Equal(t, byte(0x84), again[0])

	_, ok = mainnet.Source(make([]byte, 20))
	assert.False(t, ok)

	_, ok = mainnet.Source([]byte{1, 2, 3})
	assert.False(t, ok)

	xdai, err := LoadConfig("xdai")
	require.NoError(t, err)
	assert.False(t, xdai.Feature(FeatureEthereum))
	assert.False(t, xdai.Feature(FeatureSwapper))
	assert.True(t, xdai.Feature(FeatureSplitsV2o2))
	assert.Len(t, xdai.Contracts, 12)
	assert.Equal(t, uint64(26014830), xdai.FirstBlock())
	assert.Equal(t, "xDai", xdai.NativeToken.Symbol)

	_, _, ok = xdai.Address(SourceSwapperFactory)
	assert.False(t, ok)

	// Values of deployments/560048.json of 0xSplits/protocol.
	hoodi, err := LoadConfig("hoodi")
	require.NoError(t, err)
	assert.Equal(t, uint64(560048), hoodi.ChainID())
	assert.Equal(t, []Feature{FeatureSplitsV2, FeatureSplitsV2o1, FeatureSplitsV2o2}, hoodi.Features)
	assert.Len(t, hoodi.Contracts, 7)
	assert.Equal(t, uint64(106772), hoodi.FirstBlock())

	matic, err := LoadConfig("matic")
	require.NoError(t, err)
	assert.Equal(t, uint64(137), matic.ChainID())
	assert.Equal(t, "MATIC", matic.NativeToken.Symbol)
}

func TestParseConfigRejects(t *testing.T) {
	const good = `name: base
chainId: 8453
nativeToken: {symbol: ETH, decimals: 18}
finality: {mode: finalized}
features: [splits-v2]
contracts:
  - {source: SplitMain, address: "0x2ed6c4b5da6378c7897ac67ba9e43102feb694ee", startBlock: 1}
`

	_, err := ParseConfig([]byte(good))
	require.NoError(t, err)

	tests := map[string][2]string{
		"no name":           {"name: base", "name: \"\""},
		"no chain id":       {"chainId: 8453", "chainId: 0"},
		"no token":          {"symbol: ETH", "symbol: \"\""},
		"finality mode":     {"mode: finalized", "mode: safe"},
		"depth missing":     {"mode: finalized", "mode: confirmations"},
		"depth unexpected":  {"mode: finalized", "mode: finalized, confirmations: 5"},
		"unknown feature":   {"[splits-v2]", "[splits-v3]"},
		"repeated feature":  {"[splits-v2]", "[splits-v2, splits-v2]"},
		"unknown source":    {"source: SplitMain", "source: SplitMain2"},
		"checksum address":  {"0x2ed6c4b5da", "0x2ED6c4b5da"},
		"short address":     {"feb694ee\"", "feb694\""},
		"no prefix":         {"\"0x2ed6", "\"002ed6"},
		"unknown field":     {"name: base", "name: base\nrpc: x"},
		"no contracts":      {"contracts:", "other:"},
		"not yaml":          {"name: base", "name: [base"},
		"repeated contract": {"startBlock: 1}", "startBlock: 1}\n  - {source: SplitMain, address: \"0x" + strings.Repeat("1", 40) + "\", startBlock: 1}"},
		"repeated address": {"startBlock: 1}", "startBlock: 1}\n  - {source: Recoup, address: " +
			"\"0x2ed6c4b5da6378c7897ac67ba9e43102feb694ee\", startBlock: 1}"},
	}

	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			require.Contains(t, good, change[0])

			_, err := ParseConfig([]byte(strings.Replace(good, change[0], change[1], 1)))
			assert.Error(t, err)
		})
	}

	depth, err := ParseConfig([]byte(strings.Replace(good, "mode: finalized", "mode: confirmations, confirmations: 64", 1)))
	require.NoError(t, err)
	assert.Equal(t, uint64(64), depth.Finality.Confirmations)
}

// TestGeneratedConfigsAreCurrent runs the generator and compares its output
// with the committed files. It needs the checkouts of the subgraph and of
// 0xSplits/protocol at the pinned commits and is skipped without them:
//
//	SPX_SUBGRAPH_DIR=<dir> SPX_PROTOCOL_DIR=<dir> go test ./chain -run TestGeneratedConfigsAreCurrent
func TestGeneratedConfigsAreCurrent(t *testing.T) {
	subgraph, protocol := os.Getenv("SPX_SUBGRAPH_DIR"), os.Getenv("SPX_PROTOCOL_DIR")
	if subgraph == "" || protocol == "" {
		t.Skip("set SPX_SUBGRAPH_DIR and SPX_PROTOCOL_DIR to check the generated configurations")
	}

	// Not under the system's temporary directory: the repository's own
	// work directory is ignored by git.
	work, err := filepath.Abs(filepath.Join("..", ".work"))
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(work, 0o755))

	out, err := os.MkdirTemp(work, "chain-gen-")
	require.NoError(t, err)

	defer func() { require.NoError(t, os.RemoveAll(out)) }()

	command := exec.Command("go", "run", "./gen", "-subgraph", subgraph, "-protocol", protocol, "-out", out)

	output, err := command.CombinedOutput()
	require.NoError(t, err, string(output))

	generated, err := os.ReadDir(out)
	require.NoError(t, err)

	committed, err := os.ReadDir("configs")
	require.NoError(t, err)
	require.Len(t, generated, len(committed))

	for _, entry := range generated {
		fresh, err := os.ReadFile(filepath.Join(out, entry.Name()))
		require.NoError(t, err)

		current, err := os.ReadFile(filepath.Join("configs", entry.Name()))
		require.NoError(t, err)

		assert.Equal(t, string(current), string(fresh), entry.Name())
	}
}
