package chain

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/rpc"
)

const (
	// dayRequestBudget is the number of HTTP requests TestLiveLogDay may
	// send over all chains and endpoints; SPX_RPC_REQUEST_BUDGET replaces
	// it. dayChainShare is the most one chain gets of it.
	dayRequestBudget = 2000
	dayChainShare    = 200
	// dayReserve is kept back from a chain's share: one call can become a
	// request to every endpoint on each of the client's five attempts.
	dayReserve = 20
	// The day ends dayHeadDistance blocks below the head, and is cut into
	// slices of at most daySlice blocks, the widest range the fetcher asks
	// for by default.
	dayHeadDistance = 100
	daySlice        = 10_000
	// daySample is the number of blocks the block time is measured over.
	daySample = 1000
)

var errBudgetSpent = errors.New("the request budget of the chain is spent")

// TestLiveLogDay fetches, on every configured chain, the logs of the last
// day of blocks with the chain's real endpoints and its query plan, nothing
// followed, and throws them away. It reports what the client counted for
// each endpoint: the block range of log queries it learned, requests, rate
// limits, refused ranges and failures.
//
//	SPX_RPC_ENV_FILE=<file> go test ./chain -run TestLiveLogDay -v -timeout 2h
//
// SPX_RPC_CHAINS=RPC_BASE,RPC_XDAI restricts it to some entries of the file
// and SPX_RPC_REQUEST_BUDGET sets the number of HTTP requests it may send
// (2,000 by default, at most 200 for one chain). The run ends as soon as an
// endpoint says that a quota is used up. Endpoints appear in the output by
// chain and position only.
func TestLiveLogDay(t *testing.T) {
	if os.Getenv("SPX_RPC_ENV_FILE") == "" {
		t.Skip("set SPX_RPC_ENV_FILE to run against real endpoints")
	}

	budget := int64(dayRequestBudget)

	if text := os.Getenv("SPX_RPC_REQUEST_BUDGET"); text != "" {
		parsed, err := strconv.ParseInt(text, 10, 64)
		require.NoError(t, err)

		budget = parsed
	}

	names, err := ConfigNames()
	require.NoError(t, err)

	only := os.Getenv("SPX_RPC_CHAINS")
	selected := make([]string, 0, len(names))

	for _, name := range names {
		if only == "" || strings.Contains(","+only+",", ","+endpointKey(name)+",") {
			selected = append(selected, name)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	watch := &quotaWatch{cancel: cancel}

	var spent int64

	for i, name := range selected {
		share := min((budget-spent)/int64(len(selected)-i), dayChainShare)

		t.Run(name, func(t *testing.T) {
			if watch.seen.Load() {
				t.Skip("an endpoint reported a used-up quota; the run was stopped")
			}

			if share <= dayReserve {
				t.Skipf("%d requests left for this chain: too few to start", share)
			}

			fetchLogDay(ctx, t, name, share, watch, &spent)
		})
	}

	t.Logf("TOTAL: %d HTTP requests of a budget of %d", spent, budget)

	if watch.seen.Load() {
		t.Errorf("STOPPED EARLY: an endpoint reported a used-up quota: %s", watch.words.Load())
	}
}

// endpointKey returns the name of a chain's entry in the endpoint file.
func endpointKey(chainName string) string {
	return "RPC_" + strings.ToUpper(strings.ReplaceAll(chainName, "-", "_"))
}

// fetchLogDay runs one chain and adds the HTTP requests it sent to spent.
func fetchLogDay(
	ctx context.Context,
	t *testing.T,
	name string,
	share int64,
	watch *quotaWatch,
	spent *int64,
) {
	t.Helper()

	endpoints := liveEndpoints(t, endpointKey(name))

	logger := logrus.New()
	logger.SetOutput(testWriter{t: t})
	logger.SetLevel(logrus.DebugLevel)
	logger.SetFormatter(&logrus.TextFormatter{DisableColors: true, FullTimestamp: true})
	logger.AddHook(watch)

	client, err := rpc.NewClient(logger.WithField("chain", name), &rpc.Config{Endpoints: endpoints, RequestsPerSecond: 2})
	require.NoError(t, err)

	reader, ok := client.(rpc.StatsReader)
	require.True(t, ok, "the client reports its endpoints")

	started := time.Now()

	var covered, day, slices, seen uint64

	defer func() {
		_ = client.Stop()

		stats := reader.EndpointStats()
		total := requestsOf(stats)
		*spent += total

		for _, endpoint := range stats {
			logRange := "no limit met"
			if endpoint.LogRangeKnown {
				logRange = fmt.Sprintf("%d blocks", endpoint.LogRange)
			}

			t.Logf("ENDPOINT %s/%d: log range %s; %d requests (%d calls, %d log queries); "+
				"%d rate-limit answers, %d range refusals, %d other failures; parked: %t",
				name, endpoint.Index, logRange, endpoint.Requests, endpoint.Calls, endpoint.LogQueries,
				endpoint.RateLimited, endpoint.RangeRefusals, endpoint.Failures-endpoint.RateLimited,
				endpoint.Parked)
		}

		t.Logf("CHAIN %s: %d of %d blocks of the day covered in %d slices, %d logs, %d requests of %d, %s",
			name, covered, day, slices, seen, total, share, time.Since(started).Round(time.Second))
	}()

	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()

	require.NoError(t, client.Start(ctx))

	cfg, err := LoadConfig(name)
	require.NoError(t, err)
	require.NoError(t, CheckChainID(ctx, client, cfg))

	head, err := client.BlockByTag(ctx, rpc.TagLatest)
	require.NoError(t, err)

	earlier, err := client.BlockByNumber(ctx, head.Number-daySample)
	require.NoError(t, err)
	require.Greater(t, head.Timestamp, earlier.Timestamp)

	day = uint64(24*time.Hour/time.Second) * daySample / (head.Timestamp - earlier.Timestamp)
	last := head.Number - dayHeadDistance
	first := last - day + 1
	width := min(max(day/4, 1), daySlice)

	t.Logf("%s: head %d, %d endpoints, a day is %d blocks (%d..%d), slices of %d",
		name, head.Number, len(endpoints), day, first, last, width)

	source := &budgetedSource{source: client, reader: reader, limit: share - dayReserve}

	fetcher, err := NewLogFetcher(logger, source, cfg, noDiscoverer{}, &FetcherConfig{})
	require.NoError(t, err)

	for from := first; from <= last; from += width {
		to := min(from+width-1, last)

		logs, _, err := fetcher.Fetch(ctx, from, to, 0, emptyTracked{})
		if err != nil {
			if saysQuota(err.Error()) && watch.seen.CompareAndSwap(false, true) {
				watch.words.Store(fmt.Sprintf("chain %s: %v", name, err))
				watch.cancel()
			}

			switch {
			case watch.seen.Load():
				t.Logf("%s: stopped at block %d: an endpoint reported a used-up quota", name, from)
			case errors.Is(err, errBudgetSpent):
				t.Logf("%s: stopped at block %d: %v", name, from, err)
			default:
				t.Errorf("%s: blocks %d..%d: %v", name, from, to, err)
			}

			break
		}

		covered += to - from + 1
		seen += uint64(len(logs))
		slices++
	}
}

func requestsOf(stats []rpc.EndpointStats) int64 {
	var total int64

	for _, endpoint := range stats {
		total += endpoint.Requests
	}

	return total
}

// budgetedSource stops asking when the endpoints of a chain were sent limit
// HTTP requests.
type budgetedSource struct {
	source LogSource
	reader rpc.StatsReader
	limit  int64
}

func (s *budgetedSource) Logs(ctx context.Context, filter *rpc.LogFilter) ([]rpc.Log, error) {
	if requestsOf(s.reader.EndpointStats()) >= s.limit {
		return nil, errBudgetSpent
	}

	return s.source.Logs(ctx, filter)
}

func (s *budgetedSource) BlocksByNumber(ctx context.Context, numbers []uint64) ([]*rpc.Block, error) {
	if requestsOf(s.reader.EndpointStats()) >= s.limit {
		return nil, errBudgetSpent
	}

	return s.source.BlocksByNumber(ctx, numbers)
}

// quotaWatch reads the log lines of the client and ends the run when an
// endpoint says that a quota is used up: a number of requests, credits or
// compute units for a day or a month, as opposed to a rate per second,
// which is over a moment later.
type quotaWatch struct {
	cancel context.CancelFunc
	seen   atomic.Bool
	words  atomic.Value
}

func (w *quotaWatch) Levels() []logrus.Level {
	return []logrus.Level{logrus.WarnLevel, logrus.ErrorLevel}
}

func (w *quotaWatch) Fire(entry *logrus.Entry) error {
	failure, ok := entry.Data[logrus.ErrorKey].(error)
	if !ok || !saysQuota(failure.Error()) {
		return nil
	}

	if w.seen.CompareAndSwap(false, true) {
		w.words.Store(fmt.Sprintf("chain %v, endpoint %v: %v", entry.Data["chain"], entry.Data["endpoint"], failure))
		w.cancel()
	}

	return nil
}

func saysQuota(words string) bool {
	lowered := strings.ToLower(words)

	for _, needle := range []string{"daily", "monthly", "per day", "per month", "quota", "credit", "exhausted"} {
		if strings.Contains(lowered, needle) {
			return true
		}
	}

	return strings.Contains(lowered, "compute units") && !strings.Contains(lowered, "per second")
}

func TestSaysQuota(t *testing.T) {
	tests := map[string]bool{
		"rpc: endpoint 1: HTTP status 429: rate limited: daily request count exceeded, request rate limited": true,
		"rpc: endpoint 2: rpc: eth_getLogs: error 429: Monthly capacity limit exceeded.":                     true,
		"rpc: endpoint 2: rpc: eth_getLogs: error 429: Your app has exceeded its compute units per second " +
			"capacity.": false,
		"rpc: endpoint 1: HTTP status 429: rate limited: Too Many Requests": false,
		"rpc: endpoint 0: timeout": false,
	}

	for words, want := range tests {
		require.Equal(t, want, saysQuota(words), words)
	}
}

// testWriter sends the log lines of a client to the test's output.
type testWriter struct {
	t *testing.T
}

func (w testWriter) Write(line []byte) (int, error) {
	w.t.Log(strings.TrimRight(string(line), "\n"))

	return len(line), nil
}

// noDiscoverer follows nothing that is created.
type noDiscoverer struct{}

func (noDiscoverer) Discover(*Log) ([]NewContract, error) { return nil, nil }
