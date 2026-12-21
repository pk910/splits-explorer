package verify

import (
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"sort"
	"strings"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/store"
)

// StoresConfig configures a comparison of two stores.
type StoresConfig struct {
	// Chains are the chains to compare. Empty means the chains that the
	// manifests of both stores list.
	Chains []string
	// EventsA and EventsB are the event policies the stores were built
	// with: which event types are stored, and which only inside another
	// event.
	EventsA, EventsB account.EventPolicy
	// Accepted are the differences that are known and explained. Nil means
	// none.
	Accepted *Accepted
	// Workers is the number of accounts read in parallel.
	Workers int
	// Samples is the number of differences shown per table and kind.
	Samples int
}

// Difference is one differing row. A is the store under test, B the
// reference.
type Difference struct {
	// Kind is DiffChanged, DiffMissing or DiffExtra.
	Kind string
	// A and B are the row in either store; one of them is nil unless the
	// row is changed.
	A, B []string
	// Columns names the columns in which a changed row differs.
	Columns []string
}

// StoreTable is the comparison of one table of one chain.
type StoreTable struct {
	Table string `json:"table"`
	// RowsA and RowsB are the rows either store holds.
	RowsA int64 `json:"rowsA"`
	RowsB int64 `json:"rowsB"`
	// Equal counts the rows that both stores hold.
	Equal int64 `json:"equal"`
	// Changed, Missing and Extra count the differences that no accepted
	// entry explains: rows with the same key and other values, rows only
	// the reference has, rows only the store under test has.
	Changed int64 `json:"changed"`
	Missing int64 `json:"missing"`
	Extra   int64 `json:"extra"`
	// Accepted counts the differences an accepted entry explains, by the
	// entry's name.
	Accepted map[string]int64 `json:"accepted,omitempty"`
	// Implied counts differences of the event order that follow from
	// differing event rows: the events both stores hold are in one order.
	Implied int64 `json:"implied,omitempty"`
	// Samples shows some of the unexplained differences.
	Samples []string `json:"samples,omitempty"`
}

// AcceptedTotal returns the number of accepted differences of the table.
func (t *StoreTable) AcceptedTotal() int64 {
	var total int64
	for _, count := range t.Accepted {
		total += count
	}

	return total
}

// OK reports whether the table has no unexplained difference.
func (t *StoreTable) OK() bool { return t.Changed == 0 && t.Missing == 0 && t.Extra == 0 }

// StoreChain is the comparison of one chain.
type StoreChain struct {
	Chain   string `json:"chain"`
	ChainID uint64 `json:"chainId"`
	// A and B are what decoding either store told.
	A *ChainStats `json:"a"`
	B *ChainStats `json:"b"`

	Tables []*StoreTable `json:"tables"`
}

// CursorOK reports whether both stores stand at the same block. Batch,
// blockTime and the time of the last write are not compared: a store that
// was indexed has many batches and the real time of its block, an imported
// one has batch 0 and the time of the dump's latest activity.
func (c *StoreChain) CursorOK() bool {
	return c.A.HasCursor && c.B.HasCursor && c.A.CursorBlock == c.B.CursorBlock
}

// OK reports whether the chain is the same in both stores, accepted
// differences aside.
func (c *StoreChain) OK() bool {
	if !c.CursorOK() || !c.A.Consistent() || !c.B.Consistent() {
		return false
	}

	for _, table := range c.Tables {
		if !table.OK() {
			return false
		}
	}

	return true
}

// StoresResult is the outcome of "verify stores".
type StoresResult struct {
	Duration time.Duration `json:"duration"`
	Chains   []*StoreChain `json:"chains"`
}

// OK reports whether every chain passed.
func (r *StoresResult) OK() bool {
	for _, c := range r.Chains {
		if !c.OK() {
			return false
		}
	}

	return len(r.Chains) > 0
}

// Comparer compares two stores: a chain indexed from its first block with
// the imported snapshot, or a store indexed forward from one dump with the
// import of a later dump.
type Comparer interface {
	// Compare decodes both stores into rows and compares them table by
	// table and chain by chain.
	Compare(ctx context.Context) (*StoresResult, error)
}

type comparer struct {
	log  logrus.FieldLogger
	cfg  StoresConfig
	a, b store.Store
	seed maphash.Seed
}

var _ Comparer = (*comparer)(nil)

