package account

import (
	"context"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// The worked example in docs/format.md is a real head. This test decodes it
// straight from the document, so the document cannot drift from the code,
// and checks that the writer still produces exactly those bytes.
func TestFormatDocumentExample(t *testing.T) {
	doc, err := os.ReadFile("../../docs/format.md")
	require.NoError(t, err)

	_, rest, ok := strings.Cut(string(doc), "<!-- example:begin -->")
	require.True(t, ok)

	block, _, ok := strings.Cut(rest, "<!-- example:end -->")
	require.True(t, ok)

	var digits strings.Builder

	for _, line := range strings.Split(block, "\n") {
		if strings.HasPrefix(line, "```") {
			continue
		}

		digits.WriteString(strings.Join(strings.Fields(line), ""))
	}

	object, err := hex.DecodeString(digits.String())
	require.NoError(t, err)
	require.Len(t, object, 190)

	address := addr(0xaa)
	split := addr(0xbb)

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	_, err = st.Put(context.Background(), spx.HeadKey(100, address), object, store.PutOptions{})
	require.NoError(t, err)

	snap, err := Read(context.Background(), st, 100, address)
	require.NoError(t, err)

	assert.Equal(t, spx.KindHead, snap.Header.Kind)
	assert.Equal(t, uint8(1), snap.Header.Version)
	assert.Zero(t, snap.Header.LastBatch)
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_USER, snap.State.Type())
	assert.Equal(t, uint64(1700000100), snap.State.Account().GetLatestActivity())

	require.Len(t, snap.Relations, 1)
	assert.Equal(t, spxpb.Role_ROLE_RECIPIENT, snap.Relations[0].GetRole())
	assert.Equal(t, split, snap.Relations[0].GetContract())
	assert.Equal(t, []byte{0x0f, 0x42, 0x40}, snap.Relations[0].GetOwnership())

	events, err := snap.LatestEvents(context.Background(), 10)
	require.NoError(t, err)
	require.Len(t, events, 1)

	const id = "add-sse-0x1111111111111111111111111111111111111111111111111111111111111111-5-" +
		"0x00000000000000000000000000000000000000aa-0"

	assert.Equal(t, id, events[0].ID())
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECIPIENT_ADDED, events[0].GetType())

	data, ok := events[0].DataString()
	require.True(t, ok)
	assert.Equal(t, `{"ownership":"1000000","totalAllocation":"1000000","idx":"0"}`, data)

	// Written again from scratch, the head has the same bytes.
	file := New(100, address, DefaultLimits())
	file.SetAccount(&spxpb.Account{
		Type: spxpb.AccountType_ACCOUNT_TYPE_USER, CreatedBlock: 100, LatestBlock: 100,
		LatestActivity: 1700000100,
	})
	file.AddRelation(&spxpb.Relation{
		Role: spxpb.Role_ROLE_RECIPIENT, Contract: split, SinceBlock: 100,
		Ownership: []byte{0x0f, 0x42, 0x40},
	})

	event := &spxpb.Event{
		Type:  spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECIPIENT_ADDED,
		Block: 100, Timestamp: 1700000100, LogIndex: 5, UpstreamAccount: split,
	}
	require.True(t, event.SetID(id))
	require.True(t, event.SetData(data))
	require.NoError(t, file.Emit(event))

	result, err := file.Commit(0)
	require.NoError(t, err)
	require.Len(t, result.Mutations, 1)
	assert.Equal(t, hex.EncodeToString(object), hex.EncodeToString(result.Mutations[0].Data))
}
