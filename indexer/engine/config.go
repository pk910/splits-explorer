// Package engine is the engine of the indexer: one loop per chain that
// fetches the logs of a block range, lets the handlers change the accounts
// of a batch-scoped view of the store and commits the files of the batch
// through the journal. After a commit the process rewrites the status of
// all chains and the feed over all chains.
package engine

import (
	"errors"
	"fmt"
	"time"

	"github.com/pk910/splits-explorer/indexer/journal"
)

// Config holds the settings of the per-chain loops.
type Config struct {
	// PollInterval is how long a chain that has reached the finalized block
	// sleeps before it asks for that block again. A chain that is behind
	// does not sleep. A chain may have its own (Chain.PollInterval).
	PollInterval time.Duration `yaml:"pollInterval"`
	// MaxBatchBlocks is the largest block range of one batch.
	MaxBatchBlocks uint64 `yaml:"maxBatchBlocks"`
	// MaxBatchLogs is the number of logs above which a range is cut at a
	// block boundary.
	MaxBatchLogs int `yaml:"maxBatchLogs"`
	// CatchUpBatchLogs takes the place of MaxBatchLogs while a chain is
	// far behind: more than MaxBatchBlocks below the finalized block. The
	// head and the open chunks of an address are rewritten once per batch
	// it has events in, so larger batches write fewer files per log. Near
	// the head a batch stays as small as MaxBatchLogs, which is what keeps
	// a commit short.
	CatchUpBatchLogs int `yaml:"catchUpBatchLogs"`
	// WriteConcurrency is the number of file writes of a commit that run
	// at the same time.
	WriteConcurrency int `yaml:"writeConcurrency"`
	// StallTimeout is how long one pass of a chain and one commit may take
	// before they are cut off and tried again. A chain that fails for
	// longer than this is reported as an error once; it keeps trying.
	StallTimeout time.Duration `yaml:"stallTimeout"`
	// RetryInterval is the pause after a failed pass. It doubles with every
	// further failure in a row, up to five minutes.
	RetryInterval time.Duration `yaml:"retryInterval"`
	// UntilBlock stops a chain after the given block, by chain name
	// (run --until-block <chain>=<n>). Chains without an entry run until the
	// service is stopped.
	UntilBlock map[string]uint64 `yaml:"untilBlock"`
}

// DefaultConfig returns the default values.
func DefaultConfig() Config {
	return Config{
		PollInterval:     60 * time.Second,
		MaxBatchBlocks:   50000,
		MaxBatchLogs:     5000,
		CatchUpBatchLogs: 50000,
		WriteConcurrency: journal.DefaultConcurrency,
		StallTimeout:     30 * time.Minute,
		RetryInterval:    5 * time.Second,
	}
}

// WithDefaults fills every setting that is zero with its default.
func (c Config) WithDefaults() Config {
	def := DefaultConfig()

	if c.PollInterval == 0 {
		c.PollInterval = def.PollInterval
	}

	if c.MaxBatchBlocks == 0 {
		c.MaxBatchBlocks = def.MaxBatchBlocks
	}

	if c.MaxBatchLogs == 0 {
		c.MaxBatchLogs = def.MaxBatchLogs
	}

	if c.CatchUpBatchLogs == 0 {
		c.CatchUpBatchLogs = max(def.CatchUpBatchLogs, c.MaxBatchLogs)
	}

	if c.WriteConcurrency == 0 {
		c.WriteConcurrency = def.WriteConcurrency
	}

	if c.StallTimeout == 0 {
		c.StallTimeout = def.StallTimeout
	}

	if c.RetryInterval == 0 {
		c.RetryInterval = def.RetryInterval
	}

	return c
}

// Validate reports settings that cannot work.
func (c Config) Validate() error {
	problems := make([]error, 0, 7)

	if c.PollInterval <= 0 {
		problems = append(problems, fmt.Errorf("pollInterval must be positive, is %s", c.PollInterval))
	}

	if c.MaxBatchBlocks == 0 {
		problems = append(problems, errors.New("maxBatchBlocks must be positive"))
	}

	if c.MaxBatchLogs <= 0 {
		problems = append(problems, fmt.Errorf("maxBatchLogs must be positive, is %d", c.MaxBatchLogs))
	}

	if c.CatchUpBatchLogs < c.MaxBatchLogs {
		problems = append(problems, fmt.Errorf("catchUpBatchLogs must not be below maxBatchLogs (%d), is %d",
			c.MaxBatchLogs, c.CatchUpBatchLogs))
	}

	if c.WriteConcurrency <= 0 {
		problems = append(problems,
			fmt.Errorf("writeConcurrency must be positive, is %d", c.WriteConcurrency))
	}

	if c.StallTimeout <= 0 {
		problems = append(problems, fmt.Errorf("stallTimeout must be positive, is %s", c.StallTimeout))
	}

	if c.RetryInterval <= 0 {
		problems = append(problems,
			fmt.Errorf("retryInterval must be positive, is %s", c.RetryInterval))
	}

	if len(problems) > 0 {
		return fmt.Errorf("engine: invalid configuration: %w", errors.Join(problems...))
	}

	return nil
}
