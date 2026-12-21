package protocol

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// This file holds the dispatch rows of the vesting and waterfall modules
// (vesting.go, waterfall.go) and the port of handleCreateRecoup of
// templates.mapping.ts. handleCreateDiversifier of that file belongs to the
// pass-through wallet (swapper.go).

// Errors of the module handlers. The subgraph throws in these situations.
var (
	// ErrNoWaterfall is getWaterfallModule's "Waterfall must exist".
	ErrNoWaterfall = errors.New("protocol: waterfall must exist")
	// ErrNoVesting is getVestingModule's "Vesting must exist".
	ErrNoVesting = errors.New("protocol: vesting must exist")
	// ErrNoTranche is returned where the subgraph dereferences a
	// WaterfallTranche entity that does not exist.
	ErrNoTranche = errors.New("protocol: waterfall tranche must exist")
	// ErrNoVestingStream is returned where the subgraph dereferences a
	// VestingStream entity that does not exist.
	ErrNoVestingStream = errors.New("protocol: vesting stream must exist")
)

const (
	abiVestingModuleFactory   = "VestingModuleFactory"
	abiVestingModule          = "VestingModule"
	abiWaterfallModuleFactory = "WaterfallModuleFactory"
	abiWaterfallModule        = "WaterfallModule"
	abiRecoup                 = "Recoup"
)

// moduleRoutes returns the dispatch rows of vesting.mapping.ts,
// waterfall.mapping.ts and templates.mapping.ts (indexer-v1.md 7.5).
func moduleRoutes() []route {
	return []route{
		// vesting.mapping.ts
		{
			source: chain.SourceVestingModuleFactory, abi: abiVestingModuleFactory,
			signature: "CreateVestingModule(address,address,uint256)",
			apply:     handleCreateVestingModule,
			creates:   chain.KindVestingModule, createdArg: "vestingModule",
		},
		{
			kind: chain.KindVestingModule, abi: abiVestingModule,
			signature: "CreateVestingStream(uint256,address,uint256)",
			apply:     handleCreateVestingStream,
		},
		{
			kind: chain.KindVestingModule, abi: abiVestingModule,
			signature: "ReleaseFromVestingStream(uint256,uint256)",
			apply:     handleReleaseFromVestingStream,
		},

		// waterfall.mapping.ts
		{
			source: chain.SourceWaterfallModuleFactory, abi: abiWaterfallModuleFactory,
			signature: "CreateWaterfallModule(address,address,address,address[],uint256[])",
			apply:     handleCreateWaterfallModule,
			creates:   chain.KindWaterfallModule, createdArg: "waterfallModule",
		},
		{
			kind: chain.KindWaterfallModule, abi: abiWaterfallModule,
			signature: "WaterfallFunds(address[],uint256[],uint256)",
			apply:     handleWaterfallFunds,
		},
		{
			kind: chain.KindWaterfallModule, abi: abiWaterfallModule,
			signature: "RecoverNonWaterfallFunds(address,address,uint256)",
			apply:     handleRecoverNonWaterfallFunds,
		},

		// templates.mapping.ts
		{
			source: chain.SourceRecoup, abi: abiRecoup,
			signature: "CreateRecoup(address)",
			apply:     handleCreateRecoup,
		},
	}
}

// cloneModule returns a copy of a state record that a handler may change;
// the records a file hands out are the stored ones.
func cloneModule[T proto.Message](record T) (T, error) {
	clone, ok := proto.Clone(record).(T)
	if !ok {
		return clone, fmt.Errorf("protocol: clone of %T has the wrong type", record)
	}

	return clone, nil
}

// handleCreateRecoup is handleCreateRecoup of templates.mapping.ts: the
// waterfall a Recoup was built on, and every split among its tranche
// recipients, get the parent "recoup".
//
// CreateRecoup(address waterfallModule).
//
// The Recoup contract creates the splits and the waterfall in the same
// transaction and emits CreateRecoup last, so the splits exist here on every
// chain whose SplitMain events carry the recipients. On Ethereum mainnet the
// subgraph creates v1 splits in call handlers, which run after the event
// handlers of a transaction: there this handler found only splits that were
// older than the Recoup. In the dump 10 of the 15 splits under a mainnet
// Recoup have no parent for that reason; setSplitParentRecoup keeps that.
func handleCreateRecoup(ctx context.Context, r *logRun, args abi.Args) error {
	module, err := argAddress(args, "waterfallModule")
	if err != nil {
		return err
	}

	previous, err := r.getWaterfallModule(ctx, module)
	if err != nil {
		return err
	}

	waterfall, err := cloneModule(previous)
	if err != nil {
		return err
	}

	waterfall.Parent = spxpb.ParentEntityType_PARENT_ENTITY_TYPE_RECOUP

	if err := r.saveWaterfall(ctx, module, previous, waterfall); err != nil {
		return err
	}

	// Walk the tranches up to and including the residual one.
	for idx := uint32(0); ; idx++ {
		tranche := trancheAt(waterfall, idx)
		if tranche == nil {
			return fmt.Errorf("%w: %s", ErrNoTranche, trancheID(module, idx))
		}

		if err := r.setSplitParentRecoup(ctx, tranche.GetRecipient()); err != nil {
			return err
		}

		if tranche.Size == nil {
			return nil
		}
	}
}

// setSplitParentRecoup marks an address as part of a Recoup if it is a
// split. A split the subgraph creates in a call handler of the same
// transaction (Ethereum mainnet, see handleCreateRecoup) did not exist for
// it yet and stays unmarked.
func (r *logRun) setSplitParentRecoup(ctx context.Context, address []byte) error {
	previous, err := r.splitRecord(ctx, address)
	if err != nil || previous == nil || r.splitCreatedByCall(address) {
		return err
	}

	split, err := cloneSplit(previous)
	if err != nil {
		return err
	}

	split.Parent = spxpb.ParentEntityType_PARENT_ENTITY_TYPE_RECOUP

	return r.saveSplit(ctx, address, previous, split)
}
