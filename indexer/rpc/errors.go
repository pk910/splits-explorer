package rpc

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Errors that callers test for with errors.Is.
var (
	// ErrRangeTooLarge: the block range of an eth_getLogs query is wider
	// than the provider allows. Ask for fewer blocks.
	ErrRangeTooLarge = errors.New("rpc: block range too large")
	// ErrTooManyResults: an eth_getLogs query matches more logs, or takes
	// longer, than the provider allows. Ask for fewer blocks.
	ErrTooManyResults = errors.New("rpc: too many results")
	// ErrReverted: an eth_call ended in a revert or another EVM failure.
	ErrReverted = errors.New("rpc: execution reverted")
	// ErrNotFound: the node does not know the block, transaction or receipt.
	ErrNotFound = errors.New("rpc: not found")
	// ErrAddressRequired: the endpoint asked last takes an eth_getLogs
	// query only with an address filter. An error that matches it matches
	// ErrUnavailable too.
	ErrAddressRequired = errors.New("rpc: log query needs an address")
	// ErrUnavailable: no endpoint answered after all attempts.
	ErrUnavailable = errors.New("rpc: no endpoint available")
)

// Error is an error object of a JSON-RPC answer.
type Error struct {
	Method  string
	Code    int
	Message string
	Data    json.RawMessage
	// kind is what the message means, see classify.
	kind errorKind
	// SuggestedFrom and SuggestedTo are the block range a provider proposes
	// together with a "too many results" answer; HasSuggestion tells whether
	// it did.
	SuggestedFrom, SuggestedTo uint64
	HasSuggestion              bool
	// RangeLimit is, on an error matching ErrRangeTooLarge, the number of
	// blocks the node says it takes in one query; zero if it does not say.
	RangeLimit uint64
	// Accepted is, on an error matching ErrRangeTooLarge, the widest block
	// range an endpoint in reach takes at the moment; zero if none is known.
	// It holds for the next query only: a wider endpoint may be back by
	// the one after.
	Accepted uint64
	// needsAddress is set when the node refused a log query because it
	// names no address.
	needsAddress bool
}

func (e *Error) Error() string {
	if detail := dataText(e.Data); detail != "" {
		return fmt.Sprintf("rpc: %s: error %d: %s: %s", e.Method, e.Code, e.Message, detail)
	}

	return fmt.Sprintf("rpc: %s: error %d: %s", e.Method, e.Code, e.Message)
}

// dataText returns the data of an error object if it is a sentence rather
// than bytes. Some nodes put the reason there and keep the message generic:
// the first Gnosis endpoint answers a log query that matches too much with
// the message "invalid params" and the data "Query returned more than 50000
// results. Try with this block range [0x207066e, 0x21648ad]." (measured
// 2026-12-21). Revert data, a hex string, is not text.
func dataText(data json.RawMessage) string {
	var text string
	if len(data) == 0 || json.Unmarshal(data, &text) != nil || strings.HasPrefix(text, "0x") {
		return ""
	}

	if len(text) > 300 {
		text = text[:300]
	}

	return text
}

// Is maps the error onto the sentinel errors of this package.
func (e *Error) Is(target error) bool {
	switch e.kind {
	case kindRange:
		return target == ErrRangeTooLarge
	case kindResults:
		return target == ErrTooManyResults
	case kindRevert:
		return target == ErrReverted
	default:
		return false
	}
}

// NewRangeError returns the error of a source that takes no log query over
// asked blocks but one over accepted blocks; it matches ErrRangeTooLarge.
func NewRangeError(asked, accepted uint64) *Error {
	return &Error{
		Method:   "eth_getLogs",
		Message:  fmt.Sprintf("no endpoint in reach takes a range of %d blocks", asked),
		kind:     kindRange,
		Accepted: accepted,
	}
}

// IsLimit reports whether err says that an eth_getLogs query was too wide
// or matched too much, so that a narrower block range may succeed.
func IsLimit(err error) bool {
	return errors.Is(err, ErrRangeTooLarge) || errors.Is(err, ErrTooManyResults)
}

type errorKind uint8

const (
	// kindOther errors are answers: the request is wrong or the node says
	// no. Asking again or elsewhere does not help.
	kindOther errorKind = iota
	kindRange
	kindResults
	kindRevert
	// kindRetry errors are the endpoint's trouble: rate limits, a node that
	// lags behind, internal errors. Another endpoint or a later try helps.
	kindRetry
	// kindDisabled errors say that the endpoint does not serve the chain or
	// the request at all. Another endpoint helps; a later try does not.
	kindDisabled
)

// addressNeedle is the wording of a node that takes a log query only with
// an address filter.
const addressNeedle = "specify an address"

// messagePattern maps the wording of a provider onto a kind.
type messagePattern struct {
	kind    errorKind
	needle  string // lower case, matched as a substring of the message
	seenAt  string // where the wording comes from
	methods string // "logs", "call" or "" for any method
}

