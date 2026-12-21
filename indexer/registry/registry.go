// Package registry holds the per-chain objects that are not accounts: the
// registry of tracked contracts, the registry of tokens, the cursor and the
// store's manifest.
//
// A registry is loaded fully into memory and appended to like an account: a
// head object with the newest records and sealed chunks with the older ones.
package registry

import (
	"context"
	"errors"
	"fmt"
	"io"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// DefaultRecordsPerChunk is the number of records in a sealed registry chunk.
const DefaultRecordsPerChunk = 20000

// maxHeadFrames is the number of frames above which a registry head is
// rewritten as one frame.
const maxHeadFrames = 32

var marshal = proto.MarshalOptions{Deterministic: true}

// file is one registry object series: a head and its sealed chunks.
type file struct {
	key    string
	stream spx.Stream

	exists  bool
	frames  int
	dir     *spxpb.Directory
	head    [][]byte
	pending [][]byte
}

func (f *file) info() *spxpb.Directory_StreamInfo {
	for _, info := range f.dir.GetStreams() {
		if info.GetStream() == uint32(f.stream) {
			return info
		}
	}

	info := &spxpb.Directory_StreamInfo{Stream: uint32(f.stream)}
	f.dir.Streams = append(f.dir.Streams, info)

	return info
}

// loadFile reads a registry and calls fn for each of its records, oldest
// first. A missing head gives an empty registry.
func loadFile(
	ctx context.Context,
	st store.Store,
	key string,
	stream spx.Stream,
	fn func(rec []byte) error,
) (*file, error) {
	f := &file{key: key, stream: stream, dir: &spxpb.Directory{}}

	object, _, err := st.Get(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return f, nil
	}

	if err != nil {
		return nil, fmt.Errorf("registry: read %s: %w", key, err)
	}

	f.exists = true

	reader, err := spx.NewReader(object)
	if err != nil {
		return nil, fmt.Errorf("registry: %s: %w", key, err)
	}

	for {
		frame, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, fmt.Errorf("registry: %s: %w", key, err)
		}

		f.frames++

		if frame.Stream != spx.StreamDir && frame.Stream != stream {
			continue
		}

		records, err := frame.Records()
		if err != nil {
			return nil, fmt.Errorf("registry: %s: %w", key, err)
		}

		if frame.Stream == stream {
			f.head = append(f.head, records...)

			continue
		}

		for _, rec := range records {
			dir := &spxpb.Directory{}
			if err := proto.Unmarshal(rec, dir); err != nil {
				return nil, fmt.Errorf("registry: %s: dir record: %w", key, err)
			}

			f.dir = dir
		}
	}

	for seq := range f.info().GetSealedChunks() {
		chunkKey := spx.RegistryChunkKey(key, seq)

		chunk, _, err := st.Get(ctx, chunkKey)
		if err != nil {
			return nil, fmt.Errorf("registry: chunk %s: %w", chunkKey, err)
		}

		_, err = spx.ForEachRecord(chunk,
			func(s spx.Stream) bool { return s == stream },
			func(_ spx.Stream, rec []byte) error { return fn(rec) })
		if err != nil {
			return nil, fmt.Errorf("registry: chunk %s: %w", chunkKey, err)
		}
	}

	for _, rec := range f.head {
		if err := fn(rec); err != nil {
			return nil, err
		}
	}

	return f, nil
}

// commit returns the mutations that store the pending records.
func (f *file) commit(batch uint64, perChunk int) ([]journal.Mutation, error) {
	if len(f.pending) == 0 {
		return nil, nil
	}

	if perChunk <= 0 {
		perChunk = DefaultRecordsPerChunk
	}

	total := len(f.head) + len(f.pending)

	if f.exists && total < perChunk && f.frames < maxHeadFrames {
		frames, err := spx.EncodeFrame(nil, f.stream, f.pending)
		if err != nil {
			return nil, err
		}

		return []journal.Mutation{{
			Op: journal.OpAppend, Key: f.key, Data: frames,
			CacheControl: store.CacheHead, Public: true,
		}}, nil
	}

	records := make([][]byte, 0, total)
	records = append(records, f.head...)
	records = append(records, f.pending...)

	info := f.info()
	mutations := make([]journal.Mutation, 0, total/perChunk+1)

	for len(records) >= perChunk {
		writer := spx.NewWriter(spx.Header{Kind: spx.KindChunk, LastBatch: batch})
		if err := writer.AppendFrame(f.stream, records[:perChunk]); err != nil {
			return nil, err
		}

		mutations = append(mutations, journal.Mutation{
			Op:           journal.OpReplace,
			Key:          spx.RegistryChunkKey(f.key, info.GetSealedChunks()),
			Data:         writer.Bytes(),
			CacheControl: store.CacheImmutable,
			Public:       true,
		})

		info.SealedChunks++
		info.SealedRecords += uint64(perChunk)
		records = records[perChunk:]
	}

	writer := spx.NewWriter(spx.Header{Kind: spx.KindRegistry, LastBatch: batch})

	if info.GetSealedChunks() > 0 {
		encoded, err := marshal.Marshal(f.dir)
		if err != nil {
			return nil, fmt.Errorf("registry: encode directory: %w", err)
		}

		if err := writer.AppendFrame(spx.StreamDir, [][]byte{encoded}); err != nil {
			return nil, err
		}
	}

	if err := writer.AppendFrame(f.stream, records); err != nil {
		return nil, err
	}

	return append(mutations, journal.Mutation{
		Op: journal.OpReplace, Key: f.key, Data: writer.Bytes(),
		CacheControl: store.CacheHead, Public: true,
	}), nil
}

