package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/rpc/rpctest"
)

// placed is a test server with its place among the endpoints.
type placed struct {
	server           *rpctest.Server
	priority, weight int
}

// placedClient returns a client over servers with priorities and weights.
// Its endpoints are taken to have every block.
func placedClient(t *testing.T, cfg Config, servers ...placed) Client {
	t.Helper()

	for _, entry := range servers {
		cfg.Endpoints = append(cfg.Endpoints, EndpointConfig{
			URL: Endpoint(entry.server.URL() + "/v3/" + secret), Priority: entry.priority, Weight: entry.weight,
		})
	}

	created, _ := newTestClient(t, cfg)

	for i := range servers {
		endpointOf(created, i).saw(allBlocks)
	}

	return created
}

func do(t *testing.T, target Client, times int) {
	t.Helper()

	for range times {
		require.NoError(t, target.Do(context.Background(), &Call{Method: "x"}))
	}
}

// Requests go round among the endpoints of a priority by weight; a worse
// priority gets none while a better one is available.
func TestRequestsGoRoundByWeight(t *testing.T) {
	heavy, middle, light := rpctest.NewServer(t, echo), rpctest.NewServer(t, echo), rpctest.NewServer(t, echo)
	spare := rpctest.NewServer(t, echo)

	created := placedClient(t, Config{},
		placed{heavy, 1, 3}, placed{middle, 1, 2}, placed{light, 1, 0}, placed{spare, 2, 5})

	do(t, created, 60)

	assert.Equal(t, 30, heavy.Requests())
	assert.Equal(t, 20, middle.Requests())
	assert.Equal(t, 10, light.Requests())
	assert.Zero(t, spare.Requests())

	stats := statsOf(t, created)
	assert.Equal(t, 3, stats[0].Weight)
	assert.Equal(t, 1, stats[2].Weight, "no weight means 1")
	assert.Equal(t, 2, stats[3].Priority)
}

// An endpoint that is not available takes no turn: the others share the
// requests by their weights.
func TestWeightsAmongTheAvailableEndpoints(t *testing.T) {
	heavy, parked, light := rpctest.NewServer(t, echo), rpctest.NewServer(t, echo), rpctest.NewServer(t, echo)
	parked.FailNext(-1, http.StatusPaymentRequired, nil, "")

	created := placedClient(t, Config{}, placed{heavy, 1, 3}, placed{parked, 1, 2}, placed{light, 1, 1})

	do(t, created, 80)

	assert.Equal(t, 1, parked.Requests(), "asked once, then left alone")
	assert.InDelta(t, 60, heavy.Requests(), 2)
	assert.InDelta(t, 20, light.Requests(), 2)
	assert.Equal(t, 80, heavy.Requests()+light.Requests())
}

// The next priority is asked only while no endpoint of the better one is
// available, and the better one is used again as soon as it is back.
func TestNextPriorityAndBack(t *testing.T) {
	own, gated := rpctest.NewServer(t, echo), rpctest.NewServer(t, echo)
	created := placedClient(t, Config{}, placed{own, 1, 1}, placed{gated, 2, 1})

	do(t, created, 3)
	assert.Zero(t, gated.Requests())

	own.FailNext(1, http.StatusBadGateway, nil, "")

	// The request that fails goes on to the next priority, and so do those
	// that come while the endpoint is put aside.
	do(t, created, 2)
	assert.Equal(t, 2, gated.Requests())
	assert.Equal(t, 4, own.Requests())

	time.Sleep(2 * testCoolDown)

	do(t, created, 5)
	assert.Equal(t, 2, gated.Requests())
	assert.Equal(t, 9, own.Requests())
}

// A log query goes round among the endpoints of the priority that take its
// range: a wide range never goes to a narrow endpoint, a narrow range goes
// to all of them.
func TestLogQueriesGoRoundAmongEndpointsThatTakeTheRange(t *testing.T) {
	wide := rpctest.NewServer(t, logNode(0))
	narrow := rpctest.NewServer(t, logNode(10))
	spare := rpctest.NewServer(t, logNode(0))

	created := placedClient(t, Config{}, placed{wide, 1, 1}, placed{narrow, 1, 1}, placed{spare, 2, 1})

	// The narrow endpoint's limit is known.
	endpointOf(created, 1).logsRefused(11, 0)

	for range 6 {
		require.NoError(t, askLogs(t, created, 5000))
	}

	assert.Equal(t, 6, wide.Requests())
	assert.Zero(t, narrow.Requests())

	for range 6 {
		require.NoError(t, askLogs(t, created, 5))
	}

	assert.Equal(t, 9, wide.Requests())
	assert.Equal(t, 3, narrow.Requests())
	assert.Zero(t, spare.Requests())
}

// If no endpoint of the priority takes the range, the caller is told the
// widest range one of them takes; the wider endpoint of a worse priority is
// not asked.
func TestLogRangeIsNarrowedToThePriority(t *testing.T) {
	ten := rpctest.NewServer(t, logNode(10))
	hundred := rpctest.NewServer(t, logNode(100))
	spare := rpctest.NewServer(t, logNode(0))

	created := placedClient(t, Config{}, placed{ten, 1, 1}, placed{hundred, 1, 1}, placed{spare, 2, 1})

	// Both said what they take.
	endpointOf(created, 0).logsRefused(5000, 10)
	endpointOf(created, 1).logsRefused(5000, 100)

	err := askLogs(t, created, 5000)
	require.ErrorIs(t, err, ErrRangeTooLarge)

	var refusal *Error

	require.True(t, errors.As(err, &refusal))
	assert.Equal(t, uint64(100), refusal.Accepted)
	assert.Zero(t, spare.Requests())

	// The narrowed range goes to the endpoint that takes it.
	require.NoError(t, askLogs(t, created, 100))
	assert.Equal(t, 1, hundred.Requests())
	assert.Zero(t, ten.Requests())
}

