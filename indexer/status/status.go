// Package status holds the two JSON objects that say how far the store is:
// the status of all chains, which browsers read, and the cursor of one
// chain, which is the indexer's own.
package status

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/pk910/splits-explorer/indexer/catalog"
)

// Version is the version of the status object.
const Version = 1

// Chain is how far one chain is indexed.
type Chain struct {
	ID   uint64 `json:"id"`
	Name string `json:"name"`
	// Block is the last block the store reflects, BlockTime its time.
	Block     uint64 `json:"block"`
	BlockTime uint64 `json:"blockTime"`
	// CommitTime is when the store last took in a batch of the chain.
	CommitTime uint64 `json:"commitTime"`
	// Frozen chains are in the store but no longer followed.
	Frozen bool `json:"frozen"`
}

// Status is the object under files.StatusKey. Times are Unix seconds.
type Status struct {
	Version int     `json:"version"`
	Chains  []Chain `json:"chains"`
}

// Encode returns the object with its chains ordered by id.
func Encode(chains []Chain) ([]byte, error) {
	sorted := append([]Chain(nil), chains...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })

	out, err := json.Marshal(Status{Version: Version, Chains: sorted})
	if err != nil {
		return nil, fmt.Errorf("status: encode: %w", err)
	}

	return out, nil
}

// Decode reads the object.
func Decode(data []byte) (*Status, error) {
	var status Status
	if err := json.Unmarshal(data, &status); err != nil {
		return nil, fmt.Errorf("status: decode: %w", err)
	}

	if status.Version != Version {
		return nil, fmt.Errorf("status: version %d", status.Version)
	}

	return &status, nil
}

// Cursor is the object under files.CursorKey of a chain: which batch the
// files of the chain reflect. It is written after the files of a batch.
type Cursor struct {
	// Block is the last block of the last batch, BlockTime its time.
	Block     uint64 `json:"block"`
	BlockTime uint64 `json:"blockTime"`
	// Batch is the number of the last batch; batches count from 1.
	Batch uint64 `json:"batch"`
	// Time is when the batch was committed.
	Time   uint64 `json:"time"`
	Frozen bool   `json:"frozen"`
	// Catalog says how many chunks the chain's catalog has.
	Catalog catalog.Size `json:"catalog"`
}

// EncodeCursor returns the cursor object.
func EncodeCursor(cursor *Cursor) ([]byte, error) {
	out, err := json.Marshal(cursor)
	if err != nil {
		return nil, fmt.Errorf("status: encode cursor: %w", err)
	}

	return out, nil
}

// DecodeCursor reads a cursor object.
func DecodeCursor(data []byte) (*Cursor, error) {
	var cursor Cursor
	if err := json.Unmarshal(data, &cursor); err != nil {
		return nil, fmt.Errorf("status: decode cursor: %w", err)
	}

	return &cursor, nil
}
