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
format: {eventsPerChunk: 500}
events: {drop: [setSplitEvent]}
writesPerSecond: 50
extra: yes
`), cfg))
	cfg.Normalize()

	assert.Equal(t, store.TypeFS, cfg.Store.Type)
	assert.Equal(t, 500, cfg.Format.EventsPerChunk)
	assert.InDelta(t, 50, cfg.Store.WritesPerSecond, 0)
	assert.Equal(t, "yes", cfg.Extra)

	policy, err := cfg.Events.Policy()
	require.NoError(t, err)
	assert.Len(t, policy.Drop, 1)

	st, err := (&Shared{Store: store.Config{Type: store.TypeFS, Path: t.TempDir()}}).OpenStore(t.Context(), nil)
	require.NoError(t, err)
	assert.NotNil(t, st)

	// A key the binary does not know is refused, not ignored.
	err = Load(write(t, "store: {type: fs}\nimport: {workDir: x}\n"), &sample{})
	require.ErrorContains(t, err, "import")

	require.Error(t, Load("", cfg))
	require.Error(t, Load(filepath.Join(t.TempDir(), "missing.yaml"), cfg))
	require.Error(t, Load(write(t, "store: ["), cfg))
}
