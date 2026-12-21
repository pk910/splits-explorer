package journal

import (
	"errors"
	"fmt"
	"math"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// frameTargetBytes is the payload size at which the encoder starts a new
// frame. A journal is read as a whole, so the frames only keep a single
// payload far below spx.MaxPayloadSize.
const frameTargetBytes = 4 << 20

// ErrBadJournal is returned when a journal object cannot be decoded into a
// batch.
var ErrBadJournal = errors.New("journal: malformed journal object")

var marshal = proto.MarshalOptions{Deterministic: true}

// cacheClass maps the Cache-Control value of a mutation to its class in the
// journal schema.
func cacheClass(cacheControl string) (spxpb.CacheClass, error) {
	switch cacheControl {
	case "":
		return spxpb.CacheClass_CACHE_CLASS_UNSPECIFIED, nil
	case store.CacheImmutable:
		return spxpb.CacheClass_CACHE_CLASS_IMMUTABLE, nil
	case store.CacheHead:
		return spxpb.CacheClass_CACHE_CLASS_HEAD, nil
	case store.CacheCursor:
		return spxpb.CacheClass_CACHE_CLASS_CURSOR, nil
	default:
		return 0, fmt.Errorf("journal: no cache class for Cache-Control %q", cacheControl)
	}
}

// cacheControl is the reverse of cacheClass.
func cacheControl(class spxpb.CacheClass) (string, error) {
	switch class {
	case spxpb.CacheClass_CACHE_CLASS_UNSPECIFIED:
		return "", nil
	case spxpb.CacheClass_CACHE_CLASS_IMMUTABLE:
		return store.CacheImmutable, nil
	case spxpb.CacheClass_CACHE_CLASS_HEAD:
		return store.CacheHead, nil
	case spxpb.CacheClass_CACHE_CLASS_CURSOR:
		return store.CacheCursor, nil
	default:
		return "", fmt.Errorf("%w: unknown cache class %d", ErrBadJournal, class)
	}
}

func encodeMutation(m *Mutation) ([]byte, error) {
	var op spxpb.JournalMutation_Op

	switch m.Op {
	case OpAppend:
		op = spxpb.JournalMutation_OP_APPEND
	case OpReplace:
		op = spxpb.JournalMutation_OP_REPLACE
	default:
		return nil, fmt.Errorf("journal: unknown mutation kind %d for %s", m.Op, m.Key)
	}

	if m.Key == "" {
		return nil, errors.New("journal: mutation without a key")
	}

	class, err := cacheClass(m.CacheControl)
	if err != nil {
		return nil, fmt.Errorf("%w (key %s)", err, m.Key)
	}

	encoded, err := marshal.Marshal(&spxpb.JournalMutation{
		Op: op, Key: m.Key, Data: m.Data, Cache: class, Public: m.Public,
	})
	if err != nil {
		return nil, fmt.Errorf("journal: encode mutation of %s: %w", m.Key, err)
	}

	return encoded, nil
}

func decodeMutation(record []byte) (Mutation, error) {
	decoded := &spxpb.JournalMutation{}
	if err := proto.Unmarshal(record, decoded); err != nil {
		return Mutation{}, fmt.Errorf("%w: mutation record: %w", ErrBadJournal, err)
	}

	var op Op

	switch decoded.GetOp() {
	case spxpb.JournalMutation_OP_APPEND:
		op = OpAppend
	case spxpb.JournalMutation_OP_REPLACE:
		op = OpReplace
	default:
		return Mutation{}, fmt.Errorf("%w: mutation kind %d for %s",
			ErrBadJournal, decoded.GetOp(), decoded.GetKey())
	}

	if decoded.GetKey() == "" {
		return Mutation{}, fmt.Errorf("%w: mutation without a key", ErrBadJournal)
	}

	control, err := cacheControl(decoded.GetCache())
	if err != nil {
		return Mutation{}, fmt.Errorf("%w (key %s)", err, decoded.GetKey())
	}

	return Mutation{
		Op: op, Key: decoded.GetKey(), Data: decoded.GetData(),
		CacheControl: control, Public: decoded.GetPublic(),
	}, nil
}

// encodeBatch writes the batch as a journal object: one JournalHeader record
// followed by one JournalMutation record per mutation, all in stream
// spx.StreamJournal.
func encodeBatch(b *Batch) ([]byte, error) {
	if len(b.Mutations) > math.MaxUint32 {
		return nil, fmt.Errorf("journal: batch %d has %d mutations", b.Number, len(b.Mutations))
	}

	header, err := marshal.Marshal(&spxpb.JournalHeader{
		ChainId:   b.ChainID,
		Batch:     b.Number,
		FromBlock: b.FromBlock,
		ToBlock:   b.ToBlock,
		Mutations: uint32(len(b.Mutations)),
	})
	if err != nil {
		return nil, fmt.Errorf("journal: encode header: %w", err)
	}

	writer := spx.NewWriter(spx.Header{Kind: spx.KindJournal, LastBatch: b.Number})
	records := make([][]byte, 0, len(b.Mutations)+1)
	records = append(records, header)
	size := len(header)

	for i := range b.Mutations {
		record, err := encodeMutation(&b.Mutations[i])
		if err != nil {
			return nil, err
		}

		if size > 0 && size+len(record) > frameTargetBytes {
			if err := writer.AppendFrame(spx.StreamJournal, records); err != nil {
				return nil, fmt.Errorf("journal: encode batch %d: %w", b.Number, err)
			}

			records, size = records[:0], 0
		}

		records = append(records, record)
		size += len(record)
	}

	if err := writer.AppendFrame(spx.StreamJournal, records); err != nil {
		return nil, fmt.Errorf("journal: encode batch %d: %w", b.Number, err)
	}

	return writer.Bytes(), nil
}

// decodeBatch is the reverse of encodeBatch.
func decodeBatch(object []byte) (*Batch, error) {
	var (
		batch    *Batch
		expected uint32
	)

	container, err := spx.ForEachRecord(object,
		func(stream spx.Stream) bool { return stream == spx.StreamJournal },
		func(_ spx.Stream, record []byte) error {
			if batch == nil {
				header := &spxpb.JournalHeader{}
				if err := proto.Unmarshal(record, header); err != nil {
					return fmt.Errorf("%w: header record: %w", ErrBadJournal, err)
				}

				expected = header.GetMutations()
				batch = &Batch{
					ChainID:   header.GetChainId(),
					Number:    header.GetBatch(),
					FromBlock: header.GetFromBlock(),
					ToBlock:   header.GetToBlock(),
					Mutations: make([]Mutation, 0, min(expected, 1<<16)),
				}

				return nil
			}

			mutation, err := decodeMutation(record)
			if err != nil {
				return err
			}

			batch.Mutations = append(batch.Mutations, mutation)

			return nil
		})
	if err != nil {
		if errors.Is(err, ErrBadJournal) {
			return nil, err
		}

		return nil, fmt.Errorf("%w: %w", ErrBadJournal, err)
	}

	switch {
	case container.Kind != spx.KindJournal:
		return nil, fmt.Errorf("%w: object of kind %s", ErrBadJournal, container.Kind)
	case batch == nil:
		return nil, fmt.Errorf("%w: no header record", ErrBadJournal)
	case container.LastBatch != batch.Number:
		return nil, fmt.Errorf("%w: container names batch %d, header record batch %d",
			ErrBadJournal, container.LastBatch, batch.Number)
	case uint64(len(batch.Mutations)) != uint64(expected):
		return nil, fmt.Errorf("%w: %d mutations, header announces %d",
			ErrBadJournal, len(batch.Mutations), expected)
	}

	return batch, nil
}
