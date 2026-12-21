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
	assert.Equal(t, 64, cfg.Import.Workers)
	assert.InDelta(t, 200, cfg.Store.WritesPerSecond, 0)
}

// A key the file format does not have is refused, not ignored.
func TestConfigRefusesUnknownKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	require.NoError(t, os.WriteFile(path, []byte("store: {type: fs, path: x}\nchains: {mainnet: {}}\n"), 0o600))

	_, err := loadConfig(path)
	require.ErrorContains(t, err, "chains")

	_, err = loadConfig("")
	require.ErrorContains(t, err, "--config")
}

func TestWritesPerSecondHasTwoSpellings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	require.NoError(t, os.WriteFile(path,
		[]byte("store: {type: fs, path: x, writesPerSecond: 5}\nwritesPerSecond: 9\n"), 0o600))

	cfg, err := loadConfig(path)
	require.NoError(t, err)
	assert.InDelta(t, 9, cfg.Store.WritesPerSecond, 0)
}
