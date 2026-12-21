package verify_test

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/dump/dumptest"
	"github.com/pk910/splits-explorer/indexer/dump/importer"
	"github.com/pk910/splits-explorer/indexer/dump/verify"
	"github.com/pk910/splits-explorer/indexer/store"
)

// The tests import a small dump that has every table and the irregularities
// of the real one, and check that the comparison accepts the result and
// notices when the dump says something else than the store.

func quietLog() logrus.FieldLogger {
	log := logrus.New()
	log.SetOutput(io.Discard)

	return log
}

func dumpText(t *testing.T) []byte {
	t.Helper()

	text, err := dumptest.Build()
	require.NoError(t, err)

	return text
}

func importDump(t *testing.T, text []byte) store.Store {
	t.Helper()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	_, err = importer.New(quietLog(), &importer.Config{WorkDir: t.TempDir(), Workers: 2}, st).
		Run(context.Background(), bytes.NewReader(text))
	require.NoError(t, err)

	return st
}

func compare(t *testing.T, st store.Store, text []byte, chains ...string) *verify.DumpResult {
	t.Helper()

	result, err := verify.New(quietLog(), &verify.Config{Chains: chains, Workers: 2, Samples: 3}, st).
		Dump(context.Background(), bytes.NewReader(text))
	require.NoError(t, err)

	return result
}

func describe(t *testing.T, result *verify.DumpResult) string {
	t.Helper()

	var out bytes.Buffer
	require.NoError(t, result.WriteText(&out))

	return out.String()
}

func tableOf(t *testing.T, result *verify.DumpResult, name string) *verify.TableResult {
	t.Helper()

	require.Len(t, result.Chains, 1)

	for _, table := range result.Chains[0].Tables {
		if table.Table == name {
			return table
		}
	}

	require.Fail(t, "no table "+name)

	return nil
}

func TestImportedStoreMatchesTheDump(t *testing.T) {
	text := dumpText(t)
	result := compare(t, importDump(t, text), text)

	require.True(t, result.OK(), describe(t, result))
	require.Len(t, result.Chains, 1)

	chain := result.Chains[0]
	assert.Equal(t, "xdai", chain.Chain)
	assert.Equal(t, int64(13), chain.Addresses)
	assert.Equal(t, uint64(200), chain.CursorBlock)
	assert.Equal(t, chain.CursorBlock, chain.DumpBlock)

	expected := map[string]int64{
		"accounts": 12, "oracle accounts": 1, "parents": 4, "splits": 2, "liquid splits": 1,
		"members": 7, "member earnings": 5, "waterfalls": 1, "waterfall tranches": 2,
		"vesting modules": 1, "vesting streams": 2, "swappers": 1, "swapper pair overrides": 1,
		"pass-through wallets": 1, "swap inputs": 2, "swap outputs": 3, "oracles": 2, "oracle pairs": 1,
		"totals": 8, "current relations": 13, "events": 14, "followed contracts": 9, "tokens": 2,
	}

	for name, want := range expected {
		table := tableOf(t, result, name)
		assert.Equal(t, want, table.Expected, name)
		assert.Equal(t, want, table.StoreRows, name)
	}

	// What the store leaves out by design is counted with its reason.
	events := tableOf(t, result, "account_events")
	assert.Equal(t, int64(19), events.DumpRows)
	assert.Equal(t, map[string]int64{
		"event type has no line": 4, "row was removed (closed block_range)": 1,
	}, events.NotStored)
	assert.Equal(t, map[string]int64{"the store does not hold this table": 1},
		tableOf(t, result, "contract_account_deposits").NotStored)
	assert.Equal(t, map[string]int64{"the row it belongs to is missing or removed": 1},
		tableOf(t, result, "waterfall_tranches").NotStored)
	assert.Equal(t, map[string]int64{"address is also an oracle of a factory": 1},
		tableOf(t, result, "unknown_oracles").NotStored)
	assert.Equal(t, map[string]int64{
		"balance in a contract that is neither SplitMain nor the warehouse": 1,
	}, tableOf(t, result, "contract_account_balances").NotStored)

	out := describe(t, result)
	assert.Contains(t, out, "verify dump: PASS")
	assert.Contains(t, out, "PASS xdai")
	assert.Contains(t, out, "dump rows the store leaves out by design:")
}

