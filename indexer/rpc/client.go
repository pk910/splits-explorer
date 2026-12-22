package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/sirupsen/logrus"
)

// Client talks to the nodes of one chain.
type Client interface {
	// Start prepares the client. It does not talk to the endpoints.
	Start(ctx context.Context) error
	// Stop closes idle connections.
	Stop() error

	// Do sends calls, in batches where there are several. It returns an
	// error only if the calls could not be made at all; the outcome of each
	// call is in its Err field.
	Do(ctx context.Context, calls ...*Call) error

	// ChainID returns eth_chainId.
	ChainID(ctx context.Context) (uint64, error)
	// BlockByNumber returns the header fields of a block, or ErrNotFound.
	BlockByNumber(ctx context.Context, number uint64) (*Block, error)
	// BlockByTag returns the block a tag points at, or ErrNotFound.
	BlockByTag(ctx context.Context, tag BlockTag) (*Block, error)
	// BlocksByNumber returns the blocks of the given numbers, in the same
	// order, fetched in batches. A block the node does not know is an
	// error wrapping ErrNotFound.
	BlocksByNumber(ctx context.Context, numbers []uint64) ([]*Block, error)
	// Logs returns eth_getLogs. Errors that say the query was too wide
	// match ErrRangeTooLarge or ErrTooManyResults.
	Logs(ctx context.Context, filter *LogFilter) ([]Log, error)
	// TransactionByHash returns a transaction, or ErrNotFound.
	TransactionByHash(ctx context.Context, hash []byte) (*Transaction, error)
	// TransactionReceipt returns a receipt, or ErrNotFound.
	TransactionReceipt(ctx context.Context, hash []byte) (*Receipt, error)
	// CallContract runs eth_call at the latest block and returns the return
	// data. A revert matches ErrReverted.
	CallContract(ctx context.Context, to, data []byte) ([]byte, error)
}

// Call is one JSON-RPC call.
type Call struct {
	Method string
	Params []any
	// Result is what the answer's result is decoded into; nil discards it.
	Result any
	// Err is the outcome: nil, an *Error of the node, or a decoding error.
	Err error
	// null is set when the node answered with a JSON null result.
	null bool
	// by is the endpoint that answered.
	by *endpoint
}

const (
	// maxResponseBytes is the largest answer that is read. maxLogBytes is
	// the largest answer to a log query: a larger one is refused as one
	// with too many results, so that its caller asks for fewer blocks. The
	// logs of one block fit it many times over.
	maxResponseBytes = 256 << 20
	maxLogBytes      = 32 << 20
	// An endpoint that failed is left alone for coolDownBase, twice as long
	// after every further failure in a row, at most coolDownMax. Measured
	// on 2026-12-21: Infura answers over its rate with status 429 and no
	// Retry-After header, and is back within a second.
	coolDownBase  = time.Second
	coolDownMax   = 2 * time.Minute
	maxRetryAfter = 30 * time.Second
	// maxWait bounds how long a request waits for a failed endpoint to be
	// usable again before it tries it anyway.
	maxWait = 15 * time.Second
	// parkFor is how long an endpoint is left alone after it said that it
	// does not serve the chain or the request at all, or that its quota is
	// used up: asking again soon gets the same answer.
	parkFor = 15 * time.Minute
	// statusRateLimited is the HTTP status of an endpoint that was asked
	// too often.
	statusRateLimited = http.StatusTooManyRequests
	// logPatience is how long a log query waits for an endpoint that failed
	// before it goes to one that is usable now. Endpoints differ by orders
	// of magnitude in the block range they accept, and a rate limit is over
	// within a second: waiting for the wide endpoint is cheaper than asking
	// a narrow one for a fraction of the range. Measured on BSC, 2026-12-21:
	// after four rate-limit answers in a row the endpoint that takes 5,000
	// blocks was 8 to 16 seconds from usable, and with a patience of 5
	// seconds the queries went to a fallback that takes 10 blocks each, 8
	// requests for 40 blocks.
	logPatience = 30 * time.Second
)

