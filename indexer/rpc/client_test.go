package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/pk910/splits-explorer/indexer/rpc/rpctest"
)

const testCoolDown = 20 * time.Millisecond

// secret stands for the API key in an endpoint URL.
const secret = "s3cr3t-key-0123456789"

func testLogger() (logrus.FieldLogger, *bytes.Buffer) {
	buffer := new(bytes.Buffer)
	logger := logrus.New()
	logger.SetOutput(buffer)
	logger.SetLevel(logrus.DebugLevel)

	return logger, buffer
}

// allBlocks is a block height no test asks beyond.
const allBlocks = 1 << 60

func newTestClient(t *testing.T, cfg Config, servers ...*rpctest.Server) (Client, *bytes.Buffer) {
	t.Helper()

	// Each server is a priority of its own, in the order given: the tests
	// of failover name a first and a second endpoint.
	for i, server := range servers {
		cfg.Endpoints = append(cfg.Endpoints,
			EndpointConfig{URL: Endpoint(server.URL() + "/v3/" + secret), Priority: i + 1})
	}

	if cfg.RequestsPerSecond == 0 {
		cfg.RequestsPerSecond = -1
	}

	logger, buffer := testLogger()

	created, err := NewClient(logger, &cfg)
	require.NoError(t, err)
	require.NoError(t, created.Start(context.Background()))

	// Failed endpoints come back quickly in tests.
	setCoolDown(created, testCoolDown)

	// The endpoints are taken to have every block, so that no log query
	// asks one where it stands; the tests of lagging endpoints undo this.
	for i := range servers {
		endpointOf(created, i).saw(allBlocks)
	}

	t.Cleanup(func() { require.NoError(t, created.Stop()) })

	return created, buffer
}

func setCoolDown(target Client, pause time.Duration) {
	target.(*client).coolDown = pause //nolint:errcheck // tests know the type
}

// echo answers every call with its method and first parameter.
func echo(method string, params []json.RawMessage) (any, *rpctest.Error) {
	if len(params) == 0 {
		return method, nil
	}

	var first any
	if err := json.Unmarshal(params[0], &first); err != nil {
		return nil, &rpctest.Error{Code: -32602, Message: "bad params"}
	}

	return fmt.Sprintf("%s:%v", method, first), nil
}

func TestDoSingleAndBatch(t *testing.T) {
	server := rpctest.NewServer(t, echo)
	client, _ := newTestClient(t, Config{MaxBatchSize: 4}, server)

	var single string
	require.NoError(t, client.Do(context.Background(), &Call{Method: "a", Result: &single}))
	assert.Equal(t, "a", single)

	results := make([]string, 10)
	calls := make([]*Call, 0, len(results))

	for i := range results {
		calls = append(calls, &Call{Method: "m", Params: []any{i}, Result: &results[i]})
	}

	require.NoError(t, client.Do(context.Background(), calls...))

	for i, call := range calls {
		require.NoError(t, call.Err)
		assert.Equal(t, fmt.Sprintf("m:%d", i), results[i])
	}

	// 1 single call, then 10 calls in batches of at most 4.
	assert.Equal(t, []int{1, 4, 4, 2}, server.Batches())

	require.NoError(t, client.Do(context.Background()))
}

func TestPerCallErrors(t *testing.T) {
	server := rpctest.NewServer(t, func(method string, _ []json.RawMessage) (any, *rpctest.Error) {
		switch method {
		case "bad":
			return nil, &rpctest.Error{Code: -32601, Message: "the method bad does not exist"}
		case "null":
			return nil, nil
		case "number":
			return 5, nil
		default:
			return "ok", nil
		}
	})
	client, _ := newTestClient(t, Config{}, server)

	var text, wrongType string

	calls := []*Call{
		{Method: "good", Result: &text},
		{Method: "bad", Result: &text},
		{Method: "number", Result: &wrongType},
		{Method: "null", Result: &text},
		{Method: "good"},
	}
	require.NoError(t, client.Do(context.Background(), calls...))

	require.NoError(t, calls[0].Err)

	var failure *Error
	require.ErrorAs(t, calls[1].Err, &failure)
	assert.Equal(t, -32601, failure.Code)
	assert.Equal(t, "bad", failure.Method)
	assert.False(t, IsLimit(calls[1].Err))

	require.ErrorContains(t, calls[2].Err, "decode result")
	require.NoError(t, calls[3].Err)
	assert.True(t, calls[3].null)
	require.NoError(t, calls[4].Err)

	// A permanent error is an answer: it is not retried.
	assert.Equal(t, 1, server.Requests())
}

