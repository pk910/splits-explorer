package spx

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"sync"
)

var deflaters = sync.Pool{
	New: func() any {
		// The level is a valid constant, so NewWriter cannot fail.
		w, _ := flate.NewWriter(nil, flate.BestCompression)

		return w
	},
}

// Writer builds an SPX object in memory.
type Writer struct {
	buf []byte
}

// NewWriter starts an object with the given header.
func NewWriter(h Header) *Writer {
	return &Writer{buf: h.AppendTo(make([]byte, 0, 256))}
}

// AppendFrame adds one frame holding records to the object. An empty record
// list adds nothing.
func (w *Writer) AppendFrame(stream Stream, records [][]byte) error {
	buf, err := EncodeFrame(w.buf, stream, records)
	if err != nil {
		return err
	}

	w.buf = buf

	return nil
}

// AppendRaw adds frames that are already encoded, for example the frames of
// an existing object.
func (w *Writer) AppendRaw(frames []byte) error {
	if err := CheckFrames(frames); err != nil {
		return err
	}

	w.buf = append(w.buf, frames...)

	return nil
}

// Bytes returns the object. The slice is owned by the writer until the writer
// is discarded.
func (w *Writer) Bytes() []byte {
	return w.buf
}

// Len returns the current size of the object in bytes.
func (w *Writer) Len() int {
	return len(w.buf)
}

// EncodeFrame appends one encoded frame holding records to dst and returns the
// extended slice. Payloads of MinCompressSize bytes or more are deflated
// unless that would not make them smaller. An empty record list appends
// nothing.
func EncodeFrame(dst []byte, stream Stream, records [][]byte) ([]byte, error) {
	if len(records) == 0 {
		return dst, nil
	}

	size := 0
	for _, rec := range records {
		size += binary.MaxVarintLen32 + len(rec)
	}

	payload := make([]byte, 0, size)
	for _, rec := range records {
		payload = binary.AppendUvarint(payload, uint64(len(rec)))
		payload = append(payload, rec...)
	}

	if len(payload) > MaxPayloadSize {
		return dst, fmt.Errorf("%w: %d bytes", ErrTooLarge, len(payload))
	}

	codec := CodecNone
	stored := payload

	if len(payload) >= MinCompressSize {
		packed, err := deflate(payload)
		if err != nil {
			return dst, fmt.Errorf("spx: deflate: %w", err)
		}

		if len(packed) < len(payload) {
			codec = CodecDeflate
			stored = packed
		}
	}

	dst = binary.LittleEndian.AppendUint32(dst, uint32(frameMetaSize+len(stored)))
	dst = append(dst, byte(stream), byte(codec))
	dst = binary.LittleEndian.AppendUint32(dst, crc32.ChecksumIEEE(stored))
	dst = append(dst, stored...)

	return dst, nil
}

func deflate(payload []byte) ([]byte, error) {
	var out bytes.Buffer

	out.Grow(len(payload)/2 + 64)

	fw, ok := deflaters.Get().(*flate.Writer)
	if !ok {
		return nil, fmt.Errorf("spx: deflater pool holds %T", fw)
	}

	defer deflaters.Put(fw)

	fw.Reset(&out)

	if _, err := fw.Write(payload); err != nil {
		return nil, err
	}

	if err := fw.Close(); err != nil {
		return nil, err
	}

	return out.Bytes(), nil
}

// CheckFrames walks the frame boundaries of an encoded frame sequence without
// decoding any payload.
func CheckFrames(frames []byte) error {
	for off := 0; off < len(frames); {
		if len(frames)-off < 4 {
			return fmt.Errorf("%w: frame length at offset %d", ErrTruncated, off)
		}

		length := int(binary.LittleEndian.Uint32(frames[off:]))
		if length < frameMetaSize {
			return fmt.Errorf("%w: length %d at offset %d", ErrBadFrame, length, off)
		}

		if length > len(frames)-off-4 {
			return fmt.Errorf("%w: frame at offset %d needs %d bytes",
				ErrTruncated, off, length)
		}

		off += 4 + length
	}

	return nil
}

// Append returns a new object made of object followed by frames, with the
// header's LastBatch set to lastBatch. Existing frames are copied, never
// decoded. The inputs are not modified.
func Append(object, frames []byte, lastBatch uint64) ([]byte, error) {
	if _, err := ParseHeader(object); err != nil {
		return nil, err
	}

	if err := CheckFrames(object[HeaderSize:]); err != nil {
		return nil, fmt.Errorf("existing object: %w", err)
	}

	if err := CheckFrames(frames); err != nil {
		return nil, fmt.Errorf("appended frames: %w", err)
	}

	out := make([]byte, 0, len(object)+len(frames))
	out = append(out, object...)
	out = append(out, frames...)
	binary.LittleEndian.PutUint64(out[8:16], lastBatch)

	return out, nil
}
