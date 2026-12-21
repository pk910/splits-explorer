package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/inspect"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
)

func TestInspectCommand(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()

	st, err := store.NewFS(dir)
	require.NoError(t, err)

	address := bytes.Repeat([]byte{0xab}, 20)
	head := files.HeadKey(100, address)

	file, err := files.Encode(files.KindHead, head, &splitspb.Head{
		Account: &splitspb.Account{Type: splitspb.AccountType_ACCOUNT_TYPE_USER, CreatedBlock: 7},
	})
	require.NoError(t, err)

	_, err = st.Put(ctx, head, file, store.PutOptions{})
	require.NoError(t, err)

	// A folder store keeps the file of a key under that path.
	_, err = os.Stat(filepath.Join(dir, filepath.FromSlash(head)+".obj"))
	require.NoError(t, err)

	body, err := status.Encode([]status.Chain{{ID: 100, Name: "xdai", Block: 9}})
	require.NoError(t, err)

	_, err = st.Put(ctx, files.StatusKey, body, store.PutOptions{})
	require.NoError(t, err)

	config := writeFile(t, "c.yaml", fmt.Sprintf("store: {type: fs, path: %q}\n", dir))

	run := func(args ...string) (*inspect.View, error) {
		root := newRootCommand(logrus.New())

		var out bytes.Buffer

		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(append([]string{"inspect", "--config", config}, args...))

		if err := root.ExecuteContext(ctx); err != nil {
			return nil, err
		}

		view := &inspect.View{}

		return view, json.Unmarshal(out.Bytes(), view)
	}

	for _, args := range [][]string{
		{head},
		{"xdai", "0x" + head[len(head)-40:]},
		{"100", head[len(head)-40:]},
	} {
		view, err := run(args...)
		require.NoError(t, err, args)
		assert.Equal(t, head, view.Key)
		assert.Equal(t, "head", view.Kind)
		assert.Equal(t, len(file), view.Bytes)
		assert.JSONEq(t, `{"account":{"type":"ACCOUNT_TYPE_USER","createdBlock":"7"}}`, string(view.File))
	}

	view, err := run("status")
	require.NoError(t, err)
	assert.Empty(t, view.Kind)
	assert.JSONEq(t, string(body), string(view.File))

	_, err = run("feed")
	require.ErrorIs(t, err, store.ErrNotFound)

	_, err = run("xdai", "feed", "0")
	require.ErrorIs(t, err, store.ErrNotFound)

	_, err = run("mars", "feed")
	require.Error(t, err)

	_, err = run("xdai", "0x12")
	require.ErrorIs(t, err, inspect.ErrUsage)
}
