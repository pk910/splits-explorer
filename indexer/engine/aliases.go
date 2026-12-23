package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/pk910/splits-explorer/indexer/catalog"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// DroppedHint is a token that was listed for a contract on a visitor's
// report and taken back.
type DroppedHint struct {
	Contract []byte
	Token    []byte
}

// AliasHints is what DropNativeAliasHints found on a chain.
type AliasHints struct {
	// Contracts is the number of contracts looked at.
	Contracts int
	// Dropped are the listings taken back, or, without apply, those that
	// would be.
	Dropped []DroppedHint
	// Forgotten is the number of reports of such tokens taken out of the
	// state of the reports.
	Forgotten int
}

// DropNativeAliasHints takes back, on one chain, every token that was
// listed for a contract on a visitor's report although its address stands
// for the chain's native currency (chain.IsNativeAlias): the hinted total
// leaves the contract's head and totals pages, and the state of the
// reports forgets the pair. Nothing else of an account changes, and a
// total an event made is never touched. Without apply nothing is written.
//
// It writes files of the chain outside a batch, so the chain must not be
// indexed while it runs. Running it twice is harmless.
func DropNativeAliasHints(
	ctx context.Context,
	st store.Store,
	info chain.Info,
	native chain.NativeToken,
	apply bool,
) (*AliasHints, error) {
	out := &AliasHints{}

	// A cache in front of the store may hold the chain's files from before
	// something else wrote them.
	if err := reconcile(ctx, st, info.ID); err != nil {
		return nil, err
	}

	cursor, err := journal.ReadCursor(ctx, st, info.ID)
	if err != nil || cursor == nil {
		return out, err
	}

	reader := NewReader(st)

	known, err := catalog.Load(ctx, reader, info.ID, cursor.Catalog)
	if err != nil {
		return nil, err
	}

	if native.Symbol != "" {
		known.SetNative(native.Symbol, native.Decimals)
	}

	isAlias := func(token []byte) bool { return chain.IsNativeAlias(info.ID, token) }
	contracts := known.Contracts()
	out.Contracts = len(contracts)

	var (
		mu      sync.Mutex
		changed []*ledger.Account
	)

	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(readAhead)

	for _, contract := range contracts {
		group.Go(func() error {
			account, err := ledger.Load(groupCtx, reader, info.ID, contract.GetAddress())
			if err != nil {
				return err
			}

			if !HoldsFunds(account.Type()) {
				return nil
			}

			dropped, err := account.DropHintedTotals(groupCtx, isAlias)
			if err != nil || len(dropped) == 0 {
				return err
			}

			mu.Lock()
			defer mu.Unlock()

			changed = append(changed, account)

			for _, token := range dropped {
				out.Dropped = append(out.Dropped, DroppedHint{Contract: account.Address(), Token: token})
			}

			return nil
		})
	}

	if err := group.Wait(); err != nil {
		return nil, fmt.Errorf("engine: read the contracts of %s: %w", info.Name, err)
	}

	sort.Slice(out.Dropped, func(i, j int) bool {
		if order := bytes.Compare(out.Dropped[i].Contract, out.Dropped[j].Contract); order != 0 {
			return order < 0
		}

		return bytes.Compare(out.Dropped[i].Token, out.Dropped[j].Token) < 0
	})

	if apply {
		tokens := catalogTokens{catalog: known}

		for _, account := range changed {
			written, err := account.Files(ctx, tokens, nil)
			if err != nil {
				return nil, fmt.Errorf("engine: account 0x%x: %w", account.Address(), err)
			}

			// The pages come before the head, as their producer lists them.
			for i := range written {
				if err := journal.Apply(ctx, st, &written[i]); err != nil {
					return nil, err
				}
			}
		}
	}

	if out.Forgotten, err = forgetAliasReports(ctx, st, info.ID, isAlias, apply); err != nil {
		return nil, err
	}

	return out, nil
}

// forgetAliasReports takes the reports of tokens isAlias names out of the
// stored state of a chain's reports and returns their number.
func forgetAliasReports(
	ctx context.Context,
	st store.Store,
	chainID uint64,
	isAlias func(token []byte) bool,
	apply bool,
) (int, error) {
	key := files.HintStateKey(chainID)

	body, _, err := st.Get(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return 0, nil
	}

	if err != nil {
		return 0, fmt.Errorf("engine: read %s: %w", key, err)
	}

	var state splitspb.HintState
	if err := files.Decode(files.KindHintState, body, &state); err != nil {
		return 0, fmt.Errorf("engine: %s: %w", key, err)
	}

	forgotten := 0

	keep := func(list []*splitspb.HintState_Hint) []*splitspb.HintState_Hint {
		kept := make([]*splitspb.HintState_Hint, 0, len(list))

		for _, hint := range list {
			if isAlias(hint.GetToken()) {
				forgotten++

				continue
			}

			kept = append(kept, hint)
		}

		return kept
	}

	state.Pending, state.Verified, state.Refused = keep(state.GetPending()), keep(state.GetVerified()), keep(state.GetRefused())

	if forgotten == 0 || !apply {
		return forgotten, nil
	}

	if body, err = files.Encode(files.KindHintState, key, &state); err != nil {
		return 0, err
	}

	if _, err := st.Put(ctx, key, body, store.PutOptions{}); err != nil {
		return 0, fmt.Errorf("engine: write %s: %w", key, err)
	}

	return forgotten, nil
}
