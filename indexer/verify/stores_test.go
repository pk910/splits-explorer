package verify

import (
	"bytes"
	"context"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/feed"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

const testChainID = 100 // xdai

type testEvent struct {
	block, logIndex uint64
	prefix          string
}

type testAccount struct {
	address     byte
	latestBlock uint64
	events      []testEvent
}

// buildStore writes a small chain: the given accounts and a cursor.
func buildStore(t *testing.T, cursorBlock uint64, accounts []testAccount) store.Store {
	t.Helper()

	ctx := context.Background()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	for _, acct := range accounts {
		address := bytes.Repeat([]byte{acct.address}, 20)
		file := account.New(testChainID, address, account.DefaultLimits())

		file.SetAccount(&spxpb.Account{
			Type: spxpb.AccountType_ACCOUNT_TYPE_USER, CreatedBlock: 1, LatestBlock: acct.latestBlock,
		})

		for _, event := range acct.events {
			// EmitEncoded keeps the order given here; Emit would sort.
			encoded, err := marshalEvent(&spxpb.Event{
				Type:  spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTION,
				Block: event.block, Timestamp: event.block, LogIndex: event.logIndex,
				IdPrefix: event.prefix, TxHash: bytes.Repeat([]byte{byte(event.block)}, 32),
			})
			require.NoError(t, err)

			file.EmitEncoded(encoded)
		}

		result, err := file.Commit(1)
		require.NoError(t, err)

		for _, mutation := range result.Mutations {
			require.NoError(t, journal.Apply(ctx, st, mutation, 1))
		}
	}

	require.NoError(t, registry.WriteCursor(ctx, st, testChainID,
		&registry.Cursor{Block: cursorBlock, Batch: 7, BlockTime: cursorBlock * 5}))

	return st
}

func compare(t *testing.T, a, b store.Store, accepted *Accepted) *StoresResult {
	t.Helper()

	log := logrus.New()
	log.SetLevel(logrus.WarnLevel)

	result, err := NewComparer(log, &StoresConfig{
		Chains: []string{"xdai"}, EventsA: account.DefaultEventPolicy(),
		EventsB: account.DefaultEventPolicy(), Accepted: accepted,
	}, a, b).Compare(context.Background())
	require.NoError(t, err)
	require.Len(t, result.Chains, 1)

	return result
}

func tableOf(t *testing.T, result *StoresResult, name string) *StoreTable {
	t.Helper()

	for _, table := range result.Chains[0].Tables {
		if table.Table == name {
			return table
		}
	}

	t.Fatalf("no table %s", name)

	return nil
}

func TestStoresEqual(t *testing.T) {
	accounts := []testAccount{
		{address: 1, latestBlock: 10, events: []testEvent{{5, 1, "de"}, {10, 2, "de"}}},
		{address: 2, latestBlock: 4},
	}

	result := compare(t, buildStore(t, 50, accounts), buildStore(t, 50, accounts), nil)
	assert.True(t, result.OK())

	events := tableOf(t, result, TableEvents)
	assert.Equal(t, int64(2), events.RowsA)
	assert.Equal(t, int64(2), events.Equal)

	var text bytes.Buffer

	require.NoError(t, result.WriteText(&text))
	assert.Contains(t, text.String(), "verify stores: PASS")
	assert.Contains(t, text.String(), "blockTime 250")
}

func TestStoresDiffer(t *testing.T) {
	reference := buildStore(t, 50, []testAccount{
		{address: 1, latestBlock: 10, events: []testEvent{{5, 1, "de"}, {10, 2, "de"}}},
		{address: 2, latestBlock: 4},
		{address: 3, latestBlock: 4},
	})
	tested := buildStore(t, 50, []testAccount{
		// Another latest block; one event missing, one extra.
		{address: 1, latestBlock: 11, events: []testEvent{{5, 1, "de"}, {11, 0, "de"}}},
		{address: 2, latestBlock: 4},
		// Account 3 is missing, account 4 is extra.
		{address: 4, latestBlock: 4},
	})

	result := compare(t, tested, reference, nil)
	assert.False(t, result.OK())
	assert.True(t, result.Chains[0].CursorOK())

	accounts := tableOf(t, result, "accounts")
	assert.Equal(t, int64(1), accounts.Equal)
	assert.Equal(t, int64(1), accounts.Changed)
	assert.Equal(t, int64(1), accounts.Missing)
	assert.Equal(t, int64(1), accounts.Extra)
	require.NotEmpty(t, accounts.Samples)
	assert.Contains(t, accounts.Samples[0], "latest_block: a=11 b=10")

	events := tableOf(t, result, TableEvents)
	assert.Equal(t, int64(1), events.Equal)
	assert.Equal(t, int64(1), events.Missing)
	assert.Equal(t, int64(1), events.Extra)

	// The order differs only because the events do.
	order := tableOf(t, result, TableEventOrder)
	assert.True(t, order.OK())
	assert.Equal(t, int64(1), order.Implied)

	// The same differences, explained.
	accepted, err := parseAccepted([]byte(`accepted:
  - name: latest-block
    reason: a test entry that explains the latest block of account one in this test
    table: accounts
    difference: changed
    columns: [latest_block]
    ids: ["0x0101010101010101010101010101010101010101"]
    a: {latest_block: "11"}
  - name: lost-account
    reason: a test entry that explains the account that only the reference holds
    chains: [xdai]
    table: accounts
    difference: missing
    where: {latest_block: "4", type: user}
  - name: wrong-chain
    reason: a test entry for another chain, which must not match anything here
    chains: [bsc]
    table: accounts
    difference: extra
    where: {type: user}
`))
	require.NoError(t, err)

	result = compare(t, tested, reference, accepted)
	assert.False(t, result.OK())

	accounts = tableOf(t, result, "accounts")
	assert.Equal(t, int64(0), accounts.Changed)
	assert.Equal(t, int64(0), accounts.Missing)
	assert.Equal(t, int64(1), accounts.Extra)
	assert.Equal(t, map[string]int64{"latest-block": 1, "lost-account": 1}, accounts.Accepted)
}

func TestStoresEventOrderAndCursor(t *testing.T) {
	reference := buildStore(t, 50, []testAccount{
		{address: 1, latestBlock: 10, events: []testEvent{{5, 1, "a"}, {5, 2, "b"}}},
	})
	tested := buildStore(t, 51, []testAccount{
		{address: 1, latestBlock: 10, events: []testEvent{{5, 2, "b"}, {5, 1, "a"}}},
	})

	result := compare(t, tested, reference, nil)
	assert.False(t, result.OK())
	assert.False(t, result.Chains[0].CursorOK())
	assert.True(t, tableOf(t, result, TableEvents).OK())

	order := tableOf(t, result, TableEventOrder)
	assert.Equal(t, int64(1), order.Changed)
	require.Len(t, order.Samples, 1)
	assert.Contains(t, order.Samples[0], "event 1 of 2")
}

func TestAcceptedIsStrict(t *testing.T) {
	tests := []struct {
		name, entry, want string
	}{
		{"no reason", "{name: x, table: accounts, difference: changed, columns: [type]}", "written reason"},
		{"unknown table", "{name: x, reason: REASON, table: nope, difference: missing, ids: [a]}", "unknown table"},
		{"unknown column", "{name: x, reason: REASON, table: accounts, difference: changed, columns: [nope]}", "no column"},
		{"changed without columns", "{name: x, reason: REASON, table: accounts, difference: changed}", "columns that may differ"},
		{"blanket", "{name: x, reason: REASON, table: accounts, difference: extra}", "named by ids"},
		{"bad kind", "{name: x, reason: REASON, table: accounts, difference: other, ids: [a]}", "difference must be"},
		{"condition on a changed column", "{name: x, reason: REASON, table: accounts, difference: changed, " +
			"columns: [type], where: {type: user}}", "cannot be a condition"},
		{"unknown key", "{name: x, reason: REASON, table: accounts, difference: missing, ids: [a], why: so}", "why"},
	}

	reason := "a reason that is long enough to count as a written explanation"

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			text := bytes.ReplaceAll([]byte("accepted:\n  - "+test.entry+"\n"), []byte("REASON"), []byte(reason))

			_, err := parseAccepted(text)
			require.Error(t, err)
			assert.Contains(t, err.Error(), test.want)
		})
	}

	builtin, err := BuiltinAccepted()
	require.NoError(t, err)
	assert.NotNil(t, builtin)
}

