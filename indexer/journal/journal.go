// Package journal commits the files of one batch.
//
// A batch is everything the events of one range of blocks write on one
// chain. Its files are computed first; then the journal, which holds every
// one of them, is written, then the files, then the chain's cursor. Every
// entry of a journal replaces or removes a whole file, so a batch that was
// interrupted is applied again from its journal and the store ends up the
// same.
package journal

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/status"
)

// MaxBytes is the largest sum of file sizes a batch may have. It keeps a
// journal well below what files.Decode accepts, so that a journal that was
// written can always be read back.
const MaxBytes = 32 << 20

// Errors of this package.
var (
	// ErrInvalidBatch is returned for a batch that cannot be committed
	// safely. Nothing has been written when Commit returns it.
	ErrInvalidBatch = errors.New("journal: invalid batch")
	// ErrTooLarge is returned by Commit, before anything is written, for a
	// batch whose files exceed MaxBytes. A smaller range of blocks fits.
	ErrTooLarge = errors.New("journal: batch too large")
	// ErrMalformed is returned for a journal that does not hold a batch.
	ErrMalformed = errors.New("journal: malformed journal")
)

// Batch is the unit of work of the indexer: what the logs of one contiguous
// range of blocks change on one chain. A batch is all or nothing.
type Batch struct {
	Chain uint64
	// Number counts the batches of a chain from 1.
	Number uint64
	// FromBlock and ToBlock are the first and the last block of the range,
	// BlockTime the time of ToBlock.
	FromBlock uint64
	ToBlock   uint64
	BlockTime uint64
	// Files are the files of the chain the batch writes or removes. Files
	// below the key of another file of the batch (the numbered files of an
	// address below its head) are applied before it, in this order.
	Files []ledger.Output
	// Cursor is the chain's cursor once the batch is in the store. It is
	// part of the journal, so that a batch applied again after an
	// interruption leaves the cursor the first attempt would have left.
	Cursor *status.Cursor
}

// The journal names a file by its key below files.Prefix, as the schema
// says ("100/a/{addr}/e/3"); the prefix is the version of the format and
// the same for every key.
func journalKey(key string) string { return strings.TrimPrefix(key, files.Prefix) }

func storeKey(key string) string { return files.Prefix + key }

func chainPrefix(chain uint64) string {
	return files.Prefix + strconv.FormatUint(chain, 10) + "/"
}

// validate checks what Commit relies on.
//
// A key may be named once only: the files of a batch are applied
// concurrently, so of two entries for one key either could be the one that
// stays. And a batch writes below its chain's prefix only; the objects that
// span chains are derived from the chains' files and are not part of any
// batch.
func (b *Batch) validate() error {
	if b.Number == 0 {
		return fmt.Errorf("%w: batches count from 1", ErrInvalidBatch)
	}

	if b.ToBlock < b.FromBlock {
		return fmt.Errorf("%w: block range %d..%d", ErrInvalidBatch, b.FromBlock, b.ToBlock)
	}

	if b.Cursor == nil {
		return fmt.Errorf("%w: no cursor", ErrInvalidBatch)
	}

	if b.Cursor.Batch != b.Number || b.Cursor.Block != b.ToBlock {
		return fmt.Errorf("%w: cursor at batch %d, block %d for batch %d ending at block %d",
			ErrInvalidBatch, b.Cursor.Batch, b.Cursor.Block, b.Number, b.ToBlock)
	}

	prefix := chainPrefix(b.Chain)
	reserved := files.PrivatePrefix(b.Chain) + "j/"
	seen := make(map[string]struct{}, len(b.Files))

	for i := range b.Files {
		file := &b.Files[i]

		switch {
		case !strings.HasPrefix(file.Key, prefix) || len(file.Key) == len(prefix):
			return fmt.Errorf("%w: key %q is not a file of chain %d", ErrInvalidBatch, file.Key, b.Chain)
		case file.Key == files.CursorKey(b.Chain) || strings.HasPrefix(file.Key, reserved):
			return fmt.Errorf("%w: key %s belongs to the journal", ErrInvalidBatch, file.Key)
		case file.Remove && (len(file.Body) != 0 || file.Sealed):
			return fmt.Errorf("%w: %s is removed and written", ErrInvalidBatch, file.Key)
		case !file.Remove && len(file.Body) == 0:
			return fmt.Errorf("%w: %s has no content", ErrInvalidBatch, file.Key)
		}

		if _, dup := seen[file.Key]; dup {
			return fmt.Errorf("%w: key %s is written twice", ErrInvalidBatch, file.Key)
		}

		seen[file.Key] = struct{}{}
	}

	return nil
}

