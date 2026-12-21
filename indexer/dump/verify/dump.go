// Package verify compares a store with the dump it was imported from, on
// what the storage format keeps: accounts, contract settings, members with
// their shares and what they earned, token totals, the current roles of
// every address and the number of its events per kind.
//
// Both sides are turned into rows of text, one table per kind of fact, and
// the rows are compared as multisets. The store is read through package
// ledger; the dump is read once, as the COPY text pg_restore writes.
package verify

import (
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/store"
	stores "github.com/pk910/splits-explorer/indexer/verify"
)

// Config configures a comparison.
type Config struct {
	// Chains limits the check to the named chains. Empty means every chain
	// of the store's status.
	Chains []string
	// Workers is the number of addresses read in parallel.
	Workers int
	// Samples is the number of differing rows shown per table.
	Samples int
}

// TableResult is the comparison of one table of one chain.
type TableResult struct {
	Chain string `json:"chain"`
	Table string `json:"table"`
	// DumpRows is the number of rows the dump has in the table. It is zero
	// for tables that follow from several tables of the dump.
	DumpRows int64 `json:"dumpRows"`
	// NotStored counts the dump rows the store does not hold by design, per
	// reason.
	NotStored map[string]int64 `json:"notStored,omitempty"`
	// Expected is the number of rows the store must hold.
	Expected int64 `json:"expected"`
	// StoreRows is the number of rows read from the store.
	StoreRows int64 `json:"storeRows"`
	// Missing counts rows the dump gives and the store lacks; Extra counts
	// rows of the store that the dump does not give. A row that differs in
	// any value counts once in each.
	Missing int64 `json:"missing"`
	Extra   int64 `json:"extra"`
	// MissingSamples and ExtraSamples show some of those rows.
	MissingSamples []string `json:"missingSamples,omitempty"`
	ExtraSamples   []string `json:"extraSamples,omitempty"`
}

// OK reports whether the table matches.
func (t *TableResult) OK() bool { return t.Missing == 0 && t.Extra == 0 }

// ChainResult is the comparison of one chain.
type ChainResult struct {
	Chain   string `json:"chain"`
	ChainID uint64 `json:"chainId"`
	// Addresses is the number of heads read.
	Addresses int64 `json:"addresses"`
	// CursorBlock is the block in the store's cursor, DumpBlock the highest
	// block the dump mentions for the chain.
	CursorBlock uint64 `json:"cursorBlock"`
	DumpBlock   uint64 `json:"dumpBlock"`

	Tables []*TableResult `json:"tables"`
}

// OK reports whether the chain matches the dump.
func (c *ChainResult) OK() bool {
	if c.CursorBlock != c.DumpBlock {
		return false
	}

	for _, table := range c.Tables {
		if !table.OK() {
			return false
		}
	}

	return true
}

// DumpResult is the outcome of the comparison.
type DumpResult struct {
	Duration time.Duration  `json:"duration"`
	DumpRows int64          `json:"dumpRows"`
	Chains   []*ChainResult `json:"chains"`
}

// OK reports whether every chain matches.
func (r *DumpResult) OK() bool {
	for _, c := range r.Chains {
		if !c.OK() {
			return false
		}
	}

	return len(r.Chains) > 0
}

// Verifier compares a store with a dump.
type Verifier interface {
	// Dump reads the store, then the COPY text of the dump from input, and
	// compares them chain by chain.
	Dump(ctx context.Context, input io.Reader) (*DumpResult, error)
}

type verifier struct {
	log  logrus.FieldLogger
	cfg  Config
	st   store.Store
	seed maphash.Seed
}

var _ Verifier = (*verifier)(nil)

// New returns a verifier for a store.
func New(log logrus.FieldLogger, cfg *Config, st store.Store) Verifier {
	out := &verifier{
		log:  log.WithField("package", "verify"),
		cfg:  *cfg,
		st:   st,
		seed: maphash.MakeSeed(),
	}

	if out.cfg.Workers <= 0 {
		out.cfg.Workers = 64
	}

	if out.cfg.Samples <= 0 {
		out.cfg.Samples = 5
	}

	return out
}

// null stands for a NULL column in a row. No column value can equal it.
const null = "\x00null"

func (v *verifier) hash(values []string) uint64 {
	var h maphash.Hash

	h.SetSeed(v.seed)

	for _, value := range values {
		_, _ = h.WriteString(value)
		_ = h.WriteByte(0x1f)
	}

	return h.Sum64()
}

func rowText(values []string) string {
	shown := make([]string, len(values))

	for i, value := range values {
		switch {
		case value == null:
			shown[i] = `\N`
		case len(value) > 160:
			shown[i] = value[:160] + "…"
		default:
			shown[i] = value
		}
	}

	return strings.Join(shown, " | ")
}

