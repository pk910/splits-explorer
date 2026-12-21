package pgdump

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sample = `--
-- PostgreSQL database dump
--

SET statement_timeout = 0;

COPY public.account_events (vid, block_range, id, "timestamp", data, _gs_chain) FROM stdin;
1	[5,)	sse-0xab-1	1700000000	{"type":"create"}	base
2	[6,7)	de-0xcd-2	1700000001	\N	mainnet
3	[8,)	x	1	tab\there\\back\nline \x41\101 \q	base
\.


COPY public.calls (vid, "to", data) FROM stdin;
7	\\x5c11d1e4	\\xf2fde38b
\.

COPY public.empty (a) FROM stdin;
\.
`

func TestReaderAndDecode(t *testing.T) {
	r := NewReader(strings.NewReader(sample))

	type got struct {
		table string
		row   *Row
	}

	rows := make([]got, 0, 4)

	for {
		table, line, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		require.NoError(t, err)

		chain, ok := table.Index("_gs_chain")
		if ok {
			raw, found := RawField(line, chain)
			require.True(t, found)
			assert.Contains(t, []string{"base", "mainnet"}, string(raw))
		}

		row, err := Decode(table, line)
		require.NoError(t, err)

		rows = append(rows, got{table: table.Name, row: row})
	}

	require.Len(t, rows, 4)

	assert.Equal(t, "account_events", rows[0].table)
	assert.Equal(t, []string{"vid", "block_range", "id", "timestamp", "data", "_gs_chain"},
		rows[0].row.Table().Columns)
	assert.Equal(t, `{"type":"create"}`, rows[0].row.Text("data"))
	assert.Equal(t, "1700000000", rows[0].row.Text("timestamp"))

	value, null := rows[1].row.Get("data")
	assert.True(t, null)
	assert.Empty(t, value)

	assert.Equal(t, "tab\there\\back\nline AA q", rows[2].row.Text("data"))

	// bytea arrives as an escaped backslash followed by x and hex digits.
	assert.Equal(t, "calls", rows[3].table)
	assert.Equal(t, `\x5c11d1e4`, rows[3].row.Text("to"))
	assert.Equal(t, `\xf2fde38b`, rows[3].row.Text("data"))
	require.NoError(t, rows[3].row.Err())

	assert.Empty(t, rows[3].row.Text("nope"))
	require.ErrorContains(t, rows[3].row.Err(), `no column "nope"`)
}

func TestHeaderRoundTrip(t *testing.T) {
	table := NewTable("calls", []string{"vid", "to", "timestamp", "data"})
	assert.Equal(t, `COPY public.calls (vid, "to", "timestamp", data) FROM stdin;`, table.Header())

	parsed, err := parseHeader(table.Header())
	require.NoError(t, err)
	assert.Equal(t, table.Name, parsed.Name)
	assert.Equal(t, table.Columns, parsed.Columns)
}

func TestMalformedInput(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{name: "no terminator", input: "COPY public.t (a) FROM stdin;\n1\n"},
		{name: "no column list", input: "COPY public.t FROM stdin;\n"},
		{name: "not stdin", input: "COPY public.t (a) FROM '/tmp/x';\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewReader(strings.NewReader(tt.input))

			var err error
			for err == nil {
				_, _, err = r.Next()
			}

			require.ErrorIs(t, err, ErrSyntax)
		})
	}

	table := NewTable("t", []string{"a", "b"})

	_, err := Decode(table, []byte("only-one"))
	require.ErrorIs(t, err, ErrSyntax)

	_, err = Decode(table, []byte("x\ttrailing\\"))
	require.ErrorIs(t, err, ErrSyntax)

	_, ok := RawField([]byte("a\tb"), 5)
	assert.False(t, ok)

	raw, ok := RawField([]byte("a\tb"), 1)
	assert.True(t, ok)
	assert.Equal(t, "b", string(raw))
}

func TestLongLines(t *testing.T) {
	long := strings.Repeat("x", 3<<20)
	input := "COPY public.t (a, b) FROM stdin;\n1\t" + long + "\n\\.\n"

	r := NewReader(strings.NewReader(input))

	table, line, err := r.Next()
	require.NoError(t, err)

	row, err := Decode(table, line)
	require.NoError(t, err)
	assert.Len(t, row.Text("b"), 3<<20)

	_, _, err = r.Next()
	require.ErrorIs(t, err, io.EOF)
}
