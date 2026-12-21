package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/engine"
	"github.com/pk910/splits-explorer/indexer/importer"
	"github.com/pk910/splits-explorer/indexer/rpc"
	"github.com/pk910/splits-explorer/indexer/store"
)

// Config is the configuration file of splits-indexer (indexer-v1.md step 8).
// Secrets are not part of it: the store section names files or environment
// variables that hold them.
type Config struct {
	Store store.Config `yaml:"store"`

	// CacheDir and CacheMaxBytes configure the local cache of heads that the
	// indexer keeps in front of the store.
	CacheDir      string `yaml:"cacheDir"`
	CacheMaxBytes int64  `yaml:"cacheMaxBytes"`

	// Format holds the object size thresholds (decision D8).
	Format account.Limits `yaml:"format"`
	// Events says which event types are stored and how (decision D14). Left
	// out, the planned policy applies.
	Events *importer.EventPolicyConfig `yaml:"events"`

	Import importer.Config `yaml:"import"`

	// WritesPerSecond bounds the write rate against an s3 store across all
	// chains. It is the same setting as store.writesPerSecond and wins over
	// it when both are given.
	WritesPerSecond float64 `yaml:"writesPerSecond"`

	// Chains are the chains to index, by their indexer name.
	Chains map[string]*ChainConfig `yaml:"chains"`
	// RPCEnvFile is a file of RPC_<CHAIN>=url[,url] lines, used for chains
	// that list no endpoint here. Endpoint URLs carry keys, so they belong
	// there or in the environment rather than in this file.
	RPCEnvFile string `yaml:"rpcEnvFile"`

	// Indexer holds the loop settings: pollInterval, maxBatchBlocks,
	// maxBatchLogs, writeConcurrency, stallTimeout, retryInterval.
	Indexer engine.Config `yaml:",inline"`
}

// ChainConfig is the configuration of one chain: its endpoints and how logs
// are fetched from them.
type ChainConfig struct {
	RPC     rpc.Config          `yaml:",inline"`
	Fetcher chain.FetcherConfig `yaml:",inline"`
}

// rpcEnvName returns the environment variable that holds a chain's
// endpoints: RPC_MAINNET, RPC_ARBITRUM_ONE, ...
func rpcEnvName(chainName string) string {
	return "RPC_" + strings.ToUpper(strings.ReplaceAll(chainName, "-", "_"))
}

// endpoints returns the endpoints of a chain: those in the configuration, or
// else those in the env file or the environment.
func (c *Config) endpoints(chainName string) ([]rpc.Endpoint, error) {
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

	out := make([]rpc.Endpoint, 0, 2)

	for _, part := range strings.Split(value, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, rpc.Endpoint(part))
		}
	}

	if len(out) == 0 {
		return nil, fmt.Errorf("chain %s has no RPC endpoint (set %s)", chainName, rpcEnvName(chainName))
	}

	return out, nil
}

func loadConfig(path string) (*Config, error) {
	if path == "" {
		return nil, errors.New("no configuration file given (--config)")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read configuration: %w", err)
	}

	cfg := &Config{}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse configuration %s: %w", path, err)
	}

	if cfg.WritesPerSecond != 0 {
		cfg.Store.WritesPerSecond = cfg.WritesPerSecond
	}

	return cfg, nil
}

func (c *Config) openStore(ctx context.Context, log logrus.FieldLogger) (store.Store, error) {
	return store.Open(ctx, log, &c.Store)
}