// Encode returns the journal of the batch: the file under files.JournalKey.
// Its entries are the files of the batch in their order, then the cursor.
func (b *Batch) Encode() ([]byte, error) {
	if err := b.validate(); err != nil {
		return nil, err
	}

	cursor, err := status.EncodeCursor(b.Cursor)
	if err != nil {
		return nil, err
	}

	stored := &splitspb.Journal{
		Chain: b.Chain, Batch: b.Number, FromBlock: b.FromBlock, ToBlock: b.ToBlock,
		BlockTime: b.BlockTime,
		Puts:      make([]*splitspb.Journal_Put, 0, len(b.Files)+1),
	}

	size := len(cursor)

	for i := range b.Files {
		file := &b.Files[i]
		size += len(file.Body)

		stored.Puts = append(stored.Puts, &splitspb.Journal_Put{
			Key: journalKey(file.Key), Body: file.Body, Sealed: file.Sealed,
			Private: files.IsPrivate(file.Key), Remove: file.Remove,
		})
	}

	if size > MaxBytes {
		return nil, fmt.Errorf("%w: the files of batch %d of chain %d weigh %d bytes, the limit is %d",
			ErrTooLarge, b.Number, b.Chain, size, MaxBytes)
	}

	stored.Puts = append(stored.Puts, &splitspb.Journal_Put{
		Key: journalKey(files.CursorKey(b.Chain)), Body: cursor, Private: true,
	})

	return files.Encode(files.KindJournal, files.JournalKey(b.Chain, b.Number), stored)
}

// Decode reads a batch from its journal. The kind of a file is the one its
// header names; a file that is removed has none.
func Decode(journal []byte) (*Batch, error) {
	var stored splitspb.Journal
	if err := files.Decode(files.KindJournal, journal, &stored); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMalformed, err)
	}

	batch := &Batch{
		Chain: stored.GetChain(), Number: stored.GetBatch(),
		FromBlock: stored.GetFromBlock(), ToBlock: stored.GetToBlock(),
		BlockTime: stored.GetBlockTime(),
	}

	puts := stored.GetPuts()
	if len(puts) == 0 || storeKey(puts[len(puts)-1].GetKey()) != files.CursorKey(batch.Chain) {
		return nil, fmt.Errorf("%w: the last entry is not the cursor", ErrMalformed)
	}

	cursor, err := status.DecodeCursor(puts[len(puts)-1].GetBody())
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMalformed, err)
	}

	batch.Cursor = cursor
	batch.Files = make([]ledger.Output, 0, len(puts)-1)

	for _, put := range puts[:len(puts)-1] {
		file := ledger.Output{
			Key: storeKey(put.GetKey()), Body: put.GetBody(), Sealed: put.GetSealed(),
			Remove: put.GetRemove(),
		}

		if !file.Remove {
			if file.Kind, err = files.KindOf(file.Body); err != nil {
				return nil, fmt.Errorf("%w: %s: %w", ErrMalformed, file.Key, err)
			}
		}

		batch.Files = append(batch.Files, file)
	}

	if err := batch.validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMalformed, err)
	}

	return batch, nil
}
