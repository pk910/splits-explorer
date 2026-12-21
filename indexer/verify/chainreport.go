package verify

import (
	"fmt"
	"io"
	"text/tabwriter"
)

func (o Outcome) String() string {
	switch o {
	case OutcomeEqual:
		return "equal"
	case OutcomeChanged:
		return "changed after the cursor"
	case OutcomeUnknownRecipients:
		return "unknown recipients"
	case OutcomeKnownDifference:
		return "known subgraph difference"
	case OutcomeDumpDefect:
		return "dump defect: lost call handlers"
	default:
		return "unexplained"
	}
}

// Write prints the report: the counts per check, then every case that is
// not equal, with both values.
func (r *ChainReport) Write(out io.Writer) error {
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)

	_, _ = fmt.Fprintf(table, "chain\t%s (%d)\n", r.Chain, r.ChainID)
	_, _ = fmt.Fprintf(table, "seed\t%d\n", r.Seed)
	_, _ = fmt.Fprintf(table, "store cursor\tblock %d\n", r.CursorBlock)
	_, _ = fmt.Fprintf(table, "chain latest\tblock %d\n", r.LatestBlock)

	if r.Explained != "" {
		_, _ = fmt.Fprintf(table, "differences explained by\t%s\n", r.Explained)
	}

	if err := table.Flush(); err != nil {
		return err
	}

	_, _ = fmt.Fprintln(out)
	_, _ = fmt.Fprintln(table,
		"check\tsampled\tequal\tchanged after cursor\tunknown recipients\t"+
			"known subgraph difference\tdump defect\tunexplained\tnot comparable (not sampled)")

	for _, check := range r.Checks {
		_, _ = fmt.Fprintf(table, "%s\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\n",
			check.Name, check.Sampled, check.Equal, check.Changed, check.UnknownRecipients,
			check.KnownDifference, check.DumpDefect, check.Unexplained, check.NotComparable)
	}

	if err := table.Flush(); err != nil {
		return err
	}

	last := Outcome(0)

	for _, item := range r.Cases {
		if item.Outcome != last {
			last = item.Outcome

			_, _ = fmt.Fprintf(out, "\n%s:\n", item.Outcome)
		}

		_, _ = fmt.Fprintf(out, "  %s %s", item.Check, HexAddr(item.Address))

		if item.Token != nil {
			_, _ = fmt.Fprintf(out, " token %s", HexAddr(item.Token))
		}

		_, _ = fmt.Fprintf(out, "\n    stored %s\n    chain  %s\n", item.Stored, item.Chain)

		if item.Note != "" {
			_, _ = fmt.Fprintf(out, "    %s\n", item.Note)
		}
	}

	_, err := fmt.Fprintf(out, "\nunexplained differences: %d\n", r.Unexplained())

	return err
}
