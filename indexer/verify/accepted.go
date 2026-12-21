package verify

import (
	"bytes"
	_ "embed" // the built-in list of accepted differences
	"errors"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// Kinds of difference between the store under test (a) and the reference
// store (b).
const (
	// DiffChanged: both stores have a row with this key, with other values.
	DiffChanged = "changed"
	// DiffMissing: the reference has the row, the store under test lacks it.
	DiffMissing = "missing"
	// DiffExtra: the store under test has the row, the reference lacks it.
	DiffExtra = "extra"
)

//go:embed accepted.yaml
var builtinAccepted []byte

// AcceptedEntry describes one class of difference that is known and
// explained. A difference that matches an entry is
// reported under the entry's name and does not fail the comparison.
//
// An entry is as narrow as its explanation: it names the table, the kind of
// difference, and either the rows by id or a condition on their columns.
type AcceptedEntry struct {
	// Name identifies the entry in reports.
	Name string `yaml:"name"`
	// Reason says why the difference is correct, naming the mapping code or
	// the chain data it rests on.
	Reason string `yaml:"reason"`
	// Chains limits the entry to these chains. Empty means every chain.
	Chains []string `yaml:"chains"`
	// Table is the table of the differing rows.
	Table string `yaml:"table"`
	// Difference is changed, missing or extra.
	Difference string `yaml:"difference"`
	// Columns are the only columns in which a changed row may differ.
	Columns []string `yaml:"columns"`
	// IDs limits the entry to rows whose first column is one of these.
	IDs []string `yaml:"ids"`
	// Where limits the entry to rows whose columns have these values. For a
	// changed row the reference's row is looked at, and a column listed in
	// Columns cannot be used.
	Where map[string]string `yaml:"where"`
	// A and B require values of the changed columns in the store under test
	// and in the reference: what each side is known to hold.
	A map[string]string `yaml:"a"`
	B map[string]string `yaml:"b"`

	ids map[string]struct{}
}

// Accepted is a list of accepted differences.
type Accepted struct {
	Entries []*AcceptedEntry `yaml:"accepted"`
}

// BuiltinAccepted returns the list that is part of the program:
// verify/accepted.yaml.
func BuiltinAccepted() (*Accepted, error) {
	return parseAccepted(builtinAccepted)
}

// LoadAccepted reads a list of accepted differences from a file.
func LoadAccepted(path string) (*Accepted, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("verify: read accepted differences: %w", err)
	}

	accepted, err := parseAccepted(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	return accepted, nil
}

func parseAccepted(data []byte) (*Accepted, error) {
	accepted := &Accepted{}

	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)

	if err := decoder.Decode(accepted); err != nil {
		return nil, fmt.Errorf("verify: parse accepted differences: %w", err)
	}

	names := make(map[string]struct{}, len(accepted.Entries))

	for i, entry := range accepted.Entries {
		if err := entry.validate(); err != nil {
			return nil, fmt.Errorf("verify: accepted difference %d (%q): %w", i+1, entry.Name, err)
		}

		if _, dup := names[entry.Name]; dup {
			return nil, fmt.Errorf("verify: accepted difference %q is listed twice", entry.Name)
		}

		names[entry.Name] = struct{}{}
	}

	return accepted, nil
}

// minReasonLength keeps an entry from being a bare label.
const minReasonLength = 40

func (e *AcceptedEntry) validate() error {
	if e.Name == "" {
		return errors.New("no name")
	}

	if len(strings.TrimSpace(e.Reason)) < minReasonLength {
		return errors.New("an entry needs a written reason")
	}

	if _, ok := Columns[e.Table]; !ok {
		return fmt.Errorf("unknown table %q", e.Table)
	}

	switch e.Difference {
	case DiffChanged:
		if len(e.Columns) == 0 {
			return errors.New("a changed row needs the columns that may differ")
		}
	case DiffMissing, DiffExtra:
		if len(e.Columns) != 0 || len(e.A) != 0 || len(e.B) != 0 {
			return errors.New("columns, a and b apply to changed rows only")
		}

		if len(e.IDs) == 0 && len(e.Where) == 0 {
			return errors.New("a missing or extra row must be named by ids or by a condition")
		}
	default:
		return fmt.Errorf("difference must be %s, %s or %s", DiffChanged, DiffMissing, DiffExtra)
	}

	for _, column := range e.Columns {
		if _, ok := columnIndex(e.Table, column); !ok {
			return fmt.Errorf("table %s has no column %q", e.Table, column)
		}
	}

	for column := range e.Where {
		if _, ok := columnIndex(e.Table, column); !ok {
			return fmt.Errorf("table %s has no column %q", e.Table, column)
		}

		if containsString(e.Columns, column) {
			return fmt.Errorf("column %q may differ, so it cannot be a condition", column)
		}
	}

	for _, side := range []map[string]string{e.A, e.B} {
		for column := range side {
			if !containsString(e.Columns, column) {
				return fmt.Errorf("column %q has an expected value but is not among the columns", column)
			}
		}
	}

	e.ids = make(map[string]struct{}, len(e.IDs))
	for _, id := range e.IDs {
		e.ids[strings.ToLower(id)] = struct{}{}
	}

	return nil
}

func containsString(list []string, value string) bool {
	for _, candidate := range list {
		if candidate == value {
			return true
		}
	}

	return false
}

// matchesValue compares a row value with what an entry wants; an entry
// writes NULL the way the dump does, as \N.
func matchesValue(want, got string) bool {
	if got == Null {
		return want == `\N`
	}

	return want == got
}

// covers reports whether the entry explains a difference of a chain.
func (e *AcceptedEntry) covers(chainName, table string, diff *Difference) bool {
	if e.Table != table || e.Difference != diff.Kind {
		return false
	}

	if len(e.Chains) > 0 && !containsString(e.Chains, chainName) {
		return false
	}

	// The row the conditions look at: the reference's, or the only one.
	row := diff.B
	if diff.Kind == DiffExtra {
		row = diff.A
	}

	if len(e.ids) > 0 {
		if _, ok := e.ids[strings.ToLower(row[0])]; !ok {
			return false
		}
	}

	for column, want := range e.Where {
		index, _ := columnIndex(table, column)
		if !matchesValue(want, row[index]) {
			return false
		}
	}

	if diff.Kind != DiffChanged {
		return true
	}

	for _, column := range diff.Columns {
		if !containsString(e.Columns, column) {
			return false
		}
	}

	for column, want := range e.A {
		index, _ := columnIndex(table, column)
		if !matchesValue(want, diff.A[index]) {
			return false
		}
	}

	for column, want := range e.B {
		index, _ := columnIndex(table, column)
		if !matchesValue(want, diff.B[index]) {
			return false
		}
	}

	return true
}

// Match returns the first entry that explains a difference, or nil.
func (a *Accepted) Match(chainName, table string, diff *Difference) *AcceptedEntry {
	if a == nil {
		return nil
	}

	for _, entry := range a.Entries {
		if entry.covers(chainName, table, diff) {
			return entry
		}
	}

	return nil
}
