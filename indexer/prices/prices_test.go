package prices

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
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
	// volumes is what CoinGecko says was traded of a token in 24 hours;
	// plenty where nothing is set.
	volumes map[string]float64
	// dexScreener holds the pools by "chain/0xaddress".
	dexScreener map[string]testPool
	// down makes DefiLlama and DexScreener fail; refuse makes CoinGecko
	// turn requests away.
	down, refuse bool
	// asked counts the requests per token at CoinGecko.
	asked map[string]int

	llama, dex, gecko *httptest.Server
}

// testPool is a pool as DexScreener describes it.
type testPool struct {
	price     string
	liquidity float64
	quote     string
}

func newServices(t *testing.T) *services {
	t.Helper()

	s := &services{
		defiLlama: map[string][2]float64{}, dexScreener: map[string]testPool{},
		coinGecko: map[string]float64{}, volumes: map[string]float64{}, asked: map[string]int{},
	}

	s.dex = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		if s.down {
			w.WriteHeader(http.StatusBadGateway)

			return
		}

		chain, addresses, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		parts := make([]string, 0, 4)

		for _, address := range strings.Split(addresses, ",") {
			if found, ok := s.dexScreener[chain+"/"+address]; ok {
				parts = append(parts, fmt.Sprintf(
					`{"baseToken":{"address":%q},"quoteToken":{"address":%q},"priceUsd":%q,"liquidity":{"usd":%g}}`,
					address, found.quote, found.price, found.liquidity))
			}
		}

		_, _ = fmt.Fprintf(w, `[%s]`, strings.Join(parts, ","))
	}))
	t.Cleanup(s.dex.Close)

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
			volume, set := s.volumes[id]
			if !set {
				volume = 250000
			}

			_, _ = fmt.Fprintf(w, `{%q:{"usd":%g,"usd_24h_vol":%g}}`, address, price, volume)

			return
		}

		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(s.gecko.Close)

	return s
}

