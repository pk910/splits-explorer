package hints

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/engine"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
)

const testToken = "test-token-of-the-receiver-0123456789"

func addr(n uint32) []byte {
	out := make([]byte, 20)
	binary.BigEndian.PutUint32(out[16:], n)

	return out
}

func hexOf(n uint32) string { return "0x" + hex.EncodeToString(addr(n)) }

type noTokens struct{}

func (noTokens) Token(context.Context, []byte) (*splitspb.Token, error) { return nil, nil }

// seedAccount writes the head of an address of the given type that has a
// total in each of the tokens.
func seedAccount(t *testing.T, st store.Store, address []byte, kind splitspb.AccountType, tokens ...[]byte) {
	t.Helper()

	ctx := context.Background()

	account, err := ledger.Load(ctx, engine.NewReader(st), 1, address)
	require.NoError(t, err)

	account.SetInfo(&splitspb.Account{Type: kind})

	for _, token := range tokens {
		require.NoError(t, account.UpdateTotal(ctx, token, 5, func(total *splitspb.Total) {
			total.Distributed = []byte{1}
		}))
	}

	outputs, err := account.Files(ctx, noTokens{}, nil)
	require.NoError(t, err)

	for i := range outputs {
		require.NoError(t, journal.Apply(ctx, st, &outputs[i]))
	}
}

// world is the receiver and a public endpoint as the tests need them.
type world struct {
	mu sync.Mutex
	// queue are the rows of the receiver; acked is the id up to which it
	// was told to remove them.
	queue []map[string]any
	acked uint64
	// symbols are the tokens that answer symbol() and decimals();
	// balances the pairs token+holder with a balance above zero.
	symbols  map[string]string
	balances map[string]bool
	calls    int
	// down makes the endpoint fail.
	down bool

	receiver, endpoint *httptest.Server
}

func abiString(text string) string {
	padded := make([]byte, (len(text)+31)/32*32)
	copy(padded, text)

	return fmt.Sprintf("0x%064x%064x%x", 32, len(text), padded)
}

func newWorld(t *testing.T) *world {
	t.Helper()

	w := &world{symbols: map[string]string{}, balances: map[string]bool{}}

	w.receiver = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		defer w.mu.Unlock()

		if r.Header.Get("Authorization") != "Bearer "+testToken {
			rw.WriteHeader(http.StatusForbidden)

			return
		}

		switch r.URL.Path {
		case "/api/hints":
			rows := make([]map[string]any, 0, len(w.queue))

			for _, row := range w.queue {
				if id, _ := row["id"].(int); uint64(id) > w.acked {
					rows = append(rows, row)
				}
			}

			_ = json.NewEncoder(rw).Encode(map[string]any{"hints": rows})
		case "/api/hints/ack":
			var body struct {
				Upto uint64 `json:"upto"`
			}

			_ = json.NewDecoder(r.Body).Decode(&body)
			w.acked = body.Upto

			rw.WriteHeader(http.StatusNoContent)
		default:
			rw.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(w.receiver.Close)

	w.endpoint = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		defer w.mu.Unlock()

		w.calls++

		if w.down {
			rw.WriteHeader(http.StatusBadGateway)

			return
		}

		var request struct {
			Method string            `json:"method"`
			Params []json.RawMessage `json:"params"`
		}

		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &request)

		if request.Method == "eth_getBlockByNumber" {
			_, _ = io.WriteString(rw, `{"jsonrpc":"2.0","id":1,"result":{"number":"0x64"}}`)

			return
		}

		// Every address holds 5 of the native currency.
		if request.Method == "eth_getBalance" {
			_, _ = io.WriteString(rw, `{"jsonrpc":"2.0","id":1,"result":"0x5"}`)

			return
		}

		var call struct {
			To   string `json:"to"`
			Data string `json:"data"`
		}

		_ = json.Unmarshal(request.Params[0], &call)

		var block string

		_ = json.Unmarshal(request.Params[1], &block)

		symbol, isToken := w.symbols[call.To]
		result := "0x"

		switch {
		case block != "0x64":
			result = ""
		case !isToken:
		case call.Data == "0x95d89b41":
			result = abiString(symbol)
		case call.Data == "0x313ce567":
			result = fmt.Sprintf("0x%064x", 18)
		case strings.HasPrefix(call.Data, "0x70a08231"):
			held := 0
			if w.balances[call.To+"0x"+call.Data[len(call.Data)-40:]] {
				held = 7
			}

			// A token that shows the native balance as its own.
			if symbol == "MIRROR" {
				held = 5
			}

			result = fmt.Sprintf("0x%064x", held)
		}

		if symbol == "REVERTS" {
			_, _ = io.WriteString(rw, `{"jsonrpc":"2.0","id":1,"error":{"code":3,"message":"execution reverted"}}`)

			return
		}

		_, _ = fmt.Fprintf(rw, `{"jsonrpc":"2.0","id":1,"result":%q}`, result)
	}))
	t.Cleanup(w.endpoint.Close)

	return w
}

