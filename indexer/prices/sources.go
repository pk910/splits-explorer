package prices

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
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
	// DexScreener returned nothing for the wrapped native tokens of Gnosis
	// and Zora under any name tried, so those two are not asked there.
	dexScreenerChains = map[uint64]string{
		1: "ethereum", 10: "optimism", 56: "bsc", 137: "polygon", 8453: "base", 42161: "arbitrum",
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
	// dexScreenerBatch is the number of tokens DexScreener takes in one
	// request; asked about more, it answers with nothing.
	dexScreenerBatch = 30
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
	client      *http.Client
	defiLlama   string
	dexScreener string
	coinGecko   string
}

func newSources(cfg Config) *sources {
	return &sources{
		client:      &http.Client{Timeout: requestTimeout},
		defiLlama:   strings.TrimSuffix(cfg.DefiLlamaURL, "/"),
		dexScreener: strings.TrimSuffix(cfg.DexScreenerURL, "/"),
		coinGecko:   strings.TrimSuffix(cfg.CoinGeckoURL, "/"),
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

// pool is what DexScreener says of the pool it knows a token by.
type pool struct {
	price     float64
	liquidity float64
	// quote is the address of the token the pool trades against.
	quote string
}

// dexScreenerBatches splits tokens into the requests that ask about them:
// tokens of one chain, a batch at a time, in the order given.
func dexScreenerBatches(tokens []token) [][]token {
	out := make([][]token, 0, len(tokens)/dexScreenerBatch+1)
	open := make(map[uint64]int, 8)

	for _, t := range tokens {
		at, ok := open[t.chain]
		if !ok || len(out[at]) == dexScreenerBatch {
			at = len(out)
			open[t.chain] = at
			out = append(out, make([]token, 0, dexScreenerBatch))
		}

		out[at] = append(out[at], t)
	}

	return out
}

// askDexScreener returns, for those of the tokens of one chain that
// DexScreener knows a pool of, the pool with the most liquidity among those
// it returns.
func (s *sources) askDexScreener(ctx context.Context, tokens []token) (map[token]pool, error) {
	addresses := make([]string, 0, len(tokens))
	byAddress := make(map[string]token, len(tokens))

	for _, t := range tokens {
		addresses = append(addresses, t.hex())
		byAddress[t.hex()] = t
	}

	var answer []struct {
		BaseToken struct {
			Address string `json:"address"`
		} `json:"baseToken"`
		QuoteToken struct {
			Address string `json:"address"`
		} `json:"quoteToken"`
		PriceUSD  string `json:"priceUsd"`
		Liquidity struct {
			USD float64 `json:"usd"`
		} `json:"liquidity"`
	}

	url := s.dexScreener + "/" + dexScreenerChains[tokens[0].chain] + "/" + strings.Join(addresses, ",")
	if err := s.get(ctx, url, &answer); err != nil {
		return nil, err
	}

	out := make(map[token]pool, len(answer))

	for _, pair := range answer {
		t, ok := byAddress[strings.ToLower(pair.BaseToken.Address)]
		if !ok {
			continue
		}

		price, err := strconv.ParseFloat(pair.PriceUSD, 64)
		if err != nil || !usable(price) {
			continue
		}

		quote, err := hex.DecodeString(strings.TrimPrefix(strings.ToLower(pair.QuoteToken.Address), "0x"))
		if err != nil || len(quote) != len(t.address) {
			continue
		}

		if best, ok := out[t]; ok && best.liquidity >= pair.Liquidity.USD {
			continue
		}

		out[t] = pool{price: price, liquidity: pair.Liquidity.USD, quote: string(quote)}
	}

	return out, nil
}

// askCoinGecko returns the price of one token and what was traded of it in
// 24 hours, in US dollars; ok is false if CoinGecko has no price.
func (s *sources) askCoinGecko(ctx context.Context, t token) (price, volume float64, ok bool, err error) {
	var answer map[string]struct {
		USD    float64 `json:"usd"`
		Volume float64 `json:"usd_24h_vol"`
	}

	url := s.coinGecko + "/" + coinGeckoChains[t.chain] + "?contract_addresses=" + t.hex() +
		"&vs_currencies=usd&include_24hr_vol=true"
	if err := s.get(ctx, url, &answer); err != nil {
		return 0, 0, false, err
	}

	for address, entry := range answer {
		if strings.EqualFold(address, t.hex()) && usable(entry.USD) {
			// The volume is no price: any finite amount above zero is one.
			if !(entry.Volume > 0 && entry.Volume <= math.MaxFloat64) {
				entry.Volume = 0
			}

			return entry.USD, entry.Volume, true, nil
		}
	}

	return 0, 0, false, nil
}

// maxPrice is the most one whole token may cost, in US dollars, for a
// number to be taken as a price. Nothing traded comes near it; a service
// that returns more has an error in its data, and a balance times such a
// number is no sum to show.
const maxPrice = 1e12

// usable reports whether a number is a price: finite, above zero and not
// absurd.
func usable(price float64) bool {
	return price > 0 && price <= maxPrice
}
