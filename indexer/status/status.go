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

// Indexer is the process that writes the status.
type Indexer struct {
	// Version names the build.
	Version string `json:"version"`
	// Started is when the process started: one that keeps restarting shows
	// by a start that is always recent.
	Started uint64 `json:"started"`
	// Time is when this status was written. A running indexer writes the
	// status at least once a minute, so an old time says it does not run
	// or cannot write.
	Time uint64 `json:"time"`
}

// Prices says how fresh the prices of tokens are. It is absent while the
// indexer keeps no prices.
type Prices struct {
	// Time is when the files of prices were last written after a round.
	Time uint64 `json:"time"`
	// DefiLlama, DexScreener and CoinGecko are when each service last
	// answered a request; absent for a service that is switched off or has
	// not answered since the start.
	DefiLlama   uint64 `json:"defiLlama,omitempty"`
	DexScreener uint64 `json:"dexScreener,omitempty"`
	CoinGecko   uint64 `json:"coinGecko,omitempty"`
}

// Hints says how the reports of held tokens are getting on. It is absent
// while the indexer takes none.
type Hints struct {
	// Pulled is when the receiver was last asked for reports and
	// answered, Checked when a report was last checked on chain; zero if
	// not since the start.
	Pulled  uint64 `json:"pulled"`
	Checked uint64 `json:"checked"`
	// Pending is the number of reports waiting to be checked, Waiting the
	// number checked and waiting for their chain's next batch.
	Pending int `json:"pending"`
	Waiting int `json:"waiting"`
}

// Cache is the indexer's local cache of files. It is absent without one.
type Cache struct {
	// WriteFailures counts the files that could not be written to the
	// cache since the start: a number that grows says its disk is full.
	WriteFailures uint64 `json:"writeFailures"`
}

// Parts are the parts of the status that are not about a chain. A reader
// must expect any of them to be absent: a status written by an import, or
// by an indexer that does not have the part.
type Parts struct {
	Indexer *Indexer `json:"indexer,omitempty"`
	Prices  *Prices  `json:"prices,omitempty"`
	Hints   *Hints   `json:"hints,omitempty"`
	Cache   *Cache   `json:"cache,omitempty"`
	// Oversized counts the files written since the start although they
	// were above the size no file of their kind should have.
	Oversized uint64 `json:"oversized,omitempty"`
}

// Status is the object under files.StatusKey. Times are Unix seconds.
type Status struct {
	Version int     `json:"version"`
	Chains  []Chain `json:"chains"`
	Parts
}

// Encode returns the object with its chains ordered by id and no other
// part.
func Encode(chains []Chain) ([]byte, error) {
	return EncodeWith(chains, Parts{})
}

// EncodeWith returns the object with its chains ordered by id and the
// given parts.
func EncodeWith(chains []Chain, parts Parts) ([]byte, error) {
	sorted := append([]Chain(nil), chains...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })

	out, err := json.Marshal(Status{Version: Version, Chains: sorted, Parts: parts})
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
