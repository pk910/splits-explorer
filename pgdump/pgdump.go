// Package pgdump reads the text that "pg_restore -a -f -" writes for a
// PostgreSQL dump: one COPY block per table, rows as tab-separated text.
//
// It needs no PostgreSQL server. Columns are addressed by name, never by
// position.
package pgdump

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Table is the table of a COPY block.
type Table struct {
	// Name is the table name without its schema.
	Name string
	// Columns are the column names in the order of the row fields.
	Columns []string

	index map[string]int
}

// NewTable returns a table with the given columns.
func NewTable(name string, columns []string) *Table {
	index := make(map[string]int, len(columns))
	for i, column := range columns {
		index[column] = i
	}

	return &Table{Name: name, Columns: columns, index: index}
}

// Index returns the position of a column.
func (t *Table) Index(column string) (int, bool) {
	i, ok := t.index[column]

	return i, ok
}

// Header returns the COPY statement that opens the table's block.
func (t *Table) Header() string {
	quoted := make([]string, len(t.Columns))

	for i, column := range t.Columns {
		quoted[i] = column
		if needsQuotes(column) {
			quoted[i] = `"` + column + `"`
		}
	}

	return fmt.Sprintf("COPY public.%s (%s) FROM stdin;", t.Name, strings.Join(quoted, ", "))
}

// needsQuotes reports whether pg_dump quotes a column name. Only the reserved
// words that occur in the Splits schema matter here.
func needsQuotes(column string) bool {
	return column == "timestamp" || column == "to"
}

// Terminator is the line that ends a COPY block.
const Terminator = `\.`

// ErrSyntax is returned for input that is not COPY text.
var ErrSyntax = errors.New("pgdump: malformed COPY text")

// Reader iterates over the rows of all COPY blocks of a stream.
type Reader struct {
	br    *bufio.Reader
	table *Table
	line  []byte
	// Line is the number of the line last returned, counted from 1.
	Line int
}

// NewReader returns a reader over COPY text.
func NewReader(r io.Reader) *Reader {
	return &Reader{br: bufio.NewReaderSize(r, 1<<20)}
}

// readLine returns the next line without its line break. The slice is valid
// until the next call.
func (r *Reader) readLine() ([]byte, error) {
	r.line = r.line[:0]

	for {
		part, err := r.br.ReadSlice('\n')
		r.line = append(r.line, part...)

		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}

		if err != nil && (!errors.Is(err, io.EOF) || len(r.line) == 0) {
			return nil, err
		}

		break
	}

	r.Line++

	return bytes.TrimRight(r.line, "\r\n"), nil
}

// Next returns the next row: its table and the raw line, fields still
// escaped. The line is valid until the next call. At the end of the stream
// it returns io.EOF.
func (r *Reader) Next() (*Table, []byte, error) {
	for {
		line, err := r.readLine()
		if err != nil {
			if errors.Is(err, io.EOF) && r.table != nil {
				return nil, nil, fmt.Errorf("%w: stream ends inside table %s",
					ErrSyntax, r.table.Name)
			}

			return nil, nil, err
		}

		if r.table != nil {
			if string(line) == Terminator {
				r.table = nil

				continue
			}

			return r.table, line, nil
		}

		if !bytes.HasPrefix(line, []byte("COPY ")) {
			continue
		}

		table, err := parseHeader(string(line))
		if err != nil {
			return nil, nil, fmt.Errorf("line %d: %w", r.Line, err)
		}

		r.table = table
	}
}

func parseHeader(line string) (*Table, error) {
	rest, ok := strings.CutPrefix(line, "COPY ")
	if !ok {
		return nil, fmt.Errorf("%w: not a COPY statement", ErrSyntax)
	}

	rest, ok = strings.CutSuffix(rest, " FROM stdin;")
	if !ok {
		return nil, fmt.Errorf("%w: COPY statement without FROM stdin", ErrSyntax)
	}

	name, columns, ok := strings.Cut(rest, " (")
	if !ok || !strings.HasSuffix(columns, ")") {
		return nil, fmt.Errorf("%w: COPY statement without column list", ErrSyntax)
	}

	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		name = name[i+1:]
	}

	parts := strings.Split(strings.TrimSuffix(columns, ")"), ", ")
	for i, part := range parts {
		parts[i] = strings.Trim(part, `"`)
	}

	return NewTable(strings.Trim(name, `"`), parts), nil
}

