package engine

import (
	"context"
	"errors"
	"strings"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/store"
)

// storeReader reads files of a store for the packages that work on them.
type storeReader struct {
	store store.Store
}

var _ ledger.Reader = storeReader{}

// NewReader returns a reader of the files of a store. A key without an
// object is a file that does not exist, not an error.
func NewReader(st store.Store) ledger.Reader {
	return storeReader{store: st}
}

func (r storeReader) Read(ctx context.Context, key string) ([]byte, bool, error) {
	file, _, err := r.store.Get(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return nil, false, nil
	}

	if err != nil {
		return nil, false, err
	}

	return file, true, nil
}

// fileReader is a reader that holds one file.
type fileReader struct {
	key  string
	file []byte
}

func (r fileReader) Read(_ context.Context, key string) ([]byte, bool, error) {
	if key != r.key || r.file == nil {
		return nil, false, nil
	}

	return r.file, true, nil
}

// Cacheable is the filter of the local cache the indexer keeps in front of
// its store (store.NewCached): it accepts what a batch reads again after it
// was written. Those are the files of a chain and its cursor, without what
// is written once and not read by the indexer (the details of events, in
// packs or in files of their own, and the journals) and without what is
// written outside a batch and read once at a start (the state of the
// prices and of the reports of held tokens, the prices, the token list and the
// lists of contracts). What spans chains (the status, the feed over all
// chains) is derived anew for every write.
func Cacheable(key string) bool {
	rest, ok := strings.CutPrefix(key, files.Prefix)
	if !ok {
		return false
	}

	// Keys without a chain are the status and the feed over all chains.
	_, rest, ok = strings.Cut(rest, "/")
	if !ok {
		return false
	}

	switch {
	case strings.HasPrefix(rest, "x/j/"), strings.HasPrefix(rest, "p/"), strings.Contains(rest, "/d/"):
		return false
	case rest == "x/hints", rest == "x/prices", rest == "prices", strings.HasPrefix(rest, "prices/"),
		rest == "tokens", strings.HasPrefix(rest, "tokens/"), rest == "x/lists", strings.HasPrefix(rest, "c/"):
		// Written outside a batch, so no journal brings a cached copy up
		// to date after a write that the process did not survive.
		return false
	default:
		return true
	}
}

// reconciler is implemented by a store that keeps local copies of what it
// holds (store.Cached).
type reconciler interface {
	Reconcile(ctx context.Context, key, prefix string) error
}

// reconcile makes a caching store give up what it holds of a chain if the
// chain's files were written by something else since.
func reconcile(ctx context.Context, st store.Store, chain uint64) error {
	cache, ok := st.(reconciler)
	if !ok {
		return nil
	}

	cursor := files.CursorKey(chain)

	return cache.Reconcile(ctx, cursor, strings.TrimSuffix(cursor, "x/cursor"))
}
