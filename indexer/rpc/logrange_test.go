package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/rpc/rpctest"
)

// logNode answers eth_getLogs with no logs, and refuses ranges of more than
// limit blocks in the wording of a provider; a limit of zero accepts all.
func logNode(limit uint64) rpctest.Handler {
	return logNodeSaying(limit, func(limit uint64) string {
		return fmt.Sprintf("ranges over %d blocks are not supported on free plan", limit)
	})
}

func logNodeSaying(limit uint64, wording func(limit uint64) string) rpctest.Handler {
	return func(method string, params []json.RawMessage) (any, *rpctest.Error) {
		if method != "eth_getLogs" {
			return echo(method, params)
		}

		var filter struct {
			From string `json:"fromBlock"`
			To   string `json:"toBlock"`
		}

		if err := json.Unmarshal(params[0], &filter); err != nil {
			return nil, &rpctest.Error{Code: -32602, Message: "bad params"}
		}

		from, _ := decodeQuantity(filter.From)
		to, _ := decodeQuantity(filter.To)

		if limit != 0 && to-from+1 > limit {
			return nil, &rpctest.Error{
				Code:    -32600,
				Message: wording(limit),
			}
		}

		return []any{}, nil
	}
}

func askLogs(t *testing.T, target Client, blocks uint64) error {
	t.Helper()

	_, err := target.Logs(context.Background(), &LogFilter{FromBlock: 1000, ToBlock: 1000 + blocks - 1})

	return err
}

func endpointOf(target Client, index int) *endpoint {
	return target.(*client).endpoints[index] //nolint:errcheck // tests know the type
}

// The range of a log query is learned for each endpoint on its own: what a
// narrow fallback refuses does not narrow what the wide endpoint is asked.
func TestLogRangeIsKeptPerEndpoint(t *testing.T) {
	wide := rpctest.NewServer(t, logNode(0))
	narrow := rpctest.NewServer(t, logNode(10))

	created, _ := newTestClient(t, Config{MaxAttempts: 2}, wide, narrow)
	setCoolDown(created, time.Minute)
	created.(*client).patience = 0 //nolint:errcheck // tests know the type

	require.NoError(t, askLogs(t, created, 5000))
	assert.Equal(t, 1, wide.Requests())
	assert.Zero(t, narrow.Requests())

	// The wide endpoint is down for longer than a log query waits.
	wide.FailNext(-1, http.StatusServiceUnavailable, nil, "")

	// The fallback refuses the range. That is told with the range it takes
	// instead; nothing waits and nothing is retried.
	err := askLogs(t, created, 5000)
	require.ErrorIs(t, err, ErrRangeTooLarge)

	var refusal *Error
	require.ErrorAs(t, err, &refusal)
	assert.Equal(t, uint64(10), refusal.Accepted, "the limit the fallback stated")
	assert.Equal(t, 2, wide.Requests())
	assert.Equal(t, 1, narrow.Requests())

	// A range the fallback is known to refuse costs no request at all.
	err = askLogs(t, created, 5000)
	require.ErrorIs(t, err, ErrRangeTooLarge)
	require.ErrorAs(t, err, &refusal)
	assert.Equal(t, uint64(10), refusal.Accepted)
	assert.Equal(t, 1, narrow.Requests())

	// The accepted range is served by the fallback.
	require.NoError(t, askLogs(t, created, refusal.Accepted))
	assert.Equal(t, 2, narrow.Requests())

	// The wide endpoint is back: it is asked for the full range again, and
	// it never learned a limit.
	wide.FailNext(0, 0, nil, "")
	endpointOf(created, 0).succeeded()

	before := narrow.Requests()

	require.NoError(t, askLogs(t, created, 5000))
	assert.Equal(t, before, narrow.Requests())

	width, known := endpointOf(created, 1).logRange()
	assert.True(t, known)
	assert.Equal(t, uint64(10), width)

	_, known = endpointOf(created, 0).logRange()
	assert.False(t, known)

	// A range both take goes to the one without a known limit.
	served := wide.Requests()

	require.NoError(t, askLogs(t, created, 5))
	assert.Equal(t, served+1, wide.Requests())
	assert.Equal(t, before, narrow.Requests())
}

// An endpoint that does not state its limit is closed in on: after a few
// refusals it is asked only for ranges it takes.
func TestLogRangeClosesInOnTheLimit(t *testing.T) {
	node := rpctest.NewServer(t, logNodeSaying(5000, func(uint64) string { return "block range too large" }))
	created, _ := newTestClient(t, Config{}, node)

	asked := uint64(10_000)

	for i := 0; i < 40; i++ {
		err := askLogs(t, created, asked)
		if err == nil {
			// Ask for the widest range again, as a fetcher does.
			asked = 10_000

			continue
		}

		var refusal *Error
		require.ErrorAs(t, err, &refusal)

		asked = refusal.Accepted
	}

	// Most of the refusals were answered without asking the node.
	assert.Less(t, node.Requests(), 30)

	width, known := endpointOf(created, 0).logRange()
	require.True(t, known)
	assert.LessOrEqual(t, width, uint64(5000))
	assert.Greater(t, width, uint64(4300), "close to the limit")
}

// A log query waits a moment for the wide endpoint that just ran into its
// rate limit instead of going to a narrow one.
func TestLogQueryWaitsForTheWideEndpoint(t *testing.T) {
	wide := rpctest.NewServer(t, logNode(0))
	narrow := rpctest.NewServer(t, logNode(10))

	created, _ := newTestClient(t, Config{}, wide, narrow)

	// The fallback's limit is known.
	endpointOf(created, 1).logsRefused(11, 0)

	wide.FailNext(1, http.StatusTooManyRequests, nil, "")

	require.NoError(t, askLogs(t, created, 5000))
	assert.Equal(t, 2, wide.Requests())
	assert.Zero(t, narrow.Requests())
}

