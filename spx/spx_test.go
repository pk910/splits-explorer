package spx

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func readAll(t *testing.T, object []byte) (Header, map[Stream][][]byte) {
	t.Helper()

	out := make(map[Stream][][]byte, 4)

	header, err := ForEachRecord(object, nil, func(s Stream, rec []byte) error {
		out[s] = append(out[s], append([]byte(nil), rec...))

		return nil
	})
	require.NoError(t, err)

	return header, out
}

func TestRoundTrip(t *testing.T) {
	big := bytes.Repeat([]byte("abcdefgh"), 400)

	tests := []struct {
		name    string
		records [][]byte
		codec   Codec
	}{
		{name: "one small record", records: [][]byte{[]byte("hi")}, codec: CodecNone},
		{name: "empty record", records: [][]byte{{}}, codec: CodecNone},
		{name: "just under the threshold", records: [][]byte{make([]byte, 94)}, codec: CodecNone},
		{name: "compressible", records: [][]byte{big, big}, codec: CodecDeflate},
		{
			name:    "incompressible stays raw",
			records: [][]byte{randomBytes(512)},
			codec:   CodecNone,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := NewWriter(Header{Kind: KindHead, LastBatch: 7})
			require.NoError(t, w.AppendFrame(StreamEvt, tt.records))

			r, err := NewReader(w.Bytes())
			require.NoError(t, err)
			assert.Equal(t, Header{Kind: KindHead, Version: FormatVersion, LastBatch: 7}, r.Header)

			frame, err := r.Next()
			require.NoError(t, err)
			assert.Equal(t, StreamEvt, frame.Stream)
			assert.Equal(t, tt.codec, frame.Codec)

			records, err := frame.Records()
			require.NoError(t, err)
			require.Len(t, records, len(tt.records))

			for i := range records {
				assert.True(t, bytes.Equal(tt.records[i], records[i]))
			}

			_, err = r.Next()
			assert.ErrorIs(t, err, io.EOF)
		})
	}
}

// randomBytes returns deterministic bytes that deflate cannot shrink.
func randomBytes(n int) []byte {
	out := make([]byte, n)
	state := uint64(0x9e3779b97f4a7c15)

	for i := range out {
		state ^= state << 13
		state ^= state >> 7
		state ^= state << 17
		out[i] = byte(state)
	}

	return out
}

func TestEmptyFrameIsNotWritten(t *testing.T) {
	w := NewWriter(Header{Kind: KindHead})
	require.NoError(t, w.AppendFrame(StreamState, nil))
	assert.Equal(t, HeaderSize, w.Len())
}

func TestAppendWithoutDecode(t *testing.T) {
	w := NewWriter(Header{Kind: KindHead, LastBatch: 1})
	require.NoError(t, w.AppendFrame(StreamState, [][]byte{[]byte("state-1")}))
	require.NoError(t, w.AppendFrame(StreamEvt, [][]byte{bytes.Repeat([]byte("e"), 500)}))

	original := append([]byte(nil), w.Bytes()...)

	// Damage the payload of the first frame. Append must not notice, because
	// it must not decode existing frames.
	damaged := append([]byte(nil), original...)
	damaged[HeaderSize+FrameOverhead] ^= 0xff

	frames, err := EncodeFrame(nil, StreamEvt, [][]byte{[]byte("event-2")})
	require.NoError(t, err)

	appended, err := Append(damaged, frames, 2)
	require.NoError(t, err)
	assert.Equal(t, damaged[HeaderSize:], appended[HeaderSize:len(damaged)])
	assert.Equal(t, frames, appended[len(damaged):])

	// On an intact object the result reads back with the new batch number.
	appended, err = Append(original, frames, 2)
	require.NoError(t, err)
	assert.Equal(t, original, w.Bytes(), "input must not be modified")

	header, streams := readAll(t, appended)
	assert.Equal(t, uint64(2), header.LastBatch)
	assert.Equal(t, [][]byte{[]byte("state-1")}, streams[StreamState])
	require.Len(t, streams[StreamEvt], 2)
	assert.Equal(t, []byte("event-2"), streams[StreamEvt][1])
}

func TestAppendRejectsBrokenInput(t *testing.T) {
	w := NewWriter(Header{Kind: KindHead})
	require.NoError(t, w.AppendFrame(StreamState, [][]byte{[]byte("x")}))

	frames, err := EncodeFrame(nil, StreamEvt, [][]byte{[]byte("y")})
	require.NoError(t, err)

	_, err = Append([]byte("nope"), frames, 1)
	require.ErrorIs(t, err, ErrTruncated)

	_, err = Append(append([]byte("XXXX"), w.Bytes()[4:]...), frames, 1)
	require.ErrorIs(t, err, ErrBadMagic)

	_, err = Append(w.Bytes(), frames[:len(frames)-1], 1)
	require.ErrorIs(t, err, ErrTruncated)

	_, err = Append(w.Bytes()[:w.Len()-1], frames, 1)
	require.ErrorIs(t, err, ErrTruncated)
}

