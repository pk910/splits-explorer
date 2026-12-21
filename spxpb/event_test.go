package spxpb

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testTx   = "0x9c14506b8a711dbed143f4ac78617e3772c9323104f811ab23ad0f5f4c71beb4"
	testAddr = "0x3c499c542cef5e3811e1192ce70d8cc03d5c3359"
)

// Every id shape found in the 2026-12-15 dump, plus shapes that must fall
// back to the raw id.
func TestEventIDRoundTrip(t *testing.T) {
	tests := []struct {
		id       string
		logIndex uint64
		parts    bool
		prefix   string
		suffix   string
	}{
		{id: "sse-" + testTx + "-0", parts: true, prefix: "sse"},
		{id: "de-" + testTx + "-960", logIndex: 960, parts: true, prefix: "de"},
		{id: "rec-de-" + testTx + "-12-" + testAddr, logIndex: 12, parts: true,
			prefix: "rec-de", suffix: "-" + testAddr},
		{id: "add-sse-" + testTx + "-3-" + testAddr + "-17", logIndex: 3, parts: true,
			prefix: "add-sse", suffix: "-" + testAddr + "-17"},
		{id: "sfe-" + testAddr + "-" + testTx + "-175", logIndex: 175, parts: true,
			prefix: "sfe-" + testAddr},
		{id: "rec-sfe-" + testAddr + "-" + testTx + "-175", logIndex: 175, parts: true,
			prefix: "rec-sfe-" + testAddr},
		{id: "rec-osdfe-" + testTx + "-14-" + testAddr + "-" + testAddr + "-" + testAddr,
			logIndex: 14, parts: true, prefix: "rec-osdfe",
			suffix: "-" + testAddr + "-" + testAddr + "-" + testAddr},
		{id: "t-we-" + testTx + "-16-" + testAddr + "-" + testAddr, logIndex: 16, parts: true,
			prefix: "t-we", suffix: "-" + testAddr + "-" + testAddr},

		// The number in the id is not the row's log index.
		{id: "de-" + testTx + "-5", logIndex: 6},
		// Leading zeros would not survive the rebuild.
		{id: "de-" + testTx + "-05", logIndex: 5},
		// No prefix, upper-case hex, no log index, no hash at all.
		{id: testTx + "-5", logIndex: 5},
		{id: "de-" + strings.ToUpper(testTx) + "-5", logIndex: 5},
		{id: "de-" + testTx, logIndex: 0},
		{id: "de-" + testTx + "-x", logIndex: 0},
		{id: "something else", logIndex: 0},
		{id: "", logIndex: 0},
	}

	for _, tt := range tests {
		t.Run(EventIDShape(tt.id), func(t *testing.T) {
			event := &Event{LogIndex: tt.logIndex}

			assert.Equal(t, tt.parts, event.SetID(tt.id))
			assert.Equal(t, tt.id, event.ID(), "the id always reads back")

			if tt.parts {
				assert.Empty(t, event.GetRawId())
				assert.Equal(t, tt.prefix, event.GetIdPrefix())
				assert.Equal(t, tt.suffix, event.GetIdSuffix())
				assert.Len(t, event.GetTxHash(), 32)
			} else {
				assert.Equal(t, tt.id, event.GetRawId())
				assert.Empty(t, event.GetIdPrefix())
			}
		})
	}

	assert.Equal(t, "rec-de-TX-N-ADDR", EventIDShape("rec-de-"+testTx+"-12-"+testAddr))
}

func TestEventData(t *testing.T) {
	tests := []struct {
		name  string
		raw   string
		pairs bool
		count int
	}{
		{name: "one pair", raw: `{"type":"create"}`, pairs: true, count: 1},
		{name: "ordered pairs", raw: `{"token":"0x00","amount":"12","distributor":"0xca"}`,
			pairs: true, count: 3},
		{name: "escapes", raw: `{"k":"a\"b\\c"}`, pairs: true, count: 1},
		{name: "empty object", raw: `{}`},
		{name: "spaces", raw: `{"type": "create"}`, count: 1},
		{name: "number", raw: `{"amount":12}`},
		{name: "nested", raw: `{"a":{"b":"c"}}`},
		{name: "array", raw: `["a"]`},
		{name: "not json", raw: `hello`},
		{name: "trailing", raw: `{"a":"b"} x`},
		{name: "unicode escape", raw: `{"a":"\u00e9"}`, count: 1},
		{name: "empty string", raw: ``},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			event := &Event{}

			assert.Equal(t, tt.pairs, event.SetData(tt.raw))

			got, ok := event.DataString()
			require.True(t, ok)
			assert.Equal(t, tt.raw, got, "the data always reads back")

			if tt.pairs {
				assert.Nil(t, event.RawData)
				assert.Len(t, event.GetData(), tt.count)
			}
		})
	}

	event := &Event{}
	_, ok := event.DataString()
	assert.False(t, ok, "no data is not the same as empty data")

	event.SetData(`{"token":"0xaa","amount":"5"}`)

	value, ok := event.DataValue("amount")
	assert.True(t, ok)
	assert.Equal(t, "5", value)

	_, ok = event.DataValue("nope")
	assert.False(t, ok)
}

func TestUpstreamAndTransaction(t *testing.T) {
	hash := make([]byte, 32)
	hash[31] = 1

	event := &Event{}
	assert.Empty(t, event.UpstreamID())

	_, ok := event.Transaction()
	assert.False(t, ok)

	event.UpstreamRawId = "de-x"
	assert.Equal(t, "de-x", event.UpstreamID())

	upstream := &Event{LogIndex: 7}
	upstream.SetID("de-" + testTx + "-7")
	event.UpstreamEvent = upstream
	assert.Equal(t, "de-"+testTx+"-7", event.UpstreamID())

	event.TxHash = hash
	got, ok := event.Transaction()
	assert.True(t, ok)
	assert.Equal(t, hash, got)

	event.TransactionOverride = []byte{9}
	got, _ = event.Transaction()
	assert.Equal(t, []byte{9}, got)

	event.NoTransaction = true
	_, ok = event.Transaction()
	assert.False(t, ok)
}
