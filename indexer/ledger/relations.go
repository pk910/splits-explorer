package ledger

import (
	"bytes"
	"context"
	"sort"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// relations are the roles the address holds or held in contracts. They are
// numbered from 0 in the order they began. The head holds the newest
// HeadRelations; relation number k below that is in r/ file
// k / RelationsPerChunk, so a file never changes its place.
//
// Roles that began in the same block are ordered by contract, role and
// position, whatever the order of the logs was: that order can be rebuilt
// from the state of the contracts alone.
type relations struct {
	count, chunks uint32
	// head: the relations of the head, the oldest first.
	head []*splitspb.Relation
	// pending: relations added since the account was loaded.
	pending []*splitspb.Relation
	// loaded: r/ files that were read, the oldest relation first; dirty
	// marks those that changed.
	loaded map[uint32][]*splitspb.Relation
	dirty  map[uint32]bool
	// headDirty: a relation of the head changed or was added.
	headDirty bool
}

// AddRelation records that the address begins a role. The relation needs
// its contract, contract type, parent kind, role, position, share and total
// where the role has them, and the block in which it began.
func (a *Account) AddRelation(relation *splitspb.Relation) {
	a.relations.pending = append(a.relations.pending, relation)
	a.relations.headDirty = true
	a.dirty = true
}

func sameRole(relation *splitspb.Relation, role splitspb.Role, contract []byte, index uint32) bool {
	return !relation.GetEnded() && relation.GetRole() == role && relation.GetIndex() == index &&
		bytes.Equal(relation.GetContract(), contract)
}

func (a *Account) relationsChunk(ctx context.Context, n uint32) ([]*splitspb.Relation, error) {
	if rows, ok := a.relations.loaded[n]; ok {
		return rows, nil
	}

	var chunk splitspb.RelationsChunk
	if _, err := a.read(ctx, files.KindRelationsChunk, files.RelationsChunkKey(a.chain, a.address, n), &chunk); err != nil {
		return nil, err
	}

	if a.relations.loaded == nil {
		a.relations.loaded = make(map[uint32][]*splitspb.Relation, 1)
		a.relations.dirty = make(map[uint32]bool, 1)
	}

	rows := reversed(chunk.GetRows())
	a.relations.loaded[n] = rows

	return rows, nil
}

// UpdateRelation changes the role the address holds in a contract: the
// newest one of that role and position that has not ended. It reports
// whether there is one. The head is looked at first, then the r/ files from
// the newest to the oldest.
func (a *Account) UpdateRelation(
	ctx context.Context,
	role splitspb.Role,
	contract []byte,
	index uint32,
	change func(relation *splitspb.Relation),
) (bool, error) {
	for _, rows := range [][]*splitspb.Relation{a.relations.pending, a.relations.head} {
		for i := len(rows) - 1; i >= 0; i-- {
			if sameRole(rows[i], role, contract, index) {
				change(rows[i])

				a.relations.headDirty = true
				a.dirty = true

				return true, nil
			}
		}
	}

	for n := int(a.relations.chunks) - 1; n >= 0; n-- {
		rows, err := a.relationsChunk(ctx, uint32(n))
		if err != nil {
			return false, err
		}

		for i := len(rows) - 1; i >= 0; i-- {
			if sameRole(rows[i], role, contract, index) {
				change(rows[i])

				a.relations.dirty[uint32(n)] = true
				a.dirty = true

				return true, nil
			}
		}
	}

	return false, nil
}

// EndRelation marks the role the address holds in a contract as ended.
func (a *Account) EndRelation(ctx context.Context, role splitspb.Role, contract []byte, index uint32) (bool, error) {
	return a.UpdateRelation(ctx, role, contract, index, func(relation *splitspb.Relation) {
		relation.Ended = true
	})
}

// Relations returns every relation of the address, the oldest first. The
// messages must not be changed.
func (a *Account) Relations(ctx context.Context) ([]*splitspb.Relation, error) {
	all := make([]*splitspb.Relation, 0, int(a.relations.count)+len(a.relations.pending))

	for n := uint32(0); n < a.relations.chunks; n++ {
		rows, err := a.relationsChunk(ctx, n)
		if err != nil {
			return nil, err
		}

		all = append(all, rows...)
	}

	all = append(all, a.relations.head...)

	return append(all, a.sortedPending()...), nil
}

// RelationCount returns the number of relations, ended ones included.
func (a *Account) RelationCount() uint32 {
	return a.relations.count + uint32(len(a.relations.pending))
}

func (a *Account) sortedPending() []*splitspb.Relation {
	pending := a.relations.pending

	sort.SliceStable(pending, func(i, j int) bool {
		x, y := pending[i], pending[j]

		if x.GetSinceBlock() != y.GetSinceBlock() {
			return x.GetSinceBlock() < y.GetSinceBlock()
		}

		if c := bytes.Compare(x.GetContract(), y.GetContract()); c != 0 {
			return c < 0
		}

		if x.GetRole() != y.GetRole() {
			return x.GetRole() < y.GetRole()
		}

		return x.GetIndex() < y.GetIndex()
	})

	return pending
}

// settleRelations numbers the relations added since the account was loaded
// and moves those that no longer fit the head into their r/ files.
func (a *Account) settleRelations(ctx context.Context) error {
	if len(a.relations.pending) == 0 {
		return nil
	}

	rows := make([]*splitspb.Relation, 0, len(a.relations.head)+len(a.relations.pending))
	rows = append(rows, a.relations.head...)
	rows = append(rows, a.sortedPending()...)
	a.relations.pending = nil

	// The number of the oldest relation of the head.
	first := a.relations.count - uint32(len(a.relations.head))
	a.relations.count += uint32(len(rows)) - uint32(len(a.relations.head))

	for len(rows) > HeadRelations {
		n := first / RelationsPerChunk

		var chunk []*splitspb.Relation

		if first%RelationsPerChunk != 0 {
			loaded, err := a.relationsChunk(ctx, n)
			if err != nil {
				return err
			}

			chunk = loaded
		} else if a.relations.loaded == nil {
			a.relations.loaded = make(map[uint32][]*splitspb.Relation, 1)
			a.relations.dirty = make(map[uint32]bool, 1)
		}

		a.relations.loaded[n] = append(chunk, rows[0])
		a.relations.dirty[n] = true
		a.relations.chunks = max(a.relations.chunks, n+1)

		rows = rows[1:]
		first++
	}

	a.relations.head = rows

	return nil
}

// relationsFiles returns the r/ files that changed.
func (a *Account) relationsFiles() ([]Output, error) {
	chunks := make([]uint32, 0, len(a.relations.dirty))
	for n := range a.relations.dirty {
		chunks = append(chunks, n)
	}

	sort.Slice(chunks, func(i, j int) bool { return chunks[i] < chunks[j] })

	out := make([]Output, 0, len(chunks))

	for _, n := range chunks {
		key := files.RelationsChunkKey(a.chain, a.address, n)

		body, err := files.Encode(files.KindRelationsChunk, key,
			&splitspb.RelationsChunk{Rows: reversed(a.relations.loaded[n])})
		if err != nil {
			return nil, err
		}

		out = append(out, Output{Key: key, Kind: files.KindRelationsChunk, Body: body})
	}

	a.relations.dirty = make(map[uint32]bool, 1)

	return out, nil
}
