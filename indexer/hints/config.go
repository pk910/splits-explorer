// Package hints takes in the reports of visitors that a contract holds a
// token: it fetches them from the receiver on the web server, checks each
// on chain and hands those that are true to the loop of their chain, which
// lists the token for the contract with its next batch.
//
// A report is a claim by anyone. Nothing a visitor triggers uses the
// indexer's own RPC endpoints: the checks read from public endpoints named
// for this purpose, at a fixed small pace. The loop is one of its own and
// never holds a chain up.
package hints

import (
	"errors"
	"fmt"
	"time"
)

// TokenEnv is the name of the variable, in the env file or the
// environment, that holds the token the receiver asks of the indexer.
const TokenEnv = "HINTS_TOKEN"

// Config holds the settings of the hint loop.
type Config struct {
	// Enabled switches the loop on.
	Enabled bool `yaml:"enabled"`
	// URL is where the receiver is: the site's address, to which
	// /api/hints and /api/hints/ack are added.
	URL string `yaml:"url"`
	// PollInterval is how often the receiver is asked for new reports.
	PollInterval time.Duration `yaml:"pollInterval"`
	// ReadsPerSecond is the pace of the reads from the public endpoints,
	// over all chains. A report costs up to five.
	ReadsPerSecond float64 `yaml:"readsPerSecond"`
	// MaxPending is the number of reports of a chain that may wait to be
	// checked; beyond it the oldest are dropped.
	MaxPending int `yaml:"maxPending"`
	// RefusedFor is how long a report that failed a check is remembered,
	// so that the same pair is not checked again.
	RefusedFor time.Duration `yaml:"refusedFor"`
	// Endpoints are the public RPC endpoints the checks read from, by
	// chain name. They carry no key. A chain without any takes no reports.
	Endpoints map[string][]string `yaml:"endpoints"`

	// Token is what the receiver asks of the indexer. It comes from the
	// env file or the environment (TokenEnv), never from this file.
	Token string `yaml:"-"`
}

// DefaultConfig returns the default values, with the loop off.
func DefaultConfig() Config {
	return Config{
		PollInterval:   time.Minute,
		ReadsPerSecond: 2,
		MaxPending:     5000,
		RefusedFor:     7 * 24 * time.Hour,
	}
}

// WithDefaults fills every setting that is zero with its default.
func (c Config) WithDefaults() Config {
	def := DefaultConfig()

	if c.PollInterval == 0 {
		c.PollInterval = def.PollInterval
	}

	if c.ReadsPerSecond == 0 {
		c.ReadsPerSecond = def.ReadsPerSecond
	}

	if c.MaxPending == 0 {
		c.MaxPending = def.MaxPending
	}

	if c.RefusedFor == 0 {
		c.RefusedFor = def.RefusedFor
	}

	return c
}

// Validate reports settings that cannot work.
func (c Config) Validate() error {
	problems := make([]error, 0, 4)

	if c.URL == "" {
		problems = append(problems, errors.New("url is not set"))
	}

	if c.Token == "" {
		problems = append(problems, fmt.Errorf("%s is not set", TokenEnv))
	}

	if c.PollInterval <= 0 || c.ReadsPerSecond <= 0 || c.MaxPending <= 0 || c.RefusedFor <= 0 {
		problems = append(problems,
			errors.New("pollInterval, readsPerSecond, maxPending and refusedFor must be positive"))
	}

	if len(c.Endpoints) == 0 {
		problems = append(problems, errors.New("no chain has endpoints"))
	}

	if len(problems) > 0 {
		return fmt.Errorf("hints: invalid configuration: %w", errors.Join(problems...))
	}

	return nil
}
