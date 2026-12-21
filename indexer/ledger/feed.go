package ledger

import (
	"bytes"
	"context"
	"fmt"
	"sort"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// The feed of a chain holds the newest lines of its contracts. When it
// holds more than FeedLinesMax, the oldest are moved to the open chunk so
// that FeedLinesKept remain; a chunk is full at ChunkLines lines or
// ChunkBytes. The feed over all chains holds the newest GlobalFeedLines.
const (
	FeedLinesMax    = 100
	FeedLinesKept   = 50
	GlobalFeedLines = 50
)

// Feed is the feed of one chain while it is worked on.
type Feed struct {
	chain  uint64
	reader Reader
	table  tokenTable

	chunks uint32
	// lines of the feed file, the oldest first.
	lines []*splitspb.FeedLine

	open   *feedChunk
	closed []*feedChunk
	dirty  bool
}

type feedChunk struct {
	n     uint32
	lines []*splitspb.FeedLine
	bytes int
	dirty bool
}

// LoadFeed reads the feed of a chain; a chain without one gives an empty
// feed.
func LoadFeed(ctx context.Context, reader Reader, chain uint64) (*Feed, error) {
	feed := &Feed{chain: chain, reader: reader}

	file, found, err := reader.Read(ctx, files.FeedKey(chain))
	if err != nil {
		return nil, fmt.Errorf("ledger: read feed of chain %d: %w", chain, err)
	}

	if !found {
		return feed, nil
	}

	var stored splitspb.Feed
	if err := files.Decode(files.KindFeed, file, &stored); err != nil {
		return nil, fmt.Errorf("ledger: feed of chain %d: %w", chain, err)
	}

	var failure error

	visit := translating(feed.table.adopt(stored.GetTokens()), &failure)
	feed.chunks = stored.GetChunks()
	feed.lines = reversed(stored.GetLines())

	for _, line := range feed.lines {
		lineRefs(line.GetLine(), visit)
	}

	return feed, failure
}

// FeedLess is the order of the lines of a chain's feed: by block, by log,
// by contract and by the number of the line in the contract's log. Lines
// are appended in this order.
func FeedLess(a, b *splitspb.FeedLine) bool {
	x, y := a.GetLine(), b.GetLine()

	switch {
	case x.GetBlock() != y.GetBlock():
		return x.GetBlock() < y.GetBlock()
	case x.GetLogIndex() != y.GetLogIndex():
		return x.GetLogIndex() < y.GetLogIndex()
	}

	if c := bytes.Compare(a.GetContract(), b.GetContract()); c != 0 {
		return c < 0
	}

	return x.GetSeq() < y.GetSeq()
}

// Append adds a line of a contract's log to the feed. The line is the one
// the account holds; the feed keeps a copy with the tokens of its own
// table. Lines must be appended in the order of FeedLess.
func (f *Feed) Append(ctx context.Context, account *Account, line *splitspb.Line) error {
	copied := clone(line)
	lineRefs(copied, func(position *uint32) {
		*position = f.table.position(account.TokenAddress(*position))
	})

	f.lines = append(f.lines, &splitspb.FeedLine{
		Contract: account.Address(), ContractType: account.Type(), Line: copied,
	})
	f.dirty = true

	if len(f.lines) <= FeedLinesMax {
		return nil
	}

	for len(f.lines) > FeedLinesKept {
		if err := f.moveOldest(ctx); err != nil {
			return err
		}
	}

	return nil
}

func feedLineSize(line *splitspb.FeedLine) int {
	return lineSize(line.GetLine()) + len(line.GetContract()) + 4
}

func (f *Feed) moveOldest(ctx context.Context) error {
	if f.open == nil && f.chunks > 0 {
		n := f.chunks - 1
		key := files.FeedChunkKey(f.chain, n)

		file, found, err := f.reader.Read(ctx, key)
		if err != nil {
			return fmt.Errorf("ledger: read %s: %w", key, err)
		}

		if !found {
			return fmt.Errorf("%w: %s is missing", ErrCorrupt, key)
		}

		var stored splitspb.FeedChunk
		if err := files.Decode(files.KindFeedChunk, file, &stored); err != nil {
			return fmt.Errorf("ledger: %s: %w", key, err)
		}

		var failure error

		visit := translating(f.table.adopt(stored.GetTokens()), &failure)
		open := &feedChunk{n: n, lines: reversed(stored.GetLines())}

		for _, line := range open.lines {
			lineRefs(line.GetLine(), visit)
			open.bytes += feedLineSize(line)
		}

		if failure != nil {
			return failure
		}

		f.open = open
	}

	line := f.lines[0]
	size := feedLineSize(line)

	if f.open == nil || len(f.open.lines) >= ChunkLines || f.open.bytes+size > ChunkBytes {
		if f.open != nil {
			f.closed = append(f.closed, f.open)
		}

		f.open = &feedChunk{n: f.chunks}
		f.chunks++
	}

	f.open.lines = append(f.open.lines, line)
	f.open.bytes += size
	f.open.dirty = true
	f.lines = f.lines[1:]

	return nil
}

// feedLines returns copies of lines, the newest first, with their tokens in
// the given table.
func (f *Feed) feedLines(lines []*splitspb.FeedLine, table *fileTable) []*splitspb.FeedLine {
	out := make([]*splitspb.FeedLine, 0, len(lines))

	for i := len(lines) - 1; i >= 0; i-- {
		copied := clone(lines[i])
		lineRefs(copied.GetLine(), table.ref)
		out = append(out, copied)
	}

	return out
}

func (f *Feed) chunkFile(ctx context.Context, source TokenSource, part *feedChunk, sealed bool) (Output, error) {
	table := newFileTable(&f.table)
	stored := &splitspb.FeedChunk{Lines: f.feedLines(part.lines, table)}

	tokens, err := table.tokens(ctx, source)
	if err != nil {
		return Output{}, err
	}

	stored.Tokens = tokens
	key := files.FeedChunkKey(f.chain, part.n)

	body, err := files.Encode(files.KindFeedChunk, key, stored)
	if err != nil {
		return Output{}, err
	}

	return Output{Key: key, Kind: files.KindFeedChunk, Body: body, Sealed: sealed}, nil
}

// Files returns the files of the feed that have to be written; nothing if
// no line was appended.
func (f *Feed) Files(ctx context.Context, source TokenSource) ([]Output, error) {
	if !f.dirty {
		return nil, nil
	}

	out := make([]Output, 0, len(f.closed)+2)

	for _, part := range f.closed {
		file, err := f.chunkFile(ctx, source, part, true)
		if err != nil {
			return nil, err
		}

		out = append(out, file)
	}

	f.closed = nil

	if f.open != nil && f.open.dirty {
		file, err := f.chunkFile(ctx, source, f.open, false)
		if err != nil {
			return nil, err
		}

		out = append(out, file)
		f.open.dirty = false
	}

	table := newFileTable(&f.table)
	stored := &splitspb.Feed{Chunks: f.chunks, Lines: f.feedLines(f.lines, table)}

	tokens, err := table.tokens(ctx, source)
	if err != nil {
		return nil, err
	}

	stored.Tokens = tokens
	key := files.FeedKey(f.chain)

	body, err := files.Encode(files.KindFeed, key, stored)
	if err != nil {
		return nil, err
	}

	f.dirty = false

	return append(out, Output{Key: key, Kind: files.KindFeed, Body: body}), nil
}

// ChainTokens gives the token sources of the chains of a feed over all
// chains.
type ChainTokens func(chain uint64) TokenSource

// GlobalFeed returns the feed over all chains: the newest GlobalFeedLines
// lines of the given feeds, the newest first by time; lines of the same
// second are ordered by chain and then as in their chain's feed.
func GlobalFeed(ctx context.Context, feeds []*Feed, sources ChainTokens) (Output, error) {
	type entry struct {
		feed *Feed
		line *splitspb.FeedLine
		// order is the position in the chain's feed, the newest first.
		order int
	}

	var entries []entry

	for _, feed := range feeds {
		for i := len(feed.lines) - 1; i >= 0; i-- {
			entries = append(entries, entry{feed: feed, line: feed.lines[i], order: len(feed.lines) - 1 - i})
		}
	}

	sort.SliceStable(entries, func(i, j int) bool {
		x, y := entries[i], entries[j]

		switch {
		case x.line.GetLine().GetTimestamp() != y.line.GetLine().GetTimestamp():
			return x.line.GetLine().GetTimestamp() > y.line.GetLine().GetTimestamp()
		case x.feed.chain != y.feed.chain:
			return x.feed.chain < y.feed.chain
		default:
			return x.order < y.order
		}
	})

	if len(entries) > GlobalFeedLines {
		entries = entries[:GlobalFeedLines]
	}

	// The table of this file holds tokens of several chains: a token is
	// the same entry only for lines of the same chain.
	type tokenKey struct {
		chain   uint64
		address string
	}

	positions := make(map[tokenKey]uint32, 16)
	stored := &splitspb.Feed{}

	for _, item := range entries {
		copied := clone(item.line)
		copied.Chain = item.feed.chain

		var failure error

		lineRefs(copied.GetLine(), func(position *uint32) {
			address := item.feed.table.address(*position)
			key := tokenKey{chain: item.feed.chain, address: string(address)}

			mapped, ok := positions[key]
			if !ok {
				token, err := sources(item.feed.chain).Token(ctx, address)
				if err != nil {
					failure = fmt.Errorf("ledger: token %x: %w", address, err)

					return
				}

				named := &splitspb.Token{Address: address}
				if token != nil {
					named.Symbol, named.Decimals = token.Symbol, token.Decimals
				}

				mapped = uint32(len(stored.Tokens))
				stored.Tokens = append(stored.Tokens, named)
				positions[key] = mapped
			}

			*position = mapped
		})

		if failure != nil {
			return Output{}, failure
		}

		stored.Lines = append(stored.Lines, copied)
	}

	body, err := files.Encode(files.KindFeed, files.GlobalFeedKey, stored)
	if err != nil {
		return Output{}, err
	}

	return Output{Key: files.GlobalFeedKey, Kind: files.KindFeed, Body: body}, nil
}
