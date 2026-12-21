package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/dump/dumptest"
	"github.com/pk910/splits-explorer/indexer/dump/importer"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/store"
)

func TestGoldenExport(t *testing.T) {
	ctx := context.Background()

	log := logrus.New()
	log.SetOutput(io.Discard)

	text, err := dumptest.Build()
	require.NoError(t, err)

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	_, err = importer.New(log, &importer.Config{WorkDir: t.TempDir()}, st).Run(ctx, bytes.NewReader(text))
	require.NoError(t, err)

	info, err := chain.ByName("xdai")
	require.NoError(t, err)

	out := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(out, "v1", "stale"), 0o755))

	export := &golden{log: log, st: st, out: out, info: info}
	require.NoError(t, export.run(ctx))

	_, err = os.Stat(filepath.Join(out, "v1", "stale"))
	require.ErrorIs(t, err, os.ErrNotExist, "what was there before is removed")

	// The directory is a folder store of the exported files.
	exported, err := store.NewFS(out)
	require.NoError(t, err)

	types := make(map[splitspb.AccountType]bool, 8)
	oracles := make(map[splitspb.OracleKind]bool, 2)

	for _, file := range export.listed {
		data, _, err := exported.Get(ctx, file.key)
		require.NoError(t, err, file.key)

		original, _, err := st.Get(ctx, file.key)
		require.NoError(t, err)
		assert.Equal(t, original, data, file.key)

		if file.key == files.StatusKey {
			continue
		}

		rendered, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(file.key)+".json"))
		require.NoError(t, err, file.key)
		assert.True(t, json.Valid(rendered), file.key)

		if strings.Contains(file.what, "head of") {
			var head splitspb.Head
			require.NoError(t, files.Decode(files.KindHead, data, &head))

			types[head.GetAccount().GetType()] = true

			if head.GetOracle() != nil {
				oracles[head.GetOracle().GetKind()] = true
			}
		}
	}

	for _, kind := range []splitspb.AccountType{
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT, splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
		splitspb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT, splitspb.AccountType_ACCOUNT_TYPE_WATERFALL,
		splitspb.AccountType_ACCOUNT_TYPE_VESTING, splitspb.AccountType_ACCOUNT_TYPE_SWAPPER,
		splitspb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET, splitspb.AccountType_ACCOUNT_TYPE_USER,
		splitspb.AccountType_ACCOUNT_TYPE_ORACLE,
	} {
		assert.True(t, types[kind], kind.String())
	}

	assert.True(t, oracles[splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP])

	readme, err := os.ReadFile(filepath.Join(out, "README.md"))
	require.NoError(t, err)

	for _, file := range export.listed {
		assert.Contains(t, string(readme), "`"+file.key+"`")
	}

	assert.Contains(t, string(readme), "chain xdai (100) at block 200")
	assert.Contains(t, string(readme), "- a contract of type split_v2o1")
	assert.Contains(t, string(readme), "- an oracle of kind chainlink")
	assert.Contains(t, string(readme), "- an oracle of kind unknown", "no swapper names one")
	assert.Contains(t, string(readme), "- an address with totals pages (t/)")

	// The same store gives the same files.
	again := t.TempDir()
	second := &golden{log: log, st: st, out: again, info: info}
	require.NoError(t, second.run(ctx))

	for _, file := range export.listed {
		if file.key == files.StatusKey {
			continue
		}

		name := filepath.FromSlash(file.key) + ".json"

		first, err := os.ReadFile(filepath.Join(out, name))
		require.NoError(t, err)

		repeated, err := os.ReadFile(filepath.Join(again, name))
		require.NoError(t, err)
		assert.Equal(t, first, repeated, name)
	}
}

func TestChosenNumbers(t *testing.T) {
	assert.Empty(t, chosenNumbers(0))
	assert.Equal(t, []uint32{0, 1}, chosenNumbers(2))
	assert.Equal(t, []uint32{0, 1, 2}, chosenNumbers(3))
	assert.Equal(t, []uint32{0, 1, 2, 156}, chosenNumbers(157))
}
