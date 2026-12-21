package importer

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

// Object kinds as the report names them.
const (
	KindHead          = "account head"
	KindEventChunk    = "event chunk"
	KindRelationChunk = "relation chunk"
	KindLargeState    = "large state object"
	KindRegistryHead  = "registry head"
	KindRegistryChunk = "registry chunk"
	KindCursor        = "cursor"
	KindManifest      = "manifest"
	KindFeedHead      = "feed head"
	KindFeedChunk     = "feed chunk"
	KindOther         = "other"
)

// kindOfKey classifies a store key by its shape (architecture.md 5.5).
func kindOfKey(key string) string {
	parts := strings.Split(key, "/")

	switch {
	case key == "v1/manifest":
		return KindManifest
	case len(parts) == 3 && parts[2] == "cursor":
		return KindCursor
	case len(parts) == 3 && parts[2] == "feed":
		return KindFeedHead
	case len(parts) == 4 && parts[2] == "feed":
		return KindFeedChunk
	case len(parts) == 4 && parts[2] == "reg":
		return KindRegistryHead
	case len(parts) == 5 && parts[2] == "reg":
		return KindRegistryChunk
	case len(parts) == 4 && parts[2] == "a":
		return KindHead
	case len(parts) == 6 && parts[2] == "a" && parts[4] == "e":
		return KindEventChunk
	case len(parts) == 6 && parts[2] == "a" && parts[4] == "r":
		return KindRelationChunk
	case len(parts) == 6 && parts[2] == "a" && parts[4] == "s":
		return KindLargeState
	default:
		return KindOther
	}
}

// ObjectStats counts objects and their bytes.
type ObjectStats struct {
	Count int64 `json:"count"`
	Bytes int64 `json:"bytes"`
}

// SizedKey is a store key with the size of its object.
type SizedKey struct {
	Key   string `json:"key"`
	Bytes int    `json:"bytes"`
}

// ChainReport is what the import of one chain did.
type ChainReport struct {
	Name    string `json:"name"`
	ChainID uint64 `json:"chainId"`
	Frozen  bool   `json:"frozen"`
	// CursorBlock is the highest block of the chain in the dump.
	CursorBlock uint64 `json:"cursorBlock"`

	// RowsRead counts the dump rows per table.
	RowsRead map[string]int64 `json:"rowsRead"`
	// RowsSkipped counts the rows that were not imported, per table and
	// reason.
	RowsSkipped map[string]map[string]int64 `json:"rowsSkipped"`

	// Objects counts the objects written, per kind.
	Objects map[string]*ObjectStats `json:"objects"`
	// LargestHeads are the biggest account heads.
	LargestHeads []SizedKey `json:"largestHeads"`
	// LargestObjects are the biggest objects of any kind.
	LargestObjects []SizedKey `json:"largestObjects"`
	// HeadsOverTarget and HeadsOverHardCap count heads above the limits.
	HeadsOverTarget  int64 `json:"headsOverTarget"`
	HeadsOverHardCap int64 `json:"headsOverHardCap"`
	// AccountsByEventChunks counts accounts by their number of sealed event
	// chunks, in the classes "0", "1", "2-9", "10-99", "100+".
	AccountsByEventChunks map[string]int64 `json:"accountsByEventChunks"`

	Accounts  int64 `json:"accounts"`
	Contracts int64 `json:"contracts"`
	Tokens    int64 `json:"tokens"`

	// Events counts the events written as entries of their own.
	Events int64 `json:"events"`
	// EmbeddedChildren and EmbeddedUpstreams count the copies of events
	// stored inside other events.
	EmbeddedChildren  int64 `json:"embeddedChildren"`
	EmbeddedUpstreams int64 `json:"embeddedUpstreams"`
	// MaxChildren is the highest number of children of one event.
	MaxChildren int `json:"maxChildren"`

	// EventIDFallbacks counts, per id shape, the event ids that could not be
	// rebuilt from their parts and are stored verbatim.
	EventIDFallbacks map[string]int64 `json:"eventIdFallbacks"`
	// EventDataFallbacks counts the events whose data string is stored
	// verbatim.
	EventDataFallbacks int64 `json:"eventDataFallbacks"`
	// MissingUpstream counts, per event type, the events whose upstream
	// event is not in the store; they keep its id as a string.
	MissingUpstream map[string]int64 `json:"missingUpstream"`
	// Anomalies counts other irregularities by description.
	Anomalies map[string]int64 `json:"anomalies"`

	Duration time.Duration `json:"duration"`

	mu sync.Mutex
}

