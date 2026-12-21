package verify

import (
	"fmt"
	"io"
	"sort"
	"time"
)

func verdict(ok bool) string {
	if ok {
		return "PASS"
	}

	return "FAIL"
}

// WriteText writes the result in a form meant for people: one line per
// chain, the tables that differ in full, and the totals of what the store
// leaves out by design.
func (r *DumpResult) WriteText(out io.Writer) error {
	w := &printer{w: out}

	w.f("verify dump: %s, %d dump rows read, took %s\n\n", verdict(r.OK()), r.DumpRows,
		r.Duration.Round(time.Second))

	classes := make(map[string]int64, 4)

	var expected, stored, missing, extra int64

	for _, c := range r.Chains {
		var cExpected, cStored, cMissing, cExtra int64

		for _, t := range c.Tables {
			cExpected += t.Expected
			cStored += t.StoreRows
			cMissing += t.Missing
			cExtra += t.Extra

			for class, count := range t.NotStored {
				classes[class] += count
			}
		}

		expected += cExpected
		stored += cStored
		missing += cMissing
		extra += cExtra

		w.f("%-4s %-17s accounts %7d  objects %7d  rows expected %8d  in store %8d  "+
			"missing %d  extra %d  cursor %d\n",
			verdict(c.OK()), c.Chain, c.Accounts, c.Objects, cExpected, cStored, cMissing, cExtra,
			c.CursorBlock)

		if c.CursorBlock != c.DumpBlock {
			w.f("     cursor block %d differs from the dump's highest block %d\n",
				c.CursorBlock, c.DumpBlock)
		}

		if c.BadCopies != 0 || c.UnpairedLinks != 0 {
			w.f("     embedded event copies: %d of %d match no stored event; "+
				"%d upstream/derived links are one-sided\n",
				c.BadCopies, c.EmbeddedCopies, c.UnpairedLinks)
		}

		if c.CopyDifferences != 0 {
			w.f("     %d copies of other accounts' data differ from their original\n", c.CopyDifferences)

			for _, sample := range c.CopySamples {
				w.f("       %s\n", sample)
			}
		}

		if c.Unreferenced != 0 {
			w.f("     %d objects are referenced by no head\n", c.Unreferenced)
		}

		for _, t := range c.Tables {
			if t.OK() {
				continue
			}

			w.f("     %s: expected %d, store %d, missing %d, extra %d\n", t.Table,
				t.Expected, t.StoreRows, t.Missing, t.Extra)

			for _, sample := range t.MissingSamples {
				w.f("       only in dump:  %s\n", sample)
			}

			for _, sample := range t.ExtraSamples {
				w.f("       only in store: %s\n", sample)
			}
		}
	}

	w.f("\ntotal: rows expected %d, in store %d, missing %d, extra %d\n", expected, stored,
		missing, extra)
	w.f("dump rows the store leaves out by design:\n")

	names := make([]string, 0, len(classes))
	for class := range classes {
		names = append(names, class)
	}

	sort.Strings(names)

	for _, class := range names {
		w.f("  %9d  %s\n", classes[class], class)
	}

	return w.err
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
