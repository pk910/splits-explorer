package prices

import (
	"context"
	"encoding/binary"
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

	"github.com/pk910/splits-explorer/indexer/catalog"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
)

func addr(n uint32) []byte {
	out := make([]byte, 20)
	binary.BigEndian.PutUint32(out[:4], n)

	return out
}

func hexOf(n uint32) string { return token{address: string(addr(n))}.hex() }

func quiet() logrus.FieldLogger {
	log := logrus.New()
	log.SetOutput(io.Discard)

	return log
}

// seedTokens writes the token registry of a chain.
func seedTokens(t *testing.T, st store.Store, chainID uint64, tokens ...uint32) {
	t.Helper()

	ctx := context.Background()
	chunk := &splitspb.TokensChunk{}

	for _, n := range tokens {
		chunk.Tokens = append(chunk.Tokens, &splitspb.Token{Address: addr(n)})
	}

	key := files.TokensKey(chainID, 0)

	body, err := files.Encode(files.KindTokens, key, chunk)
	require.NoError(t, err)

	_, err = st.Put(ctx, key, body, store.PutOptions{})
	require.NoError(t, err)
	require.NoError(t, journal.WriteCursor(ctx, st, chainID, &status.Cursor{Catalog: catalog.Size{TokenChunks: 1}}))
}

// services are the two price services as the tests need them.
type services struct {
	mu sync.Mutex
	// defiLlama and coinGecko hold the answers by "chain:0xaddress" and by
	// "platform/0xaddress"; a DefiLlama answer is price and confidence.
	defiLlama map[string][2]float64
	coinGecko map[string]float64
	// down makes DefiLlama fail; refuse makes CoinGecko turn requests away.
	down, refuse bool
	// asked counts the requests per token at CoinGecko.
	asked map[string]int

	llama, gecko *httptest.Server
}

func newServices(t *testing.T) *services {
	t.Helper()

	s := &services{defiLlama: map[string][2]float64{}, coinGecko: map[string]float64{}, asked: map[string]int{}}

	s.llama = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		if s.down {
			w.WriteHeader(http.StatusBadGateway)

			return
		}

		parts := make([]string, 0, 4)

		for _, id := range strings.Split(strings.TrimPrefix(r.URL.Path, "/"), ",") {
			if answer, ok := s.defiLlama[id]; ok {
				parts = append(parts, fmt.Sprintf(`%q:{"price":%g,"confidence":%g}`, id, answer[0], answer[1]))
			}
		}

		_, _ = fmt.Fprintf(w, `{"coins":{%s}}`, strings.Join(parts, ","))
	}))
	t.Cleanup(s.llama.Close)

	s.gecko = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		if s.refuse {
			w.WriteHeader(http.StatusTooManyRequests)

			return
		}

		address := r.URL.Query().Get("contract_addresses")
		id := strings.TrimPrefix(r.URL.Path, "/") + "/" + address
		s.asked[id]++

		if price, ok := s.coinGecko[id]; ok {
			_, _ = fmt.Fprintf(w, `{%q:{"usd":%g}}`, address, price)

			return
		}

		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(s.gecko.Close)

	return s
}

func (s *services) config() Config {
	return Config{
		Enabled: true, CoinGecko: true, RoundInterval: 40 * time.Second, DemoteAfter: 120 * time.Second,
		CoinGeckoPerMinute: 12, DefiLlamaURL: s.llama.URL, CoinGeckoURL: s.gecko.URL,
	}
}

// speed is how much faster than the clock the loops of the tests run.
const speed = 1000

// fastStart is where the fast clock of all loops of the tests began.
var fastStart = time.Now()

// fast makes a second of the loop a millisecond.
func fast(svc *Service) *Service {
	svc.now = func() time.Time { return fastStart.Add(time.Since(fastStart) * speed) }
	svc.wait = func(ctx context.Context, d time.Duration) bool { return sleep(ctx, d/speed) }

	return svc
}

func (s *services) set(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()

	change()
}

func readPrices(t *testing.T, st store.Store, key string) *splitspb.Prices {
	t.Helper()

	body, _, err := st.Get(context.Background(), key)
	require.NoError(t, err)

	var out splitspb.Prices
	require.NoError(t, files.Decode(files.KindPrices, body, &out))

	return &out
}

func mainnet() []chain.Info {
	return []chain.Info{{Name: "mainnet", ID: 1}, {Name: "sepolia", ID: 11155111, Testnet: true}}
}

