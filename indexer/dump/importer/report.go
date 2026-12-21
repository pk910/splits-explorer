package importer

import (
	"fmt"
	"io"
	"sort"
	"sync"
	"time"
)

// Names of the files that are no kind of package files.
const (
	nameCursor = "cursor"
	nameStatus = "status"
)

// largestKept is the number of largest files the report lists per kind.
const largestKept = 10

// SizedKey is a key with the size of its file as stored.
type SizedKey struct {
	Key   string `json:"key"`
	Bytes int    `json:"bytes"`
}

// KindStats is what was written of one kind of file.
type KindStats struct {
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"`
	// Target is the size the kind aims at; zero if it has none. AboveTarget
	// counts the files that are larger.
	Target      int   `json:"target,omitempty"`
	AboveTarget int64 `json:"aboveTarget"`
	// Largest are the largest files, the largest first.
	Largest []SizedKey `json:"largest"`
}

func (k *KindStats) add(key string, size, target int) {
	k.Files++
	k.Bytes += int64(size)
	k.Target = target

	if target > 0 && size > target {
		k.AboveTarget++
	}

	k.Largest = pushLargest(k.Largest, SizedKey{Key: key, Bytes: size})
}

func pushLargest(list []SizedKey, item SizedKey) []SizedKey {
	if len(list) == largestKept && item.Bytes <= list[len(list)-1].Bytes {
		return list
	}

	list = append(list, item)
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Bytes != list[j].Bytes {
			return list[i].Bytes > list[j].Bytes
		}

		return list[i].Key < list[j].Key
	})

	if len(list) > largestKept {
		list = list[:largestKept]
	}

	return list
}

func mergeKinds(into map[string]*KindStats, from map[string]*KindStats) {
	for name, stats := range from {
		sum := into[name]
		if sum == nil {
			sum = &KindStats{}
			into[name] = sum
		}

		sum.Files += stats.Files
		sum.Bytes += stats.Bytes
		sum.Target = stats.Target
		sum.AboveTarget += stats.AboveTarget

		for _, item := range stats.Largest {
			sum.Largest = pushLargest(sum.Largest, item)
		}
	}
}

// Timings say how long the parts of a chain's import took.
type Timings struct {
	// State: reading the state tables into memory.
	State time.Duration `json:"state"`
	// Addresses: joining the events and writing the files of every address.
	Addresses time.Duration `json:"addresses"`
	// Feed: writing the chain's feed, catalog and cursor.
	Feed  time.Duration `json:"feed"`
	Total time.Duration `json:"total"`
}

// ChainReport is what the import of one chain did.
type ChainReport struct {
	Name    string `json:"name"`
	ChainID uint64 `json:"chainId"`
	Frozen  bool   `json:"frozen"`
	// CursorBlock is the highest block of the chain in the dump, CursorTime
	// the time of its latest activity.
	CursorBlock uint64 `json:"cursorBlock"`
	CursorTime  uint64 `json:"cursorTime"`

	// RowsRead counts the dump rows per table.
	RowsRead map[string]int64 `json:"rowsRead"`
	// RowsSkipped counts the rows that were not imported, per table and
	// reason.
	RowsSkipped map[string]map[string]int64 `json:"rowsSkipped"`

	// Kinds says what was written, per kind of file.
	Kinds map[string]*KindStats `json:"kinds"`
	// Objects and Bytes are the totals over all kinds.
	Objects int64 `json:"objects"`
	Bytes   int64 `json:"bytes"`
	// TooLarge lists the files that exceed the hard limit of their kind and
	// were not written.
	TooLarge []string `json:"tooLarge,omitempty"`

	// Accounts, Contracts and Tokens count rows of the dump; Addresses the
	// addresses that got files; Lines the lines of their logs; FeedLines
	// the lines of the chain's feed.
	Accounts  int64 `json:"accounts"`
	Contracts int64 `json:"contracts"`
	Tokens    int64 `json:"tokens"`
	Addresses int64 `json:"addresses"`
	Lines     int64 `json:"lines"`
	FeedLines int64 `json:"feedLines"`
	// AddressesByChunks counts addresses by the number of their activity
	// chunks, in the classes "0", "1", "2-9", "10-99", "100+".
	AddressesByChunks map[string]int64 `json:"addressesByChunks"`
	// MaxChildren is the highest number of events derived from one event.
	MaxChildren int `json:"maxChildren"`
	// Anomalies counts irregularities of the dump by description.
	Anomalies map[string]int64 `json:"anomalies"`

	Timings Timings `json:"timings"`

	mu sync.Mutex
}

