package prices

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// The names the services give the chains, by chain id. A chain that a
// service does not list is not asked about there; a chain neither lists has
// no prices. Testnets are in neither.
var (
	defiLlamaChains = map[uint64]string{
		1: "ethereum", 10: "optimism", 56: "bsc", 100: "xdai", 137: "polygon",
		8453: "base", 42161: "arbitrum", 7777777: "zora",
	}
	coinGeckoChains = map[uint64]string{
		1: "ethereum", 10: "optimistic-ethereum", 56: "binance-smart-chain", 100: "xdai",
		137: "polygon-pos", 8453: "base", 42161: "arbitrum-one", 7777777: "zora-network",
	}
)

// Priced reports whether the tokens of a chain can have prices: a mainnet
// that a service knows.
func Priced(chainID uint64) bool {
	_, ok := defiLlamaChains[chainID]

	return ok
}

const (
	// minConfidence is below what DefiLlama itself doubts a price.
	minConfidence = 0.9
	// maxURL bounds a request to DefiLlama; about a hundred tokens fit.
	maxURL = 6000
	// maxAnswer bounds what is read of an answer.
	maxAnswer = 4 << 20

	requestTimeout = 20 * time.Second
	userAgent      = "splits-indexer"
)

// errRefused is returned for a request a service turned away because of
// its rate limit.
var errRefused = errors.New("prices: the service refused the request")

// token names a token of a chain.
type token struct {
	chain   uint64
	address string // 20 raw bytes
}

func (t token) hex() string { return "0x" + hex.EncodeToString([]byte(t.address)) }

// sources talks to the two services.
type sources struct {
	client    *http.Client
	defiLlama string
	coinGecko string
}

func newSources(cfg Config) *sources {
	return &sources{
		client:    &http.Client{Timeout: requestTimeout},
		defiLlama: strings.TrimSuffix(cfg.DefiLlamaURL, "/"),
		coinGecko: strings.TrimSuffix(cfg.CoinGeckoURL, "/"),
	}
}

func (s *sources) get(ctx context.Context, url string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}

	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}

	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return err
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		return errRefused
	}

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("prices: the service answered %d", resp.StatusCode)
	}

	return json.Unmarshal(body, out)
}

// defiLlamaBatches splits tokens into the requests that ask about them.
func defiLlamaBatches(tokens []token, base string) [][]token {
	out := make([][]token, 0, len(tokens)/100+1)
	size := len(base) + 1

	batch := make([]token, 0, 128)

	for _, t := range tokens {
		id := len(defiLlamaChains[t.chain]) + 1 + 42 + 1
		if len(batch) > 0 && size+id > maxURL {
			out = append(out, batch)
			batch, size = make([]token, 0, 128), len(base)+1
		}

		batch = append(batch, t)
		size += id
	}

	if len(batch) > 0 {
		out = append(out, batch)
	}

	return out
}

// askDefiLlama returns the prices of those of the tokens that DefiLlama has
// a confident price for.
func (s *sources) askDefiLlama(ctx context.Context, tokens []token) (map[token]float64, error) {
	ids := make([]string, 0, len(tokens))
	byID := make(map[string]token, len(tokens))

	for _, t := range tokens {
		id := defiLlamaChains[t.chain] + ":" + t.hex()
		ids = append(ids, id)
		byID[id] = t
	}

	var answer struct {
		Coins map[string]struct {
			Price      float64  `json:"price"`
			Confidence *float64 `json:"confidence"`
		} `json:"coins"`
	}

	if err := s.get(ctx, s.defiLlama+"/"+strings.Join(ids, ","), &answer); err != nil {
		return nil, err
	}

	out := make(map[token]float64, len(answer.Coins))

	for id, coin := range answer.Coins {
		t, ok := byID[strings.ToLower(id)]
		if !ok || !usable(coin.Price) {
			continue
		}

		if coin.Confidence != nil && *coin.Confidence < minConfidence {
			continue
		}

		out[t] = coin.Price
	}

	return out, nil
}

// askCoinGecko returns the price of one token; ok is false if CoinGecko has
// none.
func (s *sources) askCoinGecko(ctx context.Context, t token) (price float64, ok bool, err error) {
	var answer map[string]struct {
		USD float64 `json:"usd"`
	}

	url := s.coinGecko + "/" + coinGeckoChains[t.chain] + "?contract_addresses=" + t.hex() + "&vs_currencies=usd"
	if err := s.get(ctx, url, &answer); err != nil {
		return 0, false, err
	}

	for address, entry := range answer {
		if strings.EqualFold(address, t.hex()) && usable(entry.USD) {
			return entry.USD, true, nil
		}
	}

	return 0, false, nil
}

// usable reports whether a number is a price: finite and above zero.
func usable(price float64) bool {
	return price > 0 && price <= 1e300
}
