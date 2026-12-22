package rpc

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/rpc/rpctest"
)

func statsOf(t *testing.T, target Client) []EndpointStats {
	t.Helper()

	reader, ok := target.(StatsReader)
	require.True(t, ok, "the client reports its endpoints")

	return reader.EndpointStats()
}

func TestEndpointStatsCountRequestsAndCalls(t *testing.T) {
	first := rpctest.NewServer(t, logNode(0))
	second := rpctest.NewServer(t, logNode(0))
	created, _ := newTestClient(t, Config{MaxBatchSize: 4}, first, second)

	calls := make([]*Call, 0, 6)
	for range 6 {
		calls = append(calls, &Call{Method: "m"})
	}

	require.NoError(t, created.Do(context.Background(), calls...))
	require.NoError(t, askLogs(t, created, 100))

	stats := statsOf(t, created)
	require.Len(t, stats, 2)

	// Two batches (4 and 2 calls) and one log query, all on the preferred
	// endpoint.
	assert.Equal(t, EndpointStats{Index: 0, Priority: 1, Weight: 1, Requests: 3, Calls: 7, LogQueries: 1}, stats[0])
	assert.Equal(t, EndpointStats{Index: 1, Priority: 2, Weight: 1}, stats[1])
}

func TestEndpointStatsTellRateLimitsFromOtherFailures(t *testing.T) {
	saying := func(code int, message string) rpctest.Handler {
		return func(string, []json.RawMessage) (any, *rpctest.Error) {
			return nil, &rpctest.Error{Code: code, Message: message}
		}
	}

	tests := []struct {
		name        string
		make        func(t *testing.T) *rpctest.Server
		rateLimited int64
	}{
		{"status 429", func(t *testing.T) *rpctest.Server {
			t.Helper()

			server := rpctest.NewServer(t, echo)
			server.FailNext(-1, http.StatusTooManyRequests, nil, "slow down")

			return server
		}, 1},
		{"status 429 with a JSON-RPC body", func(t *testing.T) *rpctest.Server {
			t.Helper()

			server := rpctest.NewServer(t, echo)
			server.FailNext(-1, http.StatusTooManyRequests, nil,
				`{"jsonrpc":"2.0","id":1,"error":{"code":429,"message":"Too Many Requests"}}`)

			return server
		}, 1},
		{"JSON-RPC error with the wording of a rate limit", func(t *testing.T) *rpctest.Server {
			t.Helper()

			return rpctest.NewServer(t, saying(-32000, "exceeded its compute units per second capacity"))
		}, 1},
		{"JSON-RPC error with the code of a rate limit", func(t *testing.T) *rpctest.Server {
			t.Helper()

			return rpctest.NewServer(t, saying(codeLimit, "slow down"))
		}, 1},
		{"status 503", func(t *testing.T) *rpctest.Server {
			t.Helper()

			server := rpctest.NewServer(t, echo)
			server.FailNext(-1, http.StatusServiceUnavailable, nil, "")

			return server
		}, 0},
		{"lagging node", func(t *testing.T) *rpctest.Server {
			t.Helper()

			return rpctest.NewServer(t, saying(-32000, "header not found"))
		}, 0},
		{"internal error", func(t *testing.T) *rpctest.Server {
			t.Helper()

			return rpctest.NewServer(t, saying(codeInternal, "oops"))
		}, 0},
		{"not JSON-RPC", func(t *testing.T) *rpctest.Server {
			t.Helper()

			server := rpctest.NewServer(t, echo)
			server.FailNext(-1, http.StatusOK, nil, "<html>gateway</html>")

			return server
		}, 0},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			broken := test.make(t)
			healthy := rpctest.NewServer(t, echo)
			created, _ := newTestClient(t, Config{}, broken, healthy)
			setCoolDown(created, time.Minute)

			var result string

			for range 3 {
				require.NoError(t, created.Do(context.Background(), &Call{Method: "x", Result: &result}))
			}

			stats := statsOf(t, created)

			// The broken endpoint was asked once and then left alone.
			assert.Equal(t, int64(1), stats[0].Requests)
			assert.Equal(t, int64(1), stats[0].Failures)
			assert.Equal(t, test.rateLimited, stats[0].RateLimited)
			assert.False(t, stats[0].Parked)

			assert.Equal(t, int64(3), stats[1].Requests)
			assert.Zero(t, stats[1].Failures)
			assert.Zero(t, stats[1].RateLimited)
		})
	}
}