func newChainReport(name string, chainID uint64) *ChainReport {
	return &ChainReport{
		Name:              name,
		ChainID:           chainID,
		RowsRead:          make(map[string]int64, 40),
		RowsSkipped:       make(map[string]map[string]int64, 8),
		Kinds:             make(map[string]*KindStats, 12),
		AddressesByChunks: make(map[string]int64, 5),
		Anomalies:         make(map[string]int64, 4),
	}
}

func (r *ChainReport) skip(table, reason string, count int64) {
	r.mu.Lock()
	defer r.mu.Unlock()

	reasons := r.RowsSkipped[table]
	if reasons == nil {
		reasons = make(map[string]int64, 2)
		r.RowsSkipped[table] = reasons
	}

	reasons[reason] += count
}

func (r *ChainReport) anomaly(what string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.Anomalies[what]++
}

// file counts one file that was written.
func (r *ChainReport) file(kind, key string, size, target int) {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := r.Kinds[kind]
	if stats == nil {
		stats = &KindStats{}
		r.Kinds[kind] = stats
	}

	stats.add(key, size, target)
	r.Objects++
	r.Bytes += int64(size)
}

func chunkClass(chunks int) string {
	switch {
	case chunks == 0:
		return "0"
	case chunks == 1:
		return "1"
	case chunks < 10:
		return "2-9"
	case chunks < 100:
		return "10-99"
	default:
		return "100+"
	}
}

// Report is the result of an import.
type Report struct {
	Started  time.Time     `json:"started"`
	Duration time.Duration `json:"duration"`
	// Split is the time the first pass took: distributing the rows of the
	// dump by chain and table.
	Split time.Duration `json:"split"`
	// RowsInDump is the number of rows the dump holds, over all chains,
	// whether or not they were imported in this run.
	RowsInDump int64          `json:"rowsInDump"`
	Chains     []*ChainReport `json:"chains"`
	// Shared are the files that belong to no chain: the feed over all
	// chains and the status.
	Shared map[string]*KindStats `json:"shared"`
}

// Totals sums the per-chain numbers and the shared files.
func (r *Report) Totals() *ChainReport {
	sum := newChainReport("all chains", 0)

	mergeKinds(sum.Kinds, r.Shared)

	for _, stats := range r.Shared {
		sum.Objects += stats.Files
		sum.Bytes += stats.Bytes
	}

	for _, chain := range r.Chains {
		for table, count := range chain.RowsRead {
			sum.RowsRead[table] += count
		}

		for table, reasons := range chain.RowsSkipped {
			for reason, count := range reasons {
				sum.skip(table, reason, count)
			}
		}

		mergeKinds(sum.Kinds, chain.Kinds)

		for class, count := range chain.AddressesByChunks {
			sum.AddressesByChunks[class] += count
		}

		for what, count := range chain.Anomalies {
			sum.Anomalies[what] += count
		}

		sum.TooLarge = append(sum.TooLarge, chain.TooLarge...)
		sum.Objects += chain.Objects
		sum.Bytes += chain.Bytes
		sum.Accounts += chain.Accounts
		sum.Contracts += chain.Contracts
		sum.Tokens += chain.Tokens
		sum.Addresses += chain.Addresses
		sum.Lines += chain.Lines
		sum.FeedLines += chain.FeedLines
		sum.MaxChildren = max(sum.MaxChildren, chain.MaxChildren)
		sum.Timings.State += chain.Timings.State
		sum.Timings.Addresses += chain.Timings.Addresses
		sum.Timings.Feed += chain.Timings.Feed
		sum.Timings.Total += chain.Timings.Total
	}

	return sum
}