// endpoint is one node with its own rate limit and health.
type endpoint struct {
	// index is the endpoint's position in the configuration.
	index    int
	url      string
	priority int
	weight   int
	limiter  *limiter

	// turn is the endpoint's standing in the weighted rotation of its
	// priority; the client's turns mutex guards it.
	turn int
	// height is the highest block the endpoint is known to have.
	height atomic.Uint64

	mu sync.Mutex
	// failures counts consecutive failures; until is when the endpoint may
	// be used again. parked is set while the endpoint is left alone because
	// it does not serve the request at all.
	failures int
	until    time.Time
	parked   bool

	// What this endpoint accepts as the block range of one eth_getLogs
	// query. Providers and plans differ (10,000 blocks, 100, 10), so the
	// range is learned and kept for each endpoint on its own.
	//
	// logWidth is the widest range the endpoint is asked for; zero means it
	// never refused one. logGood is the widest range that worked since the
	// last refusal and logTooWide the narrowest one it refused. A range
	// limit is a fixed number, so the width closes in on it instead of
	// running into it again and again.
	logWidth   uint64
	logGood    uint64
	logTooWide uint64

	counted counters
}

// saw takes in that the endpoint has a block.
func (e *endpoint) saw(block uint64) {
	for {
		known := e.height.Load()
		if block <= known || e.height.CompareAndSwap(known, block) {
			return
		}
	}
}

// takesLogs reports whether the endpoint is asked for a log query over
// asked blocks.
func (e *endpoint) takesLogs(asked uint64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.logTooWide != 0 && asked >= e.logTooWide {
		return false
	}

	return e.logWidth == 0 || asked <= e.logWidth
}

// logRange returns the widest range the endpoint is asked for, and whether
// a limit is known at all.
func (e *endpoint) logRange() (width uint64, known bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.logTooWide == 1 {
		return 0, true
	}

	return e.logWidth, e.logWidth != 0
}

// logsAccepted takes in that a log query over asked blocks worked: the
// width grows by a quarter, but only half the way towards a width that is
// known to be refused, and not at all once that is close.
func (e *endpoint) logsAccepted(asked uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.logGood = max(e.logGood, asked)

	// No limit known, or a range narrower than the endpoint would take,
	// which says nothing about wider ones.
	if e.logWidth == 0 || asked < e.logWidth {
		return
	}

	gap := e.logTooWide - min(e.logWidth, e.logTooWide)
	if gap <= max(e.logWidth/8, 1) {
		return
	}

	e.logWidth = min(e.logWidth+e.logWidth/4+1, e.logWidth+gap/2)
}

// logsRefused takes in that the endpoint refused a log query over asked
// blocks for its width: to the limit it stated, if it stated one below the
// range asked for, otherwise back to the widest range that worked, or to
// half. It returns the new width.
func (e *endpoint) logsRefused(asked, stated uint64) uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()

	if stated != 0 && stated < asked {
		e.logTooWide = stated + 1
		e.logGood = min(e.logGood, stated)
		e.logWidth = stated

		return e.logWidth
	}

	if e.logTooWide == 0 || asked < e.logTooWide {
		e.logTooWide = asked
	}

	if e.logGood >= asked {
		e.logGood = 0
	}

	e.logWidth = max(asked/2, e.logGood, 1)

	return e.logWidth
}

// wait returns how long the endpoint is still put aside.
func (e *endpoint) wait(now time.Time) time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()

	return max(e.until.Sub(now), 0)
}

func (e *endpoint) succeeded() {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.failures = 0
	e.until = time.Time{}
	e.parked = false
}

// park puts the endpoint aside for parkFor.
func (e *endpoint) park(now time.Time) time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.failures++
	e.until = now.Add(parkFor)
	e.parked = true

	return parkFor
}

func (e *endpoint) isParked(now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()

	return e.parked && e.until.After(now)
}

// failed puts the endpoint aside for a while, longer after each failure in
// a row, or for as long as the node asked.
func (e *endpoint) failed(now time.Time, base, retryAfter time.Duration) time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()

	pause := base << min(e.failures, 8)
	pause = min(pause, coolDownMax)

	if retryAfter > 0 {
		pause = min(retryAfter, maxRetryAfter)
	}

	e.failures++
	e.until = now.Add(pause)

	return pause
}

