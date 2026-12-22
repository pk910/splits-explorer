package engine

import (
	"bytes"
	"context"

	"golang.org/x/sync/errgroup"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
)

const (
	wordSize = 32

	// readAhead is the number of heads read at a time before the handlers
	// of a batch run.
	readAhead = 32
)

// headsAhead is a reader that holds the heads of the accounts a batch is
// likely to touch. The handlers read one account after the other; a store
// that takes its time for every answer, a missing file included, would
// make a batch of thousands of accounts last for an hour. A key it does
// not hold is read from the store.
//
// What it holds stays true for the batch: the heads of a chain are written
// by this chain's commit alone.
type headsAhead struct {
	reader ledger.Reader
	// heads maps the key of a head to its file; nil is a head that does
	// not exist.
	heads map[string][]byte
}

var _ ledger.Reader = (*headsAhead)(nil)

// readHeadsAhead reads the heads of every address the logs name, several
// at a time.
func readHeadsAhead(ctx context.Context, reader ledger.Reader, id uint64, logs []chain.Log) (*headsAhead, error) {
	addresses := logAddresses(logs)
	found := make([][]byte, len(addresses))

	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(readAhead)

	for i, address := range addresses {
		group.Go(func() error {
			file, _, err := reader.Read(groupCtx, files.HeadKey(id, address))
			found[i] = file

			return err
		})
	}

	if err := group.Wait(); err != nil {
		return nil, err
	}

	heads := make(map[string][]byte, len(addresses))
	for i, address := range addresses {
		heads[files.HeadKey(id, address)] = found[i]
	}

	return &headsAhead{reader: reader, heads: heads}, nil
}

func (h *headsAhead) Read(ctx context.Context, key string) ([]byte, bool, error) {
	if file, held := h.heads[key]; held {
		return file, file != nil, nil
	}

	return h.reader.Read(ctx, key)
}

// logAddresses lists what looks like an address in the logs, each once, in
// the order of first appearance: the contracts that emitted them and every
// 32-byte word of the topics and the data that holds an address. A number
// below 2^128 is not taken for one. The list is a guess that costs a read
// where it is wrong and saves nothing where an address is missing.
func logAddresses(logs []chain.Log) [][]byte {
	seen := make(map[string]struct{}, 2*len(logs))
	out := make([][]byte, 0, 2*len(logs))

	add := func(address []byte) {
		if _, ok := seen[string(address)]; ok {
			return
		}

		seen[string(address)] = struct{}{}

		out = append(out, address)
	}

	word := func(value []byte) {
		if len(value) != wordSize {
			return
		}

		padding, address := value[:wordSize-addressSize], value[wordSize-addressSize:]
		if isZeroBytes(padding) && !isZeroBytes(address[:4]) {
			add(address)
		}
	}

	for i := range logs {
		if len(logs[i].Address) == addressSize {
			add(logs[i].Address)
		}

		for _, topic := range logs[i].Topics[min(1, len(logs[i].Topics)):] {
			word(topic)
		}

		for data := logs[i].Data; len(data) >= wordSize; data = data[wordSize:] {
			word(data[:wordSize])
		}
	}

	return out
}

func isZeroBytes(value []byte) bool {
	return len(bytes.TrimLeft(value, "\x00")) == 0
}
