// Package files is the layout of the store: the keys of its files, their
// kinds, how a file is encoded and the size each kind may have.
//
// A file is one protobuf message of package splitspb, compressed with raw
// deflate, behind a 4-byte header. It is read whole and written whole.
package files

import (
	"bytes"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"sync"

	"google.golang.org/protobuf/proto"
)

// Kind is the kind of a file, the third byte of its header.
type Kind uint8

// The kinds of files. Kinds from KindContracts on are the indexer's own
// state.
const (
	KindHead           Kind = 1
	KindActivityChunk  Kind = 2
	KindActivityIndex  Kind = 3
	KindDetail         Kind = 4
	KindMembersPage    Kind = 5
	KindRelationsChunk Kind = 6
	KindTotalsPage     Kind = 7
	KindFeed           Kind = 8
	KindFeedChunk      Kind = 9
	// KindDetailPack is the one kind that is not a message: the details of
	// a batch back to back behind the header (see NewPack).
	KindDetailPack Kind = 10
	KindPrices     Kind = 11
	KindTokenList  Kind = 12
	// KindContractList and KindContractPage are the index and the pages of
	// a list of a chain's contracts.
	KindContractList Kind = 13
	KindContractPage Kind = 14

	KindContracts  Kind = 16
	KindTokens     Kind = 17
	KindJournal    Kind = 18
	KindPriceState Kind = 19
	KindHintState  Kind = 20
	KindListState  Kind = 21
)

func (k Kind) String() string {
	switch k {
	case KindHead:
		return "head"
	case KindActivityChunk:
		return "activity chunk"
	case KindActivityIndex:
		return "activity index"
	case KindDetail:
		return "detail"
	case KindMembersPage:
		return "members page"
	case KindRelationsChunk:
		return "relations chunk"
	case KindTotalsPage:
		return "totals page"
	case KindFeed:
		return "feed"
	case KindFeedChunk:
		return "feed chunk"
	case KindDetailPack:
		return "detail pack"
	case KindPrices:
		return "prices"
	case KindTokenList:
		return "token list"
	case KindContractList:
		return "contract list"
	case KindContractPage:
		return "contract page"
	case KindListState:
		return "list state"
	case KindPriceState:
		return "price state"
	case KindHintState:
		return "hint state"
	case KindContracts:
		return "contracts"
	case KindTokens:
		return "tokens"
	case KindJournal:
		return "journal"
	default:
		return fmt.Sprintf("kind(%d)", uint8(k))
	}
}

// Kinds lists the kinds of files browsers read that are one message, in
// the order of their numbers.
func Kinds() []Kind {
	return []Kind{
		KindHead, KindActivityChunk, KindActivityIndex, KindDetail, KindMembersPage,
		KindRelationsChunk, KindTotalsPage, KindFeed, KindFeedChunk, KindPrices, KindTokenList,
		KindContractList, KindContractPage,
	}
}

// Header of a file: the magic bytes, the kind and the version of the format.
const (
	magic0     = 'S'
	magic1     = 'X'
	Version    = 1
	headerSize = 4
)

// KiB is 1,024 bytes.
const KiB = 1 << 10

// Limit is what a kind of file may weigh as it is stored.
type Limit struct {
	// Target is the size the layout aims to stay below; zero: none.
	Target int
	// Hard is the size no file of the kind should have; zero: none. The
	// layout keeps files below it in every case that was foreseen. A file
	// above it is written all the same, since the alternative is a chain
	// that cannot write a batch and stands still, and whoever writes it
	// reports it (Oversized).
	Hard int
}

// LimitOf returns the limit of a kind. The indexer's own files have none.
func LimitOf(kind Kind) Limit {
	switch kind {
	case KindHead:
		return Limit{Target: 32 * KiB, Hard: 64 * KiB}
	case KindActivityChunk, KindFeedChunk, KindRelationsChunk:
		return Limit{Target: 32 * KiB, Hard: 256 * KiB}
	case KindMembersPage, KindTotalsPage, KindPrices, KindTokenList, KindContractPage:
		return Limit{Target: 64 * KiB, Hard: 256 * KiB}
	case KindDetail, KindActivityIndex, KindFeed, KindContractList:
		return Limit{Hard: 256 * KiB}
	case KindDetailPack:
		return Limit{Hard: 4096 * KiB}
	default:
		return Limit{}
	}
}

