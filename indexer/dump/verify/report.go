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
	var failure error

	printf := func(format string, args ...any) {
		if failure == nil {
			_, failure = fmt.Fprintf(out, format, args...)
		}
	}

	printf("verify dump: %s, %d dump rows read, took %s\n\n", verdict(r.OK()), r.DumpRows,
		r.Duration.Round(time.Second))

	reasons := make(map[string]int64, 4)

	var expected, stored, missing, extra int64

	for _, c := range r.Chains {
		var cExpected, cStored, cMissing, cExtra int64

		for _, t := range c.Tables {
			cExpected += t.Expected
			cStored += t.StoreRows
			cMissing += t.Missing
			cExtra += t.Extra

			for reason, count := range t.NotStored {
				reasons[reason] += count
			}
		}

		expected += cExpected
		stored += cStored
		missing += cMissing
		extra += cExtra

		printf("%-4s %-17s addresses %7d  rows expected %8d  in store %8d  missing %d  extra %d  cursor %d\n",
			verdict(c.OK()), c.Chain, c.Addresses, cExpected, cStored, cMissing, cExtra, c.CursorBlock)

		if c.CursorBlock != c.DumpBlock {
			printf("     cursor block %d differs from the dump's highest block %d\n",
				c.CursorBlock, c.DumpBlock)
		}

		for _, t := range c.Tables {
			if t.OK() {
				continue
			}

			printf("     %s: expected %d, store %d, missing %d, extra %d\n", t.Table,
				t.Expected, t.StoreRows, t.Missing, t.Extra)

			for _, sample := range t.MissingSamples {
				printf("       only in dump:  %s\n", sample)
			}

			for _, sample := range t.ExtraSamples {
				printf("       only in store: %s\n", sample)
			}
		}
	}

	printf("\ntotal: rows expected %d, in store %d, missing %d, extra %d\n", expected, stored,
		missing, extra)
	printf("dump rows the store leaves out by design:\n")

	names := make([]string, 0, len(reasons))
	for reason := range reasons {
		names = append(names, reason)
	}

	sort.Strings(names)

	for _, reason := range names {
		printf("  %9d  %s\n", reasons[reason], reason)
	}

	return failure
}
