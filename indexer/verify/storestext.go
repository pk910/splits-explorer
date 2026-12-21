package verify

import (
	"fmt"
	"io"
	"time"
)

func verdict(ok bool) string {
	if ok {
		return "PASS"
	}

	return "FAIL"
}

// WriteText writes the comparison in a form meant for people.
func (r *StoresResult) WriteText(out io.Writer) error {
	var failure error

	printf := func(format string, args ...any) {
		if failure == nil {
			_, failure = fmt.Fprintf(out, format, args...)
		}
	}

	printf("stores compared in %s: %s\n", r.Duration.Round(time.Second), verdict(r.OK()))

	for _, c := range r.Chains {
		printf("\n== %s (chain %d): %s ==\n", c.Chain, c.ChainID, verdict(c.OK()))
		printf("addresses: a %d, b %d\n", c.AddressesA, c.AddressesB)
		printf("cursor block: a %d, b %d: %s\n", c.CursorA, c.CursorB, verdict(c.CursorOK()))
		printf("%-10s %12s %10s %10s %10s\n", "part", "equal", "changed", "only in a", "only in b")

		for _, part := range c.Parts {
			printf("%-10s %12d %10d %10d %10d  %s\n", part.Name, part.Equal, part.Changed,
				part.OnlyA, part.OnlyB, verdict(part.Different() == 0))
		}

		for _, part := range c.Parts {
			if len(part.Samples) == 0 {
				continue
			}

			printf("\n%s, %d of %d differences:\n", part.Name, len(part.Samples), part.Different())

			for _, sample := range part.Samples {
				printf("  %s\n", sample)
			}
		}
	}

	return failure
}