// RawField returns the raw (still escaped) field at position index of a row
// line, without decoding the others.
func RawField(line []byte, index int) ([]byte, bool) {
	for i := 0; ; i++ {
		end := bytes.IndexByte(line, '\t')
		if i == index {
			if end < 0 {
				return line, true
			}

			return line[:end], true
		}

		if end < 0 {
			return nil, false
		}

		line = line[end+1:]
	}
}

// Row is one decoded row.
type Row struct {
	table  *Table
	values []string
	nulls  []bool
	err    error
}

// Decode splits a raw line into fields and resolves the escapes.
func Decode(table *Table, line []byte) (*Row, error) {
	row := &Row{
		table:  table,
		values: make([]string, 0, len(table.Columns)),
		nulls:  make([]bool, 0, len(table.Columns)),
	}

	for {
		end := bytes.IndexByte(line, '\t')

		field := line
		if end >= 0 {
			field = line[:end]
		}

		if string(field) == `\N` {
			row.values = append(row.values, "")
			row.nulls = append(row.nulls, true)
		} else {
			value, err := unescape(field)
			if err != nil {
				return nil, err
			}

			row.values = append(row.values, value)
			row.nulls = append(row.nulls, false)
		}

		if end < 0 {
			break
		}

		line = line[end+1:]
	}

	if len(row.values) != len(table.Columns) {
		return nil, fmt.Errorf("%w: table %s: %d fields for %d columns",
			ErrSyntax, table.Name, len(row.values), len(table.Columns))
	}

	return row, nil
}

func unescape(field []byte) (string, error) {
	if bytes.IndexByte(field, '\\') < 0 {
		return string(field), nil
	}

	out := make([]byte, 0, len(field))

	for i := 0; i < len(field); i++ {
		c := field[i]
		if c != '\\' {
			out = append(out, c)

			continue
		}

		i++
		if i >= len(field) {
			return "", fmt.Errorf("%w: field ends with a backslash", ErrSyntax)
		}

		switch c = field[i]; c {
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'v':
			out = append(out, '\v')
		case 'x':
			value, digits := 0, 0

			for digits < 2 && i+1 < len(field) && hexValue(field[i+1]) >= 0 {
				value = value<<4 | hexValue(field[i+1])
				i++
				digits++
			}

			if digits == 0 {
				out = append(out, 'x')
			} else {
				out = append(out, byte(value))
			}
		case '0', '1', '2', '3', '4', '5', '6', '7':
			value := int(c - '0')

			for digits := 1; digits < 3 && i+1 < len(field) &&
				field[i+1] >= '0' && field[i+1] <= '7'; digits++ {
				value = value<<3 | int(field[i+1]-'0')
				i++
			}

			out = append(out, byte(value))
		default:
			out = append(out, c)
		}
	}

	return string(out), nil
}

func hexValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	default:
		return -1
	}
}

// Table returns the table the row belongs to.
func (r *Row) Table() *Table { return r.table }

// Get returns the value of a column and whether it is null. Asking for a
// column the table does not have is remembered and reported by Err.
func (r *Row) Get(column string) (value string, null bool) {
	i, ok := r.table.index[column]
	if !ok {
		if r.err == nil {
			r.err = fmt.Errorf("pgdump: table %s has no column %q", r.table.Name, column)
		}

		return "", true
	}

	return r.values[i], r.nulls[i]
}

// Text returns the value of a column, or "" if it is null.
func (r *Row) Text(column string) string {
	value, _ := r.Get(column)

	return value
}

// Err returns the first error of a column lookup on this row.
func (r *Row) Err() error { return r.err }
