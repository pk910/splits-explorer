// Package feed is the activity feed of a chain: the newest events of all
// contract accounts, as references (architecture.md 5.7). The Explore page
// reads it; the events themselves are in the account objects.
//
// A feed is a head object with the newest entries and sealed chunks of 1,000
// older ones, in the same container as account files. Entries are stored
// oldest first; a reader reads the head backwards and then the chunks from
// the highest number down.
package feed

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

const (
	// EntriesPerChunk is the number of entries in a sealed chunk.
	EntriesPerChunk = 1000
	// headKeep is the number of newest entries that stay in the head when
	// older ones are sealed, so that the head alone always shows something.
	headKeep = 100
	// maxHeadFrames is the number of frames above which the head is
	// rewritten as one frame.
	maxHeadFrames = 32
	// SeedEntries is the number of newest entries the dump import puts into
	// a feed.
	SeedEntries = 5000
)

var marshal = proto.MarshalOptions{Deterministic: true}

// Listed reports whether events filed under an account of this type appear
// in the feed: contract accounts do, users do not.
func Listed(accountType spxpb.AccountType) bool {
	switch accountType {
	case spxpb.AccountType_ACCOUNT_TYPE_SPLIT,
		spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
		spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1,
		spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2,
		spxpb.AccountType_ACCOUNT_TYPE_VESTING,
		spxpb.AccountType_ACCOUNT_TYPE_WATERFALL,
		spxpb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT,
		spxpb.AccountType_ACCOUNT_TYPE_SWAPPER,
		spxpb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET:
		return true
	default:
		return false
	}
}

// Excluded reports whether events of a type never appear in a feed, whatever
// the store's event policy says: the three types the old server left out of
// every feed.
func Excluded(eventType spxpb.AccountEventType) bool {
	switch eventType {
	case spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_TRANSFER,
		spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_RECEIVED_TRANSFER,
		spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_TOKEN_WITHDRAWAL:
		return true
	default:
		return false
	}
}

// EntryOf returns the feed entry of an event filed under a contract account,
// or nil if the event is not listed.
func EntryOf(contract []byte, accountType spxpb.AccountType, event *spxpb.Event) *spxpb.FeedEntry {
	if !Listed(accountType) || Excluded(event.GetType()) {
		return nil
	}

	entry := &spxpb.FeedEntry{
		Contract:    contract,
		AccountType: accountType,
		Timestamp:   event.GetTimestamp(),
		LogIndex:    event.GetLogIndex(),
	}

	// The id travels in the same form as in the event: in parts, or verbatim.
	// An event with a verbatim id can still carry a transaction hash (from
	// its transaction reference); that is not part of the id.
	if event.GetRawId() != "" {
		entry.RawId = event.GetRawId()
	} else {
		entry.TxHash = event.GetTxHash()
		entry.IdPrefix = event.GetIdPrefix()
		entry.IdSuffix = event.GetIdSuffix()
	}

	return entry
}

// EventID returns the id of the event an entry refers to.
func EventID(entry *spxpb.FeedEntry) string {
	if entry.GetRawId() != "" || (entry.GetIdPrefix() == "" && len(entry.GetTxHash()) == 0) {
		return entry.GetRawId()
	}

	return entry.GetIdPrefix() + "-0x" + hex.EncodeToString(entry.GetTxHash()) + "-" +
		strconv.FormatUint(entry.GetLogIndex(), 10) + entry.GetIdSuffix()
}

// Less is the order of a feed: by time, then log index, then event id, then
// contract.
func Less(a, b *spxpb.FeedEntry) bool {
	switch {
	case a.GetTimestamp() != b.GetTimestamp():
		return a.GetTimestamp() < b.GetTimestamp()
	case a.GetLogIndex() != b.GetLogIndex():
		return a.GetLogIndex() < b.GetLogIndex()
	}

	if x, y := EventID(a), EventID(b); x != y {
		return x < y
	}

	return bytes.Compare(a.GetContract(), b.GetContract()) < 0
}

// Sort puts entries into feed order.
func Sort(entries []*spxpb.FeedEntry) {
	sort.SliceStable(entries, func(i, j int) bool { return Less(entries[i], entries[j]) })
}

// Feed is the feed of one chain as its writer sees it: the head, and what is
// to be appended. Sealed chunks are never read for writing. A Feed is not
// safe for concurrent use.
type Feed struct {
	chainID uint64

	exists  bool
	frames  int
	chunks  uint32
	sealed  uint64
	head    [][]byte
	pending [][]byte
}

// New returns the feed of a chain that has none in the store.
func New(chainID uint64) *Feed {
	return &Feed{chainID: chainID}
}

func parseHead(chainID uint64, object []byte) (*Feed, error) {
	f := &Feed{chainID: chainID, exists: true}

	reader, err := spx.NewReader(object)
	if err != nil {
		return nil, err
	}

	for {
		frame, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return f, nil
		}

		if err != nil {
			return nil, err
		}

		f.frames++

		if frame.Stream != spx.StreamDir && frame.Stream != spx.StreamFeed {
			continue
		}

		records, err := frame.Records()
		if err != nil {
			return nil, err
		}

		if frame.Stream == spx.StreamFeed {
			f.head = append(f.head, records...)

			continue
		}

		for _, rec := range records {
			dir := &spxpb.Directory{}
			if err := proto.Unmarshal(rec, dir); err != nil {
				return nil, fmt.Errorf("dir record: %w", err)
			}

			for _, info := range dir.GetStreams() {
				if info.GetStream() == uint32(spx.StreamFeed) {
					f.chunks, f.sealed = info.GetSealedChunks(), info.GetSealedRecords()
				}
			}
		}
	}
}