func TestFailover(t *testing.T) {
	first := rpctest.NewServer(t, echo)
	second := rpctest.NewServer(t, echo)
	client, logs := newTestClient(t, Config{}, first, second)
	setCoolDown(client, time.Minute)

	first.FailNext(1, http.StatusServiceUnavailable, nil, "down for maintenance")

	var result string
	require.NoError(t, client.Do(context.Background(), &Call{Method: "x", Result: &result}))
	assert.Equal(t, "x", result)
	assert.Equal(t, 1, first.Requests())
	assert.Equal(t, 1, second.Requests())

	// The failed endpoint is left alone for a while, although it would
	// answer again.
	for range 3 {
		require.NoError(t, client.Do(context.Background(), &Call{Method: "x", Result: &result}))
	}

	assert.Equal(t, 1, first.Requests())
	assert.Equal(t, 4, second.Requests())

	assert.Contains(t, logs.String(), "rpc endpoint failed")
	assert.NotContains(t, logs.String(), secret)
	assert.NotContains(t, logs.String(), "127.0.0.1")
}

// When every endpoint has failed recently, a request waits for the first
// to be usable again and then starts with the preferred one.
func TestAllEndpointsPutAside(t *testing.T) {
	first := rpctest.NewServer(t, echo)
	second := rpctest.NewServer(t, echo)
	client, _ := newTestClient(t, Config{}, first, second)
	setCoolDown(client, 150*time.Millisecond)

	first.FailNext(1, http.StatusServiceUnavailable, nil, "")
	second.FailNext(-1, http.StatusBadGateway, nil, "")

	started := time.Now()

	var result string
	require.NoError(t, client.Do(context.Background(), &Call{Method: "y", Result: &result}))
	assert.Equal(t, "y", result)
	assert.Equal(t, 2, first.Requests())
	assert.Equal(t, 1, second.Requests())
	assert.GreaterOrEqual(t, time.Since(started), 140*time.Millisecond)
}

