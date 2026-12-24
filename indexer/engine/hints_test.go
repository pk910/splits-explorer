package engine

import (
	"sync"
	"testing"
	"time"

	logrustest "github.com/sirupsen/logrus/hooks/test"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// fakeHints hands out checked reports until they are settled.
type fakeHints struct {
	mu              sync.Mutex
	waiting         []Hint
	listed, refused []Hint
}

func (f *fakeHints) Verified(uint64) []Hint {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]Hint(nil), f.waiting...)
}

func (f *fakeHints) Settled(_ uint64, listed, refused []Hint) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.waiting = nil
	f.listed = append(f.listed, listed...)
	f.refused = append(f.refused, refused...)
}

// A checked report lists its token for the contract with the chain's next
// batch, also one without logs, and registers a token nobody met before. A
// report for an address that is no contract lists nothing.
func TestServiceListsHintedTokens(t *testing.T) {
	st := newStore(t)
	seed(t, st)

	symbol, decimals := "NEW", int32(6)
	unknown := addr(0x7777)

	hints := &fakeHints{waiting: []Hint{
		{Contract: wallet, Token: unknown, Block: 150, Known: &splitspb.Token{Symbol: &symbol, Decimals: &decimals}},
		{Contract: addr(0x200), Token: unknown, Block: 150, Known: &splitspb.Token{Symbol: &symbol, Decimals: &decimals}},
		{Contract: wallet, Token: addr(0x8888), Block: 150},
	}}

	// The wallet is created in block 105; nothing happens afterwards.
	logs := []chain.Log{toyLog(105, 0, 0, opCreate, addr(2), wallet)}

	h := newHarness(t, st, Config{MaxBatchBlocks: 1000, UntilBlock: map[string]uint64{"base": 300}}, logs, 300)
	h.svc.chains[0].Hints = hints
	require.NoError(t, h.run(t))

	head := readHead(t, st, wallet)
	require.Len(t, head.GetTotals().GetRows(), 1)

	row := head.GetTotals().GetRows()[0]
	assert.True(t, row.GetHinted())
	assert.Equal(t, uint64(150), row.GetChangedBlock())
	assert.Empty(t, row.GetEarned())

	token := head.GetTokens()[row.GetToken()]
	assert.Equal(t, unknown, token.GetAddress())
	assert.Equal(t, "NEW", token.GetSymbol(), "the head names the token as the registry now knows it")
	assert.Equal(t, int32(6), token.GetDecimals())

	require.Len(t, hints.listed, 1)
	assert.Equal(t, wallet, hints.listed[0].Contract)
	require.Len(t, hints.refused, 2, "a user's address, and a token nothing is known of")
	assert.Nil(t, readHead(t, st, addr(2)).GetTotals())

	// The registry has the token, and so has the public list.
	var list splitspb.Tokens

	body, _, err := st.Get(t.Context(), files.TokenListKey(testChainID))
	require.NoError(t, err)
	require.NoError(t, files.Decode(files.KindTokenList, body, &list))

	found := false

	for _, entry := range list.GetTokens() {
		if string(entry.GetAddress()) == string(unknown) {
			found = true
		}
	}

	assert.True(t, found)
}

// A file above the size its kind should have is counted every time it is
// written and reported at most once an hour.
func TestOversizedFilesAreCountedAndReportedHourly(t *testing.T) {
	now := fixedTime
	log, hook := logrustest.NewNullLogger()

	r := &runner{svc: &service{now: func() time.Time { return now }}, log: log}

	big := ledger.Output{Key: files.HeadKey(testChainID, addr(1)), Kind: files.KindHead, Body: make([]byte, 70<<10)}
	small := ledger.Output{Key: files.HeadKey(testChainID, addr(2)), Kind: files.KindHead, Body: make([]byte, 100)}
	own := ledger.Output{Key: files.ContractsKey(testChainID, 0), Kind: files.KindContracts, Body: make([]byte, 1<<20)}

	r.noteOversized([]ledger.Output{big, small, own})
	r.noteOversized([]ledger.Output{big})
	assert.Equal(t, int64(2), r.stats().Oversized)
	require.Len(t, hook.AllEntries(), 1)
	assert.Equal(t, big.Key, hook.LastEntry().Data["key"])
	assert.Equal(t, 65536, hook.LastEntry().Data["limit"])

	now = now.Add(61 * time.Minute)

	r.noteOversized([]ledger.Output{big})
	assert.Len(t, hook.AllEntries(), 2)
	assert.Len(t, r.oversized, 1)
}
