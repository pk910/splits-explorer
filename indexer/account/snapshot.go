package account

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// Snapshot is a read-only view of a whole account: what a reader of the
// store (the client, inspect, verify) sees.
type Snapshot struct {
	ChainID uint64
	Address []byte
	// Header is the head's container header.
	Header spx.Header
	// HeadBytes is the size of the head object.
	HeadBytes int
	// Directory describes the sealed chunks and the large state object.
	Directory *spxpb.Directory
	// State is the folded state stream.
	State *State
	// Relations are the folded relations in the order they were added.
	Relations []*spxpb.Relation

	headEvents [][]byte
	st         store.Store
}

// ErrNoAccount is returned by Read for an address without a head.
var ErrNoAccount = errors.New("account: no such account")

// Read loads an account: its head, its large state object and its sealed
// relation chunks. Events are read on demand.
func Read(ctx context.Context, st store.Store, chainID uint64, address []byte) (*Snapshot, error) {
	key := spx.HeadKey(chainID, address)

	object, _, err := st.Get(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: %s", ErrNoAccount, key)
	}

	if err != nil {
		return nil, fmt.Errorf("account: read %s: %w", key, err)
	}

	parsed, err := parseHead(object)
	if err != nil {
		return nil, fmt.Errorf("account: %s: %w", key, err)
	}

	snap := &Snapshot{
		ChainID:    chainID,
		Address:    append([]byte(nil), address...),
		Header:     parsed.header,
		HeadBytes:  parsed.size,
		Directory:  parsed.dir,
		State:      NewState(),
		headEvents: parsed.evt,
		st:         st,
	}

	large, err := loadLargeState(ctx, st, chainID, address, parsed.dir)
	if err != nil {
		return nil, err
	}

	for _, rec := range large {
		snap.State.Apply(rec)
	}

	for _, rec := range parsed.state {
		snap.State.Apply(rec)
	}

	relInfo := streamInfo(parsed.dir, spx.StreamRel)
	relations := make([]*spxpb.Relation, 0, int(relInfo.GetSealedRecords())+len(parsed.rel))

	for seq := range relInfo.GetSealedChunks() {
		chunkKey := spx.RelationChunkKey(chainID, address, seq)

		err := chunkRecords(ctx, st, chunkKey, spx.StreamRel, func(rec []byte) error {
			rel := &spxpb.Relation{}
			if err := proto.Unmarshal(rec, rel); err != nil {
				return fmt.Errorf("rel record: %w", err)
			}

			relations = append(relations, rel)

			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	relations = append(relations, parsed.rel...)
	snap.Relations = liveRelations(relations)

	return snap, nil
}

// liveRelations applies the fold of the rel stream: last record per key wins,
// removed records delete.
func liveRelations(records []*spxpb.Relation) []*spxpb.Relation {
	folded := foldRelations(records, false)

	return folded
}

// chunkRecords calls fn for every record of one stream of a sealed chunk.
func chunkRecords(
	ctx context.Context,
	st store.Store,
	key string,
	stream spx.Stream,
	fn func(rec []byte) error,
) error {
	object, _, err := st.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("account: chunk %s: %w", key, err)
	}

	_, err = spx.ForEachRecord(object,
		func(got spx.Stream) bool { return got == stream },
		func(_ spx.Stream, rec []byte) error { return fn(rec) })
	if err != nil {
		return fmt.Errorf("account: chunk %s: %w", key, err)
	}

	return nil
}

// EventCount returns the number of events of the account.
func (s *Snapshot) EventCount() uint64 {
	return streamInfo(s.Directory, spx.StreamEvt).GetSealedRecords() + uint64(len(s.headEvents))
}

// EventChunks returns the number of sealed event chunks.
func (s *Snapshot) EventChunks() uint32 {
	return streamInfo(s.Directory, spx.StreamEvt).GetSealedChunks()
}

// RelationChunks returns the number of sealed relation chunks.
func (s *Snapshot) RelationChunks() uint32 {
	return streamInfo(s.Directory, spx.StreamRel).GetSealedChunks()
}

// Events calls fn for every event of the account, oldest first: the sealed
// chunks in order, then the head.
func (s *Snapshot) Events(ctx context.Context, fn func(event *spxpb.Event) error) error {
	decode := func(rec []byte) error {
		event := &spxpb.Event{}
		if err := proto.Unmarshal(rec, event); err != nil {
			return fmt.Errorf("account: evt record: %w", err)
		}

		return fn(event)
	}

	for seq := range s.EventChunks() {
		key := spx.EventChunkKey(s.ChainID, s.Address, seq)
		if err := chunkRecords(ctx, s.st, key, spx.StreamEvt, decode); err != nil {
			return err
		}
	}

	for _, rec := range s.headEvents {
		if err := decode(rec); err != nil {
			return err
		}
	}

	return nil
}

// LatestEvents returns up to limit events, newest first. It reads the head
// and then as many sealed chunks, newest first, as it needs.
func (s *Snapshot) LatestEvents(ctx context.Context, limit int) ([]*spxpb.Event, error) {
	out := make([]*spxpb.Event, 0, min(limit, 1024))

	take := func(records [][]byte) error {
		for i := len(records) - 1; i >= 0 && len(out) < limit; i-- {
			event := &spxpb.Event{}
			if err := proto.Unmarshal(records[i], event); err != nil {
				return fmt.Errorf("account: evt record: %w", err)
			}

			out = append(out, event)
		}

		return nil
	}

	if err := take(s.headEvents); err != nil {
		return nil, err
	}

	for seq := int(s.EventChunks()) - 1; seq >= 0 && len(out) < limit; seq-- {
		var records [][]byte

		key := spx.EventChunkKey(s.ChainID, s.Address, uint32(seq))

		err := chunkRecords(ctx, s.st, key, spx.StreamEvt, func(rec []byte) error {
			records = append(records, rec)

			return nil
		})
		if err != nil {
			return nil, err
		}

		if err := take(records); err != nil {
			return nil, err
		}
	}

	return out, nil
}