type client struct {
	log       logrus.FieldLogger
	cfg       Config
	http      *http.Client
	endpoints []*endpoint
	// turns guards the turn of every endpoint.
	turns sync.Mutex
	// coolDown is coolDownBase and patience logPatience; tests shorten them.
	coolDown time.Duration
	patience time.Duration
	// maxLogBytes is the largest answer to a log query that is read; tests
	// lower it.
	maxLogBytes int

	// requests counts the HTTP requests sent, calls the JSON-RPC calls in
	// them, failures the requests no endpoint answered usably.
	requests, calls, failures atomic.Int64
}

var (
	_ Client      = (*client)(nil)
	_ StatsReader = (*client)(nil)
)

// NewClient returns a client for the configured endpoints.
func NewClient(log logrus.FieldLogger, cfg *Config) (Client, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	resolved := cfg.withDefaults()

	created := &client{
		log: log.WithField("package", "rpc"),
		cfg: resolved,
		http: &http.Client{
			Timeout: resolved.Timeout,
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				DialContext:           (&net.Dialer{Timeout: 15 * time.Second}).DialContext,
				MaxIdleConns:          16,
				MaxIdleConnsPerHost:   8,
				IdleConnTimeout:       90 * time.Second,
				TLSHandshakeTimeout:   15 * time.Second,
				ResponseHeaderTimeout: resolved.Timeout,
			},
		},
		endpoints:   make([]*endpoint, 0, len(resolved.Endpoints)),
		coolDown:    coolDownBase,
		patience:    logPatience,
		maxLogBytes: maxLogBytes,
	}

	for i, configured := range resolved.Endpoints {
		created.endpoints = append(created.endpoints, &endpoint{
			index:    i,
			url:      configured.URL.URL(),
			priority: configured.Priority,
			weight:   configured.Weight,
			limiter:  newLimiter(resolved.RequestsPerSecond),
		})
	}

	// Better priorities first; every list of endpoints below keeps that
	// order.
	sort.SliceStable(created.endpoints, func(i, j int) bool {
		return created.endpoints[i].priority < created.endpoints[j].priority
	})

	return created, nil
}

func (c *client) Start(_ context.Context) error {
	c.log.WithFields(logrus.Fields{
		"endpoints":         len(c.endpoints),
		"requestsPerSecond": c.cfg.RequestsPerSecond,
	}).Debug("rpc client ready")

	return nil
}

func (c *client) Stop() error {
	c.http.CloseIdleConnections()

	for _, stats := range c.EndpointStats() {
		c.log.WithFields(stats.Fields()).Info("rpc endpoint statistics")
	}

	c.log.WithFields(logrus.Fields{
		"requests": c.requests.Load(),
		"calls":    c.calls.Load(),
		"failed":   c.failures.Load(),
	}).Info("rpc client stopped")

	return nil
}

// Do sends the calls in chunks of at most MaxBatchSize.
func (c *client) Do(ctx context.Context, calls ...*Call) error {
	for start := 0; start < len(calls); start += c.cfg.MaxBatchSize {
		end := min(start+c.cfg.MaxBatchSize, len(calls))

		if err := c.send(ctx, calls[start:end]); err != nil {
			return err
		}
	}

	return nil
}

// send makes one HTTP request succeed: it walks the endpoints in order of
// preference and leaves out those that failed recently. When all of them
// are put aside it waits for the first to come back. That wait is the
// back-off: it doubles with every failure in a row.
func (c *client) send(ctx context.Context, calls []*Call) error {
	var last error

	for attempt := 0; attempt < c.cfg.MaxAttempts; attempt++ {
		targets, wait := c.candidates()
		if wait > 0 {
			if err := sleep(ctx, wait); err != nil {
				return err
			}
		}

		for _, target := range targets {
			err := c.exchange(ctx, target, calls)
			if err == nil {
				target.succeeded()

				return nil
			}

			if ctx.Err() != nil {
				return ctx.Err()
			}

			last = err
			failedAt := attempt + 1

			// An endpoint that answered part of a batch made progress:
			// only the rest is asked again, and the attempts start over.
			var partial *partialError
			if errors.As(err, &partial) {
				calls = partial.remaining
				attempt = -1
			}

			c.putAside(target, err, calls, failedAt)

			if partial != nil {
				break
			}
		}
	}

	return fmt.Errorf("%w: %s after %d attempts: %w", ErrUnavailable, calls[0].Method, c.cfg.MaxAttempts, last)
}