// heightNode is a node that stands at a block and answers log queries with
// nothing.
func heightNode(height uint64) rpctest.Handler {
	return func(method string, params []json.RawMessage) (any, *rpctest.Error) {
		switch method {
		case "eth_blockNumber":
			return rpctest.Quantity(height), nil
		case "eth_getLogs":
			return []any{}, nil
		default:
			return echo(method, params)
		}
	}
}

// An endpoint that does not have the last block of a log query's range is
// not asked for the logs: it would answer with those it has.
func TestLogQuerySkipsAnEndpointThatIsBehind(t *testing.T) {
	ahead := rpctest.NewServer(t, heightNode(5000))
	lagging := rpctest.NewServer(t, heightNode(900))

	created := placedClient(t, Config{}, placed{ahead, 1, 1}, placed{lagging, 1, 1})

	// Nothing is known about where the endpoints stand.
	endpointOf(created, 0).height.Store(0)
	endpointOf(created, 1).height.Store(0)

	for range 6 {
		require.NoError(t, askLogs(t, created, 100)) // up to block 1099
	}

	assert.Equal(t, 6, ahead.Calls("eth_getLogs"))
	assert.Equal(t, 1, ahead.Calls("eth_blockNumber"), "asked once where it stands")
	assert.Zero(t, lagging.Calls("eth_getLogs"))
	assert.Positive(t, lagging.Calls("eth_blockNumber"))
	assert.Positive(t, statsOf(t, created)[1].Behind)

	// A range it has is asked of it.
	_, err := created.Logs(context.Background(), &LogFilter{FromBlock: 800, ToBlock: 900})
	require.NoError(t, err)

	_, err = created.Logs(context.Background(), &LogFilter{FromBlock: 800, ToBlock: 900})
	require.NoError(t, err)
	assert.Equal(t, 1, lagging.Calls("eth_getLogs"))
}

// If every endpoint is behind, the query fails and says so; it does not
// come back empty.
func TestLogQueryFailsWhenEveryEndpointIsBehind(t *testing.T) {
	one := rpctest.NewServer(t, heightNode(900))
	two := rpctest.NewServer(t, heightNode(950))

	created := placedClient(t, Config{MaxAttempts: 2}, placed{one, 1, 1}, placed{two, 2, 1})

	endpointOf(created, 0).height.Store(0)
	endpointOf(created, 1).height.Store(0)

	err := askLogs(t, created, 100)
	require.ErrorIs(t, err, ErrUnavailable)
	require.ErrorContains(t, err, "is behind")
	assert.Zero(t, one.Calls("eth_getLogs")+two.Calls("eth_getLogs"))
}

// The endpoint that named a block has it: a log query up to that block goes
// to it without asking where it stands.
func TestEndpointThatNamedABlockHasIt(t *testing.T) {
	node := func(method string, params []json.RawMessage) (any, *rpctest.Error) {
		if method == "eth_getBlockByNumber" {
			return map[string]any{
				"number": rpctest.Quantity(1099), "timestamp": rpctest.Quantity(1),
			}, nil
		}

		return heightNode(1)(method, params)
	}

	own, gated := rpctest.NewServer(t, node), rpctest.NewServer(t, node)
	created := placedClient(t, Config{}, placed{own, 1, 1}, placed{gated, 2, 1})

	endpointOf(created, 0).height.Store(0)

	_, err := created.BlockByTag(context.Background(), TagFinalized)
	require.NoError(t, err)

	require.NoError(t, askLogs(t, created, 100))
	assert.Zero(t, own.Calls("eth_blockNumber"))
	assert.Equal(t, 1, own.Calls("eth_getLogs"))
}

func TestParseEndpoints(t *testing.T) {
	parsed, err := ParseEndpoints(" http://own-node:8545 ; 3*https://one.example/k, https://two.example/k;;2 * https://three.example ")
	require.NoError(t, err)
	assert.Equal(t, []EndpointConfig{
		{URL: "http://own-node:8545", Priority: 1, Weight: 1},
		{URL: "https://one.example/k", Priority: 2, Weight: 3},
		{URL: "https://two.example/k", Priority: 2, Weight: 1},
		{URL: "https://three.example", Priority: 3, Weight: 2},
	}, parsed)

	single, err := ParseEndpoints("https://one.example/k,https://two.example/k")
	require.NoError(t, err)
	require.Len(t, single, 2)
	assert.Equal(t, 1, single[1].Priority)

	none, err := ParseEndpoints("")
	require.NoError(t, err)
	assert.Empty(t, none)

	for _, bad := range []string{"0*https://one.example/" + secret, "x*https://one.example/" + secret, "-1*https://one.example"} {
		_, err := ParseEndpoints(bad)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), secret)
		assert.NotContains(t, err.Error(), "example")
	}
}
