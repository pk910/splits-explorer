package engine

import (
	"context"
	"fmt"

	"github.com/pk910/splits-explorer/indexer/catalog"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/store"
)

// SyncTokenList brings the public list of a chain's tokens and the public
// lists of its contracts in line with the chain's registry as the store
// holds it. It is for chains no loop of
// this process indexes; a loop keeps the list of its own chain. A chain
// without a cursor has no list.
func SyncTokenList(ctx context.Context, st store.Store, chainID uint64, native chain.NativeToken) error {
	cursor, err := journal.ReadCursor(ctx, st, chainID)
	if err != nil || cursor == nil {
		return err
	}

	known, err := catalog.Load(ctx, NewReader(st), chainID, cursor.Catalog)
	if err != nil {
		return err
	}

	if native.Symbol != "" {
		known.SetNative(native.Symbol, native.Decimals)
	}

	if err := known.SyncTokenList(ctx, st); err != nil {
		return fmt.Errorf("engine: token list of chain %d: %w", chainID, err)
	}

	// No endpoint of the chain is at hand here, so the pages carry no
	// times.
	if err := known.SyncContractLists(ctx, st, nil); err != nil {
		return fmt.Errorf("engine: contract lists of chain %d: %w", chainID, err)
	}

	return nil
}

// syncTokenList keeps the public list of the chain's tokens and the public
// lists of its contracts. A failure is not one of the pass: they are tried
// again after the next batch.
func (r *runner) syncTokenList(ctx context.Context) {
	if err := r.catalog.SyncTokenList(ctx, r.svc.store); err != nil {
		r.log.WithError(err).Warn("could not write the list of the chain's tokens")
	}

	var times catalog.BlockTimes
	if r.chain.BlockTimes != nil {
		times = r.chain.BlockTimes.BlockTime
	}

	if err := r.catalog.SyncContractLists(ctx, r.svc.store, times); err != nil {
		r.log.WithError(err).Warn("could not write the lists of the chain's contracts")
	}
}
