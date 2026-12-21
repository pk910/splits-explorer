package journal

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sync/errgroup"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
)

// DefaultConcurrency is the number of files that are written at the same
// time unless Options says otherwise.
const DefaultConcurrency = 32

// Options tune Commit and Recover.
type Options struct {
	// Concurrency is the number of files written at the same time;
	// DefaultConcurrency if it is not positive.
	Concurrency int
}

func (o Options) concurrency() int {
	if o.Concurrency > 0 {
		return o.Concurrency
	}

	return DefaultConcurrency
}

// PutOptions returns how a file of a batch is written: with the public-read
// grant unless it is the indexer's own, and with the cache lifetime of its
// kind. A file that is full is never written again and served as
// never-changing.
func PutOptions(file *ledger.Output) store.PutOptions {
	switch {
	case files.IsPrivate(file.Key):
		return store.PutOptions{}
	case file.Sealed:
		return store.PutOptions{Public: true, CacheControl: store.CacheSealed}
	default:
		return store.PutOptions{Public: true, CacheControl: store.CacheFile}
	}
}

// Apply writes or removes one file of a batch. Doing it twice leaves the
// store as doing it once.
func Apply(ctx context.Context, st store.Store, file *ledger.Output) error {
	if file.Remove {
		if err := st.Delete(ctx, file.Key); err != nil {
			return fmt.Errorf("journal: remove %s: %w", file.Key, err)
		}

		return nil
	}

	if _, err := st.Put(ctx, file.Key, file.Body, PutOptions(file)); err != nil {
		return fmt.Errorf("journal: write %s: %w", file.Key, err)
	}

	return nil
}

