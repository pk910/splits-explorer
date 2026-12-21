package journal_test

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

func noise(n int, seed byte) []byte {
	out := make([]byte, n)
	state := uint32(seed) + 1

	for i := range out {
		state = state*1664525 + 1013904223
		out[i] = byte(state >> 24)
	}

	return out
}

func TestBatchRoundTrip(t *testing.T) {
	frames, err := spx.EncodeFrame(nil, spx.StreamEvt, [][]byte{[]byte("event")})
	require.NoError(t, err)

	tests := []struct {
		name       string
		batch      journal.Batch
		wantFrames int
	}{
		{
			name:       "no mutations",
			batch:      journal.Batch{ChainID: 1, Number: 1, FromBlock: 10, ToBlock: 20},
			wantFrames: 1,
		},
		{
			name: "every kind, cache class and visibility",
			batch: journal.Batch{
				ChainID: 8453, Number: 77, FromBlock: 70_888_920, ToBlock: 70_938_919,
				Mutations: []journal.Mutation{
					{
						Op: journal.OpReplace, Key: "v1/8453/a/00aa/e/000000", Data: []byte("chunk"),
						CacheControl: store.CacheImmutable, Public: true,
					},
					{
						Op: journal.OpAppend, Key: "v1/8453/a/00aa", Data: frames,
						CacheControl: store.CacheHead, Public: true,
					},
					{
						Op: journal.OpReplace, Key: "v1/8453/x", Data: []byte("cursor-like"),
						CacheControl: store.CacheCursor,
					},
					{Op: journal.OpReplace, Key: "v1/8453/y", Data: []byte("no cache class")},
				},
			},
			wantFrames: 1,
		},
		{
			name: "large batch is spread over several frames",
			batch: journal.Batch{
				ChainID: 1, Number: 2, FromBlock: 1, ToBlock: 1,
				Mutations: []journal.Mutation{
					{Op: journal.OpReplace, Key: "a", Data: noise(3<<20, 1), CacheControl: store.CacheHead},
					{Op: journal.OpReplace, Key: "b", Data: noise(3<<20, 2), CacheControl: store.CacheHead},
					{Op: journal.OpReplace, Key: "c", Data: noise(5<<20, 3), CacheControl: store.CacheHead},
					{Op: journal.OpReplace, Key: "d", Data: []byte("tail"), CacheControl: store.CacheHead},
				},
			},
			wantFrames: 4,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			object, err := test.batch.Encode()
			require.NoError(t, err)

			again, err := test.batch.Encode()
			require.NoError(t, err)
			assert.True(t, bytes.Equal(object, again), "encoding is deterministic")

			reader, err := spx.NewReader(object)
			require.NoError(t, err)
			assert.Equal(t, spx.KindJournal, reader.Header.Kind)
			assert.Equal(t, test.batch.Number, reader.Header.LastBatch)

			frameCount := 0

			for {
				frame, err := reader.Next()
				if errors.Is(err, io.EOF) {
					break
				}

				require.NoError(t, err)
				assert.Equal(t, spx.StreamJournal, frame.Stream)

				frameCount++
			}

			assert.Equal(t, test.wantFrames, frameCount)

			decoded, err := journal.Decode(object)
			require.NoError(t, err)

			if test.batch.Mutations == nil {
				test.batch.Mutations = []journal.Mutation{}
			}

			assert.Equal(t, &test.batch, decoded)
		})
	}
}

