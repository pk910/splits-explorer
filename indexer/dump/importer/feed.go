package importer

import (
	"container/heap"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/sirupsen/logrus"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/dump/pgdump"
	"github.com/pk910/splits-explorer/indexer/feed"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// feedSeed keeps the newest entries of a chain's activity feed while the
// events of the dump stream past in no particular order.
type feedSeed struct {
	limit   int
	entries entryHeap
}

// entryHeap is a min-heap in feed order: the oldest entry is on top.
type entryHeap []*spxpb.FeedEntry

func (h entryHeap) Len() int           { return len(h) }
func (h entryHeap) Less(i, j int) bool { return feed.Less(h[i], h[j]) }
func (h entryHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }

func (h *entryHeap) Push(x any) {
	if entry, ok := x.(*spxpb.FeedEntry); ok {
		*h = append(*h, entry)
	}
}

func (h *entryHeap) Pop() any {
	old := *h
	last := old[len(old)-1]
	*h = old[:len(old)-1]

	return last
}

func newFeedSeed() *feedSeed {
	return &feedSeed{limit: feed.SeedEntries, entries: make(entryHeap, 0, feed.SeedEntries+1)}
}

// add offers an entry; nil is ignored.
func (s *feedSeed) add(entry *spxpb.FeedEntry) {
	if entry == nil {
		return
	}

	heap.Push(&s.entries, entry)

	if len(s.entries) > s.limit {
		heap.Pop(&s.entries)
	}
}

// mutations returns the object writes of the seeded feed: always a head, so
// that a chain without listed events still has a feed to read.
func (s *feedSeed) mutations(chainID uint64) ([]journal.Mutation, error) {
	sorted := append([]*spxpb.FeedEntry(nil), s.entries...)
	feed.Sort(sorted)

	if len(sorted) == 0 {
		return []journal.Mutation{{
			Op: journal.OpReplace, Key: spx.FeedKey(chainID),
			Data:         spx.NewWriter(spx.Header{Kind: spx.KindHead}).Bytes(),
			CacheControl: store.CacheHead, Public: true,
		}}, nil
	}

	seeded := feed.New(chainID)
	if err := seeded.Append(sorted...); err != nil {
		return nil, err
	}

	return seeded.Commit(0)
}

// feedEntryOfRow returns the feed entry of one account_events row, or nil if
// the row is not listed: its range is closed, its type is not stored as an
// entry of its own, or its account is not a contract account.
func feedEntryOfRow(
	row *pgdump.Row,
	policy interface {
		Dropped(spxpb.AccountEventType) bool
		EmbeddedOnly(spxpb.AccountEventType) bool
	},
	typeOf func(address []byte) spxpb.AccountType,
) *spxpb.FeedEntry {
	if _, _, open, err := parseRange(row.Text(rangeColumn)); err != nil || !open {
		return nil
	}

	f := &fields{row: row}
	event := &spxpb.Event{
		Type:      spxpb.AccountEventTypeFromName(f.text("event_type")),
		Timestamp: f.uint("timestamp"),
		LogIndex:  f.uint("log_index"),
	}
	address := f.address("account")
	id := f.text("id")

	if f.err() != nil || event.GetType() == spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_UNSPECIFIED ||
		policy.Dropped(event.GetType()) || policy.EmbeddedOnly(event.GetType()) {
		return nil
	}

	event.SetID(id)

	return feed.EntryOf(address, typeOf(address), event)
}

// rewriteFeeds seeds the activity feed of every imported chain from the
// dump, leaving every other object alone. Account types come from the
// contract registries the import wrote.
func (i *importer) rewriteFeeds(ctx context.Context, input io.Reader, report *Report) (*Report, error) {
	if input == nil {
		return nil, errors.New("importer: seeding feeds needs the dump as input")
	}

	manifest, err := registry.ReadManifest(ctx, i.st)
	if err != nil {
		return nil, fmt.Errorf("importer: read manifest: %w", err)
	}

	wanted := make(map[string]bool, len(i.cfg.Chains))
	for _, name := range i.cfg.Chains {
		wanted[name] = true
	}

	type target struct {
		info chain.Info
		reg  *registry.Registry
		seed *feedSeed
	}

	targets := make(map[string]*target, len(manifest.Chains))

	for _, entry := range manifest.Chains {
		if len(wanted) > 0 && !wanted[entry.Name] {
			continue
		}

		cursor, err := registry.ReadCursor(ctx, i.st, entry.ID)
		if err != nil {
			return nil, fmt.Errorf("importer: cursor of chain %s: %w", entry.Name, err)
		}

		// Once the indexer runs it appends to the feed itself; seeding again
		// would throw those entries away.
		if cursor.Batch != 0 {
			return nil, fmt.Errorf("%w: %s (batch %d)", ErrChainIndexed, entry.Name, cursor.Batch)
		}

		reg, err := registry.Load(ctx, i.st, entry.ID, i.cfg.RegistryRecordsPerChunk)
		if err != nil {
			return nil, err
		}

		targets[entry.Name] = &target{
			info: chain.Info{Name: entry.Name, ID: entry.ID}, reg: reg, seed: newFeedSeed(),
		}
	}

	if len(targets) == 0 {
		return nil, errors.New("importer: the store has no imported chain to seed a feed for")
	}

	reader := pgdump.NewReader(input)

	for count := 0; ; count++ {
		if count%65536 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}

		table, line, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, fmt.Errorf("importer: read dump: %w", err)
		}

		report.RowsInDump++

		if table.Name != "account_events" {
			continue
		}

		chainIdx, ok := table.Index(chainColumn)
		if !ok {
			return nil, fmt.Errorf("importer: table %s has no %s column", table.Name, chainColumn)
		}

		chainName, _ := pgdump.RawField(line, chainIdx)

		tgt := targets[string(chainName)]
		if tgt == nil {
			continue
		}

		row, err := pgdump.Decode(table, line)
		if err != nil {
			return nil, fmt.Errorf("importer: table %s line %d: %w", table.Name, reader.Line, err)
		}

		tgt.seed.add(feedEntryOfRow(row, i.cfg.Events, func(address []byte) spxpb.AccountType {
			contract, _ := tgt.reg.Contract(address)

			return contract.GetType()
		}))
	}

	for _, tgt := range targets {
		mutations, err := tgt.seed.mutations(tgt.info.ID)
		if err != nil {
			return nil, err
		}

		for _, m := range mutations {
			_, err := i.st.Put(ctx, m.Key, m.Data, store.PutOptions{CacheControl: m.CacheControl, Public: m.Public})
			if err != nil {
				return nil, fmt.Errorf("importer: write %s: %w", m.Key, err)
			}
		}

		i.log.WithFields(logrus.Fields{
			"chain": tgt.info.Name, "entries": len(tgt.seed.entries), "objects": len(mutations),
		}).Info("feed seeded")
	}

	return report, nil
}