func TestCorruptedChecksumIsRejected(t *testing.T) {
	for _, size := range []int{10, 4000} {
		w := NewWriter(Header{Kind: KindChunk})
		require.NoError(t, w.AppendFrame(StreamEvt, [][]byte{bytes.Repeat([]byte("z"), size)}))

		object := append([]byte(nil), w.Bytes()...)
		object[len(object)-1] ^= 0x01

		_, err := ForEachRecord(object, nil, func(Stream, []byte) error { return nil })
		require.ErrorIs(t, err, ErrChecksum)
	}
}

// A head written by a newer version may carry a higher version number,
// streams this reader has never heard of and frames in a codec it cannot
// decode. The streams it knows must stay readable.
func TestNewerVersionWithUnknownStreams(t *testing.T) {
	object := Header{Kind: KindHead, Version: 9, Flags: 0x0102, LastBatch: 3}.AppendTo(nil)

	object, err := EncodeFrame(object, StreamState, [][]byte{[]byte("known")})
	require.NoError(t, err)

	object, err = EncodeFrame(object, Stream(200), [][]byte{[]byte("from the future")})
	require.NoError(t, err)

	// A frame of an unknown stream in the reserved zstd codec.
	future := []byte("not really zstd")
	object = binary.LittleEndian.AppendUint32(object, uint32(frameMetaSize+len(future)))
	object = append(object, 201, byte(CodecZstd))
	object = binary.LittleEndian.AppendUint32(object, crcOf(future))
	object = append(object, future...)

	object, err = EncodeFrame(object, StreamEvt, [][]byte{[]byte("also known")})
	require.NoError(t, err)

	got := make(map[Stream][]string, 2)
	known := func(s Stream) bool { return s <= StreamEvt }

	header, err := ForEachRecord(object, known, func(s Stream, rec []byte) error {
		got[s] = append(got[s], string(rec))

		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, uint8(9), header.Version)
	assert.Equal(t, uint16(0x0102), header.Flags)
	assert.Equal(t, map[Stream][]string{
		StreamState: {"known"},
		StreamEvt:   {"also known"},
	}, got)

	// Asking for the zstd frame is an error, not a panic.
	_, err = ForEachRecord(object, nil, func(Stream, []byte) error { return nil })
	require.ErrorIs(t, err, ErrUnsupportedCodec)
}

func TestMalformedInput(t *testing.T) {
	valid := NewWriter(Header{Kind: KindHead})
	require.NoError(t, valid.AppendFrame(StreamEvt, [][]byte{[]byte("abc")}))

	tests := []struct {
		name   string
		object []byte
		want   error
	}{
		{name: "empty", object: nil, want: ErrTruncated},
		{name: "short header", object: []byte("SPX1"), want: ErrTruncated},
		{name: "wrong magic", object: bytes.Repeat([]byte{0}, 16), want: ErrBadMagic},
		{name: "cut inside length", object: valid.Bytes()[:HeaderSize+2], want: ErrTruncated},
		{name: "cut inside frame", object: valid.Bytes()[:valid.Len()-1], want: ErrTruncated},
		{
			name: "length below minimum",
			object: append(Header{Kind: KindHead}.AppendTo(nil),
				3, 0, 0, 0, 1, 2, 3),
			want: ErrBadFrame,
		},
		{
			name: "record longer than payload",
			object: func() []byte {
				payload := []byte{9, 'a'}
				out := Header{Kind: KindHead}.AppendTo(nil)
				out = binary.LittleEndian.AppendUint32(out, uint32(frameMetaSize+len(payload)))
				out = append(out, byte(StreamEvt), byte(CodecNone))
				out = binary.LittleEndian.AppendUint32(out, crcOf(payload))

				return append(out, payload...)
			}(),
			want: ErrBadRecord,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ForEachRecord(tt.object, nil, func(Stream, []byte) error { return nil })
			require.Error(t, err)
			assert.True(t, errors.Is(err, tt.want), "got %v", err)
		})
	}
}

func TestKindAndStreamNames(t *testing.T) {
	assert.Equal(t, "head", KindHead.String())
	assert.Equal(t, "kind(77)", Kind(77).String())
	assert.Equal(t, "evt", StreamEvt.String())
	assert.Equal(t, "stream(99)", Stream(99).String())
}
