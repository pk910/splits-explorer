package importer

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/spxpb"
)

// The importer as a whole is tested together with the verifier, in package
// verify, on a dump that has every table. The tests here cover its parts.

func TestSorterOrdersAndIsStable(t *testing.T) {
	tests := []struct {
		name  string
		limit int
		count int
	}{
		{name: "in memory", limit: 1 << 20, count: 500},
		{name: "many runs", limit: 256, count: 2000},
		{name: "one record per run", limit: 1, count: 50},
		{name: "empty", limit: 64, count: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			s := newSorter(dir, "test", tt.limit)
			rng := rand.New(rand.NewPCG(1, 2))

			type record struct {
				key string
				seq int
			}

			want := make([]record, 0, tt.count)

			for i := range tt.count {
				// Few distinct keys, so that ties are common.
				key := fmt.Sprintf("key-%03d", rng.IntN(40))
				want = append(want, record{key: key, seq: i})
				require.NoError(t, s.Add([]byte(key), []byte(fmt.Sprint(i))))
			}

			sort.SliceStable(want, func(i, j int) bool { return want[i].key < want[j].key })

			got := make([]record, 0, tt.count)

			require.NoError(t, s.Iterate(func(key, value []byte) error {
				var seq int

				_, err := fmt.Sscan(string(value), &seq)
				got = append(got, record{key: string(key), seq: seq})

				return err
			}))

			assert.Equal(t, want, got)

			left, err := os.ReadDir(dir)
			require.NoError(t, err)
			assert.Empty(t, left, "run files are removed")
		})
	}
}

func TestSorterStopsOnError(t *testing.T) {
	s := newSorter(t.TempDir(), "test", 16)

	for i := range 100 {
		require.NoError(t, s.Add([]byte(fmt.Sprintf("%03d", i)), []byte("v")))
	}

	seen := 0
	err := s.Iterate(func([]byte, []byte) error {
		if seen++; seen == 10 {
			return assert.AnError
		}

		return nil
	})
	require.ErrorIs(t, err, assert.AnError)
	assert.Equal(t, 10, seen)
}

func TestFieldParsing(t *testing.T) {
	address := "0x00000000000000000000000000000000000000aa"

	got, err := parseAddress(address)
	require.NoError(t, err)
	assert.Len(t, got, 20)
	assert.Equal(t, address, hexAddress(got))

	for _, bad := range []string{"", "0x", address[2:], strings.ToUpper(address), address + "00", "0xzz"} {
		_, err := parseAddress(bad)
		require.Error(t, err, "%q", bad)
	}

	hash, err := parseHash("0x" + strings.Repeat("ab", 32))
	require.NoError(t, err)
	assert.Len(t, hash, 32)

	raw, err := parseBytea(`\x`)
	require.NoError(t, err)
	assert.NotNil(t, raw)
	assert.Empty(t, raw)

	raw, err = parseBytea(`\x00ff`)
	require.NoError(t, err)
	assert.Equal(t, []byte{0, 0xff}, raw)

	_, err = parseBytea("00ff")
	require.Error(t, err)

	amounts := map[string][]byte{
		"0":   nil,
		"1":   {1},
		"256": {1, 0},
		"340282366920938463463374607431768211456": append([]byte{1}, make([]byte, 16)...),
	}

	for text, want := range amounts {
		got, err := parseAmount(text)
		require.NoError(t, err, text)
		assert.Equal(t, len(want), len(got), text)
		assert.True(t, bytes.Equal(want, got), text)
	}

	for _, bad := range []string{"", "-1", "01", "1.5", "1e3", " 1", "0x10"} {
		_, err := parseAmount(bad)
		require.Error(t, err, "%q", bad)
	}

	for _, bad := range []string{"", "-1", "01", "18446744073709551616"} {
		_, err := parseUint(bad)
		require.Error(t, err, "%q", bad)
	}

	value, err := parseBool("t")
	require.NoError(t, err)
	assert.True(t, value)

	_, err = parseBool("true")
	require.Error(t, err)

	assert.True(t, isZeroAddress(make([]byte, 20)))
	assert.False(t, isZeroAddress(got))
}

func TestParseRange(t *testing.T) {
	tests := []struct {
		text  string
		lower uint64
		upper uint64
		open  bool
		ok    bool
	}{
		{text: "[5,)", lower: 5, open: true, ok: true},
		{text: "[0,)", lower: 0, open: true, ok: true},
		{text: "[5,9)", lower: 5, upper: 9, ok: true},
		{text: "5,9"},
		{text: "[5,9]"},
		{text: "[,9)"},
		{text: "[5)"},
		{text: "[a,)"},
		{text: ""},
	}

	for _, tt := range tests {
		lower, upper, open, err := parseRange(tt.text)
		if !tt.ok {
			require.Error(t, err, "%q", tt.text)

			continue
		}

		require.NoError(t, err, "%q", tt.text)
		assert.Equal(t, tt.lower, lower)
		assert.Equal(t, tt.upper, upper)
		assert.Equal(t, tt.open, open)
	}
}

