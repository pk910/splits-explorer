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

// applyStages splits the files of a batch into stages: the files of one
// stage are applied concurrently, the stages one after the other. The result
// holds indexes into the files.
//
// Files of different keys are independent: each entry replaces its own file.
// But a file and the files below its key belong together: a head
// (v1/{chain}/a/{addr}) says how many numbered files (.../e/3, .../m/0)
// there are, an activity index names the chunks, and a feed says how many
// chunks it has. Their producers list the files that are counted before the
// file that counts them, kind by kind; keeping that order means a browser
// never reads a head that names a file which is not there yet.
//
// So the files are grouped by the shortest key of the batch that is their
// own key or a parent of it (a prefix that ends where a "/" follows). Within
// a group, the files of one kind that follow each other do not refer to each
// other and share a stage; a file of another kind starts the group's next
// stage. An account that takes thousands of event details in one batch thus
// has them written side by side, and its head after all of them. A key that
// occurs twice is applied in the order of the batch.
//
// The packs of event details are referred to by lines in files of any
// address and of the feed, so they are a stage of their own before all
// others.
func applyStages(batch []ledger.Output) [][]int {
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

	type progress struct {
		kind  files.Kind
		stage int
	}

	first := 0

	for i := range batch {
		if batch[i].Kind == files.KindDetailPack {
			first = 1

			break
		}
	}

	groups := make(map[string]*progress, len(batch))
	written := make(map[string]int, len(batch))
	stages := make([][]int, 0, 8)

	for i := range batch {
		file := &batch[i]
		name := root(file.Key)

		group, ok := groups[name]
		if !ok {
			group = &progress{kind: file.Kind, stage: first}
			if file.Kind == files.KindDetailPack {
				group.stage = 0
			}

			groups[name] = group
		}

		if previous, twice := written[file.Key]; twice || group.kind != file.Kind {
			group.stage = max(group.stage, previous) + 1
			group.kind = file.Kind
		}

		written[file.Key] = group.stage

		for len(stages) <= group.stage {
			stages = append(stages, make([]int, 0, 1))
		}

		stages[group.stage] = append(stages[group.stage], i)
	}

	return stages
}

// applyAll applies every file of the batch, up to concurrency files at a
// time (see applyStages).
func applyAll(ctx context.Context, st store.Store, b *Batch, concurrency int) error {
	for _, stage := range applyStages(b.Files) {
		group, groupCtx := errgroup.WithContext(ctx)
		group.SetLimit(concurrency)

		for _, index := range stage {
			if groupCtx.Err() != nil {
				break
			}

			group.Go(func() error {
				return Apply(groupCtx, st, &b.Files[index])
			})
		}

		if err := group.Wait(); err != nil {
			return err
		}

		if err := ctx.Err(); err != nil {
			return err
		}
	}

	return nil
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