// putAside records the failure of an endpoint: it is left alone for a
// while, or parked if it said that it does not serve the request at all.
func (c *client) putAside(target *endpoint, err error, calls []*Call, attempt int) {
	var (
		retryAfter time.Duration
		pause      time.Duration
		transport  *transportError
	)

	if errors.As(err, &transport) {
		retryAfter = time.Duration(transport.retryAfter) * time.Second
	}

	if transport != nil && transport.disabled {
		pause = target.park(time.Now())
	} else {
		pause = target.failed(time.Now(), c.coolDown, retryAfter)
	}

	c.log.WithFields(logrus.Fields{
		"endpoint": target.index,
		"method":   calls[0].Method,
		"calls":    len(calls),
		"attempt":  attempt,
		"pause":    pause.String(),
	}).WithError(err).Warn("rpc endpoint failed")
}

// byPriority cuts a list of endpoints into its priorities, best first.
func byPriority(targets []*endpoint) [][]*endpoint {
	groups := make([][]*endpoint, 0, 2)

	for start := 0; start < len(targets); {
		end := start + 1
		for end < len(targets) && targets[end].priority == targets[start].priority {
			end++
		}

		groups = append(groups, targets[start:end])
		start = end
	}

	return groups
}

// inTurn orders endpoints for one request: the better priority first, and
// within a priority the endpoint whose turn it is, then the others. The
// turns go round by weight, interleaved: of two endpoints with weights 3
// and 1 the first is ahead three times out of four, never three times in a
// row more often than that takes. Endpoints that are not in the list take
// no turn, so those that are share the requests by their weights.
func (c *client) inTurn(targets []*endpoint) []*endpoint {
	c.turns.Lock()
	defer c.turns.Unlock()

	out := make([]*endpoint, 0, len(targets))

	for _, group := range byPriority(targets) {
		if len(group) == 1 {
			out = append(out, group[0])

			continue
		}

		total := 0
		first := group[0]

		for _, target := range group {
			target.turn += target.weight
			total += target.weight

			if target.turn > first.turn {
				first = target
			}
		}

		first.turn -= total

		rest := make([]*endpoint, 0, len(group)-1)

		for _, target := range group {
			if target != first {
				rest = append(rest, target)
			}
		}

		sort.SliceStable(rest, func(i, j int) bool { return rest[i].turn > rest[j].turn })

		out = append(append(out, first), rest...)
	}

	return out
}

// candidates lists the endpoints to try now, in the order of inTurn, without
// those that failed recently. If that leaves none, it returns the ones that
// merely failed, or all of them if every endpoint is parked, and how long
// to wait before the first may be used again, with a little extra so that
// parallel callers do not come back together.
func (c *client) candidates() (targets []*endpoint, wait time.Duration) {
	now := time.Now()
	usable := make([]*endpoint, 0, len(c.endpoints))
	failed := make([]*endpoint, 0, len(c.endpoints))

	for _, candidate := range c.endpoints {
		switch {
		case candidate.wait(now) == 0:
			usable = append(usable, candidate)
		case !candidate.isParked(now):
			failed = append(failed, candidate)
		}
	}

	if len(usable) > 0 {
		return c.inTurn(usable), 0
	}

	if len(failed) == 0 {
		failed = c.endpoints
	}

	shortest := time.Duration(-1)

	for _, candidate := range failed {
		if remaining := candidate.wait(now); shortest < 0 || remaining < shortest {
			shortest = remaining
		}
	}

	shortest = min(shortest, maxWait)

	return failed, shortest + time.Duration(rand.Int64N(int64(shortest)/4+1))
}