// applyGroups splits the files of a batch into groups that may be applied
// concurrently; the files of one group are applied one after the other, in
// the order of the batch. The result holds indexes into the files.
//
// Files of different keys are independent: each entry replaces its own file.
// But a file and the files below its key belong together: a head
// (v1/{chain}/a/{addr}) says how many numbered files (.../e/3, .../m/0)
// there are, and a feed how many chunks. Their producers list the numbered
// files before the file that counts them; keeping that order means a
// browser never reads a head that names a file which is not there yet.
//
// So the group of a file is the shortest key of the batch that is its own
// key or a parent of it (a prefix that ends where a "/" follows).
func applyGroups(batch []ledger.Output) [][]int {
	keys := make(map[string]struct{}, len(batch))
	for i := range batch {
		keys[batch[i].Key] = struct{}{}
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

	position := make(map[string]int, len(batch))
	groups := make([][]int, 0, len(batch))

	for i := range batch {
		name := root(batch[i].Key)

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

// applyAll applies every file of the batch, up to concurrency groups at a
// time (see applyGroups).
func applyAll(ctx context.Context, st store.Store, b *Batch, concurrency int) error {
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(concurrency)

	for _, members := range applyGroups(b.Files) {
		group.Go(func() error {
			for _, index := range members {
				if err := groupCtx.Err(); err != nil {
					return err
				}

				if err := Apply(groupCtx, st, &b.Files[index]); err != nil {
					return err
				}
			}

			return nil
		})
	}

	return group.Wait()
}

// WriteCursor stores the cursor of a chain. A range of blocks without
// events moves the cursor this way, without a journal.
func WriteCursor(ctx context.Context, st store.Store, chain uint64, cursor *status.Cursor) error {
	body, err := status.EncodeCursor(cursor)
	if err != nil {
		return err
	}

	key := files.CursorKey(chain)
	if _, err := st.Put(ctx, key, body, store.PutOptions{}); err != nil {
		return fmt.Errorf("journal: write %s: %w", key, err)
	}

	return nil
}

// ReadCursor returns the cursor of a chain; nil, without an error, if it has
// none.
func ReadCursor(ctx context.Context, st store.Store, chain uint64) (*status.Cursor, error) {
	key := files.CursorKey(chain)

	body, _, err := st.Get(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("journal: read %s: %w", key, err)
	}

	cursor, err := status.DecodeCursor(body)
	if err != nil {
		return nil, fmt.Errorf("journal: %s: %w", key, err)
	}

	return cursor, nil
}

// finish does everything of a commit that follows the write of the journal:
// the files, then the cursor, then the journal is removed. A journal that
// is still there after its cursor was written is never applied again
// (Recover looks for the batch after the cursor) and is removed by the next
// Recover.
func finish(ctx context.Context, st store.Store, b *Batch, opts Options) error {
	if err := applyAll(ctx, st, b, opts.concurrency()); err != nil {
		return fmt.Errorf("journal: apply batch %d of chain %d: %w", b.Number, b.Chain, err)
	}

	if err := WriteCursor(ctx, st, b.Chain, b.Cursor); err != nil {
		return fmt.Errorf("journal: batch %d of chain %d: %w", b.Number, b.Chain, err)
	}

	return discard(ctx, st, b.Chain, b.Number)
}

func discard(ctx context.Context, st store.Store, chain, batch uint64) error {
	key := files.JournalKey(chain, batch)
	if err := st.Delete(ctx, key); err != nil {
		return fmt.Errorf("journal: remove %s: %w", key, err)
	}

	return nil
}

// Commit makes a batch durable and applies it:
//
//  1. Write the journal. This single write is the commit point.
//  2. Write or remove every file, with bounded concurrency.
//  3. Write the cursor.
//  4. Remove the journal.
//
// If Commit returns an error after step 1 succeeded, the batch is committed
// but not fully applied; Recover completes it. Callers must therefore run
// Recover after a failed Commit before they compute anything new, and must
// not compute the batch again themselves. ErrInvalidBatch and ErrTooLarge
// are returned before step 1.
func Commit(ctx context.Context, st store.Store, b *Batch, opts Options) error {
	journal, err := b.Encode()
	if err != nil {
		return err
	}

	key := files.JournalKey(b.Chain, b.Number)
	if _, err := st.Put(ctx, key, journal, store.PutOptions{}); err != nil {
		return fmt.Errorf("journal: write %s: %w", key, err)
	}

	return finish(ctx, st, b, opts)
}

// Recovery is what Recover found and did.
type Recovery struct {
	// Cursor is the chain's cursor as it stands after the recovery; nil if
	// nothing of the chain was ever committed.
	Cursor *status.Cursor
	// Applied is the batch that was applied from its journal, or nil.
	Applied *Batch
}

// Recover completes a batch that was committed but not fully applied. It
// reads the chain's cursor and looks for the journal of the batch after it;
// if that journal exists, its files are applied again and the cursor moves
// to it. Run it at every start and after every failed Commit.
//
// A chain without a cursor is one that is indexed from its first block and
// has not finished its first batch; the journal looked for is then that of
// batch 1. The cursor of a frozen chain is returned untouched.
func Recover(ctx context.Context, st store.Store, chain uint64, opts Options) (Recovery, error) {
	cursor, err := ReadCursor(ctx, st, chain)
	if err != nil {
		return Recovery{}, fmt.Errorf("journal: recover chain %d: %w", chain, err)
	}

	if cursor != nil && cursor.Frozen {
		return Recovery{Cursor: cursor}, nil
	}

	var done, block uint64
	if cursor != nil {
		done, block = cursor.Batch, cursor.Block
	}

	// The journal of the batch the cursor names is left over if the commit
	// was interrupted after the cursor.
	if done > 0 {
		if err := discard(ctx, st, chain, done); err != nil {
			return Recovery{}, fmt.Errorf("journal: recover chain %d: %w", chain, err)
		}
	}

	key := files.JournalKey(chain, done+1)

	journal, _, err := st.Get(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return Recovery{Cursor: cursor}, nil
	}

	if err != nil {
		return Recovery{}, fmt.Errorf("journal: recover chain %d: read %s: %w", chain, key, err)
	}

	batch, err := Decode(journal)
	if err != nil {
		return Recovery{}, fmt.Errorf("journal: recover chain %d: %s: %w", chain, key, err)
	}

	problems := make([]string, 0, 3)

	if batch.Chain != chain {
		problems = append(problems, fmt.Sprintf("it belongs to chain %d", batch.Chain))
	}

	if batch.Number != done+1 {
		problems = append(problems, fmt.Sprintf("it holds batch %d", batch.Number))
	}

	if cursor != nil && batch.FromBlock <= block {
		problems = append(problems, fmt.Sprintf("it starts at block %d, the cursor is at %d",
			batch.FromBlock, block))
	}

	if len(problems) > 0 {
		return Recovery{}, fmt.Errorf(
			"journal: recover chain %d: %s does not continue the cursor: %s",
			chain, key, strings.Join(problems, "; "))
	}

	if err := finish(ctx, st, batch, opts); err != nil {
		return Recovery{}, err
	}

	return Recovery{Cursor: batch.Cursor, Applied: batch}, nil
}