// Load reads the head of a chain's feed. A missing head gives an empty feed.
func Load(ctx context.Context, st store.Store, chainID uint64) (*Feed, error) {
	key := spx.FeedKey(chainID)

	object, _, err := st.Get(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return New(chainID), nil
	}

	if err != nil {
		return nil, fmt.Errorf("feed: read %s: %w", key, err)
	}

	f, err := parseHead(chainID, object)
	if err != nil {
		return nil, fmt.Errorf("feed: %s: %w", key, err)
	}

	return f, nil
}

// Len returns the number of entries of the feed, sealed ones included.
func (f *Feed) Len() uint64 {
	return f.sealed + uint64(len(f.head)+len(f.pending))
}

// Chunks returns the number of sealed chunks.
func (f *Feed) Chunks() uint32 { return f.chunks }

// Append adds entries to the end of the feed. They must be in feed order and
// not older than what the feed holds; the writer appends batch after batch.
func (f *Feed) Append(entries ...*spxpb.FeedEntry) error {
	for _, entry := range entries {
		encoded, err := marshal.Marshal(entry)
		if err != nil {
			return fmt.Errorf("feed: encode entry: %w", err)
		}

		f.pending = append(f.pending, encoded)
	}

	return nil
}

// Commit returns the mutations that store what was appended: normally one
// append of a frame to the head; when the head has grown, sealed chunks of
// the oldest entries and a rewritten head. The Feed cannot be used
// afterwards.
func (f *Feed) Commit(batch uint64) ([]journal.Mutation, error) {
	if len(f.pending) == 0 {
		return nil, nil
	}

	key := spx.FeedKey(f.chainID)
	total := len(f.head) + len(f.pending)

	if f.exists && total < EntriesPerChunk+headKeep && f.frames < maxHeadFrames {
		frame, err := spx.EncodeFrame(nil, spx.StreamFeed, f.pending)
		if err != nil {
			return nil, err
		}

		return []journal.Mutation{{
			Op: journal.OpAppend, Key: key, Data: frame,
			CacheControl: store.CacheHead, Public: true,
		}}, nil
	}

	records := make([][]byte, 0, total)
	records = append(records, f.head...)
	records = append(records, f.pending...)

	mutations := make([]journal.Mutation, 0, total/EntriesPerChunk+1)

	for len(records) >= EntriesPerChunk+headKeep {
		writer := spx.NewWriter(spx.Header{Kind: spx.KindChunk, LastBatch: batch})
		if err := writer.AppendFrame(spx.StreamFeed, records[:EntriesPerChunk]); err != nil {
			return nil, err
		}

		mutations = append(mutations, journal.Mutation{
			Op: journal.OpReplace, Key: spx.FeedChunkKey(f.chainID, f.chunks),
			Data: writer.Bytes(), CacheControl: store.CacheImmutable, Public: true,
		})

		f.chunks++
		f.sealed += EntriesPerChunk
		records = records[EntriesPerChunk:]
	}

	writer := spx.NewWriter(spx.Header{Kind: spx.KindHead, LastBatch: batch})

	if f.chunks > 0 {
		dir, err := marshal.Marshal(&spxpb.Directory{Streams: []*spxpb.Directory_StreamInfo{{
			Stream: uint32(spx.StreamFeed), SealedChunks: f.chunks, SealedRecords: f.sealed,
		}}})
		if err != nil {
			return nil, fmt.Errorf("feed: encode directory: %w", err)
		}

		if err := writer.AppendFrame(spx.StreamDir, [][]byte{dir}); err != nil {
			return nil, err
		}
	}

	if err := writer.AppendFrame(spx.StreamFeed, records); err != nil {
		return nil, err
	}

	return append(mutations, journal.Mutation{
		Op: journal.OpReplace, Key: key, Data: writer.Bytes(),
		CacheControl: store.CacheHead, Public: true,
	}), nil
}

func decode(records [][]byte, out []*spxpb.FeedEntry, limit int) ([]*spxpb.FeedEntry, error) {
	for i := len(records) - 1; i >= 0 && len(out) < limit; i-- {
		entry := &spxpb.FeedEntry{}
		if err := proto.Unmarshal(records[i], entry); err != nil {
			return nil, fmt.Errorf("feed: entry: %w", err)
		}

		out = append(out, entry)
	}

	return out, nil
}

// Latest returns up to limit entries of a chain's feed, newest first: the
// head, then as many sealed chunks as needed, from the highest number down.
func Latest(ctx context.Context, st store.Store, chainID uint64, limit int) ([]*spxpb.FeedEntry, error) {
	f, err := Load(ctx, st, chainID)
	if err != nil {
		return nil, err
	}

	out, err := decode(f.head, make([]*spxpb.FeedEntry, 0, min(limit, 2048)), limit)
	if err != nil {
		return nil, err
	}

	for seq := int(f.chunks) - 1; seq >= 0 && len(out) < limit; seq-- {
		key := spx.FeedChunkKey(chainID, uint32(seq))

		object, _, err := st.Get(ctx, key)
		if err != nil {
			return nil, fmt.Errorf("feed: chunk %s: %w", key, err)
		}

		var records [][]byte

		_, err = spx.ForEachRecord(object,
			func(s spx.Stream) bool { return s == spx.StreamFeed },
			func(_ spx.Stream, rec []byte) error {
				records = append(records, rec)

				return nil
			})
		if err != nil {
			return nil, fmt.Errorf("feed: chunk %s: %w", key, err)
		}

		if out, err = decode(records, out, limit); err != nil {
			return nil, err
		}
	}

	return out, nil
}
