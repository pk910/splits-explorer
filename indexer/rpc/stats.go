package rpc

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sirupsen/logrus"
)

// EndpointStats is what the client counted for one endpoint since it was
// created, and what it knows about the endpoint now. The endpoint is named
// by its position in the configuration; the URL is not part of it.
type EndpointStats struct {
	Index int
	// Priority and Weight are the endpoint's place among the others.
	Priority, Weight int
	// Requests are the HTTP requests sent, Calls the JSON-RPC calls in
	// them, LogQueries the requests that were an eth_getLogs call.
	Requests, Calls, LogQueries int64
	// Failures are the requests that got no usable answer to every call;
	// RateLimited are those among them the endpoint answered with a rate
	// limit: HTTP status 429, or a JSON-RPC error that says so.
	Failures, RateLimited int64
	// RangeRefusals are the eth_getLogs calls the endpoint refused for the
	// width of their block range. They are answers, not failures.
	RangeRefusals int64
	// Behind counts the log queries that were not sent to the endpoint
	// because it did not have the last block of their range yet.
	Behind int64
	// LogRange is the widest block range the endpoint is asked for in one
	// eth_getLogs query; it means something only if LogRangeKnown is set,
	// which is the case once the endpoint refused a range.
	LogRange      uint64
	LogRangeKnown bool
	// Parked is set while the endpoint is left alone because it said that
	// it does not serve the chain or the request at all, or that its quota
	// is used up. PutAside is set while it is left alone after another
	// failure.
	Parked   bool
	PutAside bool
}

// Since returns the statistics with the counts of the time since earlier
// was taken; what the client knows about the endpoint now stays as it is.
func (s EndpointStats) Since(earlier EndpointStats) EndpointStats {
	s.Requests -= earlier.Requests
	s.Calls -= earlier.Calls
	s.LogQueries -= earlier.LogQueries
	s.Failures -= earlier.Failures
	s.RateLimited -= earlier.RateLimited
	s.RangeRefusals -= earlier.RangeRefusals
	s.Behind -= earlier.Behind

	return s
}

// Fields returns the statistics as fields of a log line. The endpoint is
// named by its position; there is no URL among them.
func (s EndpointStats) Fields() logrus.Fields {
	return logrus.Fields{
		"endpoint":      s.Index,
		"priority":      s.Priority,
		"weight":        s.Weight,
		"requests":      s.Requests,
		"calls":         s.Calls,
		"logQueries":    s.LogQueries,
		"failed":        s.Failures,
		"rateLimited":   s.RateLimited,
		"rangeRefusals": s.RangeRefusals,
		"behind":        s.Behind,
		"logRange":      s.LogRange,
		"logRangeKnown": s.LogRangeKnown,
		"parked":        s.Parked,
		"putAside":      s.PutAside,
	}
}

// StatsReader is implemented by the Client NewClient returns.
type StatsReader interface {
	// EndpointStats returns the statistics of every endpoint, better
	// priorities first.
	EndpointStats() []EndpointStats
}

// counters are the per-endpoint numbers behind EndpointStats.
type counters struct {
	requests, calls, logQueries atomic.Int64
	failures, rateLimited       atomic.Int64
	rangeRefusals, behind       atomic.Int64
}

// sent counts a request that goes out.
func (c *counters) sent(calls []*Call) {
	c.requests.Add(1)
	c.calls.Add(int64(len(calls)))

	if len(calls) == 1 && calls[0].Method == "eth_getLogs" {
		c.logQueries.Add(1)
	}
}

// unanswered counts a request that got no usable answer.
func (c *counters) unanswered(failure *transportError) {
	c.failures.Add(1)

	if failure.status == statusRateLimited || failure.rateLimited {
		c.rateLimited.Add(1)
	}
}

func (c *client) EndpointStats() []EndpointStats {
	now := time.Now()
	out := make([]EndpointStats, 0, len(c.endpoints))

	for _, target := range c.endpoints {
		width, known := target.logRange()

		out = append(out, EndpointStats{
			Index:         target.index,
			Priority:      target.priority,
			Weight:        target.weight,
			Behind:        target.counted.behind.Load(),
			Requests:      target.counted.requests.Load(),
			Calls:         target.counted.calls.Load(),
			LogQueries:    target.counted.logQueries.Load(),
			Failures:      target.counted.failures.Load(),
			RateLimited:   target.counted.rateLimited.Load(),
			RangeRefusals: target.counted.rangeRefusals.Load(),
			LogRange:      width,
			LogRangeKnown: known,
			Parked:        target.isParked(now),
			PutAside:      !target.isParked(now) && target.wait(now) > 0,
		})
	}

	return out
}

// rateLimitWordings are the wordings of messagePatterns that say the
// endpoint was asked too often, as opposed to its other troubles.
var rateLimitWordings = []string{
	"rate limit", "too many requests", "request limit", "limit exceeded", "capacity",
}

// rateLimit reports whether an error that is the endpoint's own trouble is
// a rate limit, by its code or its wording.
func (e *Error) rateLimit() bool {
	if e.kind != kindRetry {
		return false
	}

	if e.Code == codeLimit || e.Code == codeRateLimited {
		return true
	}

	wording := strings.ToLower(e.Message + " " + dataText(e.Data))

	for _, needle := range rateLimitWordings {
		if strings.Contains(wording, needle) {
			return true
		}
	}

	return false
}

// maxQuotedMessage bounds what is taken over from an answer into an error.
const maxQuotedMessage = 200

// refusalMessage returns the message of the first error object in a
// JSON-RPC answer, or nothing.
func refusalMessage(raw []byte) string {
	var answers []wireResponse

	if json.Unmarshal(raw, &answers) != nil {
		var single wireResponse
		if json.Unmarshal(raw, &single) != nil {
			return ""
		}

		answers = []wireResponse{single}
	}

	for i := range answers {
		if answers[i].Error == nil || answers[i].Error.Message == "" {
			continue
		}

		message := answers[i].Error.Message
		if len(message) > maxQuotedMessage {
			message = message[:maxQuotedMessage]
		}

		return message
	}

	return ""
}
