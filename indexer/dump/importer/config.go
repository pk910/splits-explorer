// Package importer turns the Splits Postgres dump into a store: it reads the
// COPY text that pg_restore writes and produces, per chain, the files of
// every address, the chain's feed, its catalog and cursor, and at the end
// the feed over all chains and the status.
package importer

import "runtime"

// Config configures an import.
type Config struct {
	// WorkDir holds the per-chain table files and sort runs: about 4 GB for
	// the full dump. It is removed after a successful import unless KeepWork
	// is set.
	WorkDir string `yaml:"workDir"`
	// KeepWork keeps the work directory, so that a later import can reuse
	// the split table files.
	KeepWork bool `yaml:"keepWork"`
	// Chains limits the import to the named chains. Empty means all.
	Chains []string `yaml:"-"`
	// Workers is the number of addresses built and written in parallel.
	Workers int `yaml:"workers"`
	// SortMemoryBytes bounds the memory of each external sort.
	SortMemoryBytes int `yaml:"sortMemoryBytes"`
	// Frozen overrides, per chain name, whether the chain is marked frozen.
	// Chains not listed keep their default.
	Frozen map[string]bool `yaml:"frozen"`
}

func (c *Config) withDefaults() Config {
	out := *c

	if out.Workers <= 0 {
		out.Workers = max(runtime.NumCPU(), 8)
	}

	if out.SortMemoryBytes <= 0 {
		out.SortMemoryBytes = 512 << 20
	}

	return out
}
