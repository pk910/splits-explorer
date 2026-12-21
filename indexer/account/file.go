package account

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/big"
	"slices"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// head is the decoded content of a head object.
type head struct {
	header spx.Header
	size   int
	frames int
	// stateBytes is the stored size of the state frames.
	stateBytes int
	dir        *spxpb.Directory
	state      []*spxpb.StateRecord
	rel        []*spxpb.Relation
	evt        [][]byte
	// other holds the raw frames of streams this version does not know, so a
	// rewrite carries them over instead of dropping them.
	other []byte
}

func parseHead(object []byte) (*head, error) {
	reader, err := spx.NewReader(object)
	if err != nil {
		return nil, err
	}

	out := &head{header: reader.Header, size: len(object), dir: &spxpb.Directory{}}

	for {
		frame, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}

		if err != nil {
			return nil, err
		}

		out.frames++

		if frame.Stream > spx.StreamEvt {
			out.other = append(out.other, frame.Raw()...)

			continue
		}

		records, err := frame.Records()
		if err != nil {
			return nil, fmt.Errorf("stream %s: %w", frame.Stream, err)
		}

		switch frame.Stream {
		case spx.StreamDir:
			for _, rec := range records {
				dir := &spxpb.Directory{}
				if err := proto.Unmarshal(rec, dir); err != nil {
					return nil, fmt.Errorf("dir record: %w", err)
				}

				out.dir = dir
			}
		case spx.StreamState:
			out.stateBytes += frame.StoredSize()

			decoded, err := decodeState(records)
			if err != nil {
				return nil, err
			}

			out.state = append(out.state, decoded...)
		case spx.StreamRel:
			for _, rec := range records {
				rel := &spxpb.Relation{}
				if err := proto.Unmarshal(rec, rel); err != nil {
					return nil, fmt.Errorf("rel record: %w", err)
				}

				out.rel = append(out.rel, rel)
			}
		case spx.StreamEvt:
			out.evt = append(out.evt, records...)
		}
	}
}

func decodeState(records [][]byte) ([]*spxpb.StateRecord, error) {
	out := make([]*spxpb.StateRecord, 0, len(records))

	for _, rec := range records {
		decoded := &spxpb.StateRecord{}
		if err := proto.Unmarshal(rec, decoded); err != nil {
			return nil, fmt.Errorf("state record: %w", err)
		}

		out = append(out, decoded)
	}

	return out, nil
}

// loadLargeState reads the large state object a directory points at, if any.
func loadLargeState(
	ctx context.Context,
	st store.Store,
	chainID uint64,
	address []byte,
	dir *spxpb.Directory,
) ([]*spxpb.StateRecord, error) {
	if dir.GetLargeState() == 0 {
		return nil, nil
	}

	key := spx.LargeStateKey(chainID, address, dir.GetLargeState()-1)

	object, _, err := st.Get(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("account: large state %s: %w", key, err)
	}

	var out []*spxpb.StateRecord

	_, err = spx.ForEachRecord(object,
		func(s spx.Stream) bool { return s == spx.StreamState },
		func(_ spx.Stream, rec []byte) error {
			decoded := &spxpb.StateRecord{}
			if err := proto.Unmarshal(rec, decoded); err != nil {
				return fmt.Errorf("state record: %w", err)
			}

			out = append(out, decoded)

			return nil
		})
	if err != nil {
		return nil, fmt.Errorf("account: large state %s: %w", key, err)
	}

	return out, nil
}

func streamInfo(dir *spxpb.Directory, stream spx.Stream) *spxpb.Directory_StreamInfo {
	for _, info := range dir.GetStreams() {
		if info.GetStream() == uint32(stream) {
			return info
		}
	}

	return &spxpb.Directory_StreamInfo{Stream: uint32(stream)}
}

func setStreamInfo(dir *spxpb.Directory, updated *spxpb.Directory_StreamInfo) {
	for i, info := range dir.GetStreams() {
		if info.GetStream() == updated.GetStream() {
			dir.Streams[i] = updated

			return
		}
	}

	dir.Streams = append(dir.Streams, updated)
}

