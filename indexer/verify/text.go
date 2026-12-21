package verify

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
)

const maxShown = 160

func shown(value string) string {
	switch {
	case value == Null:
		return `\N`
	case len(value) > maxShown:
		return value[:maxShown] + "…"
	default:
		return value
	}
}

func rowText(values []string) string {
	parts := make([]string, len(values))
	for i, value := range values {
		parts[i] = shown(value)
	}

	return strings.Join(parts, " | ")
}

// orderText shows where two event orders part.
func orderText(a, b string) string {
	idsA, idsB := strings.Fields(a), strings.Fields(b)

	for i := 0; i < len(idsA) && i < len(idsB); i++ {
		if idsA[i] != idsB[i] {
			return fmt.Sprintf("event %d of %d: a has %s, b has %s", i+1, len(idsA), idsA[i], idsB[i])
		}
	}

	return fmt.Sprintf("a has %d events, b has %d", len(idsA), len(idsB))
}

// diffText describes one difference for people.
func diffText(table string, diff *Difference) string {
	switch diff.Kind {
	case DiffMissing:
		return "only in b: " + rowText(diff.B)
	case DiffExtra:
		return "only in a: " + rowText(diff.A)
	}

	key := rowText(diff.A[:min(keyColumns(table), len(diff.A))])

	if table == TableEventOrder {
		return "changed:   " + key + ": " + orderText(diff.A[2], diff.B[2])
	}

	parts := make([]string, 0, len(diff.Columns))

	for _, column := range diff.Columns {
		index, ok := columnIndex(table, column)
		if !ok {
			continue
		}

		parts = append(parts, fmt.Sprintf("%s: a=%s b=%s", column, shown(diff.A[index]), shown(diff.B[index])))
	}

	return "changed:   " + key + ": " + strings.Join(parts, "; ")
}

func verdict(ok bool) string {
	if ok {
		return "PASS"
	}

	return "FAIL"
}

// WriteText writes the result in a form meant for people: one block per
// chain with a line per table, the unexplained differences of each table
// with samples, and the accepted differences by entry.
func (r *StoresResult) WriteText(out io.Writer) error {
	w := &printer{w: out}

	w.f("verify stores: %s, took %s (a: store under test, b: reference)\n", verdict(r.OK()),
		r.Duration.Round(time.Second))

	for _, c := range r.Chains {
		w.f("\n%s %s (chain %d)\n", verdict(c.OK()), c.Chain, c.ChainID)
		w.f("  cursor: a %s, b %s: %s (only the block is compared)\n", cursorText(c.A),
			cursorText(c.B), verdict(c.CursorOK()))
		w.f("  a: %d accounts, %d objects, %d rows; b: %d accounts, %d objects, %d rows\n",
			c.A.Accounts, c.A.Objects, c.A.Rows, c.B.Accounts, c.B.Objects, c.B.Rows)

		for _, side := range []struct {
			name  string
			stats *ChainStats
		}{{"a", c.A}, {"b", c.B}} {
			if side.stats.Consistent() {
				continue
			}

			w.f("  store %s is not consistent: %d of %d embedded event copies match no stored event, "+
				"%d upstream/derived links are one-sided, %d objects belong to no head\n",
				side.name, side.stats.BadCopies, side.stats.EmbeddedCopies, side.stats.UnpairedLinks,
				side.stats.Unreferenced)

			if side.stats.CopyDifferences != 0 {
				w.f("  store %s: %d copies of other accounts' data differ from their original\n",
					side.name, side.stats.CopyDifferences)

				for _, sample := range side.stats.CopySamples {
					w.f("    %s\n", sample)
				}
			}
		}

		w.f("  %-42s %8s %8s %8s %8s %8s %8s %8s\n", "table", "a", "b", "equal", "changed",
			"missing", "extra", "accepted")

		accepted := make(map[string]int64, 4)

		for _, t := range c.Tables {
			w.f("  %-42s %8d %8d %8d %8d %8d %8d %8d\n", t.Table, t.RowsA, t.RowsB, t.Equal,
				t.Changed, t.Missing, t.Extra, t.AcceptedTotal())

			for name, count := range t.Accepted {
				accepted[name] += count
			}
		}

		for _, t := range c.Tables {
			if t.Table == TableFeed {
				w.f("  %s: a has %d entries, b has %d; the newest %d of each are compared, in order\n",
					t.Table, t.RowsA, t.RowsB, t.Equal+t.Changed+t.Missing)
			}

			if t.Implied > 0 {
				w.f("  %s: %d differences follow from differing event rows\n", t.Table, t.Implied)
			}

			if t.OK() {
				continue
			}

			w.f("  %s: %d changed, %d missing in a, %d extra in a\n", t.Table, t.Changed, t.Missing,
				t.Extra)

			for _, sample := range t.Samples {
				w.f("    %s\n", sample)
			}
		}

		names := make([]string, 0, len(accepted))
		for name := range accepted {
			names = append(names, name)
		}

		sort.Strings(names)

		for _, name := range names {
			w.f("  accepted: %6d  %s\n", accepted[name], name)
		}
	}

	return w.err
}

func cursorText(stats *ChainStats) string {
	if !stats.HasCursor {
		return "none"
	}

	return fmt.Sprintf("block %d (batch %d, blockTime %d)", stats.CursorBlock, stats.CursorBatch,
		stats.CursorBlockTime)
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