// run lets the loop work for a while and returns once it has stopped.
func run(t *testing.T, svc *Service, d time.Duration) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()

	svc.Run(ctx)
}

func TestPricesOfAChain(t *testing.T) {
	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	// Token 1 is priced by DefiLlama, 2 only by CoinGecko, 3 by neither,
	// and DefiLlama doubts its price of 4.
	seedTokens(t, st, 1, 3, 2, 1, 4)
	seedTokens(t, st, 11155111, 1)

	services := newServices(t)
	services.defiLlama["ethereum:"+hexOf(1)] = [2]float64{1.5, 0.99}
	services.defiLlama["ethereum:"+hexOf(4)] = [2]float64{7, 0.5}
	services.defiLlama["ethereum:"+hexOf(0)] = [2]float64{3000, 0.99}
	services.coinGecko["ethereum/"+hexOf(2)] = 0.25

	svc, err := New(quiet(), services.config(), st, mainnet())
	require.NoError(t, err)
	require.Len(t, svc.chains, 1, "a testnet has no prices")

	run(t, fast(svc), 400*time.Millisecond)

	stored := readPrices(t, st, files.PricesKey(1))
	assert.Zero(t, stored.GetPageBits())
	assert.NotZero(t, stored.GetTime())
	require.Len(t, stored.GetPrices(), 3)

	native, first, second := stored.GetPrices()[0], stored.GetPrices()[1], stored.GetPrices()[2]
	assert.Equal(t, addr(0), native.GetToken(), "the native token is the zero address, and first in order")
	assert.InDelta(t, 3000, native.GetUsd(), 0)
	assert.Equal(t, addr(1), first.GetToken())
	assert.InDelta(t, 1.5, first.GetUsd(), 0)
	assert.Equal(t, splitspb.PriceSource_PRICE_SOURCE_DEFILLAMA, first.GetSource())
	assert.Equal(t, addr(2), second.GetToken())
	assert.InDelta(t, 0.25, second.GetUsd(), 0)
	assert.Equal(t, splitspb.PriceSource_PRICE_SOURCE_COINGECKO, second.GetSource())

	_, _, err = st.Get(context.Background(), files.PricesKey(11155111))
	require.ErrorIs(t, err, store.ErrNotFound)

	// Tokens without a price are asked about once, not every round, and the
	// native token never at CoinGecko.
	services.set(func() {
		assert.Equal(t, 1, services.asked["ethereum/"+hexOf(3)])
		assert.Equal(t, 1, services.asked["ethereum/"+hexOf(4)])
		assert.Zero(t, services.asked["ethereum/"+hexOf(1)], "DefiLlama prices it")
		assert.Zero(t, services.asked["ethereum/"+hexOf(0)])
		assert.Greater(t, services.asked["ethereum/"+hexOf(2)], 1, "refreshed every round")
	})

	stats := svc.Stats()
	assert.Equal(t, []ChainStats{{Name: "mainnet", Priced: 3, Unpriced: 2, CoinGeckoOnly: 1}}, stats.Chains)
	assert.Equal(t, uint64(3), stats.Promoted)
	assert.Zero(t, stats.Demoted)

	// What is known survives the process: nothing is promoted again.
	again, err := New(quiet(), services.config(), st, mainnet())
	require.NoError(t, err)

	// While DefiLlama is down and CoinGecko refuses, the prices stay.
	services.set(func() { services.down, services.refuse = true, true })
	run(t, fast(again), 300*time.Millisecond)

	assert.Zero(t, again.Stats().Promoted)
	assert.Zero(t, again.Stats().Demoted)
	assert.NotZero(t, again.Stats().DefiLlamaFailures)
	assert.NotZero(t, again.Stats().CoinGeckoFailures)
	require.Len(t, readPrices(t, st, files.PricesKey(1)).GetPrices(), 3)

	// A source that answers without the price, round after round, takes the
	// price away.
	services.set(func() {
		services.down, services.refuse = false, false
		delete(services.defiLlama, "ethereum:"+hexOf(1))
	})

	third, err := New(quiet(), services.config(), st, mainnet())
	require.NoError(t, err)

	run(t, fast(third), 500*time.Millisecond)

	left := readPrices(t, st, files.PricesKey(1)).GetPrices()
	require.Len(t, left, 2)
	assert.Equal(t, addr(2), left[1].GetToken())
	assert.Equal(t, uint64(1), third.Stats().Demoted)
}

