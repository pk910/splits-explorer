package engine

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// A token that was listed on a report although its address stands for the
// native currency is taken back; the other hinted token of the contract
// stays, and without apply nothing is written.
func TestDropNativeAliasHints(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	seed(t, st)

	// The wallet becomes a contract of the registry.
	logs := []chain.Log{toyLog(105, 0, 0, opCreate, addr(2), wallet)}
	require.NoError(t, newHarness(t, st, Config{MaxBatchBlocks: 1000, UntilBlock: map[string]uint64{"base": 300}}, logs, 300).run(t))

	alias := bytes.Repeat([]byte{0xee}, 20)
	other := addr(0x7777)

	account, err := ledger.Load(ctx, NewReader(st), testChainID, wallet)
	require.NoError(t, err)

	for _, token := range [][]byte{alias, other} {
		added, err := account.HintToken(ctx, token, 200)
		require.NoError(t, err)
		require.True(t, added)
	}

	written, err := account.Files(ctx, noTokens{}, nil)
	require.NoError(t, err)

	for i := range written {
		require.NoError(t, journal.Apply(ctx, st, &written[i]))
	}

	state, err := files.Encode(files.KindHintState, files.HintStateKey(testChainID), &splitspb.HintState{
		Pending: []*splitspb.HintState_Hint{{Contract: wallet, Token: alias}, {Contract: wallet, Token: addr(0x8888)}},
		Refused: []*splitspb.HintState_Hint{{Contract: addr(9), Token: alias}},
	})
	require.NoError(t, err)

	_, err = st.Put(ctx, files.HintStateKey(testChainID), state, store.PutOptions{})
	require.NoError(t, err)

	info := chain.Info{Name: "base", ID: testChainID}
	before := dump(t, st)

	found, err := DropNativeAliasHints(ctx, st, info, chain.NativeToken{}, false)
	require.NoError(t, err)
	assert.Equal(t, []DroppedHint{{Contract: wallet, Token: alias}}, found.Dropped)
	assert.Equal(t, 2, found.Forgotten)
	assert.Positive(t, found.Contracts)
	requireSameStore(t, before, dump(t, st))

	found, err = DropNativeAliasHints(ctx, st, info, chain.NativeToken{}, true)
	require.NoError(t, err)
	assert.Equal(t, []DroppedHint{{Contract: wallet, Token: alias}}, found.Dropped)

	head := readHead(t, st, wallet)
	require.Len(t, head.GetTotals().GetRows(), 1)
	assert.Equal(t, uint32(1), head.GetTotals().GetCount())
	assert.Equal(t, other, head.GetTokens()[head.GetTotals().GetRows()[0].GetToken()].GetAddress())
	assert.True(t, head.GetTotals().GetRows()[0].GetHinted())
	assert.Equal(t, before[files.HeadKey(testChainID, addr(2))], dump(t, st)[files.HeadKey(testChainID, addr(2))])

	var left splitspb.HintState

	body, _, err := st.Get(ctx, files.HintStateKey(testChainID))
	require.NoError(t, err)
	require.NoError(t, files.Decode(files.KindHintState, body, &left))
	require.Len(t, left.GetPending(), 1)
	assert.Equal(t, addr(0x8888), left.GetPending()[0].GetToken())
	assert.Empty(t, left.GetRefused())

	// Once more: nothing left to take back.
	found, err = DropNativeAliasHints(ctx, st, info, chain.NativeToken{}, true)
	require.NoError(t, err)
	assert.Empty(t, found.Dropped)
	assert.Zero(t, found.Forgotten)
}
