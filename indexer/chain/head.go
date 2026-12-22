package chain

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/pk910/splits-explorer/indexer/rpc"
)

// BlockSource is the part of rpc.Client the head reader uses.
type BlockSource interface {
	BlockByTag(ctx context.Context, tag rpc.BlockTag) (*rpc.Block, error)
}

type headReader struct {
	source   BlockSource
	finality Finality

	mu sync.Mutex
	// last is the block the node returned last.
	last rpc.Block
}

var (
	_ HeadReader      = (*headReader)(nil)
	_ KnownBlockTimes = (*headReader)(nil)
)

// KnownBlockTimes tells the time of a block without asking the node, where
// it is known.
type KnownBlockTimes interface {
	KnownBlockTime(number uint64) (timestamp uint64, ok bool)
}

// KnownBlockTime returns the time of the block the node returned last, if
// number is that block. With finality by tag that is the finalized block:
// the block a chain at the head writes into its cursor.
func (h *headReader) KnownBlockTime(number uint64) (uint64, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.last.Timestamp == 0 || h.last.Number != number {
		return 0, false
	}

	return h.last.Timestamp, true
}

func (h *headReader) remember(block *rpc.Block) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.last = *block
}

// NewHeadReader returns the HeadReader for a chain's finality rule.
func NewHeadReader(source BlockSource, finality Finality) (HeadReader, error) {
	switch finality.Mode {
	case FinalityFinalized:
	case FinalityConfirmations:
		if finality.Confirmations == 0 {
			return nil, errors.New("chain: finality by confirmations needs a depth")
		}
	default:
		return nil, fmt.Errorf("chain: unknown finality mode %q", finality.Mode)
	}

	if source == nil {
		return nil, errors.New("chain: head reader needs a block source")
	}

	return &headReader{source: source, finality: finality}, nil
}

// FinalizedBlock returns the newest block that will not be reorganised.
func (h *headReader) FinalizedBlock(ctx context.Context) (uint64, error) {
	if h.finality.Mode == FinalityFinalized {
		block, err := h.source.BlockByTag(ctx, rpc.TagFinalized)
		if err != nil {
			return 0, fmt.Errorf("chain: read the finalized block: %w", err)
		}

		h.remember(block)

		return block.Number, nil
	}

	block, err := h.source.BlockByTag(ctx, rpc.TagLatest)
	if err != nil {
		return 0, fmt.Errorf("chain: read the latest block: %w", err)
	}

	h.remember(block)

	if block.Number < h.finality.Confirmations {
		return 0, nil
	}

	return block.Number - h.finality.Confirmations, nil
}

// CallSource is the part of rpc.Client the caller uses.
type CallSource interface {
	CallContract(ctx context.Context, to, data []byte) ([]byte, error)
}

type caller struct {
	source CallSource
}

var _ Caller = (*caller)(nil)

// NewCaller returns a Caller on top of an RPC client.
func NewCaller(source CallSource) Caller {
	return &caller{source: source}
}

// Call runs eth_call at the latest block. A revert is ErrReverted, and so
// is an empty answer: that is what a node returns for an address without
// code, and no read the handlers make returns nothing.
func (c *caller) Call(ctx context.Context, to, data []byte) ([]byte, error) {
	if len(to) != 20 {
		return nil, fmt.Errorf("chain: call to an address of %d bytes", len(to))
	}

	result, err := c.source.CallContract(ctx, to, data)

	switch {
	case errors.Is(err, rpc.ErrReverted):
		return nil, fmt.Errorf("%w: %w", ErrReverted, err)
	case err != nil:
		return nil, fmt.Errorf("chain: call: %w", err)
	case len(result) == 0:
		return nil, fmt.Errorf("%w: empty answer", ErrReverted)
	}

	return result, nil
}

// IDSource is the part of rpc.Client CheckChainID uses.
type IDSource interface {
	ChainID(ctx context.Context) (uint64, error)
}

// CheckChainID makes sure the endpoints serve the chain that is configured,
// before anything is indexed from them.
func CheckChainID(ctx context.Context, source IDSource, contracts Contracts) error {
	id, err := source.ChainID(ctx)
	if err != nil {
		return fmt.Errorf("chain: read the chain id: %w", err)
	}

	if id != contracts.ChainID() {
		return fmt.Errorf("chain: the endpoint serves chain %d, configured is chain %d", id, contracts.ChainID())
	}

	return nil
}