// File is the view of one account that handlers and the importer work on.
// Reads see the folded state including the changes made through the file;
// nothing is written until the mutations returned by Commit are applied.
//
// A File is not safe for concurrent use.
type File struct {
	chainID uint64
	address []byte
	limits  Limits

	exists bool
	head   *head
	state  *State
	// base is the folded state as it was loaded: what the store holds
	// while the batch is being built.
	base *State
	// st is where sealed relation chunks are read from; nil for a file made
	// by New, which has none.
	st store.Store
	// sealedRel holds the relations of the sealed chunks once Relations has
	// read them. Sealed chunks never change.
	sealedRel       []*spxpb.Relation
	sealedRelLoaded bool
	// stateInLarge is true if the loaded state lives in a large state object
	// that no head frame has changed since.
	stateInLarge bool

	pendState []*spxpb.StateRecord
	pendRel   []*spxpb.Relation
	pendEvt   [][]byte
	// pendPos is the position of each pending event that came through Emit;
	// it is shorter than pendEvt once EmitEncoded was used.
	pendPos []eventPos
	// pendUpstream holds, per upstream account, the highest timestamp of
	// the pending events that came through Emit.
	pendUpstream map[string]uint64

	committed bool
}

// New returns the file of an account that is known not to exist in the store.
func New(chainID uint64, address []byte, limits Limits) *File {
	return &File{
		chainID: chainID,
		address: append([]byte(nil), address...),
		limits:  limits.WithDefaults(),
		head:    &head{dir: &spxpb.Directory{}},
		state:   NewState(),
		base:    NewState(),
	}
}

// Load reads an account's head and, if its directory names one, its large
// state object. A missing head gives an empty account. Sealed chunks are
// not read here; Relations reads the sealed relation chunks when asked.
func Load(
	ctx context.Context,
	st store.Store,
	limits Limits,
	chainID uint64,
	address []byte,
) (*File, error) {
	file := New(chainID, address, limits)
	key := spx.HeadKey(chainID, address)

	object, _, err := st.Get(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return file, nil
	}

	if err != nil {
		return nil, fmt.Errorf("account: read %s: %w", key, err)
	}

	parsed, err := parseHead(object)
	if err != nil {
		return nil, fmt.Errorf("account: %s: %w", key, err)
	}

	large, err := loadLargeState(ctx, st, chainID, address, parsed.dir)
	if err != nil {
		return nil, err
	}

	for _, rec := range large {
		file.state.Apply(rec)
	}

	for _, rec := range parsed.state {
		file.state.Apply(rec)
	}

	file.exists = true
	file.head = parsed
	file.base = file.state.clone()
	file.st = st
	file.stateInLarge = parsed.dir.GetLargeState() != 0 && len(parsed.state) == 0

	return file, nil
}

// Address returns the account's address.
func (f *File) Address() []byte { return f.address }

// Exists reports whether the account had an object when it was loaded.
func (f *File) Exists() bool { return f.exists }

// State returns the folded state, including uncommitted changes.
func (f *File) State() *State { return f.state }

// Base returns the folded state as it was when the file was loaded, without
// the changes made through the file. Its records are the stored ones and
// must not be changed.
func (f *File) Base() *State { return f.base }

// PendingState returns the state records set through this file that are not
// committed yet, in the order they were set.
func (f *File) PendingState() []*spxpb.StateRecord { return f.pendState }

// Relations returns the account's live relations: those of its sealed
// chunks, of its head and the uncommitted ones, folded. It is the one read
// that touches sealed relation chunks, and it reads them once per file.
func (f *File) Relations(ctx context.Context) ([]*spxpb.Relation, error) {
	if err := f.loadSealedRelations(ctx); err != nil {
		return nil, err
	}

	all := make([]*spxpb.Relation, 0, len(f.sealedRel)+len(f.head.rel)+len(f.pendRel))
	all = append(all, f.sealedRel...)
	all = append(all, f.head.rel...)
	all = append(all, f.pendRel...)

	return liveRelations(all), nil
}

// Relation returns the account's live relation of one key, or nil. It looks
// at the uncommitted relations and the head; the sealed chunks are read only
// if the account has any and neither knows the key.
func (f *File) Relation(
	ctx context.Context,
	role spxpb.Role,
	contract []byte,
	idx uint32,
) (*spxpb.Relation, error) {
	key := relKey(&spxpb.Relation{Role: role, Contract: contract, Idx: idx})

	find := func(list []*spxpb.Relation) (*spxpb.Relation, bool) {
		for i := len(list) - 1; i >= 0; i-- {
			if relKey(list[i]) != key {
				continue
			}

			if list[i].GetRemoved() {
				return nil, true
			}

			return list[i], true
		}

		return nil, false
	}

	for _, list := range [][]*spxpb.Relation{f.pendRel, f.head.rel} {
		if rel, ok := find(list); ok {
			return rel, nil
		}
	}

	if err := f.loadSealedRelations(ctx); err != nil {
		return nil, err
	}

	rel, _ := find(f.sealedRel)

	return rel, nil
}