// Registry is the in-memory view of one chain's contract and token
// registries. It is not safe for concurrent use.
type Registry struct {
	chainID  uint64
	perChunk int

	contracts map[string]*spxpb.Contract
	tokens    map[string]*spxpb.Token

	contractFile *file
	tokenFile    *file
}

// New returns the empty registry of a chain that has none in the store.
func New(chainID uint64, recordsPerChunk int) *Registry {
	return &Registry{
		chainID:   chainID,
		perChunk:  recordsPerChunk,
		contracts: make(map[string]*spxpb.Contract, 1024),
		tokens:    make(map[string]*spxpb.Token, 256),
		contractFile: &file{
			key: spx.ContractsKey(chainID), stream: spx.StreamContracts,
			dir: &spxpb.Directory{},
		},
		tokenFile: &file{
			key: spx.TokensKey(chainID), stream: spx.StreamTokens,
			dir: &spxpb.Directory{},
		},
	}
}

// Load reads both registries of a chain into memory. A later record for an
// address replaces an earlier one.
func Load(ctx context.Context, st store.Store, chainID uint64, recordsPerChunk int) (*Registry, error) {
	reg := New(chainID, recordsPerChunk)

	var err error

	reg.contractFile, err = loadFile(ctx, st, spx.ContractsKey(chainID), spx.StreamContracts,
		func(rec []byte) error {
			contract := &spxpb.Contract{}
			if err := proto.Unmarshal(rec, contract); err != nil {
				return fmt.Errorf("registry: contract record: %w", err)
			}

			reg.contracts[string(contract.GetAddress())] = contract

			return nil
		})
	if err != nil {
		return nil, err
	}

	reg.tokenFile, err = loadFile(ctx, st, spx.TokensKey(chainID), spx.StreamTokens,
		func(rec []byte) error {
			token := &spxpb.Token{}
			if err := proto.Unmarshal(rec, token); err != nil {
				return fmt.Errorf("registry: token record: %w", err)
			}

			reg.tokens[string(token.GetAddress())] = token

			return nil
		})
	if err != nil {
		return nil, err
	}

	return reg, nil
}

// Contract returns the tracked contract at an address.
func (r *Registry) Contract(address []byte) (*spxpb.Contract, bool) {
	contract, ok := r.contracts[string(address)]

	return contract, ok
}

// Token returns the metadata of a token.
func (r *Registry) Token(address []byte) (*spxpb.Token, bool) {
	token, ok := r.tokens[string(address)]

	return token, ok
}

// ContractCount returns the number of tracked contracts.
func (r *Registry) ContractCount() int { return len(r.contracts) }

// TokenCount returns the number of known tokens.
func (r *Registry) TokenCount() int { return len(r.tokens) }

// EachContract calls fn for every tracked contract, in no particular order.
func (r *Registry) EachContract(fn func(contract *spxpb.Contract)) {
	for _, contract := range r.contracts {
		fn(contract)
	}
}

// EachToken calls fn for every known token, in no particular order.
func (r *Registry) EachToken(fn func(token *spxpb.Token)) {
	for _, token := range r.tokens {
		fn(token)
	}
}

// AddContract records a tracked contract.
func (r *Registry) AddContract(contract *spxpb.Contract) error {
	encoded, err := marshal.Marshal(contract)
	if err != nil {
		return fmt.Errorf("registry: encode contract: %w", err)
	}

	r.contracts[string(contract.GetAddress())] = contract
	r.contractFile.pending = append(r.contractFile.pending, encoded)

	return nil
}

// AddToken records the metadata of a token.
func (r *Registry) AddToken(token *spxpb.Token) error {
	encoded, err := marshal.Marshal(token)
	if err != nil {
		return fmt.Errorf("registry: encode token: %w", err)
	}

	r.tokens[string(token.GetAddress())] = token
	r.tokenFile.pending = append(r.tokenFile.pending, encoded)

	return nil
}

// Commit returns the mutations that store everything added since the
// registry was loaded. The registry must be reloaded before it is committed
// again.
func (r *Registry) Commit(batch uint64) ([]journal.Mutation, error) {
	contracts, err := r.contractFile.commit(batch, r.perChunk)
	if err != nil {
		return nil, err
	}

	tokens, err := r.tokenFile.commit(batch, r.perChunk)
	if err != nil {
		return nil, err
	}

	r.contractFile.pending = nil
	r.tokenFile.pending = nil

	return append(contracts, tokens...), nil
}