// With CoinGecko switched off it is not asked, and a price it gave earlier
// leaves the file with the next round.
func TestCoinGeckoSwitchedOff(t *testing.T) {
	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	seedTokens(t, st, 1, 1, 2)

	services := newServices(t)
	services.defiLlama["ethereum:"+hexOf(1)] = [2]float64{1.5, 0.99}
	services.coinGecko["ethereum/"+hexOf(2)] = 0.25

	both, err := New(quiet(), services.config(), st, mainnet())
	require.NoError(t, err)

	run(t, fast(both), 300*time.Millisecond)
	require.Len(t, readPrices(t, st, files.PricesKey(1)).GetPrices(), 2)

	services.set(func() { services.asked = map[string]int{} })

	cfg := services.config()
	cfg.CoinGecko = false

	one, err := New(quiet(), cfg, st, mainnet())
	require.NoError(t, err)

	run(t, fast(one), 300*time.Millisecond)

	left := readPrices(t, st, files.PricesKey(1)).GetPrices()
	require.Len(t, left, 1)
	assert.Equal(t, addr(1), left[0].GetToken())
	assert.False(t, one.Stats().CoinGecko)
	assert.Zero(t, one.Stats().CoinGeckoRequests)
	services.set(func() { assert.Empty(t, services.asked) })

	off := false
	cfg.DefiLlama = &off
	require.Error(t, cfg.WithDefaults().Validate(), "prices without a service")
}

func TestPriceFilesSplitIntoPages(t *testing.T) {
	entries := make([]*splitspb.Price, 0, 12000)

	for n := uint32(0); n < 12000; n++ {
		token := addr(n * 357913)
		entries = append(entries, &splitspb.Price{
			Token: token, Usd: 1 + float64(n)/7, Source: splitspb.PriceSource_PRICE_SOURCE_DEFILLAMA,
		})
	}

	pages, bits, err := priceFiles(1, 1_700_000_000, entries)
	require.NoError(t, err)
	require.NotZero(t, bits)
	require.Len(t, pages, 1<<bits+1)

	target := files.LimitOf(files.KindPrices).Target
	listed := 0

	for n, file := range pages[:len(pages)-1] {
		assert.Equal(t, files.PricesPageKey(1, uint32(n)), file.key)
		assert.LessOrEqual(t, len(file.body), target)

		var stored splitspb.Prices
		require.NoError(t, files.Decode(files.KindPrices, file.body, &stored))
		assert.Zero(t, stored.GetPageBits())
		assert.Equal(t, uint64(1_700_000_000), stored.GetTime())

		for _, price := range stored.GetPrices() {
			assert.Equal(t, uint32(n), pageOf(price.GetToken(), bits))
		}

		listed += len(stored.GetPrices())
	}

	assert.Equal(t, len(entries), listed)

	// The file that names the pages comes last and lists no price.
	last := pages[len(pages)-1]
	assert.Equal(t, files.PricesKey(1), last.key)

	var first splitspb.Prices
	require.NoError(t, files.Decode(files.KindPrices, last.body, &first))
	assert.Equal(t, bits, first.GetPageBits())
	assert.Empty(t, first.GetPrices())

	assert.Equal(t, uint32(2), pageOf([]byte{0x80, 0, 0}, 2))
	assert.Equal(t, uint32(0x101), pageOf([]byte{0x80, 0x80, 0}, 9))

	small, bits, err := priceFiles(1, 5, entries[:10])
	require.NoError(t, err)
	assert.Zero(t, bits)
	require.Len(t, small, 1)
}

func TestConfig(t *testing.T) {
	cfg := Config{}.WithDefaults()
	require.NoError(t, cfg.Validate())
	assert.False(t, cfg.Enabled, "the loop is off unless asked for")
	assert.Equal(t, 5*time.Minute, cfg.RoundInterval)
	assert.Equal(t, uint32(12), cfg.misses())

	cfg.DemoteAfter = time.Minute
	require.Error(t, cfg.Validate())

	batches := defiLlamaBatches(make([]token, 250), DefaultDefiLlamaURL)
	require.Greater(t, len(batches), 1)

	for _, batch := range batches {
		assert.LessOrEqual(t, len(batch)*44+len(DefaultDefiLlamaURL), maxURL)
	}
}