func (f *File) loadSealedRelations(ctx context.Context) error {
	info := streamInfo(f.head.dir, spx.StreamRel)
	if f.sealedRelLoaded || info.GetSealedChunks() == 0 {
		return nil
	}

	if f.st == nil {
		return fmt.Errorf("account: 0x%x has sealed relation chunks and no store to read them from",
			f.address)
	}

	sealed := make([]*spxpb.Relation, 0, int(info.GetSealedRecords()))

	for seq := range info.GetSealedChunks() {
		key := spx.RelationChunkKey(f.chainID, f.address, seq)

		err := chunkRecords(ctx, f.st, key, spx.StreamRel, func(rec []byte) error {
			rel := &spxpb.Relation{}
			if err := proto.Unmarshal(rec, rel); err != nil {
				return fmt.Errorf("rel record: %w", err)
			}

			sealed = append(sealed, rel)

			return nil
		})
		if err != nil {
			return err
		}
	}

	f.sealedRel, f.sealedRelLoaded = sealed, true

	return nil
}

// Dirty reports whether the file holds uncommitted changes.
func (f *File) Dirty() bool {
	return len(f.pendState)+len(f.pendRel)+len(f.pendEvt) > 0
}

// Set records a state record: an upsert of its key.
func (f *File) Set(rec *spxpb.StateRecord) {
	f.state.Apply(rec)
	f.pendState = append(f.pendState, rec)
}

// Delete removes a key from the state.
func (f *File) Delete(key *spxpb.StateKey) {
	f.Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_Delete{Delete: &spxpb.Delete{Key: key}}})
}

// SetAccount sets the account record.
func (f *File) SetAccount(account *spxpb.Account) {
	f.Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_Account{Account: account}})
}

// SetSplit sets the split record.
func (f *File) SetSplit(split *spxpb.Split) {
	f.Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_Split{Split: split}})
}

// SetAmount sets one token amount. The amount may be negative.
func (f *File) SetAmount(kind spxpb.TokenAmountKind, contract, token []byte, amount *big.Int) {
	f.Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_TokenAmount{
		TokenAmount: &spxpb.TokenAmount{
			Kind: kind, Contract: contract, Token: token, Amount: AmountBytes(amount),
			Negative: amount != nil && amount.Sign() < 0,
		},
	}})
}

// AddAmount adds delta to one token amount and returns the new value.
func (f *File) AddAmount(
	kind spxpb.TokenAmountKind,
	contract, token []byte,
	delta *big.Int,
) *big.Int {
	current, _ := f.state.Amount(kind, contract, token)
	current.Add(current, delta)
	f.SetAmount(kind, contract, token, current)

	return current
}

// AddRelation records that the account has a role in a contract.
func (f *File) AddRelation(rel *spxpb.Relation) {
	f.pendRel = append(f.pendRel, rel)
}

// RemoveRelation records that the account no longer has a role in a contract.
// The relation may sit in a sealed chunk; the record written here hides it.
func (f *File) RemoveRelation(role spxpb.Role, contract []byte, idx uint32, block uint64) {
	f.pendRel = append(f.pendRel, &spxpb.Relation{
		Role: role, Contract: contract, Idx: idx, SinceBlock: block, Removed: true,
	})
}

// eventPos is where an event stands in the chain.
type eventPos struct {
	block, logIndex uint64
}

func (p eventPos) after(other eventPos) bool {
	return p.block > other.block || (p.block == other.block && p.logIndex > other.logIndex)
}

// Emit adds an event to the account's activity. The events of an account are
// stored in the order of their block and log index; events of the same log
// keep the order in which they were emitted. That holds no matter in which
// order the logs of a batch were handled: a log of a contract that is
// created later in its block runs after the log that creates it, and its
// events still belong before that log's.
func (f *File) Emit(event *spxpb.Event) error {
	encoded, err := marshal.Marshal(event)
	if err != nil {
		return fmt.Errorf("account: encode event: %w", err)
	}

	if upstream := event.GetUpstreamAccount(); len(upstream) > 0 {
		if f.pendUpstream == nil {
			f.pendUpstream = make(map[string]uint64, 2)
		}

		f.pendUpstream[string(upstream)] = max(f.pendUpstream[string(upstream)], event.GetTimestamp())
	}

	pos := eventPos{block: event.GetBlock(), logIndex: event.GetLogIndex()}

	// Without a position for every pending event there is no order to keep.
	if len(f.pendPos) != len(f.pendEvt) {
		f.pendEvt = append(f.pendEvt, encoded)

		return nil
	}

	at := len(f.pendEvt)
	for at > 0 && f.pendPos[at-1].after(pos) {
		at--
	}

	f.pendEvt = slices.Insert(f.pendEvt, at, encoded)
	f.pendPos = slices.Insert(f.pendPos, at, pos)

	return nil
}