func TestFailoverCauses(t *testing.T) {
	tests := []struct {
		name string
		make func(t *testing.T) *rpctest.Server
	}{
		{"http 500", func(t *testing.T) *rpctest.Server {
			server := rpctest.NewServer(t, echo)
			server.FailNext(-1, http.StatusInternalServerError, nil, "boom")

			return server
		}},
		{"http 429 with retry-after", func(t *testing.T) *rpctest.Server {
			server := rpctest.NewServer(t, echo)
			server.FailNext(-1, http.StatusTooManyRequests, http.Header{"Retry-After": {"1"}}, "slow down")

			return server
		}},
		{"http 429 with json-rpc body", func(t *testing.T) *rpctest.Server {
			server := rpctest.NewServer(t, echo)
			server.FailNext(-1, http.StatusTooManyRequests, nil,
				`{"jsonrpc":"2.0","id":1,"error":{"code":429,"message":"Too Many Requests"}}`)

			return server
		}},
		{"not json", func(t *testing.T) *rpctest.Server {
			server := rpctest.NewServer(t, echo)
			server.FailNext(-1, http.StatusOK, nil, "<html>gateway</html>")

			return server
		}},
		{"empty body", func(t *testing.T) *rpctest.Server {
			server := rpctest.NewServer(t, echo)
			server.FailNext(-1, http.StatusOK, nil, "")

			return server
		}},
		{"wrong id", func(t *testing.T) *rpctest.Server {
			server := rpctest.NewServer(t, echo)
			server.FailNext(-1, http.StatusOK, nil, `{"jsonrpc":"2.0","id":7,"result":"x"}`)

			return server
		}},
		{"neither result nor error", func(t *testing.T) *rpctest.Server {
			server := rpctest.NewServer(t, echo)
			server.FailNext(-1, http.StatusOK, nil, `{"jsonrpc":"2.0","id":1}`)

			return server
		}},
		{"connection refused", func(t *testing.T) *rpctest.Server {
			server := rpctest.NewServer(t, echo)
			server.Close()

			return server
		}},
		{"rate limit as json-rpc error", func(t *testing.T) *rpctest.Server {
			return rpctest.NewServer(t, func(string, []json.RawMessage) (any, *rpctest.Error) {
				return nil, &rpctest.Error{Code: -32005, Message: "daily request count exceeded, request rate limited"}
			})
		}},
		{"lagging node", func(t *testing.T) *rpctest.Server {
			return rpctest.NewServer(t, func(string, []json.RawMessage) (any, *rpctest.Error) {
				return nil, &rpctest.Error{Code: -32000, Message: "header not found"}
			})
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			broken := test.make(t)
			healthy := rpctest.NewServer(t, echo)
			client, logs := newTestClient(t, Config{}, broken, healthy)

			var result string
			require.NoError(t, client.Do(context.Background(), &Call{Method: "x", Result: &result}))
			assert.Equal(t, "x", result)
			assert.Equal(t, 1, healthy.Requests())
			assert.NotContains(t, logs.String(), secret)
			assert.NotContains(t, logs.String(), strings.TrimPrefix(broken.URL(), "http://"))

			// Alone, the broken endpoint makes the call fail after all
			// attempts, with an error that does not give the URL away.
			lonely, lonelyLogs := newTestClient(t, Config{MaxAttempts: 2}, broken)

			err := lonely.Do(context.Background(), &Call{Method: "x", Result: &result})
			require.ErrorIs(t, err, ErrUnavailable)

			for _, text := range []string{err.Error(), fmt.Sprintf("%+v", err), lonelyLogs.String()} {
				assert.NotContains(t, text, secret)
				assert.NotContains(t, text, strings.TrimPrefix(broken.URL(), "http://"))
				assert.NotContains(t, text, "http://")
			}
		})
	}
}

func TestBatchRefused(t *testing.T) {
	refusing := rpctest.NewServer(t, echo)
	refusing.RefuseBatches(true)

	accepting := rpctest.NewServer(t, echo)
	client, _ := newTestClient(t, Config{}, refusing, accepting)

	var first, second string
	require.NoError(t, client.Do(context.Background(),
		&Call{Method: "a", Result: &first}, &Call{Method: "b", Result: &second}))
	assert.Equal(t, "a", first)
	assert.Equal(t, "b", second)
	assert.Equal(t, []int{2}, accepting.Batches())
}

