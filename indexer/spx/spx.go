// Package spx implements the SPX container: the on-disk and on-bucket layout
// shared by account heads, sealed chunks, journals and registries.
//
// A container is a 16-byte header followed by frames. Each frame carries the
// records of one logical stream and is compressed on its own, so frames can be
// concatenated to an existing object without decoding what is already there.
// The layout is specified in docs/format.md.
package spx

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	// Magic is the first four bytes of every SPX object.
	Magic = "SPX1"
	// HeaderSize is the size of the container header in bytes.
	HeaderSize = 16
	// FrameOverhead is the number of bytes a frame adds around its payload.
	FrameOverhead = 10
	// FormatVersion is the container version this package writes.
	FormatVersion = 1
	// MinCompressSize is the payload size below which frames are stored raw.
	MinCompressSize = 96
	// MaxPayloadSize bounds the decoded size of one frame. It protects readers
	// against corrupt or hostile input; no writer comes near it.
	MaxPayloadSize = 256 << 20

	frameMetaSize = 6 // stream + codec + crc, the part counted by the length field
)

// Kind tells what an object is.
type Kind uint8

// Object kinds.
const (
	KindHead     Kind = 1
	KindChunk    Kind = 2
	KindJournal  Kind = 3
	KindRegistry Kind = 4
)

// String returns the name of the kind.
func (k Kind) String() string {
	switch k {
	case KindHead:
		return "head"
	case KindChunk:
		return "chunk"
	case KindJournal:
		return "journal"
	case KindRegistry:
		return "registry"
	default:
		return fmt.Sprintf("kind(%d)", uint8(k))
	}
}

// Stream identifies the logical stream a frame belongs to. Readers skip
// streams they do not know.
type Stream uint8

// Streams. Ids 0 to 3 live in account objects, 4 and 5 in registry objects,
// 6 in journal objects, 7 in feed objects.
const (
	StreamDir       Stream = 0
	StreamState     Stream = 1
	StreamRel       Stream = 2
	StreamEvt       Stream = 3
	StreamContracts Stream = 4
	StreamTokens    Stream = 5
	StreamJournal   Stream = 6
	StreamFeed      Stream = 7
)

// String returns the name of the stream.
func (s Stream) String() string {
	switch s {
	case StreamDir:
		return "dir"
	case StreamState:
		return "state"
	case StreamRel:
		return "rel"
	case StreamEvt:
		return "evt"
	case StreamContracts:
		return "contracts"
	case StreamTokens:
		return "tokens"
	case StreamJournal:
		return "journal"
	case StreamFeed:
		return "feed"
	default:
		return fmt.Sprintf("stream(%d)", uint8(s))
	}
}

// Codec is the compression applied to a frame's payload.
type Codec uint8

// Codecs. CodecZstd is reserved: version 1 writers never produce it and this
// package cannot decode it.
const (
	CodecNone    Codec = 0
	CodecDeflate Codec = 1
	CodecZstd    Codec = 2
)

// Errors returned by this package.
var (
	ErrBadMagic         = errors.New("spx: bad magic")
	ErrTruncated        = errors.New("spx: truncated object")
	ErrBadFrame         = errors.New("spx: malformed frame")
	ErrChecksum         = errors.New("spx: frame checksum mismatch")
	ErrUnsupportedCodec = errors.New("spx: unsupported codec")
	ErrTooLarge         = errors.New("spx: frame payload exceeds the size limit")
	ErrBadRecord        = errors.New("spx: malformed record")
)

// Header is the fixed-size container header.
type Header struct {
	Kind    Kind
	Version uint8
	Flags   uint16
	// LastBatch is the number of the last batch applied to the object.
	LastBatch uint64
}

// AppendTo appends the encoded header to dst.
func (h Header) AppendTo(dst []byte) []byte {
	version := h.Version
	if version == 0 {
		version = FormatVersion
	}

	dst = append(dst, Magic...)
	dst = append(dst, byte(h.Kind), version)
	dst = binary.LittleEndian.AppendUint16(dst, h.Flags)
	dst = binary.LittleEndian.AppendUint64(dst, h.LastBatch)

	return dst
}

// ParseHeader decodes the header of an object.
func ParseHeader(object []byte) (Header, error) {
	if len(object) < HeaderSize {
		return Header{}, fmt.Errorf("%w: %d bytes, header needs %d",
			ErrTruncated, len(object), HeaderSize)
	}

	if string(object[:4]) != Magic {
		return Header{}, ErrBadMagic
	}

	return Header{
		Kind:      Kind(object[4]),
		Version:   object[5],
		Flags:     binary.LittleEndian.Uint16(object[6:8]),
		LastBatch: binary.LittleEndian.Uint64(object[8:16]),
	}, nil
}