// PendingEvents returns the events emitted through this file that are not
// committed yet, encoded, in the order they will be stored in.
func (f *File) PendingEvents() [][]byte {
	return f.pendEvt
}

// PendingUpstreams returns, for every account that an uncommitted event
// emitted through this file derives from, the highest timestamp of those
// events. The map must not be changed.
func (f *File) PendingUpstreams() map[string]uint64 { return f.pendUpstream }

// EmitEncoded appends an event that is already encoded. The caller is
// responsible for the order.
func (f *File) EmitEncoded(event []byte) {
	f.pendEvt = append(f.pendEvt, event)
}

// Result is what a commit produced.
type Result struct {
	// Mutations are the object writes of the commit, in the order they should
	// be applied. Empty if the file had no changes.
	Mutations []journal.Mutation
	// Rewritten is true if the head was rebuilt instead of appended to.
	Rewritten bool
	// SealedChunks is the number of chunks the commit sealed.
	SealedChunks int
	// HeadBytes is the size of the head after the commit.
	HeadBytes int
	// OverHardCap is true if the head exceeds Limits.HeadHardCapBytes even
	// after sealing everything that can be sealed.
	OverHardCap bool
	// Tombstones is the number of relation tombstones left in the head if it
	// exceeds Limits.TombstoneWarn, else zero.
	Tombstones int
}

// Commit turns the recorded changes into mutations for batch. Normally that
// is one append of the new frames to the head. When a threshold is crossed
// the head is rewritten: state is folded into one frame or moved into a large
// state object, and full groups of events and relations are sealed into
// chunks.
//
// The file cannot be used after Commit.
func (f *File) Commit(batch uint64) (*Result, error) {
	if f.committed {
		return nil, errors.New("account: file already committed")
	}

	f.committed = true

	if !f.Dirty() {
		return &Result{HeadBytes: f.head.size}, nil
	}

	frames, stateFrameSize, err := f.pendingFrames()
	if err != nil {
		return nil, err
	}

	if f.exists && !f.needsRewrite(frames, stateFrameSize) {
		return &Result{
			Mutations: []journal.Mutation{{
				Op:           journal.OpAppend,
				Key:          spx.HeadKey(f.chainID, f.address),
				Data:         frames,
				CacheControl: store.CacheHead, Public: true,
			}},
			HeadBytes: f.head.size + len(frames),
		}, nil
	}

	return f.rewrite(batch)
}

// lastPerKey drops the records that a later record of the same key
// replaces: a reader folds the stream and sees the last one only. A batch
// sets the same key many times, the account record with every log.
func lastPerKey(records []*spxpb.StateRecord) []*spxpb.StateRecord {
	if len(records) < 2 {
		return records
	}

	key := func(rec *spxpb.StateRecord) (string, bool) {
		if del := rec.GetDelete(); del != nil {
			return stateKeyString(del.GetKey()), true
		}

		return keyOf(rec)
	}

	last := make(map[string]int, len(records))

	for i, rec := range records {
		if k, ok := key(rec); ok {
			last[k] = i
		}
	}

	out := make([]*spxpb.StateRecord, 0, len(last))

	for i, rec := range records {
		if k, ok := key(rec); !ok || last[k] == i {
			out = append(out, rec)
		}
	}

	return out
}

// pendingFrames encodes the uncommitted records as up to three frames.
func (f *File) pendingFrames() (frames []byte, stateFrameSize int, err error) {
	stateRecords, err := marshalAll(lastPerKey(f.pendState))
	if err != nil {
		return nil, 0, err
	}

	relRecords, err := marshalAll(f.pendRel)
	if err != nil {
		return nil, 0, err
	}

	if frames, err = spx.EncodeFrame(nil, spx.StreamState, stateRecords); err != nil {
		return nil, 0, err
	}

	stateFrameSize = len(frames)

	if frames, err = spx.EncodeFrame(frames, spx.StreamRel, relRecords); err != nil {
		return nil, 0, err
	}

	if frames, err = spx.EncodeFrame(frames, spx.StreamEvt, f.pendEvt); err != nil {
		return nil, 0, err
	}

	return frames, stateFrameSize, nil
}

