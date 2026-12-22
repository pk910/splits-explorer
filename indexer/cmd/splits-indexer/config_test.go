package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/rpc"
	"github.com/pk910/splits-explorer/indexer/store"
)

// A configuration with every setting the indexer has must load.
const fullConfig = `
store:
  type: s3
  endpoint: https://s3.example.net
  region: region
  bucket: bucket
  prefix: ""
  accessKeyFile: /run/secrets/access
  secretKeyFile: /run/secrets/secret
cacheDir: ./cache
cacheMaxBytes: 2147483648
chains:
  mainnet:
    rpc:
      - { url: "https://one.example.org/key" }
      - { url: "https://two.example.org/key", priority: 2, weight: 3 }
    requestsPerSecond: 2
    maxLogRange: 10000
  base: { pollInterval: 5m }
pollInterval: 60s
statsInterval: 30m
maxBatchBlocks: 50000
maxBatchLogs: 5000
writeConcurrency: 32
writesPerSecond: 200
`

func writeFile(t *testing.T, name, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))

	return path
}

func TestLoadConfig(t *testing.T) {
	cfg, err := loadConfig(writeFile(t, "c.yaml", fullConfig))
	require.NoError(t, err)

	assert.Equal(t, store.TypeS3, cfg.Store.Type)
	assert.InDelta(t, 200, cfg.Store.WritesPerSecond, 0, "the top-level setting reaches the store")
	assert.Equal(t, int64(2147483648), cfg.CacheMaxBytes)
	assert.Equal(t, 60*time.Second, cfg.Indexer.PollInterval)
	assert.Equal(t, uint64(50000), cfg.Indexer.MaxBatchBlocks)
	assert.Equal(t, 32, cfg.Indexer.WriteConcurrency)

	require.Contains(t, cfg.Chains, "mainnet")
	assert.Len(t, cfg.Chains["mainnet"].RPC.Endpoints, 2)
	assert.InDelta(t, 2, cfg.Chains["mainnet"].RPC.RequestsPerSecond, 0)
	assert.Equal(t, uint64(10000), cfg.Chains["mainnet"].Fetcher.MaxLogRange)

	require.NotNil(t, cfg.StatsInterval)
	assert.Equal(t, 30*time.Minute, *cfg.StatsInterval)
	assert.Equal(t, 5*time.Minute, cfg.Chains["base"].PollInterval)
	assert.Zero(t, cfg.Chains["mainnet"].PollInterval)

	names, err := selectRunChains(cfg, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"base", "mainnet"}, names)

	names, err = selectRunChains(cfg, []string{"base"})
	require.NoError(t, err)
	assert.Equal(t, []string{"base"}, names)

	_, err = selectRunChains(cfg, []string{"zora"})
	require.Error(t, err)

	_, err = loadConfig("")
	require.Error(t, err)

	_, err = loadConfig(writeFile(t, "bad.yaml", "store: ["))
	require.Error(t, err)
}

func TestEndpointsComeFromFileOrEnvironment(t *testing.T) {
	cfg, err := loadConfig(writeFile(t, "c.yaml", fullConfig))
	require.NoError(t, err)

	fromConfig, err := cfg.endpoints("mainnet")
	require.NoError(t, err)
	assert.Len(t, fromConfig, 2)

	// base lists none: the env file provides them, and they never print.
	t.Setenv("RPC_BASE", "")

	_, err = cfg.endpoints("base")
	require.ErrorContains(t, err, "RPC_BASE")

	cfg.RPCEnvFile = writeFile(t, "rpc.env",
		"RPC_BASE=https://base.example.org/secret-key; 3*https://second.example.org, https://third.example.org\n"+
			"RPC_ARBITRUM_ONE=\n")

	fromFile, err := cfg.endpoints("base")
	require.NoError(t, err)
	require.Len(t, fromFile, 3)
	assert.Equal(t, "https://base.example.org/secret-key", fromFile[0].URL.URL())
	assert.NotContains(t, fmt.Sprint(fromFile[0]), "secret-key")
	assert.Equal(t, rpc.EndpointConfig{URL: "https://base.example.org/secret-key", Priority: 1, Weight: 1}, fromFile[0])
	assert.Equal(t, rpc.EndpointConfig{URL: "https://second.example.org", Priority: 2, Weight: 3}, fromFile[1])
	assert.Equal(t, rpc.EndpointConfig{URL: "https://third.example.org", Priority: 2, Weight: 1}, fromFile[2])

	cfg.RPCEnvFile = writeFile(t, "bad.env", "RPC_BASE=x*https://base.example.org/secret-key\n")

	_, err = cfg.endpoints("base")
	require.ErrorContains(t, err, "weight")
	assert.NotContains(t, err.Error(), "secret-key")

	cfg.RPCEnvFile = writeFile(t, "rpc.env", "RPC_ARBITRUM_ONE=\n")

	_, err = cfg.endpoints("arbitrum-one")
	require.ErrorContains(t, err, "RPC_ARBITRUM_ONE")
	assert.NotContains(t, err.Error(), "secret-key")

	t.Setenv("RPC_ARBITRUM_ONE", "https://arb.example.org/k")

	fromEnv, err := cfg.endpoints("arbitrum-one")
	require.NoError(t, err)
	assert.Len(t, fromEnv, 1)
}

func TestParseUntilBlocks(t *testing.T) {
	got, err := parseUntilBlocks(map[string]uint64{"xdai": 5}, []string{"bsc=135873270", "xdai=48974112"})
	require.NoError(t, err)
	assert.Equal(t, map[string]uint64{"bsc": 135873270, "xdai": 48974112}, got)

	for _, bad := range []string{"bsc", "bsc=x", "nochain=5"} {
		_, err := parseUntilBlocks(nil, []string{bad})
		require.Error(t, err, bad)
	}
}

func TestEnvNames(t *testing.T) {
	assert.Equal(t, "RPC_BASE_SEPOLIA", rpcEnvName("base-sepolia"))
}

// splits-indexer has no settings of the dump tooling: a configuration that
// carries them is refused instead of half-understood.
func TestConfigRefusesImportSettings(t *testing.T) {
	_, err := loadConfig(writeFile(t, "c.yaml", fullConfig+"import:\n  workDir: ./work\n"))
	require.ErrorContains(t, err, "import")
}

// The indexer binary must not contain the one-time dump tooling. This fails
// if anything under indexer/dump/ becomes a dependency of this command.
func TestNoDumpToolingInIndexer(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", ".").Output()
	require.NoError(t, err)

	deps := strings.Fields(string(out))
	require.Contains(t, deps, "github.com/pk910/splits-explorer/indexer/engine", "the listing works")

	for _, dep := range deps {
		assert.NotContains(t, dep, "/indexer/dump", "splits-indexer depends on dump tooling")
	}
}

// The example configuration shipped under deploy/ must load.
func TestExampleConfigLoads(t *testing.T) {
	cfg, err := loadConfig("../../../deploy/indexer/config.example.yaml")
	require.NoError(t, err)
	assert.True(t, cfg.Store.PathStyle)
	assert.Len(t, cfg.Chains, 11)
	assert.InDelta(t, 200, cfg.Store.WritesPerSecond, 0)

	names, err := selectRunChains(cfg, nil)
	require.NoError(t, err)
	assert.Len(t, names, 11)
}
