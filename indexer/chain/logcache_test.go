package chain

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/rpc"
)

// countingSource answers every question and counts them.
type countingSource struct {
	logs, blocks int
	fail         error
}

func (s *countingSource) Logs(_ context.Context, filter *rpc.LogFilter) ([]rpc.Log, error) {
	s.logs++

	if s.fail != nil {
		return nil, s.fail
	}

	if len(filter.Addresses) == 0 {
		return nil, nil
	}

	return []rpc.Log{{
		Address: filter.Addresses[0], Topics: [][]byte{{1}, {2}}, Data: []byte{3},
		BlockNumber: filter.FromBlock, TxHash: []byte{4}, TxIndex: 5, LogIndex: 6,
		Timestamp: 7, HasTimestamp: true,
	}}, nil
}

func (s *countingSource) BlocksByNumber(_ context.Context, numbers []uint64) ([]*rpc.Block, error) {
	s.blocks++

	out := make([]*rpc.Block, 0, len(numbers))
	for _, number := range numbers {
		out = append(out, &rpc.Block{Number: number, Timestamp: number * 2})
	}

	return out, nil
}

func TestCachedLogSource(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	source := &countingSource{}

	cached, err := NewCachedLogSource(dir, source)
	require.NoError(t, err)

	filter := &rpc.LogFilter{FromBlock: 10, ToBlock: 20, Addresses: [][]byte{{0xaa}}}

	first, err := cached.Logs(ctx, filter)
	require.NoError(t, err)

	// A second source over the same directory: the answer survives the
	// process.
	again, err := NewCachedLogSource(dir, source)
	require.NoError(t, err)

	second, err := again.Logs(ctx, filter)
	require.NoError(t, err)
	assert.Equal(t, first, second)
	assert.Equal(t, 1, source.logs)

	// Another filter is another question, and an empty answer is kept too.
	for range 2 {
		empty, err := cached.Logs(ctx, &rpc.LogFilter{FromBlock: 10, ToBlock: 20, Topics: [][][]byte{{{1}}}})
		require.NoError(t, err)
		assert.Empty(t, empty)
	}

	assert.Equal(t, 2, source.logs)

	for range 2 {
		blocks, err := cached.BlocksByNumber(ctx, []uint64{5, 6})
		require.NoError(t, err)
		require.Len(t, blocks, 2)
		assert.Equal(t, uint64(12), blocks[1].Timestamp)
	}

	assert.Equal(t, 1, source.blocks)

	stats, ok := cached.(LogCacheStats)
	require.True(t, ok)

	hits, misses := stats.CacheStats()
	assert.Equal(t, int64(2), hits)
	assert.Equal(t, int64(3), misses)

	// A failure is not an answer.
	source.fail = errors.New("no")
	failing := &rpc.LogFilter{FromBlock: 30, ToBlock: 40}

	_, err = cached.Logs(ctx, failing)
	require.Error(t, err)

	source.fail = nil

	_, err = cached.Logs(ctx, failing)
	require.NoError(t, err)
}