func (w *world) report(contract, token uint32, chainID uint64) {
	w.reportToken(contract, hexOf(token), chainID)
}

func (w *world) reportToken(contract uint32, token string, chainID uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.queue = append(w.queue, map[string]any{
		"id": len(w.queue) + 1, "chain": chainID, "contract": hexOf(contract), "token": token, "time": 1,
	})
}

func (w *world) config() Config {
	return Config{
		Enabled: true, URL: w.receiver.URL, Token: testToken,
		PollInterval: 20 * time.Millisecond, ReadsPerSecond: 2000,
		Endpoints: map[string][]string{"mainnet": {w.endpoint.URL}, "sepolia": {w.endpoint.URL}},
	}
}

func quiet() logrus.FieldLogger {
	log := logrus.New()
	log.SetOutput(io.Discard)

	return log
}

func chains() []chain.Info {
	return []chain.Info{{Name: "mainnet", ID: 1}, {Name: "sepolia", ID: 11155111, Testnet: true}, {Name: "base", ID: 8453}}
}

func run(t *testing.T, svc *Service, d time.Duration) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()

	svc.Run(ctx)
}

func TestReportsAreCheckedOnChain(t *testing.T) {
	ctx := context.Background()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	const (
		split, user              = 0x100, 0x200
		held, listed, absent     = 1, 2, 3
		mute, reverting, unknown = 4, 5, 6
		mirror                   = 7
	)

	seedAccount(t, st, addr(split), splitspb.AccountType_ACCOUNT_TYPE_SPLIT, addr(listed))
	seedAccount(t, st, addr(user), splitspb.AccountType_ACCOUNT_TYPE_USER)
	require.NoError(t, journal.WriteCursor(ctx, st, 1, &status.Cursor{}))

	w := newWorld(t)
	w.symbols[hexOf(held)] = "HELD"
	w.symbols[hexOf(listed)] = "LISTED"
	w.symbols[hexOf(absent)] = "ABSENT"
	w.symbols[hexOf(reverting)] = "REVERTS"
	w.symbols[hexOf(mirror)] = "MIRROR"
	w.balances[hexOf(held)+hexOf(split)] = true
	w.balances[hexOf(listed)+hexOf(split)] = true
	w.balances[hexOf(mute)+hexOf(split)] = true
	w.balances[hexOf(held)+hexOf(user)] = true

	w.report(split, held, 1)        // true
	w.report(split, held, 1)        // the same again
	w.report(split, listed, 1)      // an event listed it already
	w.report(split, absent, 1)      // the contract holds none
	w.report(split, mute, 1)        // no symbol, no decimals
	w.report(split, reverting, 1)   // every call reverts
	w.report(user, held, 1)         // not a contract
	w.report(unknown, held, 1)      // nothing known of the address
	w.report(split, held, 11155111) // a testnet
	w.report(split, held, 8453)     // a chain without endpoints
	w.report(split, mirror, 1)      // the native balance under another name
	// An address the chain definitions name as the native currency: refused
	// without a read.
	w.reportToken(split, "0xeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", 1)

	svc, err := New(quiet(), w.config(), st, chains())
	require.NoError(t, err)
	require.Len(t, svc.order, 1, "a mainnet with endpoints")

	run(t, svc, 400*time.Millisecond)

	verified := svc.Verified(1)
	require.Len(t, verified, 1)
	assert.Equal(t, addr(split), verified[0].Contract)
	assert.Equal(t, addr(held), verified[0].Token)
	assert.Equal(t, uint64(100), verified[0].Block, "the finalized block the balance was read at")
	assert.Equal(t, "HELD", verified[0].Known.GetSymbol())
	assert.Equal(t, int32(18), verified[0].Known.GetDecimals())

	stats := svc.Stats()
	assert.Equal(t, uint64(8), stats.Pulled)
	assert.Equal(t, uint64(3), stats.Dropped, "the repeated one and those of chains that take none")
	assert.Equal(t, uint64(1), stats.Verified)
	assert.Equal(t, uint64(8), stats.Refused)
	assert.Zero(t, stats.Pending)
	assert.Equal(t, 1, stats.Waiting)

	w.mu.Lock()
	assert.Equal(t, uint64(12), w.acked, "the receiver was told to let go of all of them")
	calls := w.calls
	w.mu.Unlock()

	// The state is in the store: another process goes on from it and does
	// not check the refused pairs again.
	var stored splitspb.HintState

	body, _, err := st.Get(ctx, files.HintStateKey(1))
	require.NoError(t, err)
	require.NoError(t, files.Decode(files.KindHintState, body, &stored))
	assert.Len(t, stored.GetVerified(), 1)
	assert.Len(t, stored.GetRefused(), 7, "the named alias is not remembered: it costs nothing to refuse again")

	w.mu.Lock()
	w.acked = 0
	w.mu.Unlock()

	again, err := New(quiet(), w.config(), st, chains())
	require.NoError(t, err)

	run(t, again, 200*time.Millisecond)

	w.mu.Lock()
	assert.Equal(t, calls, w.calls, "nothing was read from the chain again")
	w.mu.Unlock()

	assert.Zero(t, again.Stats().Pulled)
	require.Len(t, again.Verified(1), 1)

	// A batch that listed the token takes the report off the list.
	again.Settled(1, again.Verified(1), nil)
	assert.Empty(t, again.Verified(1))
	assert.Equal(t, uint64(1), again.Stats().Listed)
}

