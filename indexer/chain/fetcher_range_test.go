package chain

import (
	"context"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/rpc"
)

// narrowingSource is a log source whose endpoints differ: while limit is
// set, only one that takes limit blocks is in reach.
type narrowingSource struct {
	limit  uint64
	widths []uint64
}

func (s *narrowingSource) Logs(_ context.Context, filter *rpc.LogFilter) ([]rpc.Log, error) {
	asked := filter.ToBlock - filter.FromBlock + 1
	if s.limit != 0 && asked > s.limit {
		return nil, rpc.NewRangeError(asked, s.limit)
	}

	s.widths = append(s.widths, asked)

	return nil, nil
}

func (s *narrowingSource) BlocksByNumber(context.Context, []uint64) ([]*rpc.Block, error) {
	return nil, nil
}

// A source that says what it accepts narrows the queries while that holds
// and no longer: once a wide endpoint is back, the full range is asked for
// again at once.
func TestFetchFollowsWhatTheSourceAccepts(t *testing.T) {
	logger := logrus.New()
	logger.SetLevel(logrus.PanicLevel)

	source := &narrowingSource{limit: 10}

	fetcher, err := NewLogFetcher(logger, source, testContracts(t), new(fakeDiscoverer),
		&FetcherConfig{MaxLogRange: 1000})
	require.NoError(t, err)

	_, _, err = fetcher.Fetch(context.Background(), 5000, 5049, 0, fakeTracked{})
	require.NoError(t, err)
	require.NotEmpty(t, source.widths)

	for _, width := range source.widths {
		assert.Equal(t, uint64(10), width)
	}

	source.limit, source.widths = 0, nil

	_, _, err = fetcher.Fetch(context.Background(), 5050, 7049, 0, fakeTracked{})
	require.NoError(t, err)
	require.NotEmpty(t, source.widths)

	for _, width := range source.widths {
		assert.Equal(t, uint64(1000), width)
	}
}