func TestPairRows(t *testing.T) {
	diffs := pairRows(TableRelations,
		[][]string{{"0xa", "RECIPIENT", "0xc", "0", "5", "9"}, {"0xa", "RECIPIENT", "0xd", "0", "5", "9"}},
		[][]string{{"0xa", "RECIPIENT", "0xc", "0", "6", "9"}, {"0xb", "RECIPIENT", "0xc", "0", "5", "9"}})
	require.Len(t, diffs, 3)

	assert.Equal(t, DiffChanged, diffs[0].Kind)
	assert.Equal(t, []string{"ownership"}, diffs[0].Columns)
	assert.Equal(t, DiffExtra, diffs[1].Kind)
	assert.Equal(t, DiffMissing, diffs[2].Kind)
}

func marshalEvent(event *spxpb.Event) ([]byte, error) {
	return proto.MarshalOptions{Deterministic: true}.Marshal(event)
}

// writeFeed appends entries with the given timestamps to a store's feed.
func writeFeed(t *testing.T, st store.Store, timestamps ...uint64) {
	t.Helper()

	ctx := context.Background()

	loaded, err := feed.Load(ctx, st, testChainID)
	require.NoError(t, err)

	for _, timestamp := range timestamps {
		require.NoError(t, loaded.Append(&spxpb.FeedEntry{
			Contract:    bytes.Repeat([]byte{9}, 20),
			AccountType: spxpb.AccountType_ACCOUNT_TYPE_SPLIT,
			Timestamp:   timestamp, LogIndex: 1, IdPrefix: "de",
			TxHash: bytes.Repeat([]byte{byte(timestamp)}, 32),
		}))
	}

	mutations, err := loaded.Commit(1)
	require.NoError(t, err)

	for _, mutation := range mutations {
		require.NoError(t, journal.Apply(ctx, st, mutation, 1))
	}
}

// An indexed store has a feed of all history, an imported one only the
// newest entries: the newest entries of the shorter feed are compared.
func TestStoresFeed(t *testing.T) {
	accounts := []testAccount{{address: 1, latestBlock: 10}}

	tested, reference := buildStore(t, 50, accounts), buildStore(t, 50, accounts)
	writeFeed(t, tested, 1, 2, 3, 4, 5)
	writeFeed(t, reference, 3, 4, 5)

	result := compare(t, tested, reference, nil)
	assert.True(t, result.OK())

	table := tableOf(t, result, TableFeed)
	assert.Equal(t, int64(5), table.RowsA)
	assert.Equal(t, int64(3), table.RowsB)
	assert.Equal(t, int64(3), table.Equal)

	// The reference has an entry the tested store lacks.
	other := buildStore(t, 50, accounts)
	writeFeed(t, other, 3, 4, 6)

	result = compare(t, tested, other, nil)
	assert.False(t, result.OK())

	table = tableOf(t, result, TableFeed)
	assert.Equal(t, int64(1), table.Missing)
	assert.Equal(t, int64(1), table.Extra)
	require.NotEmpty(t, table.Samples)
	assert.Contains(t, table.Samples[0], "only in b: entry 1 from the newest")
}
