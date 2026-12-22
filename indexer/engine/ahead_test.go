package engine

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
)

// countingReader holds files and counts the reads of every key.
type countingReader struct {
	mu    sync.Mutex
	files map[string][]byte
	reads map[string]int
	err   error
}

func (r *countingReader) Read(_ context.Context, key string) ([]byte, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.reads[key]++

	if r.err != nil {
		return nil, false, r.err
	}

	file, ok := r.files[key]

	return file, ok, nil
}

func addressWord(address []byte) []byte {
	return append(make([]byte, 12), address...)
}

func TestLogAddresses(t *testing.T) {
	contract := bytes.Repeat([]byte{0xc0}, 20)
	owner := bytes.Repeat([]byte{0x0a}, 20)
	recipient := bytes.Repeat([]byte{0x0b}, 20)

	amount := make([]byte, 32)
	amount[31], amount[20] = 7, 1

	hash := bytes.Repeat([]byte{0xee}, 32)

	logs := []chain.Log{
		{
			Address: contract,
			Topics:  [][]byte{addressWord(bytes.Repeat([]byte{0x77}, 20)), addressWord(owner), hash},
			// The last bytes are no whole word.
			Data: bytes.Join([][]byte{amount, addressWord(recipient), addressWord(owner), {1, 2, 3}}, nil),
		},
		{Address: contract, Topics: nil, Data: make([]byte, 64)},
	}

	// The event's signature, a number, a hash and the zero address are not
	// addresses; an address is listed once.
	assert.Equal(t, [][]byte{contract, owner, recipient}, logAddresses(logs))
	assert.Empty(t, logAddresses(nil))
}

func TestReadHeadsAhead(t *testing.T) {
	const id = 100

	known := bytes.Repeat([]byte{0x01}, 20)
	unknown := bytes.Repeat([]byte{0x02}, 20)
	other := bytes.Repeat([]byte{0x03}, 20)

	reader := &countingReader{
		files: map[string][]byte{
			files.HeadKey(id, known): []byte("head"),
			files.FeedKey(id):        []byte("feed"),
		},
		reads: map[string]int{},
	}

	logs := []chain.Log{{Address: known, Topics: [][]byte{make([]byte, 32), addressWord(unknown)}}}

	heads, err := readHeadsAhead(context.Background(), reader, id, logs)
	require.NoError(t, err)

	// Both heads were read once, and are not read again.
	for range 3 {
		file, found, err := heads.Read(context.Background(), files.HeadKey(id, known))
		require.NoError(t, err)
		assert.True(t, found)
		assert.Equal(t, []byte("head"), file)

		_, found, err = heads.Read(context.Background(), files.HeadKey(id, unknown))
		require.NoError(t, err)
		assert.False(t, found)
	}

	assert.Equal(t, 1, reader.reads[files.HeadKey(id, known)])
	assert.Equal(t, 1, reader.reads[files.HeadKey(id, unknown)])

	// What the logs did not name is read from the store.
	_, found, err := heads.Read(context.Background(), files.HeadKey(id, other))
	require.NoError(t, err)
	assert.False(t, found)

	file, found, err := heads.Read(context.Background(), files.FeedKey(id))
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, []byte("feed"), file)
	assert.Equal(t, 1, reader.reads[files.HeadKey(id, other)])

	reader.err = errors.New("store is down")

	_, err = readHeadsAhead(context.Background(), reader, id, logs)
	require.ErrorIs(t, err, reader.err)
}
