package journal

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/store"
)

// DefaultConcurrency is the number of mutations that are applied at the same
// time unless Options says otherwise.
const DefaultConcurrency = 32

// ErrInvalidBatch is returned by Commit for a batch that cannot be committed
// safely. Nothing has been written when it is returned.
var ErrInvalidBatch = errors.New("journal: invalid batch")

var errNoCursors = errors.New("journal: Options.Cursors is not set")

// Position is where the cursor of a chain stands.
type Position struct {
	// Block is the last block whose logs are in the store.
	Block uint64
	// Batch is the number of the last committed batch.
	Batch uint64
	// Frozen chains are not indexed any further.
	Frozen bool
}

// Cursors reads and writes the cursor objects of chains.
//
// The cursor object and its encoding belong to package registry, and registry
// imports this package for the Mutation type, so this package cannot call
// registry.ReadCursor and registry.WriteCursor itself. The caller hands them
// in through this interface.
type Cursors interface {
	// Read returns the cursor of a chain; found is false if it has none.
	Read(ctx context.Context, st store.Store, chainID uint64) (pos Position, found bool, err error)
	// Write stores the cursor of a chain, with at as its time.
	Write(ctx context.Context, st store.Store, chainID uint64, pos Position, at time.Time) error
}

// Options tune Commit and Recover.
type Options struct {
	// Cursors gives access to the cursor objects. It is required.
	Cursors Cursors
	// Concurrency is the number of mutations applied at the same time;
	// DefaultConcurrency if it is not positive.
	Concurrency int
	// Now gives the time that is written into the cursor; time.Now if nil.
	Now func() time.Time
}

func (o Options) concurrency() int {
	if o.Concurrency > 0 {
		return o.Concurrency
	}

	return DefaultConcurrency
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now().UTC()
	}

	return time.Now().UTC()
}

// validate checks what Commit relies on.
//
// A batch may name a key only once. Apply skips an append when the object
// already carries the batch number, which is what makes a replay after a
// crash harmless; a second append to the same key, or an append after a
// replace that stamped the object with the batch number, would be skipped
// for the same reason and its frames would be lost. One mutation per key
// rules that out, and it is what the producers (account.File.Commit,
// registry.Registry.Commit) emit.
func (b *Batch) validate() error {
	if b.Number == 0 {
		return fmt.Errorf("%w: batch number 0 is the dump import", ErrInvalidBatch)
	}

	if b.ToBlock < b.FromBlock {
		return fmt.Errorf("%w: block range %d..%d", ErrInvalidBatch, b.FromBlock, b.ToBlock)
	}

	seen := make(map[string]struct{}, len(b.Mutations))

	for i := range b.Mutations {
		m := &b.Mutations[i]

		if m.Key == "" {
			return fmt.Errorf("%w: mutation %d has no key", ErrInvalidBatch, i)
		}

		if m.Op != OpAppend && m.Op != OpReplace {
			return fmt.Errorf("%w: mutation kind %d for %s", ErrInvalidBatch, m.Op, m.Key)
		}

		if _, dup := seen[m.Key]; dup {
			return fmt.Errorf("%w: key %s is written twice", ErrInvalidBatch, m.Key)
		}

		seen[m.Key] = struct{}{}
	}

	return nil
}

// applyGroups splits the mutations of a batch into groups that may be applied
// concurrently; the mutations of one group are applied one after the other,
// in the order of the batch. The result holds indexes into mutations.
//
// Ordering constraints between mutations:
//
//   - Different objects are independent: every mutation reads and writes its
//     own key only, so their order does not change the result.
//   - An object and the objects below its key belong together: a head
//     (v1/{chain}/a/{address}) and its sealed chunks and large state object
//     (v1/{chain}/a/{address}/e/000003, .../s/000001), a registry head and its
//     chunks. The producer lists the chunks before the head that points at
//     them. Keeping that order means a reader never sees a head whose
//     directory names an object that is not there yet. It matters to readers
//     only; a replay after a crash rewrites all of them anyway.
//
// So the group of a mutation is the shortest key of the batch that is its own
// key or a parent of it (a prefix that ends where a "/" follows).
func applyGroups(mutations []Mutation) [][]int {
	keys := make(map[string]struct{}, len(mutations))
	for i := range mutations {
		keys[mutations[i].Key] = struct{}{}
	}

	root := func(key string) string {
		for i := 0; i < len(key); i++ {
			if key[i] != '/' {
				continue
			}

			if _, ok := keys[key[:i]]; ok {
				return key[:i]
			}
		}

		return key
	}

	position := make(map[string]int, len(mutations))
	groups := make([][]int, 0, len(mutations))

	for i := range mutations {
		name := root(mutations[i].Key)

		at, ok := position[name]
		if !ok {
			at = len(groups)
			position[name] = at
			groups = append(groups, make([]int, 0, 1))
		}

		groups[at] = append(groups[at], i)
	}

	return groups
}