// logCandidates lists the endpoints a log query may go to: those usable
// now or within logPatience, and if there are none, the ones candidates
// returns.
func (c *client) logCandidates() []*endpoint {
	now := time.Now()
	near := make([]*endpoint, 0, len(c.endpoints))

	for _, candidate := range c.endpoints {
		if candidate.wait(now) <= c.patience {
			near = append(near, candidate)
		}
	}

	if len(near) > 0 {
		return near
	}

	targets, _ := c.candidates()

	return targets
}

// logs makes one eth_getLogs call over asked blocks that end at block to.
//
// The call goes to the best priority that has an endpoint in reach. Each
// endpoint has its own range limit: within the priority the call goes round
// by weight among the endpoints that take the range, a refusal for the width
// narrows that endpoint alone, and if no endpoint of the priority takes the
// range, the outcome of the call is an error matching ErrRangeTooLarge whose
// Accepted field is the widest range one of them takes. A wide range is
// thus never sent to a narrow endpoint twice, and a narrow endpoint takes
// part as soon as the ranges asked for fit it.
//
// An endpoint is asked only if it has block to: one that lags behind the
// endpoint that named the block would answer with the logs it has, and
// nothing in its answer would tell. An endpoint that is not known to have
// the block is asked for its block number first, and left out of this call
// if it is behind.
//
// When every endpoint of a priority failed, the next priority is asked.
func (c *client) logs(ctx context.Context, call *Call, asked, to uint64) error {
	var (
		last    error
		refusal *Error
	)

	for attempt := 0; attempt < c.cfg.MaxAttempts; attempt++ {
		refused, behind := false, false

		for position, group := range byPriority(c.logCandidates()) {
			able := make([]*endpoint, 0, len(group))

			var accepted uint64

			for _, target := range group {
				if target.takesLogs(asked) {
					able = append(able, target)

					continue
				}

				width, _ := target.logRange()
				accepted = max(accepted, width)
			}

			// A worse priority that does not take the range is no reason
			// to narrow it while endpoints of a better one that do are in
			// reach: they failed just now, and the next attempt waits for
			// them.
			if len(able) == 0 && position > 0 {
				break
			}

			if len(able) == 0 {
				if refusal == nil {
					refusal = NewRangeError(asked, 0)
				}

				refusal.Accepted = accepted
				call.Err = refusal

				return nil
			}

			// Those that can be asked now come before those that are still
			// put aside; among each the turns decide.
			now := time.Now()
			ready := make([]*endpoint, 0, len(able))
			waiting := make([]*endpoint, 0, len(able))

			for _, target := range able {
				if target.wait(now) == 0 {
					ready = append(ready, target)
				} else {
					waiting = append(waiting, target)
				}
			}

			for _, target := range append(c.inTurn(ready), waiting...) {
				if pause := min(target.wait(time.Now()), maxWait); pause > 0 {
					if err := sleep(ctx, pause); err != nil {
						return err
					}
				}

				has, err := c.reaches(ctx, target, to)
				if err == nil && !has {
					behind = true
					last = &transportError{endpoint: target.index, reason: fmt.Sprintf(
						"is behind: its newest block is %d, asked for logs up to block %d", target.height.Load(), to)}

					target.counted.behind.Add(1)

					continue
				}

				if err == nil {
					err = c.exchange(ctx, target, []*Call{call})
				}

				if err != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}

					last = err

					c.putAside(target, err, []*Call{call}, attempt+1)

					continue
				}

				target.succeeded()

				if !errors.As(call.Err, &refusal) || refusal.kind != kindRange {
					if call.Err == nil {
						target.logsAccepted(asked)
					}

					return nil
				}

				refused = true

				target.counted.rangeRefusals.Add(1)

				c.log.WithFields(logrus.Fields{
					"endpoint": target.index,
					"asked":    asked,
					"width":    target.logsRefused(asked, refusal.RangeLimit),
				}).WithError(refusal).Debug("rpc endpoint refused the block range of a log query")
			}

			// The endpoints that refused are out of the next round, which
			// starts with the best priority again.
			if refused {
				break
			}
		}

		switch {
		case refused:
			// A round that ended in refusals is no failed attempt.
			attempt--
		case behind:
			// Give the endpoints that lag a moment to catch up.
			if err := sleep(ctx, c.coolDown); err != nil {
				return err
			}
		}
	}

	return fmt.Errorf("%w: %s after %d attempts: %w", ErrUnavailable, call.Method, c.cfg.MaxAttempts, last)
}