// An endpoint that says it does not serve the chain or the request is left
// alone; it is not asked again with every request.
func TestEndpointThatDoesNotServeIsParked(t *testing.T) {
	refusing := func(message string) rpctest.Handler {
		return func(string, []json.RawMessage) (any, *rpctest.Error) {
			return nil, &rpctest.Error{Code: -32600, Message: message}
		}
	}

	tests := []struct {
		name  string
		first func(t *testing.T) *rpctest.Server
	}{
		{"not enabled for this app", func(t *testing.T) *rpctest.Server {
			t.Helper()

			return rpctest.NewServer(t, refusing("ETH_SEPOLIA is not enabled for this app. Visit the dashboard."))
		}},
		{"not enough providers", func(t *testing.T) *rpctest.Server {
			t.Helper()

			return rpctest.NewServer(t, refusing("Not enough providers available for this request"))
		}},
		{"HTTP 403", func(t *testing.T) *rpctest.Server {
			t.Helper()

			server := rpctest.NewServer(t, echo)
			server.FailNext(-1, http.StatusForbidden, nil, "forbidden")

			return server
		}},
		{"HTTP 402, the quota is used up", func(t *testing.T) *rpctest.Server {
			t.Helper()

			server := rpctest.NewServer(t, echo)
			server.FailNext(-1, http.StatusPaymentRequired, nil,
				`{"jsonrpc":"2.0","id":1,"error":{"code":-32005,"message":"daily request count exceeded"}}`)

			return server
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			first := test.first(t)
			second := rpctest.NewServer(t, logNode(0))
			created, _ := newTestClient(t, Config{}, first, second)

			for i := 0; i < 6; i++ {
				var result string

				require.NoError(t, created.Do(context.Background(), &Call{Method: "x", Result: &result}))
				assert.Equal(t, "x", result)
				require.NoError(t, askLogs(t, created, 100))

				// Longer than the pause after an ordinary failure.
				time.Sleep(2 * testCoolDown)
			}

			assert.Equal(t, 1, first.Requests())
			assert.Equal(t, 12, second.Requests())
			assert.True(t, endpointOf(created, 0).isParked(time.Now()))
		})
	}
}

// A node that serves only recent history says so about an older range. That
// is no answer to the query: the next endpoint is asked, and the node stays
// in use for everything it does serve.
func TestLogQueryLeavesANodeWithoutHistory(t *testing.T) {
	recent := rpctest.NewServer(t, func(method string, params []json.RawMessage) (any, *rpctest.Error) {
		if method != "eth_getLogs" {
			return echo(method, params)
		}

		return nil, &rpctest.Error{
			Code:    -32602,
			Message: "only the latest 250 blocks are served: fromBlock must be >= 140721332",
		}
	})
	archive := rpctest.NewServer(t, logNode(0))

	created, logs := newTestClient(t, Config{}, recent, archive)

	require.NoError(t, askLogs(t, created, 100))
	assert.Equal(t, 1, recent.Requests())
	assert.Equal(t, 1, archive.Requests())
	assert.Contains(t, logs.String(), "only the latest 250 blocks are served")

	stats := statsOf(t, created)
	assert.Equal(t, int64(1), stats[0].Failures)
	assert.Zero(t, stats[0].RateLimited)
	assert.Zero(t, stats[0].RangeRefusals)
	assert.False(t, stats[0].LogRangeKnown, "nothing is learned about the range")
	assert.False(t, stats[0].Parked)

	// After the pause of an ordinary failure it serves other calls again.
	time.Sleep(2 * testCoolDown)

	var result string

	require.NoError(t, created.Do(context.Background(), &Call{Method: "x", Result: &result}))
	assert.Equal(t, "x", result)
	assert.Equal(t, 2, recent.Requests())
	assert.Equal(t, 1, archive.Requests())
}

func TestStatedLimit(t *testing.T) {
	tests := map[string]uint64{
		"ranges over 100 blocks are not supported on free plan":                                   100,
		"Under the Free tier plan, you can make eth_getLogs requests with up to a 10 block range": 10,
		"query exceeds max block range: range 19999 exceeds limit of 10000":                       10000,
		"exceed maximum block range: 50000":                                                       50000,
		"exceed maximum block range 5000":                                                         5000,
		"eth_getLogs is limited to a 10,000 range":                                                10000,
		"block range too large":                                                                   0,
	}

	for wording, want := range tests {
		failure := newError("eth_getLogs", -32600, wording, nil)
		require.ErrorIs(t, failure, ErrRangeTooLarge, wording)
		assert.Equal(t, want, failure.RangeLimit, wording)
	}
}

func TestLogAnswerThatIsTooLargeIsARefusal(t *testing.T) {
	server := rpctest.NewServer(t, func(method string, params []json.RawMessage) (any, *rpctest.Error) {
		if method != "eth_getLogs" {
			return echo(method, params)
		}

		return []any{strings.Repeat("00", 4096)}, nil
	})

	target, output := newTestClient(t, Config{}, server)
	target.(*client).maxLogBytes = 1024 //nolint:errcheck // tests know the type

	// The caller is told to ask for less, and the endpoint has not failed.
	err := askLogs(t, target, 100)
	require.ErrorIs(t, err, ErrTooManyResults)
	assert.True(t, IsLimit(err))
	assert.NotContains(t, output.String(), "rpc endpoint failed")

	// Other calls are not held to the limit of log queries.
	var answer string

	call := &Call{Method: "eth_chainId", Params: []any{strings.Repeat("11", 4096)}, Result: &answer}
	require.NoError(t, target.Do(context.Background(), call))
	require.NoError(t, call.Err)
}