func newChainReport(name string, chainID uint64) *ChainReport {
	return &ChainReport{
		Name:                  name,
		ChainID:               chainID,
		RowsRead:              make(map[string]int64, 40),
		RowsSkipped:           make(map[string]map[string]int64, 8),
		Objects:               make(map[string]*ObjectStats, 8),
		AccountsByEventChunks: make(map[string]int64, 5),
		EventIDFallbacks:      make(map[string]int64, 4),
		MissingUpstream:       make(map[string]int64, 4),
		Anomalies:             make(map[string]int64, 4),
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

const topN = 20

func pushTop(list []SizedKey, item SizedKey) []SizedKey {
	if len(list) == topN && item.Bytes <= list[len(list)-1].Bytes {
		return list
	}

	list = append(list, item)
	sort.Slice(list, func(i, j int) bool { return list[i].Bytes > list[j].Bytes })

	if len(list) > topN {
		list = list[:topN]
	}

	return list
}

func (r *ChainReport) object(key string, size, headTarget, headHardCap int) {
	kind := kindOfKey(key)

	r.mu.Lock()
	defer r.mu.Unlock()

	stats := r.Objects[kind]
	if stats == nil {
		stats = &ObjectStats{}
		r.Objects[kind] = stats
	}

	stats.Count++
	stats.Bytes += int64(size)
	r.LargestObjects = pushTop(r.LargestObjects, SizedKey{Key: key, Bytes: size})

	if kind != KindHead {
		return
	}

	r.LargestHeads = pushTop(r.LargestHeads, SizedKey{Key: key, Bytes: size})

	if size > headTarget {
		r.HeadsOverTarget++
	}

	if size > headHardCap {
		r.HeadsOverHardCap++
	}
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
	// RowsInDump is the number of rows the dump holds, over all chains,
	// whether or not they were imported in this run.
	RowsInDump int64          `json:"rowsInDump"`
	Chains     []*ChainReport `json:"chains"`
}

// Totals sums the per-chain numbers.
func (r *Report) Totals() *ChainReport {
	total := newChainReport("all chains", 0)

	for _, chain := range r.Chains {
		for table, count := range chain.RowsRead {
			total.RowsRead[table] += count
		}

		for table, reasons := range chain.RowsSkipped {
			for reason, count := range reasons {
				total.skip(table, reason, count)
			}
		}

		for kind, stats := range chain.Objects {
			sum := total.Objects[kind]
			if sum == nil {
				sum = &ObjectStats{}
				total.Objects[kind] = sum
			}

			sum.Count += stats.Count
			sum.Bytes += stats.Bytes
		}

		for _, item := range chain.LargestHeads {
			total.LargestHeads = pushTop(total.LargestHeads, item)
		}

		for _, item := range chain.LargestObjects {
			total.LargestObjects = pushTop(total.LargestObjects, item)
		}

		for class, count := range chain.AccountsByEventChunks {
			total.AccountsByEventChunks[class] += count
		}

		for shape, count := range chain.EventIDFallbacks {
			total.EventIDFallbacks[shape] += count
		}

		for typ, count := range chain.MissingUpstream {
			total.MissingUpstream[typ] += count
		}

		for what, count := range chain.Anomalies {
			total.Anomalies[what] += count
		}

		total.HeadsOverTarget += chain.HeadsOverTarget
		total.HeadsOverHardCap += chain.HeadsOverHardCap
		total.Accounts += chain.Accounts
		total.Contracts += chain.Contracts
		total.Tokens += chain.Tokens
		total.Events += chain.Events
		total.EmbeddedChildren += chain.EmbeddedChildren
		total.EmbeddedUpstreams += chain.EmbeddedUpstreams
		total.EventDataFallbacks += chain.EventDataFallbacks
		total.MaxChildren = max(total.MaxChildren, chain.MaxChildren)
		total.Duration += chain.Duration
	}

	return total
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

func (r *ChainReport) writeText(w *printer, detail bool) {
	var skipped int64
	for _, reasons := range r.RowsSkipped {
		skipped += sumValues(reasons)
	}

	w.f("rows read %d, skipped %d, accounts %d, contracts %d, tokens %d\n",
		sumValues(r.RowsRead), skipped, r.Accounts, r.Contracts, r.Tokens)
	w.f("events %d (+ %d embedded children, %d embedded upstream copies; "+
		"most children on one event: %d)\n",
		r.Events, r.EmbeddedChildren, r.EmbeddedUpstreams, r.MaxChildren)

	var objects, bytes int64

	w.f("objects by kind:\n")

	for _, kind := range sortedKeys(r.Objects) {
		stats := r.Objects[kind]
		objects += stats.Count
		bytes += stats.Bytes
		w.f("  %-20s %9d objects %14d bytes\n", kind, stats.Count, stats.Bytes)
	}

	w.f("  %-20s %9d objects %14d bytes\n", "total", objects, bytes)
	w.f("heads over target size: %d, over hard cap: %d\n",
		r.HeadsOverTarget, r.HeadsOverHardCap)

	w.f("accounts by sealed event chunks:")

	for _, class := range []string{"0", "1", "2-9", "10-99", "100+"} {
		w.f("  %s: %d", class, r.AccountsByEventChunks[class])
	}

	w.f("\n")

	if len(r.RowsSkipped) > 0 {
		w.f("rows skipped:\n")

		for _, table := range sortedKeys(r.RowsSkipped) {
			for _, reason := range sortedKeys(r.RowsSkipped[table]) {
				w.f("  %-36s %9d  %s\n", table, r.RowsSkipped[table][reason], reason)
			}
		}
	}

	w.f("event ids stored verbatim (round trip failed): %d\n", sumValues(r.EventIDFallbacks))

	for _, shape := range sortedKeys(r.EventIDFallbacks) {
		w.f("  %-36s %9d\n", shape, r.EventIDFallbacks[shape])
	}

	w.f("event data stored verbatim: %d\n", r.EventDataFallbacks)
	w.f("events whose upstream event is not stored: %d\n", sumValues(r.MissingUpstream))

	for _, typ := range sortedKeys(r.MissingUpstream) {
		w.f("  %-36s %9d\n", typ, r.MissingUpstream[typ])
	}

	for _, what := range sortedKeys(r.Anomalies) {
		w.f("anomaly: %s: %d\n", what, r.Anomalies[what])
	}

	if !detail {
		return
	}

	w.f("largest heads:\n")

	for _, item := range r.LargestHeads {
		w.f("  %9d  %s\n", item.Bytes, item.Key)
	}

	w.f("largest objects:\n")

	for _, item := range r.LargestObjects {
		w.f("  %9d  %s\n", item.Bytes, item.Key)
	}
}

// WriteText writes the report in a form meant for people.
func (r *Report) WriteText(out io.Writer) error {
	w := &printer{w: out}

	w.f("import started %s, took %s\n", r.Started.UTC().Format(time.RFC3339),
		r.Duration.Round(time.Second))
	w.f("rows in the dump: %d\n\n", r.RowsInDump)

	w.f("== all chains ==\n")
	r.Totals().writeText(w, true)

	for _, chain := range r.Chains {
		w.f("\n== %s (chain %d) ==\n", chain.Name, chain.ChainID)
		w.f("cursor block %d, frozen %t, took %s\n", chain.CursorBlock, chain.Frozen,
			chain.Duration.Round(time.Second))
		chain.writeText(w, false)
	}

	return w.err
}
