package verify

import (
	"context"
	"fmt"

	"github.com/pk910/splits-explorer/indexer/feed"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// TableFeed is the activity feed of a chain: one row per entry.
const TableFeed = "(feed)"

// feedWindow is the largest number of newest feed entries compared: what a
// dump import puts into a feed. A store that was indexed from a chain's
// first block has a feed of all history, an imported one only the newest
// entries of the dump, so only the newest entries of the shorter feed can
// be compared.
const feedWindow = feed.SeedEntries

func feedRow(entry *spxpb.FeedEntry) []string {
	return []string{
		HexAddr(entry.GetContract()), entry.GetAccountType().SubgraphName(),
		Utoa(entry.GetTimestamp()), Utoa(entry.GetLogIndex()), feed.EventID(entry),
	}
}

// compareFeeds compares the newest entries of two feeds: as many as the
// shorter feed has, at most feedWindow. They must be the same entries in
// the same order.
func (c *comparer) compareFeeds(ctx context.Context, a, b store.Store, chainID uint64) (*StoreTable, error) {
	loadedA, err := feed.Load(ctx, a, chainID)
	if err != nil {
		return nil, fmt.Errorf("store a: %w", err)
	}

	loadedB, err := feed.Load(ctx, b, chainID)
	if err != nil {
		return nil, fmt.Errorf("store b: %w", err)
	}

	table := &StoreTable{Table: TableFeed, RowsA: int64(loadedA.Len()), RowsB: int64(loadedB.Len())}
	window := int(min(loadedA.Len(), loadedB.Len(), feedWindow))

	if window == 0 {
		return table, nil
	}

	// Newest first.
	entriesA, err := feed.Latest(ctx, a, chainID, window)
	if err != nil {
		return nil, fmt.Errorf("store a: %w", err)
	}

	entriesB, err := feed.Latest(ctx, b, chainID, window)
	if err != nil {
		return nil, fmt.Errorf("store b: %w", err)
	}

	if len(entriesA) != window || len(entriesB) != window {
		return nil, fmt.Errorf("feed: read %d and %d entries, expected %d of each",
			len(entriesA), len(entriesB), window)
	}

	// Entries that only one window holds are missing or extra; if the
	// windows hold the same entries, positions that differ are changed.
	counts := make(map[uint64]int32, window)
	rowsA := make([][]string, window)

	for i, entry := range entriesA {
		rowsA[i] = feedRow(entry)
		counts[hashRow(c.seed, rowsA[i])]++
	}

	sample := func(text string) {
		if len(table.Samples) < 3*c.cfg.Samples {
			table.Samples = append(table.Samples, text)
		}
	}

	for i, entry := range entriesB {
		row := feedRow(entry)
		hash := hashRow(c.seed, row)

		if counts[hash] > 0 {
			counts[hash]--

			continue
		}

		table.Missing++

		sample(fmt.Sprintf("only in b: entry %d from the newest: %s", i+1, rowText(row)))
	}

	for i, row := range rowsA {
		hash := hashRow(c.seed, row)
		if counts[hash] == 0 {
			continue
		}

		counts[hash]--
		table.Extra++

		sample(fmt.Sprintf("only in a: entry %d from the newest: %s", i+1, rowText(row)))
	}

	if table.Missing > 0 || table.Extra > 0 {
		table.Equal = int64(window) - table.Missing

		return table, nil
	}

	for i := range rowsA {
		rowB := feedRow(entriesB[i])

		if hashRow(c.seed, rowsA[i]) == hashRow(c.seed, rowB) {
			table.Equal++

			continue
		}

		table.Changed++

		sample(fmt.Sprintf("changed:   entry %d from the newest: a=%s b=%s", i+1, rowText(rowsA[i]),
			rowText(rowB)))
	}

	return table, nil
}