func (s *services) config() Config {
	return Config{
		Enabled: true, DexScreener: true, CoinGecko: true,
		RoundInterval: 40 * time.Second, DemoteAfter: 120 * time.Second,
		CoinGeckoPerMinute: 12, DexScreenerPerMinute: 60,
		DefiLlamaURL: s.llama.URL, DexScreenerURL: s.dex.URL, CoinGeckoURL: s.gecko.URL,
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

	// Token 1 is priced by DefiLlama, 2 only by CoinGecko, 3 by none, and
	// DefiLlama doubts its price of 4. Token 5 has a pool against token 1,
	// token 6 a pool that is too small, token 7 a large pool against a
	// token nobody prices, and token 8 one against a token that is not in
	// the registry but that DefiLlama prices.
	seedTokens(t, st, 1, 3, 2, 1, 4, 5, 6, 7, 8)
	seedTokens(t, st, 11155111, 1)

	services := newServices(t)
	services.defiLlama["ethereum:"+hexOf(1)] = [2]float64{1.5, 0.99}
	services.defiLlama["ethereum:"+hexOf(4)] = [2]float64{7, 0.5}
	services.defiLlama["ethereum:"+hexOf(0)] = [2]float64{3000, 0.99}
	services.defiLlama["ethereum:"+hexOf(99)] = [2]float64{2000, 0.99}
	services.coinGecko["ethereum/"+hexOf(2)] = 0.25
	services.coinGecko["ethereum/"+hexOf(5)] = 55
	services.dexScreener["ethereum/"+hexOf(5)] = testPool{price: "0.5", liquidity: 30000, quote: hexOf(1)}
	services.dexScreener["ethereum/"+hexOf(6)] = testPool{price: "6", liquidity: 24999, quote: hexOf(1)}
	services.dexScreener["ethereum/"+hexOf(7)] = testPool{price: "7", liquidity: 9e6, quote: hexOf(3)}
	services.dexScreener["ethereum/"+hexOf(8)] = testPool{price: "8", liquidity: 9e6, quote: hexOf(99)}

	svc, err := New(quiet(), services.config(), st, mainnet())
	require.NoError(t, err)
	require.Len(t, svc.chains, 1, "a testnet has no prices")

	run(t, fast(svc), 600*time.Millisecond)

	stored := readPrices(t, st, files.PricesKey(1))
	assert.Zero(t, stored.GetPageBits())
	assert.NotZero(t, stored.GetTime())
	require.Len(t, stored.GetPrices(), 5)

	native, first, second := stored.GetPrices()[0], stored.GetPrices()[1], stored.GetPrices()[2]

	// The pool's price, not CoinGecko's: the service asked first decides.
	pooled, viaReference := stored.GetPrices()[3], stored.GetPrices()[4]
	assert.Equal(t, addr(5), pooled.GetToken())
	assert.InDelta(t, 0.5, pooled.GetUsd(), 0)
	assert.Equal(t, splitspb.PriceSource_PRICE_SOURCE_DEXSCREENER, pooled.GetSource())
	assert.Equal(t, addr(8), viaReference.GetToken(), "the other side of its pool is priced, though no token of the registry")
	assert.InDelta(t, 8, viaReference.GetUsd(), 0)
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
		assert.Equal(t, 1, services.asked["ethereum/"+hexOf(6)], "a pool below the floor is no price")
		assert.Equal(t, 1, services.asked["ethereum/"+hexOf(7)], "nor is one against a token without a price")
		assert.Zero(t, services.asked["ethereum/"+hexOf(5)], "DexScreener prices it")
		assert.Zero(t, services.asked["ethereum/"+hexOf(99)], "a reference is asked about at DefiLlama only")
		assert.Zero(t, services.asked["ethereum/"+hexOf(1)], "DefiLlama prices it")
		assert.Zero(t, services.asked["ethereum/"+hexOf(0)])
		assert.Greater(t, services.asked["ethereum/"+hexOf(2)], 1, "refreshed every round")
	})

	stats := svc.Stats()
	assert.Equal(t, []ChainStats{{Name: "mainnet", DefiLlama: 2, DexScreener: 2, CoinGecko: 1, Unpriced: 4}},
		stats.Chains)
	assert.Equal(t, uint64(6), stats.Promoted, "five tokens and the reference")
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
	assert.NotZero(t, again.Stats().DexScreenerFailures)
	require.Len(t, readPrices(t, st, files.PricesKey(1)).GetPrices(), 5)

	// A source that answers without the price, round after round, takes the
	// price away.
	services.set(func() {
		services.down, services.refuse = false, false
		delete(services.defiLlama, "ethereum:"+hexOf(1))
	})

	third, err := New(quiet(), services.config(), st, mainnet())
	require.NoError(t, err)

	run(t, fast(third), 500*time.Millisecond)

	// Token 5 loses the price of its pool with it, the other side having
	// none any more, and goes on to the next service.
	left := readPrices(t, st, files.PricesKey(1)).GetPrices()
	require.Len(t, left, 4)
	assert.Equal(t, addr(2), left[1].GetToken())
	assert.Equal(t, addr(5), left[2].GetToken())
	assert.Equal(t, splitspb.PriceSource_PRICE_SOURCE_COINGECKO, left[2].GetSource())
	assert.Equal(t, addr(8), left[3].GetToken())
	assert.Equal(t, uint64(2), third.Stats().Demoted)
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
	cfg.DexScreener = false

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

// The warehouse's id of the native token is no token to ask about: the
// zero address stands for the native token.
func TestWarehouseNativeIsNotAskedAbout(t *testing.T) {
	ctx := context.Background()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	key := files.TokensKey(1, 0)

	body, err := files.Encode(files.KindTokens, key, &splitspb.TokensChunk{
		Tokens: []*splitspb.Token{{Address: bytes.Repeat([]byte{0xee}, 20)}, {Address: addr(1)}},
	})
	require.NoError(t, err)

	_, err = st.Put(ctx, key, body, store.PutOptions{})
	require.NoError(t, err)
	require.NoError(t, journal.WriteCursor(ctx, st, 1, &status.Cursor{Catalog: catalog.Size{TokenChunks: 1}}))

	svc, err := New(quiet(), newServices(t).config(), st, mainnet())
	require.NoError(t, err)

	run(t, fast(svc), 200*time.Millisecond)

	assert.Equal(t, []ChainStats{{Name: "mainnet", Unpriced: 2}}, svc.Stats().Chains, "the native token and token 1")
}

