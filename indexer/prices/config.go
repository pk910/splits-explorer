// Package prices keeps the prices of the tokens of the mainnet chains: it
// asks two public price services about the tokens the indexer knows and
// writes, per chain, a file of those that have a price.
//
// It is a loop of its own beside the loops of the chains. It reads the
// token registries the chains write and nothing else of theirs, has its own
// pace towards the services and never holds a chain up: a service that is
// down leaves the last file standing.
package prices

import (
	"errors"
	"fmt"
	"time"

	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// Config holds the settings of the price loop.
type Config struct {
	// Enabled switches the loop on. It is off unless asked for: the
	// services are an outbound dependency the indexer does not need.
	Enabled bool `yaml:"enabled"`
	// DefiLlama, DexScreener and CoinGecko switch the three services on. A
	// token is asked about at them in this order, at the next one only
	// after the one before had no price. DefiLlama is on unless set to
	// false. The other two are off unless set to true: their terms speak
	// about passing their data on, which is for whoever runs the indexer
	// to read. A service that is off is not asked anything and no price of
	// it stays in a file.
	DefiLlama   *bool `yaml:"defiLlama"`
	DexScreener bool  `yaml:"dexScreener"`
	CoinGecko   bool  `yaml:"coinGecko"`
	// RoundInterval is the length of a round: every token that has a price
	// is asked about once per round, the requests spread evenly over it,
	// and the files are written at its end.
	RoundInterval time.Duration `yaml:"roundInterval"`
	// DemoteAfter is how long the source of a price may answer without one
	// before the token counts as having none. Requests that fail do not
	// count: an outage ages the prices and removes none.
	DemoteAfter time.Duration `yaml:"demoteAfter"`
	// UnpricedDefiLlamaInterval, UnpricedDexScreenerInterval and
	// UnpricedCoinGeckoInterval are how often a token without a price is
	// asked about again at each service.
	UnpricedDefiLlamaInterval   time.Duration `yaml:"unpricedDefiLlamaInterval"`
	UnpricedDexScreenerInterval time.Duration `yaml:"unpricedDexScreenerInterval"`
	UnpricedCoinGeckoInterval   time.Duration `yaml:"unpricedCoinGeckoInterval"`
	// DexScreenerPerMinute is the most requests a minute to DexScreener,
	// which takes thirty tokens of one chain per request. What does not
	// fit a round waits for the next.
	DexScreenerPerMinute float64 `yaml:"dexScreenerPerMinute"`
	// DexScreenerMinLiquidity is the least a pool must hold, in US dollars,
	// for its price to count: anyone can open a pool for a made-up token.
	DexScreenerMinLiquidity float64 `yaml:"dexScreenerMinLiquidity"`
	// CoinGeckoMinVolume is the least that must have been traded of a
	// token in 24 hours, in US dollars, for CoinGecko's price of it to
	// count. A listing nobody trades has a price all the same, and a large
	// balance of such a token would show as a large sum.
	CoinGeckoMinVolume float64 `yaml:"coinGeckoMinVolume"`
	// CoinGeckoPerMinute is the pace of requests to CoinGecko, which takes
	// one token per request without a key.
	CoinGeckoPerMinute float64 `yaml:"coinGeckoPerMinute"`
	// DefiLlamaURL, DexScreenerURL and CoinGeckoURL are the services'
	// addresses; leave them empty for the public ones.
	DefiLlamaURL   string `yaml:"defiLlamaURL"`
	DexScreenerURL string `yaml:"dexScreenerURL"`
	CoinGeckoURL   string `yaml:"coinGeckoURL"`
}

// The public addresses of the services.
const (
	DefaultDefiLlamaURL   = "https://coins.llama.fi/prices/current"
	DefaultDexScreenerURL = "https://api.dexscreener.com/tokens/v1"
	DefaultCoinGeckoURL   = "https://api.coingecko.com/api/v3/simple/token_price"
)

// DefaultConfig returns the default values, with the loop off.
func DefaultConfig() Config {
	return Config{
		RoundInterval:               5 * time.Minute,
		DemoteAfter:                 time.Hour,
		UnpricedDefiLlamaInterval:   24 * time.Hour,
		UnpricedDexScreenerInterval: 24 * time.Hour,
		UnpricedCoinGeckoInterval:   7 * 24 * time.Hour,
		DexScreenerPerMinute:        30,
		DexScreenerMinLiquidity:     25000,
		CoinGeckoMinVolume:          10000,
		CoinGeckoPerMinute:          8,
		DefiLlamaURL:                DefaultDefiLlamaURL,
		DexScreenerURL:              DefaultDexScreenerURL,
		CoinGeckoURL:                DefaultCoinGeckoURL,
	}
}

// WithDefaults fills every setting that is zero with its default.
func (c Config) WithDefaults() Config {
	def := DefaultConfig()

	if c.RoundInterval == 0 {
		c.RoundInterval = def.RoundInterval
	}

	if c.DemoteAfter == 0 {
		c.DemoteAfter = def.DemoteAfter
	}

	if c.UnpricedDefiLlamaInterval == 0 {
		c.UnpricedDefiLlamaInterval = def.UnpricedDefiLlamaInterval
	}

	if c.UnpricedDexScreenerInterval == 0 {
		c.UnpricedDexScreenerInterval = def.UnpricedDexScreenerInterval
	}

	if c.DexScreenerPerMinute == 0 {
		c.DexScreenerPerMinute = def.DexScreenerPerMinute
	}

	if c.DexScreenerMinLiquidity == 0 {
		c.DexScreenerMinLiquidity = def.DexScreenerMinLiquidity
	}

	if c.DexScreenerURL == "" {
		c.DexScreenerURL = def.DexScreenerURL
	}

	if c.UnpricedCoinGeckoInterval == 0 {
		c.UnpricedCoinGeckoInterval = def.UnpricedCoinGeckoInterval
	}

	if c.CoinGeckoMinVolume == 0 {
		c.CoinGeckoMinVolume = def.CoinGeckoMinVolume
	}

	if c.CoinGeckoPerMinute == 0 {
		c.CoinGeckoPerMinute = def.CoinGeckoPerMinute
	}

	if c.DefiLlamaURL == "" {
		c.DefiLlamaURL = def.DefiLlamaURL
	}

	if c.CoinGeckoURL == "" {
		c.CoinGeckoURL = def.CoinGeckoURL
	}

	return c
}

// Validate reports settings that cannot work.
func (c Config) Validate() error {
	problems := make([]error, 0, 6)

	if c.RoundInterval <= 0 {
		problems = append(problems, fmt.Errorf("roundInterval must be positive, is %s", c.RoundInterval))
	}

	if c.DemoteAfter < c.RoundInterval {
		problems = append(problems, fmt.Errorf("demoteAfter must not be below roundInterval (%s), is %s",
			c.RoundInterval, c.DemoteAfter))
	}

	if c.UnpricedDefiLlamaInterval <= 0 || c.UnpricedDexScreenerInterval <= 0 || c.UnpricedCoinGeckoInterval <= 0 {
		problems = append(problems, errors.New("the intervals for tokens without a price must be positive"))
	}

	if c.CoinGeckoPerMinute <= 0 || c.CoinGeckoMinVolume <= 0 {
		problems = append(problems, errors.New("coinGeckoPerMinute and coinGeckoMinVolume must be positive"))
	}

	if c.DexScreenerPerMinute <= 0 || c.DexScreenerMinLiquidity <= 0 {
		problems = append(problems, errors.New("dexScreenerPerMinute and dexScreenerMinLiquidity must be positive"))
	}

	if c.Enabled && !c.defiLlama() && !c.DexScreener && !c.CoinGecko {
		problems = append(problems, errors.New("prices are enabled and every service is off"))
	}

	if len(problems) > 0 {
		return fmt.Errorf("prices: invalid configuration: %w", errors.Join(problems...))
	}

	return nil
}

// misses is the number of answers without a price after which a token
// counts as having none.
func (c Config) misses() uint32 {
	return uint32(max(c.DemoteAfter/c.RoundInterval, 2))
}

// defiLlama reports whether DefiLlama is asked.
func (c Config) defiLlama() bool {
	return c.DefiLlama == nil || *c.DefiLlama
}

// uses reports whether the service a price came from is switched on.
func (c Config) uses(source splitspb.PriceSource) bool {
	switch source {
	case splitspb.PriceSource_PRICE_SOURCE_DEFILLAMA:
		return c.defiLlama()
	case splitspb.PriceSource_PRICE_SOURCE_DEXSCREENER:
		return c.DexScreener
	case splitspb.PriceSource_PRICE_SOURCE_COINGECKO:
		return c.CoinGecko
	default:
		return false
	}
}
