// Package journal turns the changes of one batch into object writes.
//
// A batch is a list of mutations. Each mutation either appends frames to an
// object or replaces an object, and both are safe to repeat, which is what
// makes a batch recoverable after a crash (architecture.md 6.1).
package journal

import (
	"context"
	"errors"
	"fmt"

	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/store"
)

// Op is the kind of a mutation.
type Op uint8

// Mutation kinds.
const (
	// OpAppend adds frames to the end of an existing object.
	OpAppend Op = 1
	// OpReplace writes an object, whatever was there before.
	OpReplace Op = 2
)

// Mutation is one object write of a batch.
type Mutation struct {
	Op  Op
	Key string
	// Data is a sequence of encoded frames for OpAppend and a whole object
	// for OpReplace.
	Data []byte
	// CacheControl is stored with the object (store.CacheHead and friends).
	CacheControl string
	// Public marks objects that browsers read (store.PutOptions.Public).
	Public bool
}

// ErrAppendTarget is returned when frames are to be appended to an object
// that does not exist.
var ErrAppendTarget = errors.New("journal: append to a missing object")

// Apply performs one mutation of the given batch. An append is skipped if the
// object already carries the batch number, so applying a mutation twice gives
// the same object as applying it once.
func Apply(ctx context.Context, st store.Store, m Mutation, batch uint64) error {
	opts := store.PutOptions{CacheControl: m.CacheControl, Public: m.Public}

	switch m.Op {
	case OpReplace:
		if _, err := st.Put(ctx, m.Key, m.Data, opts); err != nil {
			return fmt.Errorf("journal: replace %s: %w", m.Key, err)
		}

		return nil
	case OpAppend:
		object, _, err := st.Get(ctx, m.Key)
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: %s", ErrAppendTarget, m.Key)
		}

		if err != nil {
			return fmt.Errorf("journal: read %s: %w", m.Key, err)
		}

		header, err := spx.ParseHeader(object)
		if err != nil {
			return fmt.Errorf("journal: %s: %w", m.Key, err)
		}

		if header.LastBatch >= batch {
			return nil
		}

		appended, err := spx.Append(object, m.Data, batch)
		if err != nil {
			return fmt.Errorf("journal: append to %s: %w", m.Key, err)
		}

		if _, err := st.Put(ctx, m.Key, appended, opts); err != nil {
			return fmt.Errorf("journal: append to %s: %w", m.Key, err)
		}

		return nil
	default:
		return fmt.Errorf("journal: unknown mutation kind %d for %s", m.Op, m.Key)
	}
}