func TestBatchRecordsFollowTheSchema(t *testing.T) {
	batch := journal.Batch{
		ChainID: 100, Number: 3, FromBlock: 5, ToBlock: 9,
		Mutations: []journal.Mutation{{
			Op: journal.OpAppend, Key: "v1/100/a/aa", Data: []byte{1, 2, 3},
			CacheControl: store.CacheHead, Public: true,
		}},
	}

	object, err := batch.Encode()
	require.NoError(t, err)

	var records [][]byte

	_, err = spx.ForEachRecord(object, nil, func(_ spx.Stream, record []byte) error {
		records = append(records, record)

		return nil
	})
	require.NoError(t, err)
	require.Len(t, records, 2)

	header := &spxpb.JournalHeader{}
	require.NoError(t, proto.Unmarshal(records[0], header))
	assert.Equal(t, uint64(100), header.GetChainId())
	assert.Equal(t, uint64(3), header.GetBatch())
	assert.Equal(t, uint64(5), header.GetFromBlock())
	assert.Equal(t, uint64(9), header.GetToBlock())
	assert.Equal(t, uint32(1), header.GetMutations())

	mutation := &spxpb.JournalMutation{}
	require.NoError(t, proto.Unmarshal(records[1], mutation))
	assert.Equal(t, spxpb.JournalMutation_OP_APPEND, mutation.GetOp())
	assert.Equal(t, "v1/100/a/aa", mutation.GetKey())
	assert.Equal(t, []byte{1, 2, 3}, mutation.GetData())
	assert.Equal(t, spxpb.CacheClass_CACHE_CLASS_HEAD, mutation.GetCache())
	assert.True(t, mutation.GetPublic())
}

func TestEncodeRejects(t *testing.T) {
	tests := []struct {
		name     string
		mutation journal.Mutation
	}{
		{name: "unknown kind", mutation: journal.Mutation{Op: 9, Key: "k"}},
		{name: "no key", mutation: journal.Mutation{Op: journal.OpReplace}},
		{
			name:     "Cache-Control without a class",
			mutation: journal.Mutation{Op: journal.OpReplace, Key: "k", CacheControl: "max-age=1"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			batch := journal.Batch{ChainID: 1, Number: 1, Mutations: []journal.Mutation{test.mutation}}

			_, err := batch.Encode()
			require.Error(t, err)
		})
	}
}

func journalObject(t *testing.T, kind spx.Kind, lastBatch uint64, records ...proto.Message) []byte {
	t.Helper()

	encoded := make([][]byte, 0, len(records))

	for _, record := range records {
		data, err := proto.Marshal(record)
		require.NoError(t, err)

		encoded = append(encoded, data)
	}

	writer := spx.NewWriter(spx.Header{Kind: kind, LastBatch: lastBatch})
	require.NoError(t, writer.AppendFrame(spx.StreamJournal, encoded))

	return writer.Bytes()
}

func TestDecodeRejects(t *testing.T) {
	header := &spxpb.JournalHeader{ChainId: 1, Batch: 4, FromBlock: 1, ToBlock: 2, Mutations: 1}
	mutation := &spxpb.JournalMutation{
		Op: spxpb.JournalMutation_OP_REPLACE, Key: "k", Data: []byte("d"),
		Cache: spxpb.CacheClass_CACHE_CLASS_HEAD,
	}

	valid := journalObject(t, spx.KindJournal, 4, header, mutation)
	_, err := journal.Decode(valid)
	require.NoError(t, err)

	corrupt := append([]byte(nil), valid...)
	corrupt[len(corrupt)-1] ^= 0xff

	tests := []struct {
		name   string
		object []byte
	}{
		{name: "not a container", object: []byte("hello")},
		{name: "truncated", object: valid[:len(valid)-3]},
		{name: "corrupt frame", object: corrupt},
		{name: "wrong kind", object: journalObject(t, spx.KindHead, 4, header, mutation)},
		{name: "no records", object: journalObject(t, spx.KindJournal, 4)},
		{name: "container names another batch", object: journalObject(t, spx.KindJournal, 5, header, mutation)},
		{name: "fewer mutations than announced", object: journalObject(t, spx.KindJournal, 4, header)},
		{
			name:   "more mutations than announced",
			object: journalObject(t, spx.KindJournal, 4, header, mutation, mutation),
		},
		{
			name: "unknown mutation kind",
			object: journalObject(t, spx.KindJournal, 4, header,
				&spxpb.JournalMutation{Op: 7, Key: "k"}),
		},
		{
			name: "unknown cache class",
			object: journalObject(t, spx.KindJournal, 4, header,
				&spxpb.JournalMutation{Op: spxpb.JournalMutation_OP_REPLACE, Key: "k", Cache: 9}),
		},
		{
			name: "mutation without a key",
			object: journalObject(t, spx.KindJournal, 4, header,
				&spxpb.JournalMutation{Op: spxpb.JournalMutation_OP_REPLACE}),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := journal.Decode(test.object)
			require.ErrorIs(t, err, journal.ErrBadJournal)
		})
	}
}