// reaches tells whether an endpoint has a block. With one endpoint there is
// nothing to compare: the block it was asked about is one it named itself.
func (c *client) reaches(ctx context.Context, target *endpoint, block uint64) (bool, error) {
	if len(c.endpoints) == 1 || target.height.Load() >= block {
		return true, nil
	}

	var latest hexUint

	probe := &Call{Method: "eth_blockNumber", Result: &latest}
	if err := c.exchange(ctx, target, []*Call{probe}); err != nil {
		return false, err
	}

	// A node that does not say where it stands is asked all the same.
	if answered := probe.Err == nil && !probe.null; !answered {
		return true, nil
	}

	target.saw(latest.value)

	return latest.value >= block, nil
}

func sleep(ctx context.Context, pause time.Duration) error {
	timer := time.NewTimer(pause)
	defer timer.Stop()

	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// wireRequest and wireResponse are the JSON-RPC 2.0 envelopes.
type wireRequest struct {
	Version string `json:"jsonrpc"`
	ID      int    `json:"id"`
	Method  string `json:"method"`
	Params  []any  `json:"params"`
}

type wireError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type wireResponse struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *wireError      `json:"error"`
}

// exchange posts the calls to one endpoint and fills in their outcome. It
// returns an error if the endpoint did not give a usable answer to every
// call, including answers that say "ask again" (rate limits, a lagging
// node); the calls are then untouched and can be sent elsewhere.
func (c *client) exchange(ctx context.Context, target *endpoint, calls []*Call) error {
	err := c.converse(ctx, target, calls)

	// Every failure of a request that went out is a transportError.
	var failure *transportError
	if errors.As(err, &failure) {
		target.counted.unanswered(failure)
	}

	return err
}

func (c *client) converse(ctx context.Context, target *endpoint, calls []*Call) error {
	if err := target.limiter.Wait(ctx, len(calls)); err != nil {
		return err
	}

	body, err := encodeCalls(calls)
	if err != nil {
		return err
	}

	c.requests.Add(1)
	c.calls.Add(int64(len(calls)))
	target.counted.sent(calls)

	limit := maxResponseBytes
	if len(calls) == 1 && calls[0].Method == "eth_getLogs" {
		limit = c.maxLogBytes
	}

	raw, err := c.post(ctx, target, body, limit)
	var oversized *transportError
	if errors.As(err, &oversized) && oversized.tooLarge && limit == c.maxLogBytes {
		calls[0].Err, calls[0].null, calls[0].by = &Error{
			Method:  "eth_getLogs",
			Message: fmt.Sprintf("the answer is larger than %d bytes", limit),
			kind:    kindResults,
		}, false, target

		return nil
	}

	if err != nil {
		c.failures.Add(1)

		return err
	}

	responses, answered, err := decodeResponses(target.index, raw, len(calls))
	if err != nil {
		return err
	}

	// An answer that says "ask again" (a rate limit, a lagging node) is no
	// answer to its call.
	failures := make([]*Error, len(calls))

	var refusal *Error

	for i, response := range responses {
		if !answered[i] || response.Error == nil {
			continue
		}

		failure := newError(calls[i].Method, response.Error.Code, response.Error.Message, response.Error.Data)
		if failure.kind == kindRetry || failure.kind == kindDisabled {
			answered[i] = false
			refusal = failure

			continue
		}

		failures[i] = failure
	}

	remaining := make([]*Call, 0, len(calls))

	for i, response := range responses {
		call := calls[i]

		if !answered[i] {
			remaining = append(remaining, call)

			continue
		}

		call.Err, call.null, call.by = nil, false, target

		switch {
		case failures[i] != nil:
			call.Err = failures[i]
		case isNull(response.Result):
			call.null = true
		case call.Result != nil:
			if err := json.Unmarshal(response.Result, call.Result); err != nil {
				call.Err = fmt.Errorf("rpc: %s: decode result: %w", call.Method, err)
			}
		}
	}

	if len(remaining) == 0 {
		return nil
	}

	reason := "calls of a batch were not answered"
	if refusal != nil {
		reason = refusal.Error()
	}

	failure := &transportError{endpoint: target.index, reason: reason}
	failure.disabled = refusal != nil && refusal.kind == kindDisabled
	failure.rateLimited = refusal != nil && refusal.rateLimit()
	failure.needsAddress = refusal != nil && refusal.needsAddress

	// Nothing answered: the whole request goes to the next endpoint.
	if len(remaining) == len(calls) {
		return failure
	}

	return &partialError{transportError: failure, remaining: remaining}
}