// NewComparer returns the comparison of the store under test a with the
// reference store b.
func NewComparer(log logrus.FieldLogger, cfg *StoresConfig, a, b store.Store) Comparer {
	out := &comparer{
		log:  log.WithField("package", "verify"),
		cfg:  *cfg,
		a:    a,
		b:    b,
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

func (c *comparer) Compare(ctx context.Context) (*StoresResult, error) {
	started := time.Now()

	chains, err := c.chains(ctx)
	if err != nil {
		return nil, err
	}

	result := &StoresResult{Chains: make([]*StoreChain, 0, len(chains))}

	for _, info := range chains {
		compared, err := c.compareChain(ctx, info)
		if err != nil {
			return nil, fmt.Errorf("verify: chain %s: %w", info.Name, err)
		}

		result.Chains = append(result.Chains, compared)
	}

	result.Duration = time.Since(started)

	return result, nil
}

// chains returns the chains to compare: the configured ones, or those both
// manifests list. A store that was indexed from a chain's first block has
// no manifest, so its chains must be named.
func (c *comparer) chains(ctx context.Context) ([]chain.Info, error) {
	if len(c.cfg.Chains) > 0 {
		out := make([]chain.Info, 0, len(c.cfg.Chains))

		for _, name := range c.cfg.Chains {
			info, err := chain.ByName(name)
			if err != nil {
				return nil, err
			}

			out = append(out, info)
		}

		return out, nil
	}

	manifestA, err := registry.ReadManifest(ctx, c.a)
	if err != nil {
		return nil, fmt.Errorf("verify: read manifest of store a: %w", err)
	}

	manifestB, err := registry.ReadManifest(ctx, c.b)
	if err != nil {
		return nil, fmt.Errorf("verify: read manifest of store b: %w", err)
	}

	inB := make(map[uint64]struct{}, len(manifestB.Chains))
	for _, entry := range manifestB.Chains {
		inB[entry.ID] = struct{}{}
	}

	out := make([]chain.Info, 0, len(manifestA.Chains))

	for _, entry := range manifestA.Chains {
		if _, ok := inB[entry.ID]; ok {
			out = append(out, chain.Info{Name: entry.Name, ID: entry.ID, Frozen: entry.Frozen})
		}
	}

	if len(out) == 0 {
		return nil, errors.New("verify: the manifests of the two stores share no chain; name the chains to compare")
	}

	return out, nil
}

// tableCounts holds, per table, how often each row (by hash) is present.
type tableCounts map[string]map[uint64]int32

func (t tableCounts) add(table string, hash uint64) {
	rows := t[table]
	if rows == nil {
		rows = make(map[uint64]int32, 1024)
		t[table] = rows
	}

	rows[hash]++
}

// take removes one occurrence of a row and reports whether there was one.
func (t tableCounts) take(table string, hash uint64) bool {
	rows := t[table]
	if rows[hash] == 0 {
		return false
	}

	if rows[hash]--; rows[hash] == 0 {
		delete(rows, hash)
	}

	return true
}

func (t tableCounts) empty() bool {
	for _, rows := range t {
		if len(rows) > 0 {
			return false
		}
	}

	return true
}

func (c *comparer) compareChain(ctx context.Context, info chain.Info) (*StoreChain, error) {
	log := c.log.WithField("chain", info.Name)
	result := &StoreChain{Chain: info.Name, ChainID: info.ID}
	tables := make(map[string]*StoreTable, 40)

	table := func(name string) *StoreTable {
		t := tables[name]
		if t == nil {
			t = &StoreTable{Table: name}
			tables[name] = t
		}

		return t
	}

	// First pass: rows as hashes. What is left in onlyA and onlyB after it
	// are the rows one store has and the other lacks.
	onlyA := make(tableCounts, 40)
	onlyB := make(tableCounts, 40)

	log.Info("reading store a")

	var err error

	result.A, err = ChainRows(ctx, c.a, info.ID, c.cfg.EventsA, c.cfg.Workers,
		func(name string, values []string) {
			table(name).RowsA++
			onlyA.add(name, hashRow(c.seed, values))
		})
	if err != nil {
		return nil, fmt.Errorf("store a: %w", err)
	}

	log.Info("reading store b")

	result.B, err = ChainRows(ctx, c.b, info.ID, c.cfg.EventsB, c.cfg.Workers,
		func(name string, values []string) {
			t := table(name)
			t.RowsB++

			hash := hashRow(c.seed, values)
			if onlyA.take(name, hash) {
				t.Equal++
			} else {
				onlyB.add(name, hash)
			}
		})
	if err != nil {
		return nil, fmt.Errorf("store b: %w", err)
	}

	// Second pass, only if something differs: read the differing rows in
	// full.
	rowsA, rowsB := map[string][][]string{}, map[string][][]string{}

	if !onlyA.empty() {
		if rowsA, err = c.collect(ctx, c.a, info.ID, c.cfg.EventsA, onlyA); err != nil {
			return nil, fmt.Errorf("store a: %w", err)
		}
	}

	if !onlyB.empty() {
		if rowsB, err = c.collect(ctx, c.b, info.ID, c.cfg.EventsB, onlyB); err != nil {
			return nil, fmt.Errorf("store b: %w", err)
		}
	}

	for name, t := range tables {
		for _, diff := range pairRows(name, rowsA[name], rowsB[name]) {
			c.record(info.Name, t, diff)
		}
	}

	if tables[TableFeed], err = c.compareFeeds(ctx, c.a, c.b, info.ID); err != nil {
		return nil, err
	}

	names := make([]string, 0, len(tables))
	for name := range tables {
		names = append(names, name)
	}

	sort.Strings(names)

	for _, name := range names {
		result.Tables = append(result.Tables, tables[name])
	}

	return result, nil
}

// collect reads a chain again and returns the rows that wanted counts.
func (c *comparer) collect(
	ctx context.Context,
	st store.Store,
	chainID uint64,
	policy account.EventPolicy,
	wanted tableCounts,
) (map[string][][]string, error) {
	out := make(map[string][][]string, len(wanted))

	_, err := ChainRows(ctx, st, chainID, policy, c.cfg.Workers, func(name string, values []string) {
		if wanted.take(name, hashRow(c.seed, values)) {
			out[name] = append(out[name], values)
		}
	})
	if err != nil {
		return nil, err
	}

	if !wanted.empty() {
		return nil, errors.New("the store changed while it was read")
	}

	return out, nil
}

func rowKey(table string, values []string) string {
	return strings.Join(values[:min(keyColumns(table), len(values))], "\x1f")
}

// pairRows turns the rows that only one store has into differences: a row
// of each store with the same key is one changed row, the others are extra
// (a) or missing (b). The result is ordered by key.
func pairRows(table string, a, b [][]string) []*Difference {
	byKeyA := make(map[string][][]string, len(a))
	byKeyB := make(map[string][][]string, len(b))
	keys := make([]string, 0, len(a)+len(b))

	for _, row := range a {
		key := rowKey(table, row)
		if len(byKeyA[key]) == 0 {
			keys = append(keys, key)
		}

		byKeyA[key] = append(byKeyA[key], row)
	}

	for _, row := range b {
		key := rowKey(table, row)
		if len(byKeyA[key]) == 0 && len(byKeyB[key]) == 0 {
			keys = append(keys, key)
		}

		byKeyB[key] = append(byKeyB[key], row)
	}

	sort.Strings(keys)

	out := make([]*Difference, 0, len(keys))

	for _, key := range keys {
		inA, inB := byKeyA[key], byKeyB[key]

		if len(inA) == 1 && len(inB) == 1 {
			out = append(out, &Difference{
				Kind: DiffChanged, A: inA[0], B: inB[0], Columns: differingColumns(table, inA[0], inB[0]),
			})

			continue
		}

		for _, row := range inA {
			out = append(out, &Difference{Kind: DiffExtra, A: row})
		}

		for _, row := range inB {
			out = append(out, &Difference{Kind: DiffMissing, B: row})
		}
	}

	return out
}

func differingColumns(table string, a, b []string) []string {
	names := Columns[table]
	out := make([]string, 0, 2)

	for i := range a {
		if i < len(b) && a[i] == b[i] {
			continue
		}

		if i < len(names) {
			out = append(out, names[i])
		} else {
			out = append(out, fmt.Sprintf("#%d", i))
		}
	}

	return out
}

// sameOrderOfShared reports whether the events that two accounts' orders
// share are in the same order in both.
func sameOrderOfShared(a, b string) bool {
	idsA, idsB := strings.Fields(a), strings.Fields(b)

	inA := make(map[string]int, len(idsA))
	for _, id := range idsA {
		inA[id]++
	}

	inB := make(map[string]int, len(idsB))
	for _, id := range idsB {
		inB[id]++
	}

	shared := func(ids []string, other map[string]int) []string {
		out := make([]string, 0, len(ids))

		for _, id := range ids {
			if other[id] > 0 {
				out = append(out, id)
			}
		}

		return out
	}

	sharedA, sharedB := shared(idsA, inB), shared(idsB, inA)

	// An id that one side holds more often than the other has no single
	// place; that is a difference of the event rows.
	if len(sharedA) != len(sharedB) {
		return true
	}

	for i := range sharedA {
		if sharedA[i] != sharedB[i] {
			return false
		}
	}

	return true
}

// record files one difference under its table: accepted, implied or
// unexplained.
func (c *comparer) record(chainName string, t *StoreTable, diff *Difference) {
	if t.Table == TableEventOrder {
		switch {
		case diff.Kind != DiffChanged:
			// An account that has events in one store only.
			t.Implied++

			return
		case sameOrderOfShared(diff.A[2], diff.B[2]):
			t.Implied++

			return
		}
	}

	if entry := c.cfg.Accepted.Match(chainName, t.Table, diff); entry != nil {
		if t.Accepted == nil {
			t.Accepted = make(map[string]int64, 2)
		}

		t.Accepted[entry.Name]++

		return
	}

	switch diff.Kind {
	case DiffChanged:
		t.Changed++
	case DiffMissing:
		t.Missing++
	case DiffExtra:
		t.Extra++
	}

	if len(t.Samples) < 3*c.cfg.Samples {
		t.Samples = append(t.Samples, diffText(t.Table, diff))
	}
}
