package inspect

import (
	"context"
	"encoding/hex"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/feed"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/store"
)

// FeedEntryView is one entry of an activity feed in the form inspect prints.
type FeedEntryView struct {
	Contract    string `json:"contract"`
	AccountType string `json:"accountType"`
	EventID     string `json:"eventId"`
	Timestamp   uint64 `json:"timestamp"`
	LogIndex    uint64 `json:"logIndex"`
}

// FeedView is the activity feed of a chain: its newest entries, newest
// first.
type FeedView struct {
	Key          string          `json:"key"`
	Entries      uint64          `json:"entries"`
	SealedChunks uint32          `json:"sealedChunks"`
	Newest       []FeedEntryView `json:"newest"`
}

// Feed reads the newest entries of a chain's activity feed.
func Feed(ctx context.Context, st store.Store, info chain.Info, limit int) (*FeedView, error) {
	head, err := feed.Load(ctx, st, info.ID)
	if err != nil {
		return nil, err
	}

	entries, err := feed.Latest(ctx, st, info.ID, limit)
	if err != nil {
		return nil, err
	}

	view := &FeedView{
		Key: spx.FeedKey(info.ID), Entries: head.Len(), SealedChunks: head.Chunks(),
		Newest: make([]FeedEntryView, 0, len(entries)),
	}

	for _, entry := range entries {
		view.Newest = append(view.Newest, FeedEntryView{
			Contract:    "0x" + hex.EncodeToString(entry.GetContract()),
			AccountType: entry.GetAccountType().SubgraphName(),
			EventID:     feed.EventID(entry),
			Timestamp:   entry.GetTimestamp(),
			LogIndex:    entry.GetLogIndex(),
		})
	}

	return view, nil
}