func (f *File) needsRewrite(frames []byte, stateFrameSize int) bool {
	newFrames := 0

	for _, pending := range []int{len(f.pendState), len(f.pendRel), len(f.pendEvt)} {
		if pending > 0 {
			newFrames++
		}
	}

	adds := 0

	for _, list := range [][]*spxpb.Relation{f.head.rel, f.pendRel} {
		for _, rel := range list {
			if !rel.GetRemoved() {
				adds++
			}
		}
	}

	switch {
	case len(f.head.evt)+len(f.pendEvt) >= f.limits.EventsPerChunk:
		return true
	case adds >= f.limits.RelationsPerChunk:
		return true
	case f.head.frames+newFrames > f.limits.MaxHeadFrames:
		return true
	case stateFrameSize > 0 && f.head.stateBytes+stateFrameSize > f.limits.StateCompactBytes:
		return true
	case f.head.size+len(frames) > f.limits.HeadTargetBytes:
		return true
	default:
		return false
	}
}

func relKey(rel *spxpb.Relation) string {
	key := make([]byte, 0, 5+len(rel.GetContract()))
	key = append(key, byte(rel.GetRole()))
	key = append(key, rel.GetContract()...)
	key = append(key, byte(rel.GetIdx()>>24), byte(rel.GetIdx()>>16),
		byte(rel.GetIdx()>>8), byte(rel.GetIdx()))

	return string(key)
}

// foldRelations keeps the last record per key, in the order of those last
// records. A tombstone survives only if sealed chunks exist, because only
// then can it still hide something.
func foldRelations(records []*spxpb.Relation, haveSealed bool) []*spxpb.Relation {
	last := make(map[string]int, len(records))
	for i, rel := range records {
		last[relKey(rel)] = i
	}

	out := make([]*spxpb.Relation, 0, len(last))

	for i, rel := range records {
		if last[relKey(rel)] != i {
			continue
		}

		if rel.GetRemoved() && !haveSealed {
			continue
		}

		out = append(out, rel)
	}

	return out
}