// messagePatterns is the one table of provider wordings. The first match
// wins, so the specific wordings stand before the generic ones.
//
// "measured" entries were seen on 2026-12-21 with the endpoints named; the
// others are taken from the providers' documentation and from other
// indexers, and have not been seen by this code.
var messagePatterns = []messagePattern{
	// Result limits whose long messages also talk about block ranges.
	{kindResults, "query returned more than", "Infura, 'query returned more than 10000 results'", "logs"},
	{kindResults, "log response size exceeded", "Alchemy", "logs"},
	{kindResults, "response size exceeded", "various", "logs"},

	// Block range limits of eth_getLogs.
	{kindRange, "exceeds limit of", "measured: Infura, all chains, 'range 19999 exceeds limit of 10000'", "logs"},
	{kindRange, "block range is too wide", "geth-based public nodes", "logs"},
	{kindRange, "block range too large", "various", "logs"},
	{kindRange, "exceed maximum block range", "measured: Infura (BSC), 'exceed maximum block range 5000'; " +
		"publicnode (Gnosis), 'exceed maximum block range: 50000'", "logs"},
	{kindRange, "max block range", "various", "logs"},
	{kindRange, "maximum block range", "various", "logs"},
	{kindRange, "block range limit", "various", "logs"},
	{kindRange, "range is too large", "various", "logs"},
	{kindRange, "range too large", "various", "logs"},
	{kindRange, "limited to a", "QuickNode, 'eth_getLogs is limited to a 10,000 range'", "logs"},
	{kindRange, "ranges over", "measured: dRPC free plan, code 35 with HTTP status 400, " +
		"'ranges over 100 blocks are not supported on free plan'", "logs"},
	{kindRange, "up to a", "measured: Alchemy free tier, code -32600 with HTTP status 400, " +
		"'you can make eth_getLogs requests with up to a 10 block range'", "logs"},
	{kindRange, "requested too many blocks", "Erigon, Blast API", "logs"},
	{kindRange, "too many blocks", "various", "logs"},
	{kindRange, "blocks distance", "Nethermind-based (Gnosis)", "logs"},
	{kindRange, "eth_getlogs range", "various", "logs"},

	// Result count, response size and query time limits of eth_getLogs.
	{kindResults, "response size should not", "Ankr", "logs"},
	{kindResults, "response is too big", "various", "logs"},
	{kindResults, "response too large", "various", "logs"},
	{kindResults, "too many results", "various", "logs"},
	{kindResults, "too many logs", "various", "logs"},
	{kindResults, "exceeds max results", "geth, 'query exceeds max results 20000'", "logs"},
	{kindResults, "more than 10000", "various", "logs"},
	{kindResults, "query timeout exceeded", "geth, slow filters", "logs"},
	{kindResults, "query timeout", "various", "logs"},
	{kindResults, "request timed out", "various", "logs"},
	{kindResults, "backend response too large", "various", "logs"},

	// EVM failures of eth_call.
	{kindRevert, "execution reverted", "geth and everything derived from it", "call"},
	{kindRevert, "revert", "OpenEthereum, Nethermind ('VM execution error', 'Reverted')", "call"},
	{kindRevert, "invalid opcode", "geth", "call"},
	{kindRevert, "invalid jump", "geth", "call"},
	{kindRevert, "out of gas", "geth", "call"},
	{kindRevert, "stack underflow", "geth", "call"},
	{kindRevert, "stack limit reached", "geth", "call"},
	{kindRevert, "vm execution error", "Nethermind, Erigon", "call"},
	{kindRevert, "bad instruction", "OpenEthereum", "call"},
	{kindRevert, "evm error", "reth", "call"},

	// The endpoint does not serve this.
	{kindDisabled, "not enabled for this app", "Alchemy, a network that is switched off for the key", ""},
	{kindDisabled, "not enough providers", "dRPC, no provider of the plan serves the request", ""},

	// The endpoint's own trouble.
	{kindRetry, addressNeedle, "measured: publicnode (Gnosis) refuses eth_getLogs without an address, " +
		"code -32701; another endpoint may accept it", "logs"},
	{kindRetry, "only the latest", "measured: dRPC free plan (BSC), code -32602, 'only the latest 250 blocks " +
		"are served: fromBlock must be >= ...'; the endpoint still serves recent blocks and other calls", "logs"},
	{kindRetry, "rate limit", "various", ""},
	{kindRetry, "too many requests", "various", ""},
	{kindRetry, "request limit", "various", ""},
	{kindRetry, "limit exceeded", "geth code -32005", ""},
	{kindRetry, "capacity", "Alchemy, 'exceeded its compute units per second capacity'", ""},
	{kindRetry, "header not found", "a node behind a load balancer that lags", ""},
	{kindRetry, "unknown block", "the same, Nethermind and Erigon wording", ""},
	{kindRetry, "block not found", "the same", ""},
	{kindRetry, "after last accepted block", "the same, Avalanche-style", ""},
	{kindRetry, "internal error", "code -32603", ""},
	{kindRetry, "internal server error", "various", ""},
	{kindRetry, "service unavailable", "various", ""},
	{kindRetry, "temporarily unavailable", "various", ""},
	{kindRetry, "try again", "various", ""},
	{kindRetry, "timeout", "various", ""},
	{kindRetry, "timed out", "various", ""},
	{kindRetry, "connection", "various", ""},
	{kindRetry, "overloaded", "various", ""},
}

