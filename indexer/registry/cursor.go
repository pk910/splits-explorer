package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/store"
)

// Cursor is the indexing position of one chain. It is stored as a small JSON
// object because it doubles as the public status of the chain: a browser or
// an operator can read it without a decoder.
type Cursor struct {
	// Block is the last block whose logs are in the store.
	Block uint64 `json:"block"`
	// BlockTime is the Unix time, in seconds, of the block the cursor stands
	// at: the age of the data. After the dump import it is the time of the
	// chain's latest activity in the dump.
	BlockTime uint64 `json:"blockTime"`
	// Batch is the number of the last committed batch; 0 right after the
	// dump import.
	Batch uint64 `json:"batch"`
	// Time is when the cursor was last written (the last commit).
	Time time.Time `json:"time"`
	// Frozen chains are not indexed any further.
	Frozen bool `json:"frozen"`
}

// ReadCursor returns a chain's cursor, or store.ErrNotFound.
func ReadCursor(ctx context.Context, st store.Store, chainID uint64) (*Cursor, error) {
	data, _, err := st.Get(ctx, spx.CursorKey(chainID))
	if err != nil {
		return nil, err
	}

	cursor := &Cursor{}
	if err := json.Unmarshal(data, cursor); err != nil {
		return nil, fmt.Errorf("registry: cursor of chain %d: %w", chainID, err)
	}

	return cursor, nil
}

// WriteCursor stores a chain's cursor.
func WriteCursor(ctx context.Context, st store.Store, chainID uint64, cursor *Cursor) error {
	data, err := json.Marshal(cursor)
	if err != nil {
		return fmt.Errorf("registry: encode cursor: %w", err)
	}

	_, err = st.Put(ctx, spx.CursorKey(chainID), data,
		store.PutOptions{CacheControl: store.CacheCursor, Public: true})
	if err != nil {
		return fmt.Errorf("registry: write cursor of chain %d: %w", chainID, err)
	}

	return nil
}

// ManifestChain is one chain of a store.
type ManifestChain struct {
	ID     uint64 `json:"id"`
	Name   string `json:"name"`
	Frozen bool   `json:"frozen"`
}

// Manifest lists what a store holds. Like the cursor it is JSON.
type Manifest struct {
	// FormatVersion is the SPX container version of the store's objects.
	FormatVersion int             `json:"formatVersion"`
	Chains        []ManifestChain `json:"chains"`
}

// ReadManifest returns the store's manifest, or an empty one if there is none.
func ReadManifest(ctx context.Context, st store.Store) (*Manifest, error) {
	data, _, err := st.Get(ctx, spx.ManifestKey)
	if errors.Is(err, store.ErrNotFound) {
		return &Manifest{FormatVersion: spx.FormatVersion}, nil
	}

	if err != nil {
		return nil, err
	}

	manifest := &Manifest{}
	if err := json.Unmarshal(data, manifest); err != nil {
		return nil, fmt.Errorf("registry: manifest: %w", err)
	}

	return manifest, nil
}

// SetChain adds a chain to the manifest or replaces its entry.
func (m *Manifest) SetChain(entry ManifestChain) {
	for i, existing := range m.Chains {
		if existing.ID == entry.ID {
			m.Chains[i] = entry

			return
		}
	}

	m.Chains = append(m.Chains, entry)
	sort.Slice(m.Chains, func(i, j int) bool { return m.Chains[i].ID < m.Chains[j].ID })
}

// WriteManifest stores the manifest.
func WriteManifest(ctx context.Context, st store.Store, manifest *Manifest) error {
	data, err := json.Marshal(manifest)
	if err != nil {
		return fmt.Errorf("registry: encode manifest: %w", err)
	}

	_, err = st.Put(ctx, spx.ManifestKey, data,
		store.PutOptions{CacheControl: store.CacheHead, Public: true})
	if err != nil {
		return fmt.Errorf("registry: write manifest: %w", err)
	}

	return nil
}