// Each change makes the dump say something the store does not hold.
func TestComparisonNoticesDifferences(t *testing.T) {
	text := dumpText(t)
	st := importDump(t, text)

	tests := []struct {
		name, old, changed, table string
		missing, extra            int64
		sample                    string
	}{
		{
			name: "another controller", table: "splits", missing: 1, extra: 1,
			old:     dumptest.Split1 + "\t" + dumptest.Split1 + "\t\\N\t" + dumptest.User2,
			changed: dumptest.Split1 + "\t" + dumptest.Split1 + "\t\\N\t" + dumptest.User3,
			sample:  "only in dump:  " + dumptest.Split1 + " | " + dumptest.User3,
		},
		{
			name: "another share", table: "members", missing: 1, extra: 1,
			old:     "\t0\t" + dumptest.User1 + "\t600000\t",
			changed: "\t0\t" + dumptest.User1 + "\t600001\t",
			sample:  "600001 | f",
		},
		{
			name: "another amount earned", table: "member earnings", missing: 1, extra: 1,
			old:     dumptest.Token1 + "\t400\t" + dumptest.User2,
			changed: dumptest.Token1 + "\t401\t" + dumptest.User2,
			sample:  "| 401",
		},
		{
			name: "another total", table: "totals", missing: 1, extra: 1,
			old:     dumptest.Token1 + "\t600\t" + dumptest.User1 + "\t0x2ed6",
			changed: dumptest.Token1 + "\t601\t" + dumptest.User1 + "\t0x2ed6",
			sample:  "only in store: " + dumptest.User1 + " | " + dumptest.Token1 + " | 670 | 600 | 0 | 0 | 0",
		},
		{
			name: "another account type", table: "accounts", missing: 1, extra: 1,
			old:     dumptest.Vesting1 + "\tvesting\t70",
			changed: dumptest.Vesting1 + "\tswapper\t70",
			sample:  "ACCOUNT_TYPE_SWAPPER",
		},
		{
			name: "an event more", table: "events", missing: 1, extra: 1,
			old:     "\twithdrawalEvent\t" + dumptest.User1,
			changed: "\twithdrawalEvent\t" + dumptest.User2,
			sample:  "EVENT_KIND_WITHDRAWAL | 1",
		},
		{
			name: "another beneficiary", table: "current relations", missing: 1, extra: 1,
			old:     "\t3600\t" + dumptest.User1,
			changed: "\t3600\t" + dumptest.User2,
			sample:  "ROLE_BENEFICIARY",
		},
		{
			name: "another oracle period", table: "oracles", missing: 1, extra: 1,
			old: "\tf\t1800\t", changed: "\tf\t1801\t", sample: "1801",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require.Equal(t, 1, strings.Count(string(text), test.old), "the change hits one row")

			changed := bytes.Replace(text, []byte(test.old), []byte(test.changed), 1)
			result := compare(t, st, changed, "xdai")
			require.False(t, result.OK())

			table := tableOf(t, result, test.table)
			assert.Equal(t, test.missing, table.Missing, describe(t, result))
			assert.Equal(t, test.extra, table.Extra)
			assert.Contains(t, describe(t, result), test.sample)
			assert.Contains(t, describe(t, result), "FAIL xdai")
		})
	}
}

func TestComparisonChecksTheCursor(t *testing.T) {
	text := dumpText(t)
	st := importDump(t, text)

	later := bytes.Replace(text, []byte("\t200\t"+dumptest.Tx(1)), []byte("\t201\t"+dumptest.Tx(1)), 1)
	require.NotEqual(t, text, later)

	result := compare(t, st, later)
	require.False(t, result.OK())
	assert.Contains(t, describe(t, result), "cursor block 200 differs from the dump's highest block 201")
}

func TestComparisonNeedsItsChains(t *testing.T) {
	text := dumpText(t)
	st := importDump(t, text)

	_, err := verify.New(quietLog(), &verify.Config{Chains: []string{"base"}}, st).
		Dump(context.Background(), bytes.NewReader(text))
	require.ErrorContains(t, err, `chain "base" is not in the store's status`)

	empty, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	_, err = verify.New(quietLog(), &verify.Config{}, empty).Dump(context.Background(), bytes.NewReader(text))
	require.Error(t, err)
}
