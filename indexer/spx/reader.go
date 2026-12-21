package spx

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
)

// Frame is one frame of an object. Its payload is decoded on demand.
type Frame struct {
	Stream Stream
	Codec  Codec

	crc    uint32
	stored []byte
	raw    []byte
}

// Raw returns the encoded frame as it sits in the object, so that it can be
// copied into another object unchanged.
func (f Frame) Raw() []byte {
	return f.raw
}

// StoredSize returns the size of the frame in the object, overhead included.
func (f Frame) StoredSize() int {
	return FrameOverhead + len(f.stored)
}

// Payload verifies the checksum and returns the decompressed payload.
func (f Frame) Payload() ([]byte, error) {
	if crc32.ChecksumIEEE(f.stored) != f.crc {
		return nil, ErrChecksum
	}

	switch f.Codec {
	case CodecNone:
		return f.stored, nil
	case CodecDeflate:
		fr := flate.NewReader(bytes.NewReader(f.stored))

		out, err := io.ReadAll(io.LimitReader(fr, MaxPayloadSize+1))
		if err != nil {
			return nil, fmt.Errorf("%w: inflate: %w", ErrBadFrame, err)
		}

		if len(out) > MaxPayloadSize {
			return nil, ErrTooLarge
		}

		return out, nil
	default:
		return nil, fmt.Errorf("%w: %d", ErrUnsupportedCodec, f.Codec)
	}
}

// Records returns the records of the frame. The returned slices alias the
// decoded payload.
func (f Frame) Records() ([][]byte, error) {
	payload, err := f.Payload()
	if err != nil {
		return nil, err
	}

	return SplitRecords(payload)
}

// SplitRecords splits a decoded payload into its length-prefixed records.
func SplitRecords(payload []byte) ([][]byte, error) {
	records := make([][]byte, 0, 8)

	for len(payload) > 0 {
		size, n := binary.Uvarint(payload)
		if n <= 0 {
			return nil, fmt.Errorf("%w: bad length prefix", ErrBadRecord)
		}

		payload = payload[n:]
		if size > uint64(len(payload)) {
			return nil, fmt.Errorf("%w: record of %d bytes, %d left",
				ErrBadRecord, size, len(payload))
		}

		records = append(records, payload[:size:size])
		payload = payload[size:]
	}

	return records, nil
}

// Reader iterates over the frames of an object.
type Reader struct {
	// Header is the decoded container header.
	Header Header

	data []byte
	off  int
}

// NewReader parses the header of object and returns a reader positioned at
// the first frame. Objects written by a newer format version are accepted:
// such writers may only add streams, codecs and record fields, all of which
// old readers skip or reject per frame.
func NewReader(object []byte) (*Reader, error) {
	header, err := ParseHeader(object)
	if err != nil {
		return nil, err
	}

	return &Reader{Header: header, data: object, off: HeaderSize}, nil
}

// Next returns the next frame, or io.EOF after the last one.
func (r *Reader) Next() (Frame, error) {
	rest := r.data[r.off:]
	if len(rest) == 0 {
		return Frame{}, io.EOF
	}

	if len(rest) < 4 {
		return Frame{}, fmt.Errorf("%w: frame length at offset %d", ErrTruncated, r.off)
	}

	length := int(binary.LittleEndian.Uint32(rest))
	if length < frameMetaSize {
		return Frame{}, fmt.Errorf("%w: length %d at offset %d", ErrBadFrame, length, r.off)
	}

	if length > len(rest)-4 {
		return Frame{}, fmt.Errorf("%w: frame at offset %d needs %d bytes",
			ErrTruncated, r.off, length)
	}

	body := rest[4 : 4+length]
	r.off += 4 + length

	return Frame{
		Stream: Stream(body[0]),
		Codec:  Codec(body[1]),
		crc:    binary.LittleEndian.Uint32(body[2:6]),
		stored: body[6:],
		raw:    rest[: 4+length : 4+length],
	}, nil
}

// Frames returns the raw bytes of all frames, without the header.
func (r *Reader) Frames() []byte {
	return r.data[HeaderSize:]
}

// ForEachRecord decodes every frame of object and calls fn for each record of
// the streams that want returns true for. Frames of other streams are not
// decoded, so unknown streams and codecs in them are harmless.
func ForEachRecord(
	object []byte,
	want func(Stream) bool,
	fn func(stream Stream, record []byte) error,
) (Header, error) {
	reader, err := NewReader(object)
	if err != nil {
		return Header{}, err
	}

	for {
		frame, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return reader.Header, nil
		}

		if err != nil {
			return reader.Header, err
		}

		if want != nil && !want(frame.Stream) {
			continue
		}

		records, err := frame.Records()
		if err != nil {
			return reader.Header, fmt.Errorf("stream %s: %w", frame.Stream, err)
		}

		for _, rec := range records {
			if err := fn(frame.Stream, rec); err != nil {
				return reader.Header, err
			}
		}
	}
}
