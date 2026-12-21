package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/store"
)

// The configuration example of indexer-v1.md step 8 (without the trace
// setting, which decision D10 removed) must load.
const planConfig = `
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
format:
  headTargetBytes: 65536
  eventsPerChunk: 1000
  relationsPerChunk: 2000
chains:
  mainnet:
    rpc: ["https://one.example.org/key", "https://two.example.org/key"]
    requestsPerSecond: 2
    maxLogRange: 10000
  base: {}
pollInterval: 60s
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
	cfg, err := loadConfig(writeFile(t, "c.yaml", planConfig))
	require.NoError(t, err)

	assert.Equal(t, store.TypeS3, cfg.Store.Type)
	assert.InDelta(t, 200, cfg.Store.WritesPerSecond, 0, "the top-level setting reaches the store")
	assert.Equal(t, int64(2147483648), cfg.CacheMaxBytes)
	assert.Equal(t, 1000, cfg.Format.EventsPerChunk)
	assert.Equal(t, 60*time.Second, cfg.Indexer.PollInterval)
	assert.Equal(t, uint64(50000), cfg.Indexer.MaxBatchBlocks)
	assert.Equal(t, 32, cfg.Indexer.WriteConcurrency)

	require.Contains(t, cfg.Chains, "mainnet")
	assert.Len(t, cfg.Chains["mainnet"].RPC.Endpoints, 2)
	assert.InDelta(t, 2, cfg.Chains["mainnet"].RPC.RequestsPerSecond, 0)
	assert.Equal(t, uint64(10000), cfg.Chains["mainnet"].Fetcher.MaxLogRange)

	// No section "events": the planned policy.
	policy, err := cfg.Events.Policy()
	require.NoError(t, err)
	assert.Len(t, policy.Drop, 2)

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
	cfg, err := loadConfig(writeFile(t, "c.yaml", planConfig))
	require.NoError(t, err)

	fromConfig, err := cfg.endpoints("mainnet")
	require.NoError(t, err)
	assert.Len(t, fromConfig, 2)

	// base lists none: the env file provides them, and they never print.
	t.Setenv("RPC_BASE", "")

	_, err = cfg.endpoints("base")
	require.ErrorContains(t, err, "RPC_BASE")

	cfg.RPCEnvFile = writeFile(t, "rpc.env",
		"RPC_BASE=https://base.example.org/secret-key, https://second.example.org\nRPC_ARBITRUM_ONE=\n")

	fromFile, err := cfg.endpoints("base")
	require.NoError(t, err)
	require.Len(t, fromFile, 2)
	assert.Equal(t, "https://base.example.org/secret-key", fromFile[0].URL())
	assert.NotContains(t, fromFile[0].String(), "secret-key")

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
	_, err := loadConfig(writeFile(t, "c.yaml", planConfig+"import:\n  workDir: ./work\n"))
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
	assert.Len(t, cfg.Chains, 10)
	assert.InDelta(t, 200, cfg.Store.WritesPerSecond, 0)

	names, err := selectRunChains(cfg, nil)
	require.NoError(t, err)
	assert.Len(t, names, 10)
}