// An endpoint that fails does not make a report false: it is tried again,
// then let go without being remembered as refused.
func TestReportsWaitForAnEndpoint(t *testing.T) {
	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	seedAccount(t, st, addr(0x100), splitspb.AccountType_ACCOUNT_TYPE_SPLIT)
	require.NoError(t, journal.WriteCursor(context.Background(), st, 1, &status.Cursor{}))

	w := newWorld(t)
	w.symbols[hexOf(1)] = "HELD"
	w.balances[hexOf(1)+hexOf(0x100)] = true
	w.down = true
	w.report(0x100, 1, 1)

	svc, err := New(quiet(), w.config(), st, chains())
	require.NoError(t, err)

	run(t, svc, 150*time.Millisecond)

	assert.Empty(t, svc.Verified(1))
	assert.Equal(t, uint64(maxAttempts), svc.Stats().ReadFailures)
	assert.Zero(t, svc.Stats().Refused)
	assert.Equal(t, uint64(1), svc.Stats().Dropped)

	// The same report, sent again once the endpoint answers, is checked.
	w.mu.Lock()
	w.down = false
	w.acked = 0
	w.mu.Unlock()

	run(t, svc, 150*time.Millisecond)
	assert.Len(t, svc.Verified(1), 1)
}

// The refused reports a chain remembers are bounded by their number, not
// only by their age.
func TestRefusedReportsAreBounded(t *testing.T) {
	cs := &chainState{}

	for n := uint32(0); n < maxRefused+25; n++ {
		cs.refuse(&splitspb.HintState_Hint{Contract: addr(n), Token: addr(1)})
	}

	require.Len(t, cs.refused, maxRefused)
	assert.Equal(t, addr(25), cs.refused[0].GetContract(), "the oldest are forgotten")
	assert.False(t, cs.has(addr(3), addr(1)))
	assert.True(t, cs.has(addr(maxRefused), addr(1)))
}

// A problem that lasts is a warning when it starts, hourly while it lasts
// and a line when it is over, not a warning at every turn.
func TestLastingTroubleIsNotLoggedAtEveryTurn(t *testing.T) {
	log := logrus.New()
	log.SetOutput(io.Discard)
	log.SetLevel(logrus.DebugLevel)

	levels := make([]logrus.Level, 0, 8)
	log.AddHook(levelHook(func(level logrus.Level) { levels = append(levels, level) }))

	var lasting trouble

	start := time.Unix(1_700_000_000, 0)
	down := []string{"receiver: the receiver answered 502"}

	lasting.report(log, start, nil, "down", "up again")
	lasting.report(log, start.Add(time.Minute), down, "down", "up again")
	lasting.report(log, start.Add(2*time.Minute), down, "down", "up again")
	lasting.report(log, start.Add(59*time.Minute), down, "down", "up again")
	lasting.report(log, start.Add(62*time.Minute), down, "down", "up again")
	lasting.report(log, start.Add(63*time.Minute), nil, "down", "up again")
	lasting.report(log, start.Add(64*time.Minute), nil, "down", "up again")

	assert.Equal(t, []logrus.Level{
		logrus.WarnLevel, logrus.DebugLevel, logrus.DebugLevel, logrus.WarnLevel, logrus.InfoLevel,
	}, levels)
}

type levelHook func(level logrus.Level)

func (levelHook) Levels() []logrus.Level { return logrus.AllLevels }

func (h levelHook) Fire(entry *logrus.Entry) error {
	h(entry.Level)

	return nil
}

func TestConfig(t *testing.T) {
	cfg := Config{}.WithDefaults()
	assert.False(t, cfg.Enabled)
	require.Error(t, cfg.Validate(), "no receiver, no token, no endpoints")

	cfg.URL, cfg.Token = "https://site.example", testToken
	cfg.Endpoints = map[string][]string{"mainnet": {"https://rpc.example"}}
	require.NoError(t, cfg.Validate())

	assert.True(t, sane(&splitspb.Token{Symbol: ptr("USDC"), Decimals: ptr(int32(6))}))
	assert.False(t, sane(&splitspb.Token{Symbol: ptr(" "), Decimals: ptr(int32(6))}))
	assert.False(t, sane(&splitspb.Token{Symbol: ptr(strings.Repeat("A", 33)), Decimals: ptr(int32(6))}))
	assert.False(t, sane(&splitspb.Token{Symbol: ptr("A\u0000B"), Decimals: ptr(int32(6))}))
	assert.False(t, sane(&splitspb.Token{Symbol: ptr("A"), Decimals: ptr(int32(99))}))
	assert.Nil(t, address("0x12"))
	assert.Equal(t, addr(1), address(hexOf(1)))
}

func ptr[T any](value T) *T { return &value }
