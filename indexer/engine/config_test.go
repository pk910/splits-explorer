package engine

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/pk910/splits-explorer/indexer/journal"
)

func TestConfigDefaults(t *testing.T) {
	cfg := Config{}.WithDefaults()

	assert.Equal(t, 60*time.Second, cfg.PollInterval)
	assert.Equal(t, uint64(50000), cfg.MaxBatchBlocks)
	assert.Equal(t, 5000, cfg.MaxBatchLogs)
	assert.Equal(t, 32, cfg.WriteConcurrency)
	assert.Equal(t, journal.DefaultConcurrency, cfg.WriteConcurrency)
	assert.Positive(t, cfg.StallTimeout)
	assert.Positive(t, cfg.RetryInterval)
	require.NoError(t, cfg.Validate())

	// Set values are kept.
	custom := Config{PollInterval: time.Second, MaxBatchLogs: 7}.WithDefaults()
	assert.Equal(t, time.Second, custom.PollInterval)
	assert.Equal(t, 7, custom.MaxBatchLogs)
}

func TestConfigYAML(t *testing.T) {
	document := `
pollInterval: 15s
maxBatchBlocks: 2000
maxBatchLogs: 100
writeConcurrency: 8
stallTimeout: 10m
retryInterval: 3s
untilBlock:
  xdai: 48974112
  bsc: 135873270
`

	var cfg Config

	require.NoError(t, yaml.Unmarshal([]byte(document), &cfg))
	assert.Equal(t, Config{
		PollInterval:     15 * time.Second,
		MaxBatchBlocks:   2000,
		MaxBatchLogs:     100,
		WriteConcurrency: 8,
		StallTimeout:     10 * time.Minute,
		RetryInterval:    3 * time.Second,
		UntilBlock:       map[string]uint64{"xdai": 48974112, "bsc": 135873270},
	}, cfg)
}

func TestConfigValidate(t *testing.T) {
	tests := []struct {
		name   string
		change func(cfg *Config)
	}{
		{name: "poll interval", change: func(cfg *Config) { cfg.PollInterval = -time.Second }},
		{name: "batch logs", change: func(cfg *Config) { cfg.MaxBatchLogs = -1 }},
		{name: "catch-up batch logs", change: func(cfg *Config) { cfg.CatchUpBatchLogs = cfg.MaxBatchLogs - 1 }},
		{name: "write concurrency", change: func(cfg *Config) { cfg.WriteConcurrency = -4 }},
		{name: "stall timeout", change: func(cfg *Config) { cfg.StallTimeout = -time.Minute }},
		{name: "retry interval", change: func(cfg *Config) { cfg.RetryInterval = -time.Second }},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := DefaultConfig()
			test.change(&cfg)
			require.Error(t, cfg.Validate())
		})
	}

	require.Error(t, Config{}.Validate(), "an unfilled configuration is not valid")
}
