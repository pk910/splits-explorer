package inspect

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

func TestParseAddress(t *testing.T) {
	address, err := ParseAddress("0x00000000000000000000000000000000000000AA")
	require.NoError(t, err)
	assert.Len(t, address, 20)
	assert.Equal(t, byte(0xaa), address[19])

	for _, bad := range []string{"", "0x12", "zz"} {
		_, err := ParseAddress(bad)
		require.Error(t, err, bad)
	}
}

func TestAccountView(t *testing.T) {
	ctx := context.Background()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	info, err := chain.ByName("xdai")
	require.NoError(t, err)

	address, err := ParseAddress("00000000000000000000000000000000000000aa")
	require.NoError(t, err)

	_, err = Account(ctx, st, info, address, 10, true)
	require.ErrorIs(t, err, account.ErrNoAccount)

	file := account.New(info.ID, address, account.DefaultLimits())
	file.SetAccount(&spxpb.Account{Type: spxpb.AccountType_ACCOUNT_TYPE_USER, CreatedBlock: 5})
	file.AddRelation(&spxpb.Relation{Role: spxpb.Role_ROLE_HOLDER, Contract: address})

	for i := range 3 {
		require.NoError(t, file.Emit(&spxpb.Event{Block: uint64(i + 1), RawId: "e"}))
	}

	result, err := file.Commit(1)
	require.NoError(t, err)

	for _, m := range result.Mutations {
		require.NoError(t, journal.Apply(ctx, st, m, 1))
	}

	view, err := Account(ctx, st, info, address, 2, true)
	require.NoError(t, err)
	assert.Equal(t, "v1/100/a/00000000000000000000000000000000000000aa", view.Key)
	assert.Equal(t, "head", view.Header.Kind)
	assert.Equal(t, uint64(3), view.EventCount)
	assert.Len(t, view.State, 1)
	assert.Len(t, view.Relations, 1)
	require.Len(t, view.Events, 2, "the newest two")
	assert.Contains(t, string(view.Events[0]), `"block":"3"`)
	require.Len(t, view.Frames, 3)
	assert.Equal(t, "state", view.Frames[0].Stream)

	view, err = Account(ctx, st, info, address, 0, false)
	require.NoError(t, err)
	assert.Empty(t, view.Frames)
	assert.Empty(t, view.Events)
}