// Error codes that mean the same on every node.
const (
	codeRevert      = 3      // geth: execution reverted, data holds the reason
	codeLimit       = -32005 // limit exceeded
	codeInternal    = -32603
	codeRateLimited = 429 // some providers put the HTTP status into the code
)

// classify tells what a JSON-RPC error means for a request of a method.
func classify(method string, code int, message string) errorKind {
	lowered := strings.ToLower(message)
	logs := method == "eth_getLogs"
	call := method == "eth_call"

	for i := range messagePatterns {
		pattern := &messagePatterns[i]

		if (pattern.methods == "logs" && !logs) || (pattern.methods == "call" && !call) {
			continue
		}

		if strings.Contains(lowered, pattern.needle) {
			return pattern.kind
		}
	}

	switch {
	case call && code == codeRevert:
		return kindRevert
	case code == codeLimit, code == codeInternal, code == codeRateLimited:
		return kindRetry
	default:
		return kindOther
	}
}

// suggestionPattern finds the block range some providers propose with a
// "too many results" answer: "Try with this block range [0x1, 0xff]."
// (Infura) and "this block range should work: [0x1, 0xff]" (Alchemy).
var suggestionPattern = regexp.MustCompile(`\[\s*(0x[0-9a-fA-F]+)\s*,\s*(0x[0-9a-fA-F]+)\s*\]`)

// limitPattern finds the range limit in the wordings that state it right
// after a fixed phrase: "exceeds limit of 10000" and "exceed maximum block
// range 5000" (Infura), "exceed maximum block range: 50000" (publicnode),
// "ranges over 100 blocks" (dRPC), "up to a 10 block range" (Alchemy),
// "limited to a 10,000 range" (QuickNode).
var limitPattern = regexp.MustCompile(
	`(?i)(?:limit of|maximum block range:?|ranges over|up to a|limited to a) ([0-9][0-9,]*)`)

// statedLimit returns the range limit a refusal states, or zero.
func statedLimit(wording string) uint64 {
	match := limitPattern.FindStringSubmatch(wording)
	if match == nil {
		return 0
	}

	limit, err := strconv.ParseUint(strings.ReplaceAll(match[1], ",", ""), 10, 64)
	if err != nil {
		return 0
	}

	return limit
}

// newError builds the error of an answer.
func newError(method string, code int, message string, data json.RawMessage) *Error {
	// What the error means is looked for in the message and in a textual
	// data field alike.
	wording := message
	if detail := dataText(data); detail != "" {
		wording += " " + detail
	}

	failure := &Error{
		Method:  method,
		Code:    code,
		Message: message,
		Data:    data,
		kind:    classify(method, code, wording),
	}

	if failure.kind == kindRange {
		failure.RangeLimit = statedLimit(wording)
	}

	failure.needsAddress = method == "eth_getLogs" &&
		strings.Contains(strings.ToLower(wording), addressNeedle)

	if failure.kind != kindResults {
		return failure
	}

	match := suggestionPattern.FindStringSubmatch(wording)
	if match == nil {
		return failure
	}

	from, errFrom := strconv.ParseUint(match[1][2:], 16, 64)
	to, errTo := strconv.ParseUint(match[2][2:], 16, 64)

	if errFrom == nil && errTo == nil && from <= to {
		failure.SuggestedFrom, failure.SuggestedTo, failure.HasSuggestion = from, to, true
	}

	return failure
}

// transportError is a failure below JSON-RPC: the connection, the HTTP
// status, or an answer that is not JSON-RPC. It is always worth another try.
type transportError struct {
	endpoint int
	status   int
	reason   string
	// retryAfter is the Retry-After header of a 429 or 503 answer, in
	// seconds, or zero.
	retryAfter int
	// disabled is set when the endpoint said that it does not serve the
	// request at all.
	disabled bool
	// rateLimited is set when the endpoint answered with a JSON-RPC error
	// that is a rate limit; status 429 says the same without it.
	rateLimited bool
	// needsAddress is set when the endpoint refused a log query because it
	// names no address.
	needsAddress bool
	// tooLarge is set when the answer was longer than what is read.
	tooLarge bool
}

// Is lets a caller find out that a log query failed for want of an address.
func (e *transportError) Is(target error) bool {
	return target == ErrAddressRequired && e.needsAddress
}

func (e *transportError) Error() string {
	if e.status != 0 && e.retryAfter > 0 {
		return fmt.Sprintf("rpc: endpoint %d: HTTP status %d: %s (retry after %d s)",
			e.endpoint, e.status, e.reason, e.retryAfter)
	}

	if e.status != 0 {
		return fmt.Sprintf("rpc: endpoint %d: HTTP status %d: %s", e.endpoint, e.status, e.reason)
	}

	return fmt.Sprintf("rpc: endpoint %d: %s", e.endpoint, e.reason)
}
