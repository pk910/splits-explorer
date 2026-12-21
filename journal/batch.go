package journal

import "errors"

// Batch is the unit of work of the indexer: the changes that the logs of one
// contiguous block range cause on one chain. A batch is all or nothing
// (architecture.md 6.1).
//
// The types in this file are a frozen contract between the engine and the
// packages that produce mutations. Change them only through the lead of the
// build.
type Batch struct {
	ChainID uint64
	// Number counts the batches of a chain from 1. The dump import is
	// batch 0.
	Number uint64
	// FromBlock and ToBlock are the first and the last block of the range.
	FromBlock uint64
	ToBlock   uint64
	// Mutations are the object writes of the batch, in the order they are
	// applied.
	Mutations []Mutation
}

// ErrNotImplemented is returned by the parts of this package that are not
// built yet.
var ErrNotImplemented = errors.New("journal: not implemented")

// Encode returns the batch as an SPX object of kind journal: the form in
// which it is written to v1/{chainId}/j/{batch} (proto/spx/v1/journal.proto).
//
// The engine stream builds the body.
func (b *Batch) Encode() ([]byte, error) {
	return nil, ErrNotImplemented
}

// Decode reads a batch from its journal object.
//
// The engine stream builds the body.
func Decode(_ []byte) (*Batch, error) {
	return nil, ErrNotImplemented
}
