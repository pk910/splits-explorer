package verify

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/rpc"
)

// burstLimited is an endpoint that refuses a request of more than limit
// calls, the way a provider that meters by the second does.
type burstLimited struct {
	limit  int
	groups []int
	// fail is returned for the next failures requests, for all if that is
	// negative; asked counts the requests refused that way.
	fail     error
	failures int
	asked    int
}

func (b *burstLimited) Do(_ context.Context, calls ...*rpc.Call) error {
	if b.fail != nil && b.failures != 0 {
		b.failures--
		b.asked++

		return b.fail
	}

	if len(calls) > b.limit {
		return errors.New("refused")
	}

	b.groups = append(b.groups, len(calls))

	for i, call := range calls {
		var message struct{ Input string }

		raw, _ := json.Marshal(call.Params[0])
		_ = json.Unmarshal(raw, &message)

		switch {
		case i == 0 && len(b.groups) == 1:
			call.Err = &rpc.Error{Method: "eth_call", Code: -32000, Message: "missing trie node"}
		default:
			*call.Result.(*string) = message.Input //nolint:forcetypeassert // set by readGroup
		}
	}

	return nil
}

func (*burstLimited) BlockByTag(context.Context, rpc.BlockTag) (*rpc.Block, error) {
	return nil, errors.New("not used")
}

func (*burstLimited) Logs(context.Context, *rpc.LogFilter) ([]rpc.Log, error) {
	return nil, errors.New("not used")
}

func someReads(count int) []*read {
	reads := make([]*read, 0, count)
	for i := range count {
		reads = append(reads, &read{to: make([]byte, 20), data: wordOf(int64(i + 1))})
	}

	return reads
}

// Groups the endpoint refuses are cut in half until it takes them; every
// read is made once and keeps its own outcome.
func TestReadAllShrinksRefusedGroups(t *testing.T) {
	source := &burstLimited{limit: 3}
	reads := someReads(50)

	require.NoError(t, readAll(context.Background(), source, blockLatest, reads))

	total := 0
	for _, size := range source.groups {
		assert.LessOrEqual(t, size, 3)

		total += size
	}

	assert.Equal(t, 50, total)

	// The first read failed on its own; the others echo their input.
	require.Error(t, reads[0].err)

	for i, item := range reads[1:] {
		require.NoError(t, item.err)
		assert.Equal(t, wordOf(int64(i+2)), item.out)

		value, err := item.outputWord()
		require.NoError(t, err)
		assert.Equal(t, item.out, value)
	}
}

// An endpoint that takes nothing for a while is waited for; one that never
// does ends the check.
func TestReadAllWaitsForTheEndpoint(t *testing.T) {
	pause := stallPause
	stallPause = time.Millisecond

	t.Cleanup(func() { stallPause = pause })

	source := &burstLimited{limit: 5, fail: rpc.ErrUnavailable, failures: 6}
	reads := someReads(7)

	require.NoError(t, readAll(context.Background(), source, blockLatest, reads))
	assert.Equal(t, []int{1, 1, 1, 1, 1, 1, 1}, source.groups)

	source = &burstLimited{fail: rpc.ErrUnavailable, failures: -1}

	err := readAll(context.Background(), source, blockLatest, someReads(5))
	require.ErrorIs(t, err, rpc.ErrUnavailable)

	// Any other failure of a single call is not waited for.
	source = &burstLimited{fail: errors.New("broken"), failures: -1}

	require.Error(t, readAll(context.Background(), source, blockLatest, someReads(5)))
	assert.Equal(t, 4, source.asked, "groups of 5, 3, 2 and 1, none of them repeated")
}

func TestReadAllStopsWithTheContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	source := &burstLimited{fail: rpc.ErrUnavailable, failures: -1}

	require.ErrorIs(t, readAll(ctx, source, blockLatest, someReads(5)), context.Canceled)
}

func TestReadOutcomes(t *testing.T) {
	tests := []struct {
		name string
		item read
		want error
	}{
		{"reverted", read{reverted: true}, rpc.ErrReverted},
		{"own error", read{err: rpc.ErrNotFound}, rpc.ErrNotFound},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := test.item.outputWord()
			require.ErrorIs(t, err, test.want)
		})
	}

	_, err := (&read{out: []byte{1, 2}}).outputWord()
	require.Error(t, err)

	value, err := chainValue(CheckSplitV1, &read{reverted: true})
	require.NoError(t, err)
	assert.Equal(t, "(reverted)", value)

	value, err = chainValue(CheckWarehouseBalance, &read{out: wordOf(1234)})
	require.NoError(t, err)
	assert.Equal(t, "1234", value)
}