// chainState is what is known about one chain while it is compared.
type chainState struct {
	info   chain.Info
	result *ChainResult
	// rows holds, per table, how often each row (by hash) is in the store
	// and not yet matched by a row of the dump.
	rows   map[string]map[uint64]int32
	tables map[string]*TableResult
	// dump is what the rows of the dump add up to.
	dump *dumpChain
}

func (c *chainState) table(name string) *TableResult {
	t := c.tables[name]
	if t == nil {
		t = &TableResult{Chain: c.info.Name, Table: name}
		c.tables[name] = t
	}

	return t
}

func (c *chainState) notStored(table, reason string, count int64) {
	t := c.table(table)
	if t.NotStored == nil {
		t.NotStored = make(map[string]int64, 2)
	}

	t.NotStored[reason] += count
}

func (v *verifier) Dump(ctx context.Context, input io.Reader) (*DumpResult, error) {
	started := time.Now()

	chains, err := v.chains(ctx)
	if err != nil {
		return nil, err
	}

	states := make(map[string]*chainState, len(chains))

	for _, info := range chains {
		state := &chainState{
			info:   info,
			result: &ChainResult{Chain: info.Name, ChainID: info.ID},
			rows:   make(map[string]map[uint64]int32, 40),
			tables: make(map[string]*TableResult, 40),
			dump:   newDumpChain(info),
		}
		states[info.Name] = state

		v.log.WithField("chain", info.Name).Info("reading the store")

		if err := v.readStore(ctx, state, nil); err != nil {
			return nil, fmt.Errorf("verify: chain %s: %w", info.Name, err)
		}
	}

	v.log.Info("reading the dump")

	total, err := v.readDump(ctx, input, states)
	if err != nil {
		return nil, err
	}

	result := &DumpResult{DumpRows: total}

	for _, info := range chains {
		state := states[info.Name]

		if err := v.finish(ctx, state); err != nil {
			return nil, fmt.Errorf("verify: chain %s: %w", info.Name, err)
		}

		result.Chains = append(result.Chains, state.result)
	}

	result.Duration = time.Since(started)

	return result, nil
}

// chains returns the chains to compare: those of the store's status, or the
// configured ones among them.
func (v *verifier) chains(ctx context.Context) ([]chain.Info, error) {
	state, err := stores.ReadStatus(ctx, v.st)
	if err != nil {
		return nil, err
	}

	if len(state.Chains) == 0 {
		return nil, errors.New("verify: the store's status lists no chain")
	}

	wanted := make(map[string]bool, len(v.cfg.Chains))
	for _, name := range v.cfg.Chains {
		wanted[name] = false
	}

	out := make([]chain.Info, 0, len(state.Chains))

	filter := len(wanted) > 0

	for _, entry := range state.Chains {
		if _, ok := wanted[entry.Name]; filter && !ok {
			continue
		}

		if filter {
			wanted[entry.Name] = true
		}

		out = append(out, chain.Info{Name: entry.Name, ID: entry.ID, Frozen: entry.Frozen})
	}

	for name, found := range wanted {
		if !found {
			return nil, fmt.Errorf("verify: chain %q is not in the store's status", name)
		}
	}

	return out, nil
}

// expect takes one row the dump gives: it is matched against the rows of
// the store, and counted as missing if the store has none left of it.
func (v *verifier) expect(state *chainState, table string, values ...string) bool {
	t := state.table(table)
	t.Expected++

	hash := v.hash(values)

	if left := state.rows[table][hash]; left > 0 {
		state.rows[table][hash] = left - 1

		return true
	}

	t.Missing++

	if len(t.MissingSamples) < v.cfg.Samples {
		t.MissingSamples = append(t.MissingSamples, rowText(values))
	}

	return false
}

// finish compares what the rows of the dump add up to, counts the rows of
// the store no row of the dump matched, and reads the store once more for
// samples of those.
func (v *verifier) finish(ctx context.Context, state *chainState) error {
	state.dump.finish(func(table string, values ...string) { v.expect(state, table, values...) },
		state.notStored)

	state.result.DumpBlock = state.dump.maxBlock

	extra := false

	for table, rows := range state.rows {
		t := state.table(table)

		for _, left := range rows {
			t.Extra += int64(left)
		}

		extra = extra || t.Extra > 0
	}

	if extra {
		err := v.readStore(ctx, state, func(table string, values []string) {
			t := state.table(table)
			hash := v.hash(values)

			if state.rows[table][hash] > 0 && len(t.ExtraSamples) < v.cfg.Samples {
				state.rows[table][hash]--
				t.ExtraSamples = append(t.ExtraSamples, rowText(values))
			}
		})
		if err != nil {
			return err
		}
	}

	names := make([]string, 0, len(state.tables))
	for name := range state.tables {
		names = append(names, name)
	}

	sort.Strings(names)

	for _, name := range names {
		state.result.Tables = append(state.result.Tables, state.tables[name])
	}

	return nil
}
