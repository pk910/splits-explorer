// Package importer turns the Splits Postgres dump into a store: it reads the
// COPY text that pg_restore writes and produces account heads, sealed chunks,
// registries, cursors and the manifest (indexer-v1.md step 4).
package importer

import (
	"fmt"
	"runtime"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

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
	// Workers is the number of accounts built and written in parallel.
	Workers int `yaml:"workers"`
	// SortMemoryBytes bounds the memory of each external sort.
	SortMemoryBytes int `yaml:"sortMemoryBytes"`
	// RegistryRecordsPerChunk is the number of records in a sealed registry
	// chunk.
	RegistryRecordsPerChunk int `yaml:"registryRecordsPerChunk"`
	// Frozen overrides, per chain name, whether the chain is marked frozen
	// in its cursor (decision D6). Chains not listed keep their default.
	Frozen map[string]bool `yaml:"frozen"`

	// Limits are the object size thresholds (decision D8).
	Limits account.Limits `yaml:"-"`
	// Events says which event types are stored and how (decision D14).
	Events account.EventPolicy `yaml:"-"`
}

// EventPolicyConfig is the YAML form of account.EventPolicy: event types by
// their subgraph names.
type EventPolicyConfig struct {
	Drop      []string `yaml:"drop"`
	EmbedOnly []string `yaml:"embedOnly"`
}

// Policy converts the names into an event policy. A nil receiver gives the
// default policy.
func (c *EventPolicyConfig) Policy() (account.EventPolicy, error) {
	if c == nil {
		return account.DefaultEventPolicy(), nil
	}

	convert := func(names []string) ([]spxpb.AccountEventType, error) {
		out := make([]spxpb.AccountEventType, 0, len(names))

		for _, name := range names {
			typ := spxpb.AccountEventTypeFromName(name)
			if typ == spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_UNSPECIFIED {
				return nil, fmt.Errorf("importer: unknown event type %q", name)
			}

			out = append(out, typ)
		}

		return out, nil
	}

	drop, err := convert(c.Drop)
	if err != nil {
		return account.EventPolicy{}, err
	}

	embedOnly, err := convert(c.EmbedOnly)
	if err != nil {
		return account.EventPolicy{}, err
	}

	return account.EventPolicy{Drop: drop, EmbedOnly: embedOnly}, nil
}

func (c *Config) withDefaults() Config {
	out := *c

	if out.Workers <= 0 {
		out.Workers = max(runtime.NumCPU(), 8)
	}

	if out.SortMemoryBytes <= 0 {
		out.SortMemoryBytes = 512 << 20
	}

	if out.RegistryRecordsPerChunk <= 0 {
		out.RegistryRecordsPerChunk = registry.DefaultRecordsPerChunk
	}

	out.Limits = out.Limits.WithDefaults()

	return out
}