// partialError is the failure of a batch of which an endpoint answered a
// part. The answered calls are filled in; remaining are the others.
//
// Infura answers a batch that runs into its rate limit this way: the calls
// it still served, and for each of the others a bare
// {"code":-32005,"message":"Too Many Requests"} without an id (measured on
// BSC, 2026-12-21). Asking for the whole batch again never ends when the
// batch alone is more than the limit allows.
type partialError struct {
	*transportError
	remaining []*Call
}

func (e *partialError) Unwrap() error { return e.transportError }

func isNull(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)

	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

func encodeCalls(calls []*Call) ([]byte, error) {
	requests := make([]wireRequest, 0, len(calls))

	for i, call := range calls {
		params := call.Params
		if params == nil {
			params = []any{}
		}

		requests = append(requests, wireRequest{Version: "2.0", ID: i + 1, Method: call.Method, Params: params})
	}

	var (
		body []byte
		err  error
	)

	// A single call goes out as an object: not every node accepts batches.
	if len(requests) == 1 {
		body, err = json.Marshal(requests[0])
	} else {
		body, err = json.Marshal(requests)
	}

	if err != nil {
		return nil, fmt.Errorf("rpc: encode request: %w", err)
	}

	return body, nil
}

// post sends a body and returns the answer's body. Its errors name the
// endpoint by index and never carry the URL: the error of net/http is
// unwrapped to its cause, which has none.
func (c *client) post(ctx context.Context, target *endpoint, body []byte, limit int) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target.url, bytes.NewReader(body))
	if err != nil {
		return nil, &transportError{endpoint: target.index, reason: "cannot build the request"}
	}

	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")

	response, err := c.http.Do(request)
	if err != nil {
		return nil, &transportError{endpoint: target.index, reason: causeOf(err)}
	}

	defer func() { _ = response.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(response.Body, int64(limit)+1))
	if err != nil {
		return nil, &transportError{endpoint: target.index, reason: "read answer: " + causeOf(err)}
	}

	if len(raw) > limit {
		return nil, &transportError{endpoint: target.index, reason: "answer is too large", tooLarge: true}
	}

	// Nodes answer JSON-RPC errors with status 200, some with 4xx or 5xx
	// and a JSON-RPC body. A body that is JSON-RPC is always looked at;
	// anything else with a bad status is the endpoint's failure.
	// The plan's quota is used up: every request gets this answer until
	// the quota is renewed, whatever the body says.
	if response.StatusCode == http.StatusPaymentRequired {
		reason := "quota used up"
		if message := refusalMessage(raw); message != "" {
			reason += ": " + message
		}

		return nil, &transportError{
			endpoint: target.index,
			status:   response.StatusCode,
			reason:   reason,
			disabled: true,
		}
	}

	if response.StatusCode != http.StatusOK && !looksLikeJSONRPC(raw) {
		retryAfter, _ := strconv.Atoi(response.Header.Get("Retry-After"))

		return nil, &transportError{
			endpoint:   target.index,
			status:     response.StatusCode,
			reason:     http.StatusText(response.StatusCode),
			retryAfter: max(retryAfter, 0),
			// The key is wrong or the path does not exist: the same answer
			// comes for every request.
			disabled: response.StatusCode == http.StatusUnauthorized ||
				response.StatusCode == http.StatusForbidden ||
				response.StatusCode == http.StatusNotFound,
		}
	}

	if response.StatusCode == statusRateLimited {
		retryAfter, _ := strconv.Atoi(response.Header.Get("Retry-After"))

		// The node's own words tell a rate that is over within a second
		// from a quota that is used up for the day or the month. They are
		// there only if the body is JSON-RPC: measured on 2026-12-21, the
		// first endpoints of Arbitrum, Base, BSC and Optimism answered 429
		// with a body that is not, at two requests a second.
		reason := "rate limited"
		if message := refusalMessage(raw); message != "" {
			reason += ": " + message
		}

		return nil, &transportError{
			endpoint:   target.index,
			status:     response.StatusCode,
			reason:     reason,
			retryAfter: max(retryAfter, 0),
		}
	}

	return raw, nil
}

