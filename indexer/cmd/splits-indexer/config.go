package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/config"
	"github.com/pk910/splits-explorer/indexer/engine"
	"github.com/pk910/splits-explorer/indexer/hints"
	"github.com/pk910/splits-explorer/indexer/prices"
	"github.com/pk910/splits-explorer/indexer/rpc"
	"github.com/pk910/splits-explorer/indexer/store"
)

// Config is the configuration file of splits-indexer.
// Secrets are not part of it: the store section and rpcEnvFile name files
// that hold them. It has no settings of the dump tooling; that has its own
// binary and configuration.
type Config struct {
	// Shared is where the store is.
	config.Shared `yaml:",inline"`

	// CacheDir and CacheMaxBytes configure the local cache of files that
	// the indexer keeps in front of the store: what a batch read or wrote
	// is not read from the bucket again.
	CacheDir      string `yaml:"cacheDir"`
	CacheMaxBytes int64  `yaml:"cacheMaxBytes"`

	// Chains are the chains to index, by their indexer name.
	Chains map[string]*ChainConfig `yaml:"chains"`
	// RPCEnvFile is a file of RPC_<CHAIN>=... lines, used for chains that
	// list no endpoint here: priority groups separated by ";", endpoints of
	// a group by ",", an optional weight as "N*" in front of a URL. Endpoint URLs carry keys, so they belong
	// there or in the environment rather than in this file.
	RPCEnvFile string `yaml:"rpcEnvFile"`

	// LogCacheDir, if set, keeps every answer to a log query in this
	// directory, per chain, and serves a repeated query from there. It is
	// for indexing a chain's history more than once (validation, a handler
	// fix); a running indexer does not need it.
	LogCacheDir string `yaml:"logCacheDir"`

	// StatsInterval is how often the statistics of the endpoints, the
	// chains and the process are logged. Not set means an hour; 0 switches
	// them off.
	StatsInterval *time.Duration `yaml:"statsInterval"`

	// Prices configures the loop that keeps the prices of the tokens of the
	// mainnet chains. It is off unless enabled.
	Prices prices.Config `yaml:"prices"`

	// Hints configures the loop that takes in visitors' reports that a
	// contract holds a token. It is off unless enabled.
	Hints hints.Config `yaml:"hints"`

	// Indexer holds the loop settings: pollInterval, maxBatchBlocks,
	// maxBatchLogs, writeConcurrency, stallTimeout, retryInterval.
	Indexer engine.Config `yaml:",inline"`
}

// ChainConfig is the configuration of one chain: its endpoints, how logs
// are fetched from them and how often the chain is asked for new blocks.
type ChainConfig struct {
	// PollInterval, if set, replaces the pollInterval of the file for this
	// chain: a chain on an own node can be asked every minute while one on
	// a plan with a daily quota is asked less often.
	PollInterval time.Duration `yaml:"pollInterval"`

	RPC     rpc.Config          `yaml:",inline"`
	Fetcher chain.FetcherConfig `yaml:",inline"`
}

// rpcEnvName returns the environment variable that holds a chain's
// endpoints: RPC_MAINNET, RPC_ARBITRUM_ONE, ...
func rpcEnvName(chainName string) string {
	return "RPC_" + strings.ToUpper(strings.ReplaceAll(chainName, "-", "_"))
}

// endpoints returns the endpoints of a chain: those in the configuration, or
// else those in the env file or the environment, in the form
// rpc.ParseEndpoints reads.
func (c *Config) endpoints(chainName string) ([]rpc.EndpointConfig, error) {
	if entry := c.Chains[chainName]; entry != nil && len(entry.RPC.Endpoints) > 0 {
		return entry.RPC.Endpoints, nil
	}

	value := os.Getenv(rpcEnvName(chainName))

	if c.RPCEnvFile != "" {
		env, err := store.ReadEnvFile(c.RPCEnvFile)
		if err != nil {
			return nil, err
		}

		if fromFile := env[rpcEnvName(chainName)]; fromFile != "" {
			value = fromFile
		}
	}

	out, err := rpc.ParseEndpoints(value)
	if err != nil {
		return nil, fmt.Errorf("chain %s: %s: %w", chainName, rpcEnvName(chainName), err)
	}

	if len(out) == 0 {
		return nil, fmt.Errorf("chain %s has no RPC endpoint (set %s)", chainName, rpcEnvName(chainName))
	}

	return out, nil
}

// secret returns a value that must not stand in the configuration file:
// from the env file, or else from the environment.
func (c *Config) secret(name string) (string, error) {
	value := os.Getenv(name)

	if c.RPCEnvFile != "" {
		env, err := store.ReadEnvFile(c.RPCEnvFile)
		if err != nil {
			return "", err
		}

		if fromFile := env[name]; fromFile != "" {
			value = fromFile
		}
	}

	return value, nil
}

func loadConfig(path string) (*Config, error) {
	cfg := &Config{}
	if err := config.Load(path, cfg); err != nil {
		return nil, err
	}

	cfg.Normalize()

	return cfg, nil
}