// CoinGecko's price of a token nobody trades is none: such a listing has a
// price all the same, and a large balance of it would show as a large sum.
func TestCoinGeckoPriceNeedsVolume(t *testing.T) {
	ctx := context.Background()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	seedTokens(t, st, 1, 1, 2)

	services := newServices(t)
	services.coinGecko["ethereum/"+hexOf(1)] = 0.0056704
	services.volumes["ethereum/"+hexOf(1)] = 462.7
	services.coinGecko["ethereum/"+hexOf(2)] = 3
	services.volumes["ethereum/"+hexOf(2)] = 10000

	svc, err := New(quiet(), services.config(), st, mainnet())
	require.NoError(t, err)

	run(t, fast(svc), 300*time.Millisecond)

	stored := readPrices(t, st, files.PricesKey(1)).GetPrices()
	require.Len(t, stored, 1)
	assert.Equal(t, addr(2), stored[0].GetToken(), "exactly what is asked for is enough")
	assert.Equal(t, uint64(1), svc.Stats().ThinVolume)
	services.set(func() {
		assert.Equal(t, 1, services.asked["ethereum/"+hexOf(1)], "asked again in a week, not every round")
	})

	// A token loses CoinGecko's price at once when its volume falls below
	// what is asked for; no waiting for answers without a price.
	services.set(func() { services.volumes["ethereum/"+hexOf(2)] = 9999 })

	again, err := New(quiet(), services.config(), st, mainnet())
	require.NoError(t, err)

	run(t, fast(again), 300*time.Millisecond)

	_, _, err = st.Get(ctx, files.PricesKey(1))
	require.NoError(t, err)
	assert.Empty(t, readPrices(t, st, files.PricesKey(1)).GetPrices())
	assert.Equal(t, uint64(1), again.Stats().Demoted)

	// A stored price of CoinGecko that came without a volume is not kept on
	// trust: it leaves the file with the first round and comes back once
	// CoinGecko has said what is traded.
	services.set(func() { services.volumes["ethereum/"+hexOf(2)] = 80000 })

	state := &splitspb.PriceState{Tokens: []*splitspb.PriceState_Token{{
		Address: addr(2), Priced: true, Usd: 3, PriceTime: uint64(fastStart.Unix()),
		Source: splitspb.PriceSource_PRICE_SOURCE_COINGECKO, AskedCoingecko: uint64(fastStart.Unix()) + 1_000_000,
		AskedDefillama: uint64(fastStart.Unix()) + 1_000_000, AskedDexscreener: uint64(fastStart.Unix()) + 1_000_000,
	}}}

	body, err := files.Encode(files.KindPriceState, files.PriceStateKey(1), state)
	require.NoError(t, err)

	_, err = st.Put(ctx, files.PriceStateKey(1), body, store.PutOptions{})
	require.NoError(t, err)

	third, err := New(quiet(), services.config(), st, mainnet())
	require.NoError(t, err)

	run(t, fast(third), 300*time.Millisecond)

	assert.Equal(t, uint64(1), third.Stats().Demoted)
	back := readPrices(t, st, files.PricesKey(1)).GetPrices()
	require.Len(t, back, 1)
	assert.Equal(t, addr(2), back[0].GetToken())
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
	assert.False(t, cfg.DexScreener)
	assert.False(t, cfg.CoinGecko)

	chains := dexScreenerBatches([]token{{chain: 1, address: "a"}, {chain: 10, address: "b"}, {chain: 1, address: "c"}})
	require.Len(t, chains, 2, "a request asks about one chain")
	assert.Len(t, chains[0], 2)
	assert.Len(t, dexScreenerBatches(make([]token, 61)), 3)

	cfg.DemoteAfter = time.Minute
	require.Error(t, cfg.Validate())

	for value, want := range map[float64]bool{
		1: true, 1e-18: true, maxPrice: true, 0: false, -1: false, maxPrice * 10: false,
		math.Inf(1): false, math.NaN(): false,
	} {
		assert.Equal(t, want, usable(value), "%g", value)
	}

	batches := defiLlamaBatches(make([]token, 250), DefaultDefiLlamaURL)
	require.Greater(t, len(batches), 1)

	for _, batch := range batches {
		assert.LessOrEqual(t, len(batch)*44+len(DefaultDefiLlamaURL), maxURL)
	}
}