func sumValues[K comparable](m map[K]int64) int64 {
	var total int64
	for _, value := range m {
		total += value
	}

	return total
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}

	sort.Strings(keys)

	return keys
}

// printer writes formatted text and remembers the first error.
type printer struct {
	w   io.Writer
	err error
}

func (p *printer) f(format string, args ...any) {
	if p.err == nil {
		_, p.err = fmt.Fprintf(p.w, format, args...)
	}
}

func (r *ChainReport) writeText(w *printer, largest bool) {
	var skipped int64
	for _, reasons := range r.RowsSkipped {
		skipped += sumValues(reasons)
	}

	w.f("rows read %d, skipped %d, accounts %d, contracts %d, tokens %d\n",
		sumValues(r.RowsRead), skipped, r.Accounts, r.Contracts, r.Tokens)
	w.f("addresses %d, lines %d, feed lines %d (most events derived from one event: %d)\n",
		r.Addresses, r.Lines, r.FeedLines, r.MaxChildren)
	w.f("timings: state %s, addresses %s, feed %s, total %s\n",
		r.Timings.State.Round(time.Millisecond), r.Timings.Addresses.Round(time.Millisecond),
		r.Timings.Feed.Round(time.Millisecond), r.Timings.Total.Round(time.Millisecond))

	w.f("files by kind:\n")

	for _, kind := range sortedKeys(r.Kinds) {
		stats := r.Kinds[kind]
		w.f("  %-16s %9d files %14d bytes", kind, stats.Files, stats.Bytes)

		if stats.Target > 0 {
			w.f("  above %d bytes: %d", stats.Target, stats.AboveTarget)
		}

		w.f("\n")
	}

	w.f("  %-16s %9d files %14d bytes\n", "total", r.Objects, r.Bytes)

	for _, key := range r.TooLarge {
		w.f("not written, above the hard limit: %s\n", key)
	}

	w.f("addresses by activity chunks:")

	for _, class := range []string{"0", "1", "2-9", "10-99", "100+"} {
		w.f("  %s: %d", class, r.AddressesByChunks[class])
	}

	w.f("\n")

	if len(r.RowsSkipped) > 0 {
		w.f("rows skipped:\n")

		for _, table := range sortedKeys(r.RowsSkipped) {
			for _, reason := range sortedKeys(r.RowsSkipped[table]) {
				w.f("  %-40s %9d  %s\n", table, r.RowsSkipped[table][reason], reason)
			}
		}
	}

	for _, what := range sortedKeys(r.Anomalies) {
		w.f("anomaly: %s: %d\n", what, r.Anomalies[what])
	}

	if !largest {
		return
	}

	for _, kind := range sortedKeys(r.Kinds) {
		w.f("largest files of kind %q:\n", kind)

		for _, item := range r.Kinds[kind].Largest {
			w.f("  %9d  %s\n", item.Bytes, item.Key)
		}
	}
}

// WriteText writes the report in a form meant for people.
func (r *Report) WriteText(out io.Writer) error {
	w := &printer{w: out}

	w.f("import started %s, took %s (first pass %s)\n", r.Started.UTC().Format(time.RFC3339),
		r.Duration.Round(time.Second), r.Split.Round(time.Second))
	w.f("rows in the dump: %d\n\n", r.RowsInDump)

	w.f("== all chains ==\n")
	r.Totals().writeText(w, true)

	for _, chain := range r.Chains {
		w.f("\n== %s (chain %d) ==\n", chain.Name, chain.ChainID)
		w.f("cursor block %d, block time %d, frozen %t\n", chain.CursorBlock, chain.CursorTime, chain.Frozen)
		chain.writeText(w, false)
	}

	return w.err
}