// An answer that is an error of the request itself is no failure of the
// endpoint.
func TestEndpointStatsDoNotCountAnswersAsFailures(t *testing.T) {
	server := rpctest.NewServer(t, func(string, []json.RawMessage) (any, *rpctest.Error) {
		return nil, &rpctest.Error{Code: -32602, Message: "invalid argument"}
	})
	created, _ := newTestClient(t, Config{}, server)

	call := &Call{Method: "x"}
	require.NoError(t, created.Do(context.Background(), call))
	require.Error(t, call.Err)

	stats := statsOf(t, created)
	assert.Equal(t, int64(1), stats[0].Requests)
	assert.Zero(t, stats[0].Failures)
}

func TestEndpointStatsCountRangeRefusals(t *testing.T) {
	wide := rpctest.NewServer(t, logNode(0))
	narrow := rpctest.NewServer(t, logNode(10))

	created, _ := newTestClient(t, Config{MaxAttempts: 2}, wide, narrow)
	setCoolDown(created, time.Minute)
	created.(*client).patience = 0 //nolint:errcheck // tests know the type

	require.NoError(t, askLogs(t, created, 5000))

	wide.FailNext(-1, http.StatusServiceUnavailable, nil, "")

	// The fallback is asked once for the wide range, and never again.
	for range 3 {
		require.ErrorIs(t, askLogs(t, created, 5000), ErrRangeTooLarge)
	}

	require.NoError(t, askLogs(t, created, 10))

	stats := statsOf(t, created)

	assert.Equal(t, int64(2), stats[0].LogQueries)
	assert.Equal(t, int64(1), stats[0].Failures)
	assert.Zero(t, stats[0].RangeRefusals)
	assert.False(t, stats[0].LogRangeKnown)

	assert.Equal(t, int64(2), stats[1].LogQueries)
	assert.Equal(t, int64(1), stats[1].RangeRefusals)
	assert.Zero(t, stats[1].Failures, "a refused range is an answer")
	assert.True(t, stats[1].LogRangeKnown)
	assert.Equal(t, uint64(10), stats[1].LogRange)
}

func TestEndpointStatsShowParkedEndpoints(t *testing.T) {
	disabled := rpctest.NewServer(t, func(string, []json.RawMessage) (any, *rpctest.Error) {
		return nil, &rpctest.Error{Code: -32600, Message: "ETH_SEPOLIA is not enabled for this app."}
	})
	healthy := rpctest.NewServer(t, echo)
	created, _ := newTestClient(t, Config{}, disabled, healthy)

	for range 3 {
		require.NoError(t, created.Do(context.Background(), &Call{Method: "x"}))
	}

	stats := statsOf(t, created)
	assert.True(t, stats[0].Parked)
	assert.Equal(t, int64(1), stats[0].Requests)
	assert.Equal(t, int64(1), stats[0].Failures)
	assert.Zero(t, stats[0].RateLimited)
	assert.False(t, stats[1].Parked)
}

// Stop reports every endpoint by its position, never by its URL.
func TestStopLogsEndpointStatistics(t *testing.T) {
	first := rpctest.NewServer(t, echo)
	second := rpctest.NewServer(t, echo)

	cfg := Config{
		Endpoints: []EndpointConfig{
			{URL: Endpoint(first.URL() + "/v3/" + secret)},
			{URL: Endpoint(second.URL() + "/v3/" + secret), Priority: 2},
		},
		RequestsPerSecond: -1,
	}

	logger, buffer := testLogger()

	created, err := NewClient(logger, &cfg)
	require.NoError(t, err)

	first.FailNext(1, http.StatusTooManyRequests, nil,
		`{"jsonrpc":"2.0","id":1,"error":{"code":-32005,"message":"daily request count exceeded"}}`)

	require.NoError(t, created.Do(context.Background(), &Call{Method: "x"}))

	// The node's words on a 429 are kept: they tell a quota from a rate.
	assert.Contains(t, buffer.String(), "rate limited: daily request count exceeded")

	buffer.Reset()
	require.NoError(t, created.Stop())

	output := buffer.String()
	assert.Contains(t, output, "rpc endpoint statistics")
	assert.Contains(t, output, "endpoint=0")
	assert.Contains(t, output, "endpoint=1")
	assert.Contains(t, output, "rateLimited=1")
	assert.NotContains(t, output, secret)
	assert.NotContains(t, output, "127.0.0.1")
}
