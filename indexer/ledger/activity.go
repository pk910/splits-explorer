package ledger

import (
	"context"
	"fmt"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// activity is the log of the address. The head holds the newest lines; the
// older ones are in e/ files, of which the last is open until it is full.
//
// Lines are moved from the head to the open chunk one at a time, and the
// rules look at each line as it is appended. The files that result
// therefore depend on the events alone and not on how they were grouped
// into writes.
type activity struct {
	next   uint64
	chunks uint32
	// lines of the head, the oldest first; bytes is their encoded size.
	lines []*splitspb.Line
	bytes int

	// open is the last e/ file once it was needed; closed are chunks that
	// filled up since the account was loaded.
	open   *chunk
	closed []*chunk
	// index is the ei file once it was needed.
	index      *splitspb.ActivityIndex
	indexDirty bool

	details []pendingDetail
}

type chunk struct {
	n     uint32
	lines []*splitspb.Line
	bytes int
	dirty bool
}

type pendingDetail struct {
	line   *splitspb.Line
	detail *splitspb.Detail
}

// tokenFieldSize is the encoded size of a token position inside an amount.
// Positions differ from file to file, so sizes are measured without them.
func tokenFieldSize(position uint32) int {
	if position == 0 {
		return 0
	}

	return 1 + protowire.SizeVarint(uint64(position))
}

// detailAtField is the number of the field of a line that says where in a
// detail pack its detail is.
const detailAtField = 21

// detailFlagSize is the encoded size of the field of a line that says its
// detail is a file of its own.
const detailFlagSize = 2

// lineSize is the encoded size of a line without its token positions. A
// detail counts the same wherever it is stored: where it ends up is known
// only when the files are written, after the line was given its place.
func lineSize(line *splitspb.Line) int {
	size := proto.Size(line)

	if at := line.GetDetailAt(); at != nil {
		size += detailFlagSize - protowire.SizeTag(detailAtField) - protowire.SizeBytes(proto.Size(at))
	}

	for _, amount := range line.GetAmounts() {
		size -= tokenFieldSize(amount.GetToken())
	}

	return size
}

// HasDetail reports whether a line has a detail, wherever it is stored.
func HasDetail(line *splitspb.Line) bool {
	return line.GetDetail() || line.GetDetailAt() != nil
}

// NextSeq returns the number the next event of the address gets.
func (a *Account) NextSeq() uint64 { return a.activity.next }

// Append adds an event to the log of the address and returns its number.
// detail is what a click on the line reveals, or nil; its token fields, like
// the line's, hold positions of the account's table.
func (a *Account) Append(ctx context.Context, line *splitspb.Line, detail *splitspb.Detail) (uint64, error) {
	line.Seq = a.activity.next
	line.Detail = detail != nil
	a.activity.next++

	if detail != nil {
		a.activity.details = append(a.activity.details, pendingDetail{line: line, detail: detail})
	}

	a.activity.lines = append(a.activity.lines, line)
	a.activity.bytes += lineSize(line)
	a.dirty = true

	if len(a.activity.lines) <= HeadLinesMax && a.activity.bytes <= HeadLinesBytes {
		return line.GetSeq(), nil
	}

	for len(a.activity.lines) > HeadLinesKept {
		if err := a.moveOldest(ctx); err != nil {
			return 0, err
		}
	}

	return line.GetSeq(), nil
}

// loadOpenChunk reads the last e/ file and the index.
func (a *Account) loadOpenChunk(ctx context.Context) error {
	if a.activity.open != nil || a.activity.chunks == 0 {
		return nil
	}

	n := a.activity.chunks - 1

	var stored splitspb.ActivityChunk
	if _, err := a.read(ctx, files.KindActivityChunk, files.ActivityChunkKey(a.chain, a.address, n), &stored); err != nil {
		return err
	}

	var failure error

	visit := translating(a.table.adopt(stored.GetTokens()), &failure)
	open := &chunk{n: n, lines: reversed(stored.GetLines())}

	for _, line := range open.lines {
		lineRefs(line, visit)
		open.bytes += lineSize(line)
	}

	if failure != nil {
		return failure
	}

	a.activity.open = open

	return nil
}

func (a *Account) loadIndex(ctx context.Context) error {
	if a.activity.index != nil {
		return nil
	}

	a.activity.index = &splitspb.ActivityIndex{}

	if a.activity.chunks == 0 {
		return nil
	}

	if _, err := a.read(ctx, files.KindActivityIndex, files.ActivityIndexKey(a.chain, a.address), a.activity.index); err != nil {
		return err
	}

	if len(a.activity.index.GetChunks()) != int(a.activity.chunks) {
		return fmt.Errorf("%w: the activity index of %x lists %d chunks, the head %d",
			ErrCorrupt, a.address, len(a.activity.index.GetChunks()), a.activity.chunks)
	}

	return nil
}

// moveOldest moves the oldest line of the head into the open chunk, starting
// a new chunk if the open one is full.
func (a *Account) moveOldest(ctx context.Context) error {
	if err := a.loadOpenChunk(ctx); err != nil {
		return err
	}

	line := a.activity.lines[0]
	size := lineSize(line)
	open := a.activity.open

	if open == nil || len(open.lines) >= ChunkLines || open.bytes+size > ChunkBytes {
		if err := a.loadIndex(ctx); err != nil {
			return err
		}

		if open != nil {
			a.activity.closed = append(a.activity.closed, open)
		}

		open = &chunk{n: a.activity.chunks}
		a.activity.open = open
		a.activity.chunks++
		a.activity.index.Chunks = append(a.activity.index.Chunks, &splitspb.ActivityIndex_Entry{
			FirstSeq: line.GetSeq(), FirstTimestamp: line.GetTimestamp(),
		})
		a.activity.indexDirty = true
	}

	open.lines = append(open.lines, line)
	open.bytes += size
	open.dirty = true

	a.activity.lines = a.activity.lines[1:]
	a.activity.bytes -= size

	return nil
}

func (a *Account) chunkFile(ctx context.Context, source TokenSource, part *chunk, sealed bool) (Output, error) {
	table := newFileTable(&a.table)
	stored := &splitspb.ActivityChunk{Lines: make([]*splitspb.Line, 0, len(part.lines))}

	for i := len(part.lines) - 1; i >= 0; i-- {
		copied := clone(part.lines[i])
		lineRefs(copied, table.ref)
		stored.Lines = append(stored.Lines, copied)
	}

	tokens, err := table.tokens(ctx, source)
	if err != nil {
		return Output{}, err
	}

	stored.Tokens = tokens
	key := files.ActivityChunkKey(a.chain, a.address, part.n)

	body, err := files.Encode(files.KindActivityChunk, key, stored)
	if err != nil {
		return Output{}, err
	}

	return Output{Key: key, Kind: files.KindActivityChunk, Body: body, Sealed: sealed}, nil
}

// detailFiles stores the details of the events appended since the account
// was loaded and notes on each line where its detail is: in packs, or, if
// packs is nil, in a file of its own, which is returned.
func (a *Account) detailFiles(ctx context.Context, source TokenSource, packs *DetailPacks) ([]Output, error) {
	out := make([]Output, 0, len(a.activity.details))

	for _, pending := range a.activity.details {
		table := newFileTable(&a.table)
		copied := clone(pending.detail)
		detailRefs(copied, table.ref)

		tokens, err := table.tokens(ctx, source)
		if err != nil {
			return nil, err
		}

		copied.Tokens = tokens
		key := files.DetailKey(a.chain, a.address, pending.line.GetSeq())

		body, err := files.Encode(files.KindDetail, key, copied)
		if err != nil {
			return nil, err
		}

		if packs == nil {
			out = append(out, Output{Key: key, Kind: files.KindDetail, Body: body, Sealed: true})

			continue
		}

		pending.line.Detail = false
		pending.line.DetailAt = packs.Add(body)
	}

	a.activity.details = nil

	return out, nil
}

// activityFiles returns the e/ files and the index that have to be
// written. A chunk that filled up is written one last time, sealed.
func (a *Account) activityFiles(ctx context.Context, source TokenSource) ([]Output, error) {
	out := make([]Output, 0, len(a.activity.closed)+2)

	for _, part := range a.activity.closed {
		file, err := a.chunkFile(ctx, source, part, true)
		if err != nil {
			return nil, err
		}

		out = append(out, file)
	}

	a.activity.closed = nil

	if open := a.activity.open; open != nil && open.dirty {
		file, err := a.chunkFile(ctx, source, open, false)
		if err != nil {
			return nil, err
		}

		out = append(out, file)
		open.dirty = false
	}

	if a.activity.indexDirty {
		key := files.ActivityIndexKey(a.chain, a.address)

		body, err := files.Encode(files.KindActivityIndex, key, a.activity.index)
		if err != nil {
			return nil, err
		}

		out = append(out, Output{Key: key, Kind: files.KindActivityIndex, Body: body})
		a.activity.indexDirty = false
	}

	return out, nil
}

// HeadLines returns the lines of the head, the oldest first. The messages
// must not be changed.
func (a *Account) HeadLines() []*splitspb.Line { return a.activity.lines }

// Lines returns every line of the address, the oldest first, reading all
// e/ files. Token fields hold positions of the account's table.
func (a *Account) Lines(ctx context.Context) ([]*splitspb.Line, error) {
	all := make([]*splitspb.Line, 0, a.activity.next)

	parts := make(map[uint32]*chunk, len(a.activity.closed)+1)
	for _, part := range a.activity.closed {
		parts[part.n] = part
	}

	if a.activity.open != nil {
		parts[a.activity.open.n] = a.activity.open
	}

	for n := uint32(0); n < a.activity.chunks; n++ {
		if part, ok := parts[n]; ok {
			all = append(all, part.lines...)

			continue
		}

		var stored splitspb.ActivityChunk
		if _, err := a.read(ctx, files.KindActivityChunk, files.ActivityChunkKey(a.chain, a.address, n), &stored); err != nil {
			return nil, err
		}

		var failure error

		visit := translating(a.table.adopt(stored.GetTokens()), &failure)
		lines := reversed(stored.GetLines())

		for _, line := range lines {
			lineRefs(line, visit)
		}

		if failure != nil {
			return nil, failure
		}

		all = append(all, lines...)
	}

	return append(all, a.activity.lines...), nil
}

// Detail returns the detail of a line of the address, with token fields
// holding positions of the account's table. The line must have one.
func (a *Account) Detail(ctx context.Context, line *splitspb.Line) (*splitspb.Detail, error) {
	for _, pending := range a.activity.details {
		if pending.line.GetSeq() == line.GetSeq() {
			return pending.detail, nil
		}
	}

	var detail splitspb.Detail

	if at := line.GetDetailAt(); at != nil {
		key := files.DetailPackKey(a.chain, at.GetBatch(), at.GetPack())

		pack, found, err := a.reader.Read(ctx, key)
		if err != nil {
			return nil, fmt.Errorf("ledger: read %s: %w", key, err)
		}

		if !found {
			return nil, fmt.Errorf("%w: %s is missing", ErrCorrupt, key)
		}

		file, err := files.PackSlice(pack, at.GetOffset(), at.GetLength())
		if err == nil {
			err = files.Decode(files.KindDetail, file, &detail)
		}

		if err != nil {
			return nil, fmt.Errorf("ledger: %s: %w", key, err)
		}
	} else if _, err := a.read(ctx, files.KindDetail, files.DetailKey(a.chain, a.address, line.GetSeq()), &detail); err != nil {
		return nil, err
	}

	var failure error

	detailRefs(&detail, translating(a.table.adopt(detail.GetTokens()), &failure))
	detail.Tokens = nil

	return &detail, failure
}