func TestAmountOwner(t *testing.T) {
	split := "0x00000000000000000000000000000000000000aa"
	recipient := "0x00000000000000000000000000000000000000bb"

	owner, raw, ok := amountOwner(recipient)
	require.True(t, ok)
	assert.Equal(t, recipient, hexAddress(owner))
	assert.Empty(t, raw)

	owner, raw, ok = amountOwner(split + "-" + recipient + "-3")
	require.True(t, ok)
	assert.Equal(t, recipient, hexAddress(owner), "the amount goes to the recipient")
	assert.Equal(t, split+"-"+recipient+"-3", raw)

	for _, bad := range []string{"", "nope", split + "-" + recipient, split + "-" + recipient + "-x",
		"x-" + recipient + "-0", split + "-y-0"} {
		_, _, ok := amountOwner(bad)
		assert.False(t, ok, "%q", bad)
	}
}

func TestSplitDump(t *testing.T) {
	input := strings.Join([]string{
		"-- header",
		"COPY public.accounts (vid, block_range, id, _gs_chain, _gs_gid) FROM stdin;",
		"1\t[10,)\ta\tbase\tg1",
		"2\t[20,35)\tb\tmainnet\tg2",
		"3\t[5,)\tc\tbase\tg3",
		`\.`,
		"",
		`COPY public.tokens (vid, block, id, "timestamp", _gs_chain, _gs_gid) FROM stdin;`,
		"1\t99\tt\t7\tbase\tg4",
		`\.`,
		"COPY public.transactions (vid, block, id, _gs_chain, _gs_gid) FROM stdin;",
		"1\t500\tx\tbase\tg5",
		`\.`,
		"",
	}, "\n")

	dir := t.TempDir()

	stats, err := splitDump(context.Background(), strings.NewReader(input), dir)
	require.NoError(t, err)

	assert.Equal(t, int64(5), stats.Total)
	assert.Equal(t, map[string]int64{"accounts": 2, "tokens": 1, "transactions": 1}, stats.Rows["base"])
	assert.Equal(t, map[string]int64{"accounts": 1}, stats.Rows["mainnet"])
	// The highest block can sit in a closed range or in a table that is not
	// imported.
	assert.Equal(t, uint64(500), stats.MaxBlock["base"])
	assert.Equal(t, uint64(35), stats.MaxBlock["mainnet"])

	content, err := os.ReadFile(filepath.Join(dir, "base", "accounts.copy"))
	require.NoError(t, err)
	assert.Equal(t, "COPY public.accounts (vid, block_range, id, _gs_chain, _gs_gid) FROM stdin;\n"+
		"1\t[10,)\ta\tbase\tg1\n3\t[5,)\tc\tbase\tg3\n\\.\n", string(content))

	content, err = os.ReadFile(filepath.Join(dir, "base", "tokens.copy"))
	require.NoError(t, err)
	assert.Contains(t, string(content), `"timestamp"`, "reserved column names stay quoted")

	_, err = os.Stat(filepath.Join(dir, "base", "transactions.copy"))
	require.ErrorIs(t, err, os.ErrNotExist, "the transactions table is counted, not kept")

	again, err := loadSplit(dir)
	require.NoError(t, err)
	assert.Equal(t, stats, again)

	_, err = loadSplit(t.TempDir())
	require.Error(t, err)

	_, err = splitDump(context.Background(),
		strings.NewReader("COPY public.t (a) FROM stdin;\n1\n\\.\n"), t.TempDir())
	require.ErrorContains(t, err, "_gs_chain")
}

func TestKindOfKey(t *testing.T) {
	head := "v1/1/a/00000000000000000000000000000000000000aa"

	tests := map[string]string{
		"v1/manifest":                  KindManifest,
		"v1/8453/cursor":               KindCursor,
		"v1/1/reg/contracts":           KindRegistryHead,
		"v1/1/reg/contracts/000003":    KindRegistryChunk,
		head:                           KindHead,
		head + "/e/000001":             KindEventChunk,
		head + "/r/000000":             KindRelationChunk,
		head + "/s/000002":             KindLargeState,
		"v1/1/j/0000000001":            KindOther,
		"something/else/entirely/here": KindOther,
	}

	for key, want := range tests {
		assert.Equal(t, want, kindOfKey(key), key)
	}

	assert.Equal(t, "0", chunkClass(0))
	assert.Equal(t, "1", chunkClass(1))
	assert.Equal(t, "2-9", chunkClass(9))
	assert.Equal(t, "10-99", chunkClass(10))
	assert.Equal(t, "100+", chunkClass(218))
}

func TestEventPolicyConfig(t *testing.T) {
	var none *EventPolicyConfig

	policy, err := none.Policy()
	require.NoError(t, err)
	assert.True(t, policy.Dropped(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_TRANSFER))
	assert.True(t, policy.EmbeddedOnly(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_TOKEN_WITHDRAWAL))

	// An empty section switches both behaviours off.
	policy, err = (&EventPolicyConfig{}).Policy()
	require.NoError(t, err)
	assert.False(t, policy.Dropped(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_TRANSFER))
	assert.False(t, policy.EmbeddedOnly(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_TOKEN_WITHDRAWAL))

	policy, err = (&EventPolicyConfig{Drop: []string{"setSplitEvent"}}).Policy()
	require.NoError(t, err)
	assert.True(t, policy.Dropped(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_SET_SPLIT))

	_, err = (&EventPolicyConfig{EmbedOnly: []string{"noSuchEvent"}}).Policy()
	require.ErrorContains(t, err, "noSuchEvent")
}
