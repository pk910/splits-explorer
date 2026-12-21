package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/store"
)

type sample struct {
	Shared `yaml:",inline"`
	Extra  string `yaml:"extra"`
}

func write(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "c.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))

	return path
}

func TestLoad(t *testing.T) {
	cfg := &sample{}
	require.NoError(t, Load(write(t, `
store: {type: fs, path: ./data}
writesPerSecond: 50
extra: yes
`), cfg))
	cfg.Normalize()

	assert.Equal(t, store.TypeFS, cfg.Store.Type)
	assert.InDelta(t, 50, cfg.Store.WritesPerSecond, 0)
	assert.Equal(t, "yes", cfg.Extra)

	st, err := (&Shared{Store: store.Config{Type: store.TypeFS, Path: t.TempDir()}}).OpenStore(t.Context(), nil)
	require.NoError(t, err)
	assert.NotNil(t, st)

	// A key the binary does not know is refused, not ignored. The sizes of
	// files are part of the format and cannot be configured.
	err = Load(write(t, "store: {type: fs}\nimport: {workDir: x}\n"), &sample{})
	require.ErrorContains(t, err, "import")

	err = Load(write(t, "store: {type: fs}\nformat: {eventsPerChunk: 500}\n"), &sample{})
	require.ErrorContains(t, err, "format")

	require.Error(t, Load("", cfg))
	require.Error(t, Load(filepath.Join(t.TempDir(), "missing.yaml"), cfg))
	require.Error(t, Load(write(t, "store: ["), cfg))
}