func TestTimeoutAndCancel(t *testing.T) {
	release := make(chan struct{})
	slow := rpctest.NewServer(t, func(string, []json.RawMessage) (any, *rpctest.Error) {
		<-release

		return "late", nil
	})

	defer close(release)

	client, logs := newTestClient(t, Config{Timeout: 50 * time.Millisecond, MaxAttempts: 1}, slow)

	err := client.Do(context.Background(), &Call{Method: "x"})
	require.ErrorIs(t, err, ErrUnavailable)
	require.ErrorContains(t, err, "timeout")
	assert.NotContains(t, err.Error(), secret)
	assert.NotContains(t, logs.String(), secret)

	patient, _ := newTestClient(t, Config{Timeout: time.Minute}, slow)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	err = patient.Do(ctx, &Call{Method: "x"})
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestRateLimit(t *testing.T) {
	server := rpctest.NewServer(t, echo)
	client, _ := newTestClient(t, Config{RequestsPerSecond: 100}, server)

	started := time.Now()

	// 1 + 10 + 1 calls at 100 per second: the last one starts 110 ms after
	// the first.
	require.NoError(t, client.Do(context.Background(), &Call{Method: "a"}))

	batch := make([]*Call, 10)
	for i := range batch {
		batch[i] = &Call{Method: "b"}
	}

	require.NoError(t, client.Do(context.Background(), batch...))
	require.NoError(t, client.Do(context.Background(), &Call{Method: "c"}))

	assert.GreaterOrEqual(t, time.Since(started), 105*time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	require.ErrorIs(t, client.Do(ctx, &Call{Method: "d"}), context.Canceled)
}

func TestEndpointIsNeverPrinted(t *testing.T) {
	url := "https://mainnet.example.org/v3/" + secret
	cfg := Config{Endpoints: Single(url), MaxAttempts: 3}

	asYAML, err := yaml.Marshal(cfg)
	require.NoError(t, err)

	asJSON, err := json.Marshal(cfg)
	require.NoError(t, err)

	for _, text := range []string{
		fmt.Sprint(cfg), fmt.Sprintf("%v", cfg), fmt.Sprintf("%+v", cfg), fmt.Sprintf("%#v", cfg),
		cfg.Endpoints[0].URL.String(), fmt.Sprintf("%q", cfg.Endpoints[0].URL), fmt.Sprint(cfg.Endpoints), fmt.Sprintf("%v", &cfg),
		string(asYAML), string(asJSON),
	} {
		assert.NotContains(t, text, secret)
		assert.NotContains(t, text, "example.org")
	}

	assert.Equal(t, url, cfg.Endpoints[0].URL.URL())

	var parsed Config
	require.NoError(t, yaml.Unmarshal([]byte(
		"rpc:\n  - { url: \""+url+"\" }\n  - { url: \"https://second.example.org\", priority: 2, weight: 3 }\n"+
			"requestsPerSecond: 5\n",
	), &parsed))
	require.NoError(t, parsed.Validate())
	require.Len(t, parsed.Endpoints, 2)
	assert.Equal(t, url, parsed.Endpoints[0].URL.URL())
	assert.Equal(t, EndpointConfig{URL: "https://second.example.org", Priority: 2, Weight: 3}, parsed.Endpoints[1])
	assert.InDelta(t, 5.0, parsed.RequestsPerSecond, 0)
}

func TestConfigValidate(t *testing.T) {
	good := EndpointConfig{URL: Endpoint("https://example.org/" + secret)}

	tests := []struct {
		name string
		cfg  Config
		ok   bool
	}{
		{"ok", Config{Endpoints: []EndpointConfig{good}}, true},
		{"http", Config{Endpoints: Single("http://localhost:8545")}, true},
		{"none", Config{}, false},
		{"no scheme", Config{Endpoints: Single("example.org/" + secret)}, false},
		{"websocket", Config{Endpoints: Single("wss://example.org/" + secret)}, false},
		{"garbage", Config{Endpoints: []EndpointConfig{good, {URL: Endpoint("://" + secret)}}}, false},
		{"negative weight", Config{Endpoints: []EndpointConfig{{URL: good.URL, Weight: -1}}}, false},
		{"negative attempts", Config{Endpoints: []EndpointConfig{good}, MaxAttempts: -1}, false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.cfg.Validate()
			if test.ok {
				require.NoError(t, err)

				return
			}

			require.Error(t, err)
			assert.NotContains(t, err.Error(), secret)

			logger, _ := testLogger()
			_, err = NewClient(logger, &test.cfg)
			require.Error(t, err)
		})
	}
}

func TestClassify(t *testing.T) {
	tests := []struct {
		method  string
		code    int
		message string
		want    error // nil: none of the sentinels
		retry   bool
	}{
		// Measured on 2026-12-21, see the table in errors.go.
		{"eth_getLogs", -32602, "range 19999 exceeds limit of 10000", ErrRangeTooLarge, false},
		{"eth_getLogs", -32005, "query returned more than 10000 results. Try with this block range " +
			"[0x1A2B3C, 0x1A2BFF].", ErrTooManyResults, false},
		{"eth_getLogs", -32602, "Log response size exceeded. You can make eth_getLogs requests with up to a " +
			"2K block range and no limit on the response size, or you can request any block range with a cap " +
			"of 10K logs in the response. Based on your parameters and the response size limit, this block " +
			"range should work: [0x10, 0x20]", ErrTooManyResults, false},
		{"eth_getLogs", -32602, "exceed maximum block range 5000", ErrRangeTooLarge, false},
		{"eth_getLogs", -32701, "exceed maximum block range: 50000", ErrRangeTooLarge, false},
		{"eth_getLogs", -32701, "Please specify an address in your request or, to remove restrictions, order a " +
			"dedicated full node here: https://example.org/host", nil, true},
		{"eth_getLogs", -32602, "only the latest 250 blocks are served: fromBlock must be >= 140721332", nil, true},
		{"eth_getBlockByNumber", -32602, "only the latest 250 blocks are served", nil, false},
		{"eth_getLogs", -32614, "eth_getLogs is limited to a 10,000 range", ErrRangeTooLarge, false},
		{"eth_getLogs", -32000, "block range is too wide", ErrRangeTooLarge, false},
		{"eth_getLogs", -32000, "query timeout exceeded", ErrTooManyResults, false},
		{"eth_getLogs", -32000, "query exceeds max results 20000", ErrTooManyResults, false},
		{"eth_getLogs", -32005, "limit exceeded", nil, true},
		{"eth_getLogs", -32000, "header not found", nil, true},
		{"eth_getLogs", -32602, "invalid argument 0: hex string without 0x prefix", nil, false},
		{"eth_call", 3, "execution reverted: ERC20: transfer amount exceeds balance", ErrReverted, false},
		{"eth_call", 3, "", ErrReverted, false},
		{"eth_call", -32000, "execution reverted", ErrReverted, false},
		{"eth_call", -32015, "VM execution error.", ErrReverted, false},
		{"eth_call", -32000, "out of gas", ErrReverted, false},
		{"eth_call", -32000, "header not found", nil, true},
		// The wording of a range limit means nothing outside eth_getLogs.
		{"eth_getBlockByNumber", -32602, "value exceeds limit of 10", nil, false},
		{"eth_chainId", -32603, "Internal error", nil, true},
		{"eth_chainId", 429, "Too Many Requests", nil, true},
		{"eth_chainId", -32601, "the method eth_chainId does not exist/is not available", nil, false},
	}

	for _, test := range tests {
		t.Run(test.method+"/"+test.message, func(t *testing.T) {
			failure := newError(test.method, test.code, test.message, nil)

			for _, sentinel := range []error{ErrRangeTooLarge, ErrTooManyResults, ErrReverted} {
				assert.Equal(t, errors.Is(test.want, sentinel), errors.Is(failure, sentinel), "%v", sentinel)
			}

			assert.Equal(t, test.retry, failure.kind == kindRetry)
			assert.Equal(t, IsLimit(test.want), IsLimit(failure))
			assert.Contains(t, failure.Error(), test.method)
		})
	}

	infura := newError("eth_getLogs", -32005,
		"query returned more than 10000 results. Try with this block range [0x1A2B3C, 0x1A2BFF].", nil)
	require.True(t, infura.HasSuggestion)
	assert.Equal(t, uint64(0x1A2B3C), infura.SuggestedFrom)
	assert.Equal(t, uint64(0x1A2BFF), infura.SuggestedTo)

	assert.False(t, newError("eth_getLogs", -32005, "query returned more than 10000 results", nil).HasSuggestion)
	assert.False(t, newError("eth_getLogs", -32005, "too many results [0x5, 0x1]", nil).HasSuggestion)

	// The first Gnosis endpoint keeps the message generic and puts the
	// reason into the data field.
	gnosis := newError("eth_getLogs", -32602, "invalid params", json.RawMessage(
		`"Query returned more than 50000 results. Try with this block range [0x207066e, 0x21648ad]."`))
	require.ErrorIs(t, gnosis, ErrTooManyResults)
	require.True(t, gnosis.HasSuggestion)
	assert.Equal(t, uint64(0x207066e), gnosis.SuggestedFrom)
	assert.Equal(t, uint64(0x21648ad), gnosis.SuggestedTo)
	assert.Contains(t, gnosis.Error(), "more than 50000 results")

	// Revert data is bytes, not wording.
	assert.False(t, IsLimit(newError("eth_getLogs", -32602, "invalid params", json.RawMessage(`"0xdead"`))))

	for i := range messagePatterns {
		assert.Equal(t, strings.ToLower(messagePatterns[i].needle), messagePatterns[i].needle)
		assert.NotEmpty(t, messagePatterns[i].seenAt)
	}
}

// Infura answers a batch that runs into its rate limit with the calls it
// still served and, for each of the others, a bare error without an id. The
// client keeps what was answered and asks for the rest again, however many
// rounds that takes.
func TestPartiallyAnsweredBatch(t *testing.T) {
	const perRequest = 2

	var requests, served int

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var calls []struct {
			ID     int      `json:"id"`
			Method string   `json:"method"`
			Params []string `json:"params"`
		}

		body, err := io.ReadAll(request.Body)
		if err != nil || json.Unmarshal(body, &calls) != nil {
			// A single call, not a batch.
			var one struct {
				ID     int      `json:"id"`
				Params []string `json:"params"`
			}

			_ = json.Unmarshal(body, &one)
			_, _ = fmt.Fprintf(writer, `{"jsonrpc":"2.0","id":%d,"result":%q}`, one.ID, one.Params[0])

			requests++
			served++

			return
		}

		requests++

		parts := make([]string, 0, len(calls))

		for i, call := range calls {
			if i < perRequest {
				parts = append(parts, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%q}`, call.ID, call.Params[0]))
				served++
			} else {
				parts = append(parts, `{"code":-32005,"message":"Too Many Requests","data":{"see":"x"}}`)
			}
		}

		// The status of such an answer is 200.
		_, _ = writer.Write([]byte("[" + strings.Join(parts, ",") + "]"))
	}))
	t.Cleanup(server.Close)

	logger, output := testLogger()

	// Two attempts are far fewer than the rounds needed: progress must
	// start them over.
	created, err := NewClient(logger, &Config{
		Endpoints: Single(server.URL), RequestsPerSecond: -1, MaxAttempts: 2,
	})
	require.NoError(t, err)
	setCoolDown(created, testCoolDown)

	const count = 11

	results := make([]string, count)
	calls := make([]*Call, count)

	for i := range calls {
		calls[i] = &Call{Method: "m", Params: []any{fmt.Sprintf("value-%d", i)}, Result: &results[i]}
	}

	require.NoError(t, created.Do(context.Background(), calls...))

	for i := range results {
		require.NoError(t, calls[i].Err)
		assert.Equal(t, fmt.Sprintf("value-%d", i), results[i])
	}

	// Every call was served once: nothing answered was asked again.
	assert.Equal(t, count, served)
	assert.Equal(t, 6, requests)

	// Each partly answered batch is reported with the attempt it was, the
	// first, although the attempts start over after it.
	assert.Equal(t, 5, strings.Count(output.String(), "rpc endpoint failed"))
	assert.Equal(t, 5, strings.Count(output.String(), "attempt=1 "))
	assert.NotContains(t, output.String(), "attempt=0")
}
