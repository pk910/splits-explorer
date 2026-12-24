package inspect

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
)

const hexAddress = "00000000000000000000000000000000000000aa"

func chainID(name string) (uint64, error) {
	if name != "xdai" {
		return 0, errors.New("unknown chain")
	}

	return 100, nil
}

func TestParseAddress(t *testing.T) {
	address, err := ParseAddress("0x00000000000000000000000000000000000000AA")
	require.NoError(t, err)
	assert.Len(t, address, 20)
	assert.Equal(t, byte(0xaa), address[19])

	for _, bad := range []string{"", "0x12", "zz"} {
		_, err := ParseAddress(bad)
		require.ErrorIs(t, err, ErrUsage, bad)
	}
}

func TestKey(t *testing.T) {
	head := "v1/100/a/" + hexAddress

	tests := []struct {
		args []string
		want string
	}{
		{[]string{"status"}, "v1/status"},
		{[]string{"feed"}, "v1/feed"},
		{[]string{"v1/1/x/tokens/3"}, "v1/1/x/tokens/3"},
		{[]string{"xdai", "feed"}, "v1/100/feed"},
		{[]string{"xdai", "feed", "7"}, "v1/100/feed/7"},
		{[]string{"xdai", "cursor"}, "v1/100/x/cursor"},
		{[]string{"xdai", "prices"}, "v1/100/prices"},
		{[]string{"xdai", "prices", "3"}, "v1/100/prices/3"},
		{[]string{"xdai", "price-state"}, "v1/100/x/prices"},
		{[]string{"xdai", "contracts", "all"}, "v1/100/c/all"},
		{[]string{"xdai", "contracts", "vesting", "2"}, "v1/100/c/vesting/2"},
		{[]string{"xdai", hexAddress}, head},
		{[]string{"xdai", "0x" + hexAddress}, head},
		{[]string{"xdai", hexAddress, "ei"}, head + "/ei"},
		{[]string{"xdai", hexAddress, "e", "3"}, head + "/e/3"},
		{[]string{"xdai", hexAddress, "d", "18446744073709551615"}, head + "/d/18446744073709551615"},
		{[]string{"xdai", hexAddress, "m", "0"}, head + "/m/0"},
		{[]string{"xdai", hexAddress, "r", "1"}, head + "/r/1"},
		{[]string{"xdai", hexAddress, "t", "2"}, head + "/t/2"},
	}

	for _, test := range tests {
		key, err := Key(test.args, chainID)
		require.NoError(t, err, test.args)
		assert.Equal(t, test.want, key)
	}

	for _, bad := range [][]string{
		nil,
		{"head"},
		{"xdai", "feed", "x"},
		{"xdai", "feed", "1", "2"},
		{"xdai", "cursor", "1"},
		{"xdai", "nobody"},
		{"xdai", hexAddress, "e"},
		{"xdai", hexAddress, "ei", "1"},
		{"xdai", hexAddress, "x", "1"},
		{"xdai", hexAddress, "e", "-1"},
		{"xdai", hexAddress, "e", "4294967296"},
		{"xdai", hexAddress, "e", "1", "2"},
	} {
		_, err := Key(bad, chainID)
		require.ErrorIs(t, err, ErrUsage, bad)
	}

	_, err := Key([]string{"mars", hexAddress}, chainID)
	require.ErrorContains(t, err, "unknown chain")
}

func TestFile(t *testing.T) {
	ctx := context.Background()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	address, err := ParseAddress(hexAddress)
	require.NoError(t, err)

	key := files.HeadKey(100, address)

	_, err = File(ctx, st, key)
	require.ErrorIs(t, err, store.ErrNotFound)

	symbol := "TOY"
	head := &splitspb.Head{
		Account: &splitspb.Account{Type: splitspb.AccountType_ACCOUNT_TYPE_SWAPPER, CreatedBlock: 5},
		Tokens:  []*splitspb.Token{{Address: address, Symbol: &symbol}},
		Activity: &splitspb.Activity{Next: 3, Lines: []*splitspb.Line{
			{Seq: 2, Kind: splitspb.EventKind_EVENT_KIND_SWAP_FUNDS, Block: 9},
		}},
	}

	file, err := files.Encode(files.KindHead, key, head)
	require.NoError(t, err)

	_, err = st.Put(ctx, key, file, store.PutOptions{})
	require.NoError(t, err)

	view, err := File(ctx, st, key)
	require.NoError(t, err)
	assert.Equal(t, key, view.Key)
	assert.Equal(t, "head", view.Kind)
	assert.Equal(t, len(file), view.Bytes)

	var decoded struct {
		Account struct {
			Type string `json:"type"`
		} `json:"account"`
		Tokens []struct {
			Symbol string `json:"symbol"`
		} `json:"tokens"`
		Activity struct {
			Next  string `json:"next"`
			Lines []struct {
				Kind string `json:"kind"`
			} `json:"lines"`
		} `json:"activity"`
	}

	require.NoError(t, json.Unmarshal(view.File, &decoded))
	assert.Equal(t, "ACCOUNT_TYPE_SWAPPER", decoded.Account.Type)
	assert.Equal(t, "TOY", decoded.Tokens[0].Symbol)
	assert.Equal(t, "3", decoded.Activity.Next)
	assert.Equal(t, "EVENT_KIND_SWAP_FUNDS", decoded.Activity.Lines[0].Kind)

	// The whole view is one JSON document.
	out, err := json.Marshal(view)
	require.NoError(t, err)
	assert.True(t, json.Valid(out))
}

// Every kind of file has its message.
func TestDecodeKinds(t *testing.T) {
	kinds := append(files.Kinds(), files.KindContracts, files.KindTokens, files.KindJournal, files.KindPriceState, files.KindHintState,
		files.KindListState)

	for _, kind := range kinds {
		message, err := messageOf(kind)
		require.NoError(t, err, kind)

		file, err := files.Encode(kind, "test", message)
		require.NoError(t, err)

		view, err := Decode("v1/1/test", file)
		require.NoError(t, err, kind)
		assert.Equal(t, kind.String(), view.Kind)
		assert.JSONEq(t, "{}", string(view.File))
	}

	_, err := messageOf(files.Kind(99))
	require.Error(t, err)

	_, err = Decode("v1/1/test", []byte{'S', 'X', 99, files.Version})
	require.Error(t, err)

	_, err = Decode("v1/1/test", []byte("neither"))
	require.ErrorIs(t, err, files.ErrMalformed)
}

func TestDecodeJSONObjects(t *testing.T) {
	body, err := status.Encode([]status.Chain{{ID: 100, Name: "xdai", Block: 7}})
	require.NoError(t, err)

	view, err := Decode(files.StatusKey, body)
	require.NoError(t, err)
	assert.Empty(t, view.Kind)
	assert.JSONEq(t, string(body), string(view.File))

	cursor, err := status.EncodeCursor(&status.Cursor{Block: 7, Batch: 2})
	require.NoError(t, err)

	view, err = Decode(files.CursorKey(100), cursor)
	require.NoError(t, err)
	assert.JSONEq(t, string(cursor), string(view.File))

	_, err = Decode(files.StatusKey, []byte("{"))
	require.Error(t, err)
}