// Errors of this package.
var (
	// ErrMalformed: the bytes are not a file of the expected kind.
	ErrMalformed = errors.New("files: malformed file")
)

// maxDecoded bounds what a file inflates to.
const maxDecoded = 64 << 20

var deflaters = sync.Pool{
	New: func() any {
		// The level is valid, so NewWriter cannot fail.
		writer, _ := flate.NewWriter(nil, flate.BestCompression)

		return writer
	},
}

var marshal = proto.MarshalOptions{Deterministic: true}

// Encode returns the file of a message. key is used in errors only. The
// size of the file is not judged here: see Oversized.
func Encode(kind Kind, key string, message proto.Message) ([]byte, error) {
	raw, err := marshal.Marshal(message)
	if err != nil {
		return nil, fmt.Errorf("files: encode %s %s: %w", kind, key, err)
	}

	out := bytes.NewBuffer(make([]byte, 0, headerSize+len(raw)/2+16))
	out.Write([]byte{magic0, magic1, byte(kind), Version})

	writer, _ := deflaters.Get().(*flate.Writer)
	writer.Reset(out)

	if _, err := writer.Write(raw); err != nil {
		return nil, fmt.Errorf("files: compress %s %s: %w", kind, key, err)
	}

	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("files: compress %s %s: %w", kind, key, err)
	}

	deflaters.Put(writer)

	return out.Bytes(), nil
}

// Oversized reports whether a file of the given size is above the size no
// file of its kind should have.
func Oversized(kind Kind, size int) bool {
	limit := LimitOf(kind).Hard

	return limit != 0 && size > limit
}

// KindOf returns the kind a file says it is.
func KindOf(file []byte) (Kind, error) {
	if len(file) < headerSize || file[0] != magic0 || file[1] != magic1 {
		return 0, fmt.Errorf("%w: no header", ErrMalformed)
	}

	if file[3] != Version {
		return 0, fmt.Errorf("%w: version %d", ErrMalformed, file[3])
	}

	return Kind(file[2]), nil
}

// Decode reads a file of the given kind into message.
func Decode(kind Kind, file []byte, message proto.Message) error {
	found, err := KindOf(file)
	if err != nil {
		return err
	}

	if found != kind {
		return fmt.Errorf("%w: a %s where a %s is expected", ErrMalformed, found, kind)
	}

	reader := flate.NewReader(bytes.NewReader(file[headerSize:]))

	raw, err := io.ReadAll(io.LimitReader(reader, maxDecoded+1))
	if err != nil {
		return fmt.Errorf("%w: %s: inflate: %w", ErrMalformed, kind, err)
	}

	if len(raw) > maxDecoded {
		return fmt.Errorf("%w: %s inflates to more than %d bytes", ErrMalformed, kind, maxDecoded)
	}

	if err := proto.Unmarshal(raw, message); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrMalformed, kind, err)
	}

	return nil
}

// NewPack returns an empty detail pack: the header, to which detail files
// are appended whole. A reader is given offset and length of one of them
// and never reads the pack as a whole.
func NewPack() []byte {
	return []byte{magic0, magic1, byte(KindDetailPack), Version}
}

// PackSlice returns the file that a detail pack holds at offset.
func PackSlice(pack []byte, offset, length uint32) ([]byte, error) {
	kind, err := KindOf(pack)
	if err != nil {
		return nil, err
	}

	if kind != KindDetailPack {
		return nil, fmt.Errorf("%w: a %s where a %s is expected", ErrMalformed, kind, KindDetailPack)
	}

	end := uint64(offset) + uint64(length)
	if offset < headerSize || end > uint64(len(pack)) {
		return nil, fmt.Errorf("%w: bytes %d..%d of a %s of %d bytes",
			ErrMalformed, offset, end, KindDetailPack, len(pack))
	}

	return pack[offset:end], nil
}

// AddressPage returns the page an address is in when a list is split into
// 2^bits pages: the first bits of the address read as a number. bits is at
// most 16.
func AddressPage(address []byte, bits uint32) uint32 {
	if bits == 0 || len(address) < 2 {
		return 0
	}

	return (uint32(address[0])<<8 | uint32(address[1])) >> (16 - bits)
}