// causeOf describes a transport error without the request URL.
func causeOf(err error) string {
	var urlError *url.Error
	if errors.As(err, &urlError) {
		err = urlError.Err
	}

	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	}

	var netError net.Error
	if errors.As(err, &netError) && netError.Timeout() {
		return "timeout"
	}

	// A name lookup error names the host, which can hold a key.
	var dnsError *net.DNSError
	if errors.As(err, &dnsError) {
		return "name lookup failed"
	}

	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno.Error()
	}

	var opError *net.OpError
	if errors.As(err, &opError) {
		return opError.Op + " failed"
	}

	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "connection closed"
	}

	return "request failed"
}

func looksLikeJSONRPC(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return false
	}

	return bytes.Contains(trimmed, []byte(`"jsonrpc"`))
}

// decodeResponses matches the answers to the calls by id and returns them
// in the order of the calls, with a mark for every call that has one. In
// the answer to a batch, elements without an id are refusals that cannot be
// told apart; the calls they belong to are the ones left unmarked.
func decodeResponses(index int, raw []byte, count int) ([]wireResponse, []bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, nil, &transportError{endpoint: index, reason: "empty answer"}
	}

	var answers []wireResponse

	batch := trimmed[0] == '['

	if batch {
		if err := json.Unmarshal(trimmed, &answers); err != nil {
			return nil, nil, &transportError{endpoint: index, reason: "answer is not JSON-RPC"}
		}
	} else {
		var single wireResponse
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return nil, nil, &transportError{endpoint: index, reason: "answer is not JSON-RPC"}
		}

		// One error object for a whole batch: the node refused the batch.
		if count > 1 {
			reason := "one answer for a batch"
			if single.Error != nil {
				reason = fmt.Sprintf("batch refused: error %d: %s", single.Error.Code, single.Error.Message)
			}

			return nil, nil, &transportError{endpoint: index, reason: reason}
		}

		// A node that cannot parse the request answers with a null id.
		if isNull(single.ID) {
			single.ID = json.RawMessage("1")
		}

		answers = []wireResponse{single}
	}

	ordered := make([]wireResponse, count)
	seen := make([]bool, count)
	found := 0

	for i := range answers {
		if batch && isNull(answers[i].ID) && answers[i].Result == nil {
			continue
		}

		var id int
		if err := json.Unmarshal(answers[i].ID, &id); err != nil || id < 1 || id > count || seen[id-1] {
			return nil, nil, &transportError{endpoint: index, reason: "answer with an unexpected id"}
		}

		if answers[i].Error == nil && answers[i].Result == nil {
			return nil, nil, &transportError{endpoint: index, reason: "answer without result"}
		}

		ordered[id-1] = answers[i]
		seen[id-1] = true
		found++
	}

	if found == 0 || (!batch && found < count) {
		return nil, nil, &transportError{endpoint: index, reason: "answer is missing calls"}
	}

	return ordered, seen, nil
}
