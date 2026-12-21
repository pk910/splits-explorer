package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExampleConfigLoads(t *testing.T) {
	cfg, err := loadConfig("../../../deploy/import/config.example.yaml")
	require.NoError(t, err)
	assert.True(t, cfg.Store.PathStyle)
	assert.NotEmpty(t, cfg.Import.WorkDir)
	assert.InDelta(t, 200, cfg.Store.WritesPerSecond, 0)

	policy, err := cfg.Events.Policy()
	require.NoError(t, err)
	assert.Len(t, policy.Drop, 2)
}

// The settings of the running indexer are not this binary's.
func TestConfigRefusesIndexerSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	require.NoError(t, os.WriteFile(path, []byte("store: {type: fs, path: x}\nchains: {mainnet: {}}\n"), 0o600))

	_, err := loadConfig(path)
	require.ErrorContains(t, err, "chains")
}