// applyAll applies every mutation of the batch, up to concurrency groups at a
// time (see applyGroups).
func applyAll(ctx context.Context, st store.Store, b *Batch, concurrency int) error {
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(concurrency)

	for _, members := range applyGroups(b.Mutations) {
		group.Go(func() error {
			for _, index := range members {
				if err := groupCtx.Err(); err != nil {
					return err
				}

				if err := Apply(groupCtx, st, b.Mutations[index], b.Number); err != nil {
					return err
				}
			}

			return nil
		})
	}

	return group.Wait()
}

// finish does everything of a commit that follows the journal PUT.
func finish(ctx context.Context, st store.Store, b *Batch, opts Options) (Position, error) {
	if err := applyAll(ctx, st, b, opts.concurrency()); err != nil {
		return Position{}, fmt.Errorf("journal: apply batch %d of chain %d: %w",
			b.Number, b.ChainID, err)
	}

	pos := Position{Block: b.ToBlock, Batch: b.Number}
	if err := opts.Cursors.Write(ctx, st, b.ChainID, pos, opts.now()); err != nil {
		return Position{}, fmt.Errorf("journal: cursor of batch %d of chain %d: %w",
			b.Number, b.ChainID, err)
	}

	return pos, nil
}

// Commit makes a batch durable and applies it (architecture.md 6.1):
//
//  1. PUT the journal object. This single write is the commit point. Journals
//     are private: they are written without the public flag.
//  2. Apply every mutation, with bounded concurrency.
//  3. Write the cursor.
//
// If Commit returns an error after step 1 succeeded, the batch is committed
// but not fully applied; Recover completes it. Callers must therefore run
// Recover after a failed Commit before they compute anything new, and must
// not recompute the batch themselves.
func Commit(ctx context.Context, st store.Store, b *Batch, opts Options) error {
	if opts.Cursors == nil {
		return errNoCursors
	}

	if err := b.validate(); err != nil {
		return err
	}

	object, err := b.Encode()
	if err != nil {
		return err
	}

	key := spx.JournalKey(b.ChainID, b.Number)

	_, err = st.Put(ctx, key, object, store.PutOptions{CacheControl: store.CacheImmutable})
	if err != nil {
		return fmt.Errorf("journal: write %s: %w", key, err)
	}

	_, err = finish(ctx, st, b, opts)

	return err
}

// Recovery is what Recover found and did.
type Recovery struct {
	// Cursor is the chain's cursor as it stands after the recovery.
	Cursor Position
	// HasCursor is false if the chain has neither a cursor nor a first
	// journal: nothing of it was ever committed.
	HasCursor bool
	// Applied is true if a committed batch was applied.
	Applied bool
}

// Recover completes a batch that was committed but not fully applied. It
// reads the chain's cursor and looks for the journal of the batch after it;
// if that journal exists, its mutations are applied again (which is safe, see
// Apply) and the cursor moves to it. Run it at every start and after every
// failed Commit.
//
// A chain without a cursor is one that is indexed from its first block and
// has not finished its first batch; the journal looked for is then batch 1.
// The cursor of a frozen chain is returned untouched.
func Recover(ctx context.Context, st store.Store, chainID uint64, opts Options) (Recovery, error) {
	if opts.Cursors == nil {
		return Recovery{}, errNoCursors
	}

	cursor, found, err := opts.Cursors.Read(ctx, st, chainID)
	if err != nil {
		return Recovery{}, fmt.Errorf("journal: recover chain %d: %w", chainID, err)
	}

	if found && cursor.Frozen {
		return Recovery{Cursor: cursor, HasCursor: true}, nil
	}

	// Without a cursor, cursor.Batch is 0 and the first journal is batch 1.
	next := cursor.Batch + 1
	key := spx.JournalKey(chainID, next)

	object, _, err := st.Get(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return Recovery{Cursor: cursor, HasCursor: found}, nil
	}

	if err != nil {
		return Recovery{}, fmt.Errorf("journal: recover chain %d: read %s: %w", chainID, key, err)
	}

	batch, err := Decode(object)
	if err != nil {
		return Recovery{}, fmt.Errorf("journal: recover chain %d: %s: %w", chainID, key, err)
	}

	problems := make([]string, 0, 3)

	if batch.ChainID != chainID {
		problems = append(problems, fmt.Sprintf("it belongs to chain %d", batch.ChainID))
	}

	if batch.Number != next {
		problems = append(problems, fmt.Sprintf("it holds batch %d", batch.Number))
	}

	if found && batch.FromBlock <= cursor.Block {
		problems = append(problems, fmt.Sprintf("it starts at block %d, the cursor is at %d",
			batch.FromBlock, cursor.Block))
	}

	if len(problems) > 0 {
		return Recovery{}, fmt.Errorf(
			"journal: recover chain %d: %s does not continue the cursor: %s",
			chainID, key, strings.Join(problems, "; "))
	}

	cursor, err = finish(ctx, st, batch, opts)
	if err != nil {
		return Recovery{}, err
	}

	return Recovery{Cursor: cursor, HasCursor: true, Applied: true}, nil
}