// rewrite rebuilds the head from the folded content and seals what is due.
func (f *File) rewrite(batch uint64) (*Result, error) {
	result := &Result{Rewritten: true}
	dir, ok := proto.Clone(f.head.dir).(*spxpb.Directory)

	if !ok {
		return nil, errors.New("account: directory clone has the wrong type")
	}

	chunk := func(key string, stream spx.Stream, records [][]byte) error {
		writer := spx.NewWriter(spx.Header{Kind: spx.KindChunk, LastBatch: batch})
		if err := writer.AppendFrame(stream, records); err != nil {
			return err
		}

		result.Mutations = append(result.Mutations, journal.Mutation{
			Op: journal.OpReplace, Key: key, Data: writer.Bytes(),
			CacheControl: store.CacheImmutable, Public: true,
		})
		result.SealedChunks++

		return nil
	}

	// State: one frame in the head, or its own object if that frame is large.
	var stateFrame []byte

	stateChanged := !f.stateInLarge || len(f.pendState) > 0

	if stateChanged {
		records, err := marshalAll(f.state.Records())
		if err != nil {
			return nil, err
		}

		if stateFrame, err = spx.EncodeFrame(nil, spx.StreamState, records); err != nil {
			return nil, err
		}

		if len(stateFrame) > f.limits.LargeStateBytes {
			gen := dir.GetStateGenerations()
			writer := spx.NewWriter(spx.Header{Kind: spx.KindChunk, LastBatch: batch})

			if err := writer.AppendRaw(stateFrame); err != nil {
				return nil, err
			}

			result.Mutations = append(result.Mutations, journal.Mutation{
				Op:           journal.OpReplace,
				Key:          spx.LargeStateKey(f.chainID, f.address, gen),
				Data:         writer.Bytes(),
				CacheControl: store.CacheImmutable, Public: true,
			})

			dir.StateGenerations = gen + 1
			dir.LargeState = gen + 1
			stateFrame = nil
		} else {
			dir.LargeState = 0
		}
	}

	// Relations: fold what the head holds, seal full groups of additions.
	relInfo := streamInfo(dir, spx.StreamRel)
	all := make([]*spxpb.Relation, 0, len(f.head.rel)+len(f.pendRel))
	all = append(all, f.head.rel...)
	all = append(all, f.pendRel...)
	folded := foldRelations(all, relInfo.GetSealedChunks() > 0)

	adds := make([]*spxpb.Relation, 0, len(folded))
	tombstones := make([]*spxpb.Relation, 0, 4)

	for _, rel := range folded {
		if rel.GetRemoved() {
			tombstones = append(tombstones, rel)
		} else {
			adds = append(adds, rel)
		}
	}

	for len(adds) >= f.limits.RelationsPerChunk {
		records, err := marshalAll(adds[:f.limits.RelationsPerChunk])
		if err != nil {
			return nil, err
		}

		key := spx.RelationChunkKey(f.chainID, f.address, relInfo.GetSealedChunks())
		if err := chunk(key, spx.StreamRel, records); err != nil {
			return nil, err
		}

		relInfo.SealedChunks++
		relInfo.SealedRecords += uint64(len(records))
		adds = adds[f.limits.RelationsPerChunk:]
	}

	// Sealing reorders nothing that matters: a tombstone in the head hides a
	// relation in an older chunk, and a relation re-added after its tombstone
	// has replaced that tombstone in the fold above.
	headRel := make([]*spxpb.Relation, 0, len(tombstones)+len(adds))
	headRel = append(headRel, tombstones...)
	headRel = append(headRel, adds...)

	relRecords, err := marshalAll(headRel)
	if err != nil {
		return nil, err
	}

	if len(tombstones) > f.limits.TombstoneWarn {
		result.Tombstones = len(tombstones)
	}

	// Events: seal full groups, oldest first.
	evtInfo := streamInfo(dir, spx.StreamEvt)
	events := make([][]byte, 0, len(f.head.evt)+len(f.pendEvt))
	events = append(events, f.head.evt...)
	events = append(events, f.pendEvt...)

	sealEvents := func(count int) error {
		key := spx.EventChunkKey(f.chainID, f.address, evtInfo.GetSealedChunks())
		if err := chunk(key, spx.StreamEvt, events[:count]); err != nil {
			return err
		}

		evtInfo.SealedChunks++
		evtInfo.SealedRecords += uint64(count)
		events = events[count:]

		return nil
	}

	for len(events) >= f.limits.EventsPerChunk {
		if err := sealEvents(f.limits.EventsPerChunk); err != nil {
			return nil, err
		}
	}

	build := func() ([]byte, error) {
		if relInfo.GetSealedChunks() > 0 {
			setStreamInfo(dir, relInfo)
		}

		if evtInfo.GetSealedChunks() > 0 {
			setStreamInfo(dir, evtInfo)
		}

		writer := spx.NewWriter(spx.Header{Kind: spx.KindHead, LastBatch: batch})

		if len(dir.GetStreams()) > 0 || dir.GetLargeState() > 0 || dir.GetStateGenerations() > 0 {
			encoded, err := marshal.Marshal(dir)
			if err != nil {
				return nil, fmt.Errorf("account: encode directory: %w", err)
			}

			if err := writer.AppendFrame(spx.StreamDir, [][]byte{encoded}); err != nil {
				return nil, err
			}
		}

		if err := writer.AppendRaw(stateFrame); err != nil {
			return nil, err
		}

		if err := writer.AppendFrame(spx.StreamRel, relRecords); err != nil {
			return nil, err
		}

		if err := writer.AppendFrame(spx.StreamEvt, events); err != nil {
			return nil, err
		}

		if err := writer.AppendRaw(f.head.other); err != nil {
			return nil, err
		}

		return writer.Bytes(), nil
	}

	object, err := build()
	if err != nil {
		return nil, err
	}

	// Still above the target: the remaining events go into a short chunk.
	if len(object) > f.limits.HeadTargetBytes && len(events) > 0 {
		if err := sealEvents(len(events)); err != nil {
			return nil, err
		}

		if object, err = build(); err != nil {
			return nil, err
		}
	}

	result.Mutations = append(result.Mutations, journal.Mutation{
		Op:           journal.OpReplace,
		Key:          spx.HeadKey(f.chainID, f.address),
		Data:         object,
		CacheControl: store.CacheHead, Public: true,
	})
	result.HeadBytes = len(object)
	result.OverHardCap = len(object) > f.limits.HeadHardCapBytes

	return result, nil
}
