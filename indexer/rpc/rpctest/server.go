// Package rpctest is a fake JSON-RPC node for tests: an HTTP server that
// answers calls from a handler function, counts what it is asked, and can be
// told to fail.
package rpctest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
)

// Error is a JSON-RPC error a handler answers with.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Handler answers one call. It returns the result, which is marshalled to
// JSON (nil becomes null), or an error.
type Handler func(method string, params []json.RawMessage) (result any, failure *Error)

// Server is a fake node.
type Server struct {
	server  *httptest.Server
	handler Handler

	mu sync.Mutex
	// calls counts the calls answered, by method.
	calls map[string]int
	// batches holds the number of calls of each HTTP request answered.
	batches []int
	// requests counts HTTP requests, answered or failed.
	requests int
	// failStatus and failLeft make the next requests fail.
	failStatus int
	failLeft   int
	failHeader http.Header
	failBody   string
	// refuseBatches makes the server answer a batch with one error.
	refuseBatches bool
}

// NewServer starts a fake node. It is closed when the test ends.
func NewServer(t testing.TB, handler Handler) *Server {
	t.Helper()

	fake := &Server{handler: handler, calls: make(map[string]int, 8)}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)

	return fake
}

// URL returns the address of the node.
func (s *Server) URL() string { return s.server.URL }

// Close stops the node; later requests fail to connect.
func (s *Server) Close() { s.server.Close() }

// FailNext makes the next count HTTP requests fail with a status. A count
// below zero fails all requests from now on.
func (s *Server) FailNext(count, status int, header http.Header, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.failLeft, s.failStatus, s.failHeader, s.failBody = count, status, header, body
}

// RefuseBatches makes the node answer every batch with a single error.
func (s *Server) RefuseBatches(refuse bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.refuseBatches = refuse
}

// Calls returns how many calls of a method were answered.
func (s *Server) Calls(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.calls[method]
}

// Requests returns the number of HTTP requests received.
func (s *Server) Requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.requests
}

// Batches returns the number of calls in each answered HTTP request.
func (s *Server) Batches() []int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]int(nil), s.batches...)
}

type wireRequest struct {
	ID     json.RawMessage   `json:"id"`
	Method string            `json:"method"`
	Params []json.RawMessage `json:"params"`
}

type wireResponse struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

func (s *Server) serve(writer http.ResponseWriter, request *http.Request) {
	body, err := io.ReadAll(request.Body)
	if err != nil {
		http.Error(writer, "read", http.StatusBadRequest)

		return
	}

	s.mu.Lock()
	s.requests++

	if s.failLeft != 0 {
		if s.failLeft > 0 {
			s.failLeft--
		}

		status, header, failBody := s.failStatus, s.failHeader, s.failBody
		s.mu.Unlock()

		for name, values := range header {
			writer.Header()[name] = values
		}

		writer.WriteHeader(status)
		_, _ = writer.Write([]byte(failBody))

		return
	}

	refuse := s.refuseBatches
	s.mu.Unlock()

	var (
		calls []wireRequest
		batch bool
	)

	if len(body) > 0 && body[0] == '[' {
		batch = true
		err = json.Unmarshal(body, &calls)
	} else {
		var single wireRequest

		err = json.Unmarshal(body, &single)
		calls = []wireRequest{single}
	}

	if err != nil {
		http.Error(writer, "not JSON-RPC", http.StatusBadRequest)

		return
	}

	writer.Header().Set("Content-Type", "application/json")

	if batch && refuse {
		_ = json.NewEncoder(writer).Encode(wireResponse{
			Version: "2.0", ID: json.RawMessage("null"),
			Error: &Error{Code: -32600, Message: "batch requests are not supported"},
		})

		return
	}

	responses := make([]wireResponse, 0, len(calls))

	for _, call := range calls {
		result, failure := s.handler(call.Method, call.Params)
		response := wireResponse{Version: "2.0", ID: call.ID, Error: failure}

		if failure == nil {
			encoded, err := json.Marshal(result)
			if err != nil {
				http.Error(writer, "handler result: "+err.Error(), http.StatusInternalServerError)

				return
			}

			response.Result = encoded
		}

		responses = append(responses, response)
	}

	s.mu.Lock()
	s.batches = append(s.batches, len(calls))

	for _, call := range calls {
		s.calls[call.Method]++
	}
	s.mu.Unlock()

	// Answer a batch back to front: the client must match answers by id.
	if batch {
		for i, j := 0, len(responses)-1; i < j; i, j = i+1, j-1 {
			responses[i], responses[j] = responses[j], responses[i]
		}

		_ = json.NewEncoder(writer).Encode(responses)

		return
	}

	_ = json.NewEncoder(writer).Encode(responses[0])
}

// Quantity formats a number the way JSON-RPC does.
func Quantity(value uint64) string {
	return "0x" + strconv.FormatUint(value, 16)
}
