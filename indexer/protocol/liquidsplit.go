package protocol

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"sort"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// This file is the port of liquid-split.mapping.ts: liquid splits, whose
// payout split is redistributed to the holders of an NFT. There are three
// kinds: the ERC-1155 clones of the liquid split factory, any contract that
// extends the abstract LiquidSplit contract (it announces itself with
// CreateLiquidSplit), and the Chaos ERC-721 contract on Ethereum mainnet.

const (
	abiFullLiquidSplit    = "FullLiquidSplit"
	abiChaosSplit         = "ChaosSplit"
	abiLiquidSplitFactory = "LiquidSplitFactory"

	prefixCreateLiquidSplit = "clse"
	prefixNFTTransfer       = "tne"
)

// ErrNoLiquidSplit is getLiquidSplit's "Liquid split must exist".
var ErrNoLiquidSplit = errors.New("protocol: liquid split must exist")

var (
	// factoryGeneratedTotalSupply is FACTORY_GENERATED_TOTAL_SUPPLY: a clone
	// of the factory mints 1000 tokens.
	factoryGeneratedTotalSupply = big.NewInt(1000)
	// chaosMultiplier and chaosTotalSupply are CHAOS_MULTIPLIER and
	// CHAOS_TOTAL_SUPPLY.
	chaosMultiplier  = big.NewInt(1_000_000)
	chaosTotalSupply = big.NewInt(1000)
	// chaosLastToken is the highest token id that is part of the Chaos
	// liquid split.
	chaosLastToken = big.NewInt(999)
)

// liquidSplitRoutes returns the dispatch rows of liquid-split.mapping.ts.
func liquidSplitRoutes() []route {
	template := func(signature string, apply applyFunc) route {
		return route{
			kind: chain.KindLiquidSplit, abi: abiFullLiquidSplit, signature: signature, apply: apply,
		}
	}

	return []route{
		// Data source LiquidSplitFactory.
		{
			source: chain.SourceLiquidSplitFactory, abi: abiLiquidSplitFactory,
			signature: "CreateLS1155Clone(address)", apply: handleCreateLiquidSplitClone,
			creates: chain.KindLiquidSplit, createdArg: "ls",
		},
		// Data source LiquidSplit, which has no address: the event is
		// handled whoever emits it, and the emitter is the liquid split.
		{
			anyAddress: true, abi: abiFullLiquidSplit,
			signature: "CreateLiquidSplit(address)", apply: handleCreateLiquidSplit,
			creates: chain.KindLiquidSplit, createsEmitter: true,
		},
		// Data source Chaos (the chain configuration has it on Ethereum
		// mainnet only).
		{
			source: chain.SourceChaos, abi: abiChaosSplit,
			signature: "Transfer(address,address,uint256)", apply: handleTransferChaos721,
		},
		// Template LiquidSplit.
		template("TransferSingle(address,address,address,uint256,uint256)",
			handleTransferSingle1155),
		template("TransferBatch(address,address,address,uint256[],uint256[])",
			handleTransferBatch1155),
		template("Transfer(address,address,uint256)", handleTransfer721),
	}
}

// readContract is "Contract.bind(address).function(...)": a contract read
// that must succeed. The subgraph made its reads at the block of the event;
// Txn.Call reads at the latest block. Each caller says what that means for
// its value.
func (r *logRun) readContract(
	ctx context.Context,
	contract []byte,
	abiName, signature string,
	inputs ...any,
) (any, error) {
	fail := func(err error) (any, error) {
		return nil, fmt.Errorf("protocol: %s of %s: %w", signature, hexAddress(contract), err)
	}

	declared, err := abi.Embedded(abiName)
	if err != nil {
		return fail(err)
	}

	function, ok := declared.Function(signature)
	if !ok {
		return fail(fmt.Errorf("ABI %q has no such function", abiName))
	}

	calldata, err := function.EncodeInput(inputs...)
	if err != nil {
		return fail(err)
	}

	answer, err := r.txn.Call(ctx, contract, calldata)
	if err != nil {
		return fail(err)
	}

	outputs, err := function.DecodeOutput(answer)
	if err != nil {
		return fail(err)
	}

	if outputs.Len() != 1 {
		return fail(fmt.Errorf("%d return values, want 1", outputs.Len()))
	}

	return outputs.At(0), nil
}

// liquidSplitTerms are the two values handleLiquidSplitCreation reads from
// the contract.
type liquidSplitTerms struct {
	distributorFee *big.Int
	payoutSplit    []byte
}

// readLiquidSplitTerms is the first contract read of the mapping
// (LiquidSplitContract.bind in handleLiquidSplitCreation): distributorFee()
// and payoutSplit().
//
// Read at the latest block instead of the creation block, both give the same
// values for the contracts of Splits: the abstract LiquidSplit keeps
// payoutSplit and distributorFee in immutables, the factory's clone keeps the
// fee in its immutable clone arguments and sets payoutSplit once, in its
// initializer, and Chaos is an instance of the abstract contract. A contract
// of somebody else that only announces itself with CreateLiquidSplit may
// answer anything at any time; for such a contract the values can differ.
// They can also differ, by failing, for a contract that had code at its
// creation and has none now (self-destruct): the call reverts where the
// subgraph's did not.
func (r *logRun) readLiquidSplitTerms(
	ctx context.Context,
	liquidSplit []byte,
) (*liquidSplitTerms, error) {
	fee, err := r.readContract(ctx, liquidSplit, abiFullLiquidSplit, "distributorFee()")
	if err != nil {
		return nil, err
	}

	payoutSplit, err := r.readContract(ctx, liquidSplit, abiFullLiquidSplit, "payoutSplit()")
	if err != nil {
		return nil, err
	}

	terms := &liquidSplitTerms{}

	if terms.distributorFee, err = uintValue(fee, "distributorFee"); err != nil {
		return nil, err
	}

	if terms.payoutSplit, err = addressValue(payoutSplit, "payoutSplit"); err != nil {
		return nil, err
	}

	return terms, nil
}

// handleCreateLiquidSplit is handleCreateLiquidSplit of
// liquid-split.mapping.ts.
//
// CreateLiquidSplit(address indexed payoutSplit), from any contract.
//
// The abstract LiquidSplit contract creates its payout split in its
// constructor and emits this event after that, so SplitMain's CreateSplit
// has been handled when this runs: the split exists, without a parent, and
// its recipient events have been saved. The handler marks the split
// afterwards. (For a clone of the factory the order is the other way round,
// see handleCreateLiquidSplitClone.)
func handleCreateLiquidSplit(ctx context.Context, r *logRun, args abi.Args) error {
	payoutSplit, err := argAddress(args, "payoutSplit")
	if err != nil {
		return err
	}

	// "If the event has a payoutSplit arg and it's a valid split id, we're
	// going to assume it's a legit liquid split."
	previous, err := r.splitRecord(ctx, payoutSplit)
	if err != nil {
		return err
	}

	if previous == nil || r.splitCreatedByCall(payoutSplit) {
		return nil
	}

	liquidSplit := r.log.Address

	// The original marks the split first and reads the contract second, and
	// a read that fails stops the subgraph for good. The emitter is a
	// contract nobody vouches for: one that does not answer the two reads is
	// not a liquid split, and the event is left alone instead, before
	// anything is written.
	terms, err := r.readLiquidSplitTerms(ctx, liquidSplit)
	if errors.Is(err, chain.ErrReverted) {
		return nil
	}

	if err != nil {
		return err
	}

	split, err := cloneSplit(previous)
	if err != nil {
		return err
	}

	split.Parent = spxpb.ParentEntityType_PARENT_ENTITY_TYPE_LIQUID_SPLIT

	if err := r.saveSplit(ctx, payoutSplit, previous, split); err != nil {
		return err
	}

	_, err = r.handleLiquidSplitCreation(ctx, liquidSplit, terms, liquidSplitOrigin{})

	return err
}

// ScratchCallCreatedSplits is the scratch key under which the handlers of
// Ethereum mainnet's SplitMain keep the splits of a transaction that the
// subgraph creates in a call handler (handleCreateSplitCall of
// ethereum.mapping.ts). The value is a map[string]struct{} keyed by the raw
// address.
const ScratchCallCreatedSplits = "callCreatedSplits"

// noteSplitCreatedByCall records that the subgraph creates a split in a call
// handler of the log's transaction. The port of handleCreateSplitCall has to
// call it.
func (r *logRun) noteSplitCreatedByCall(split []byte) {
	scratch := r.txn.Tx(r.log.TxHash)
	if scratch == nil {
		return
	}

	created := make(map[string]struct{}, 1)

	if stored, ok := scratch.Get(ScratchCallCreatedSplits); ok {
		if typed, ok := stored.(map[string]struct{}); ok {
			created = typed
		}
	}

	created[string(split)] = struct{}{}
	scratch.Set(ScratchCallCreatedSplits, created)
}

// splitCreatedByCall reports whether a split that exists now did not exist
// for the subgraph when it handled the events of the log's transaction.
//
// On Ethereum mainnet the subgraph creates splits in a call handler, and
// graph-node runs the call handlers of a transaction after all its event
// handlers. The indexer has events only and handles CreateSplit where it
// stands in the log order, which is earlier. So a liquid split that creates
// its payout split and emits CreateLiquidSplit in one transaction, as the
// abstract contract does, finds the split here but did not find it in the
// subgraph: the subgraph skipped the event, and Ethereum mainnet has no
// liquid split of this kind in the dump.
func (r *logRun) splitCreatedByCall(split []byte) bool {
	scratch := r.txn.Tx(r.log.TxHash)
	if scratch == nil {
		return false
	}

	stored, ok := scratch.Get(ScratchCallCreatedSplits)
	if !ok {
		return false
	}

	created, _ := stored.(map[string]struct{})
	_, found := created[string(split)]

	return found
}

// handleCreateLiquidSplitClone is handleCreateLiquidSplitClone of
// liquid-split.mapping.ts.
//
// CreateLS1155Clone(address indexed ls), from the liquid split factory.
//
// The factory emits this before the clone's initializer creates the payout
// split, so the liquid split exists when SplitMain's CreateSplit is handled:
// handleCreateSplit finds it as the split's controller and sets the split's
// parent, and the split's later events are saved on the liquid split
// (getAccountIDForSplitEvents).
func handleCreateLiquidSplitClone(ctx context.Context, r *logRun, args abi.Args) error {
	liquidSplit, err := argAddress(args, "ls")
	if err != nil {
		return err
	}

	terms, err := r.readLiquidSplitTerms(ctx, liquidSplit)
	if err != nil {
		return err
	}

	_, err = r.handleLiquidSplitCreation(ctx, liquidSplit, terms,
		liquidSplitOrigin{factoryGenerated: true})

	return err
}

// liquidSplitOrigin is isFactoryGenerated and isChaosSplit of
// handleLiquidSplitCreation.
type liquidSplitOrigin struct {
	factoryGenerated bool
	chaos            bool
}

// handleLiquidSplitCreation is handleLiquidSplitCreation of
// liquid-split.mapping.ts, with the contract read done by the caller. It
// returns the liquid split as it is stored.
func (r *logRun) handleLiquidSplitCreation(
	ctx context.Context,
	address []byte,
	terms *liquidSplitTerms,
	origin liquidSplitOrigin,
) (*spxpb.LiquidSplit, error) {
	const typ = spxpb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT

	if err := r.createAccount(ctx, address, typ); err != nil {
		return nil, err
	}

	previous, err := r.liquidSplitRecord(ctx, address)
	if err != nil {
		return nil, err
	}

	// "new LiquidSplit(id)" and save() write the columns the handler sets;
	// an entity that exists already (the event came twice) keeps the rest,
	// and its holders, which are entities of their own.
	next := &spxpb.LiquidSplit{}

	if previous != nil {
		if next, err = cloneLiquidSplit(previous); err != nil {
			return nil, err
		}
	}

	next.FactoryGenerated = origin.factoryGenerated
	next.DistributorFee = account.AmountBytes(terms.distributorFee)
	next.Split = append([]byte(nil), terms.payoutSplit...)

	if err := r.saveLiquidSplit(ctx, address, previous, next); err != nil {
		return nil, err
	}

	// "LiquidSplitTemplate.create(address)". Chaos is a fixed contract: its
	// events arrive anyway, and it is a contract of the registry only.
	kind := chain.KindLiquidSplit
	if origin.chaos {
		kind = chain.KindUnknown
	}

	if err := r.trackContract(ctx, address, kind, typ); err != nil {
		return nil, err
	}

	r.events.save(r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_CREATE_LIQUID_SPLIT,
		jointID(prefixCreateLiquidSplit, r.txHash, r.logIdx), address))

	return next, nil
}

// liquidSplitRecord is LiquidSplit.load.
func (r *logRun) liquidSplitRecord(
	ctx context.Context,
	address []byte,
) (*spxpb.LiquidSplit, error) {
	file, err := r.file(ctx, address)
	if err != nil {
		return nil, err
	}

	return file.State().LiquidSplit(), nil
}

// getLiquidSplit is getLiquidSplit of helpers.ts.
func (r *logRun) getLiquidSplit(ctx context.Context, address []byte) (*spxpb.LiquidSplit, error) {
	record, err := r.liquidSplitRecord(ctx, address)
	if err != nil {
		return nil, err
	}

	if record == nil {
		return nil, fmt.Errorf("%w: %s", ErrNoLiquidSplit, hexAddress(address))
	}

	return record, nil
}

func cloneLiquidSplit(liquidSplit *spxpb.LiquidSplit) (*spxpb.LiquidSplit, error) {
	clone, ok := proto.Clone(liquidSplit).(*spxpb.LiquidSplit)
	if !ok {
		return nil, errors.New("protocol: liquid split clone has the wrong type")
	}

	return clone, nil
}

// liquidSplitRowEqual compares the columns of the LiquidSplit entity itself;
// holders are entities of their own.
func liquidSplitRowEqual(a, b *spxpb.LiquidSplit) bool {
	return a.GetParent() == b.GetParent() &&
		bytes.Equal(a.GetDistributorFee(), b.GetDistributorFee()) &&
		bytes.Equal(a.GetSplit(), b.GetSplit()) &&
		a.GetFactoryGenerated() == b.GetFactoryGenerated()
}

// saveLiquidSplit stores a liquid split with its holders.
//
// previous is the liquid split as the handler loaded it, nil for a new one.
// Holders are compared between the two: a holder that is new or has another
// ownership takes the log's block as its since_block, and a holder that ends
// the handler as it began keeps its block, whatever happened in between.
// That is the row's history in the Postgres dump: graph-node writes a new
// version of a Holder entity only if the entity differs from the stored one,
// and the importer puts the lower bound of the open row's block_range into
// since_block. The HOLDER relations take their since_block from the
// holders; they are derived when the batch ends (copies.Finish).
func (r *logRun) saveLiquidSplit(
	ctx context.Context,
	address []byte,
	previous, next *spxpb.LiquidSplit,
) error {
	// The importer stores holders ordered by address.
	sort.SliceStable(next.Holders, func(i, j int) bool {
		return bytes.Compare(next.Holders[i].GetAccount(), next.Holders[j].GetAccount()) < 0
	})

	if previous == nil || !liquidSplitRowEqual(previous, next) {
		next.ChangedBlock = r.log.Block
	}

	// A holder that was removed and added again in between is a new entry
	// in next; if it ends as it began it is the stored one all the same.
	for i, holder := range next.GetHolders() {
		before := findHolder(previous, holder.GetAccount())

		switch {
		case before == nil || !bytes.Equal(before.GetOwnership(), holder.GetOwnership()):
			holder.SinceBlock = r.log.Block
		case !proto.Equal(before, holder):
			kept, err := cloneRecord(before)
			if err != nil {
				return err
			}

			next.Holders[i] = kept
		}
	}

	if previous != nil && proto.Equal(previous, next) {
		return nil
	}

	file, err := r.file(ctx, address)
	if err != nil {
		return err
	}

	file.Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_LiquidSplit{LiquidSplit: next}})

	return nil
}

// findHolder returns a liquid split's holder entry of an account, or nil.
func findHolder(liquidSplit *spxpb.LiquidSplit, accountAddress []byte) *spxpb.Holder {
	for _, holder := range liquidSplit.GetHolders() {
		if bytes.Equal(holder.GetAccount(), accountAddress) {
			return holder
		}
	}

	return nil
}

// getHolder is getHolder of liquid-split.mapping.ts: it returns the holder's
// ownership, zero for a holder that does not exist yet, whose account it
// creates.
func (r *logRun) getHolder(
	ctx context.Context,
	liquidSplit *spxpb.LiquidSplit,
	accountAddress []byte,
) (*big.Int, error) {
	if holder := findHolder(liquidSplit, accountAddress); holder != nil {
		return amountOf(holder.GetOwnership()), nil
	}

	err := r.createAccount(ctx, accountAddress, spxpb.AccountType_ACCOUNT_TYPE_USER)
	if err != nil {
		return nil, err
	}

	return new(big.Int), nil
}

// setHolderOwnership is holder.ownership = value and holder.save(): the
// holder is stored with the value, zero included.
func setHolderOwnership(
	liquidSplit *spxpb.LiquidSplit,
	accountAddress []byte,
	ownership *big.Int,
) error {
	// The ownership is a share of the supply. A negative one would need a
	// transfer of more than the sender has, and the record has no sign.
	if ownership.Sign() < 0 {
		return fmt.Errorf("protocol: holder %s gets a negative ownership %s",
			hexAddress(accountAddress), ownership)
	}

	if holder := findHolder(liquidSplit, accountAddress); holder != nil {
		holder.Ownership = account.AmountBytes(ownership)

		return nil
	}

	liquidSplit.Holders = append(liquidSplit.Holders, &spxpb.Holder{
		Account:   append([]byte(nil), accountAddress...),
		Ownership: account.AmountBytes(ownership),
	})

	return nil
}

// updateHolderOwnership is updateHolderOwnership of liquid-split.mapping.ts:
// a holder whose ownership becomes zero is removed.
func updateHolderOwnership(
	liquidSplit *spxpb.LiquidSplit,
	accountAddress []byte,
	ownership *big.Int,
) error {
	if ownership.Sign() != 0 {
		return setHolderOwnership(liquidSplit, accountAddress, ownership)
	}

	liquidSplit.Holders = slices.DeleteFunc(liquidSplit.GetHolders(), func(holder *spxpb.Holder) bool {
		return bytes.Equal(holder.GetAccount(), accountAddress)
	})

	return nil
}

// moveFactoryOwnership is the factory-generated branch the two ERC-1155
// handlers share: a clone of the factory has 1000 tokens, so a transfer of
// amount tokens moves amount * 1e6 / 1000 of ownership from one holder to the
// other. The zero address (mint, burn) is not a holder.
func (r *logRun) moveFactoryOwnership(
	ctx context.Context,
	liquidSplit *spxpb.LiquidSplit,
	from, to []byte,
	amount *big.Int,
) error {
	share := new(big.Int).Mul(amount, percentageScale)
	share.Quo(share, factoryGeneratedTotalSupply)

	if !isZeroAddress(from) {
		ownership, err := r.getHolder(ctx, liquidSplit, from)
		if err != nil {
			return err
		}

		err = updateHolderOwnership(liquidSplit, from, ownership.Sub(ownership, share))
		if err != nil {
			return err
		}
	}

	if !isZeroAddress(to) {
		ownership, err := r.getHolder(ctx, liquidSplit, to)
		if err != nil {
			return err
		}

		err = updateHolderOwnership(liquidSplit, to, ownership.Add(ownership, share))
		if err != nil {
			return err
		}
	}

	return nil
}

// scaledPercentBalanceOf is the third contract read of the mapping
// (LiquidSplitContract.bind in updateHolderOwnershipNonFactoryLiquidSplit):
// scaledPercentBalanceOf(account), a holder's share of the supply in parts
// per million.
//
// This value is NOT a constant: it is the holder's balance over the supply.
// The subgraph read it at the block of the transfer, the indexer reads it at
// the latest block. When the indexer follows the chain head the two agree up
// to the distance to the head (the indexer reads finalized blocks only). When it replays
// history they differ in between: every transfer stores the holder's share
// of today, not of then. The end is the same in the usual case, because the
// last event that touches a holder stores its final share in both: a share
// changes only with a transfer of the holder (which is such an event) or with
// a mint or burn (which updates every holder). What can stay different after
// a replay:
//
//   - since_block of a HOLDER relation: it is the block of the first event
//     that stored the final share, which with today's values is earlier than
//     in the dump;
//   - a holder whose share is zero today but was not at its last event in a
//     contract that changes balances without the events handled here;
//   - a contract whose answer does not depend on its transfers at all.
func (r *logRun) scaledPercentBalanceOf(
	ctx context.Context,
	liquidSplit, accountAddress []byte,
) (*big.Int, error) {
	answer, err := r.readContract(ctx, liquidSplit, abiFullLiquidSplit,
		"scaledPercentBalanceOf(address)", accountAddress)
	if err != nil {
		return nil, err
	}

	return uintValue(answer, "scaledPercentBalanceOf")
}

// refreshHolder is the pair getHolder, updateHolderOwnership of
// updateHolderOwnershipNonFactoryLiquidSplit with the ownership read from the
// contract.
func (r *logRun) refreshHolder(
	ctx context.Context,
	address []byte,
	liquidSplit *spxpb.LiquidSplit,
	accountAddress []byte,
) error {
	if _, err := r.getHolder(ctx, liquidSplit, accountAddress); err != nil {
		return err
	}

	ownership, err := r.scaledPercentBalanceOf(ctx, address, accountAddress)
	if err != nil {
		return err
	}

	return updateHolderOwnership(liquidSplit, accountAddress, ownership)
}

// updateHolderOwnershipNonFactoryLiquidSplit is the function of that name in
// liquid-split.mapping.ts: the ownership of the two sides of a transfer is
// read from the contract, and after a mint or burn, which changes the supply,
// that of every other holder too.
func (r *logRun) updateHolderOwnershipNonFactoryLiquidSplit(
	ctx context.Context,
	address []byte,
	liquidSplit *spxpb.LiquidSplit,
	from, to []byte,
) error {
	for _, side := range [][]byte{from, to} {
		if isZeroAddress(side) {
			continue
		}

		if err := r.refreshHolder(ctx, address, liquidSplit, side); err != nil {
			return err
		}
	}

	if !isZeroAddress(from) && !isZeroAddress(to) {
		return nil
	}

	// "liquidSplit.holders.load()". These holders are saved directly: one
	// whose share is zero stays, with zero.
	for _, holder := range liquidSplit.GetHolders() {
		if bytes.Equal(holder.GetAccount(), from) || bytes.Equal(holder.GetAccount(), to) {
			continue
		}

		ownership, err := r.scaledPercentBalanceOf(ctx, address, holder.GetAccount())
		if err != nil {
			return err
		}

		if err := setHolderOwnership(liquidSplit, holder.GetAccount(), ownership); err != nil {
			return err
		}
	}

	return nil
}

// transfer1155 is the body handleTransferSingle1155 and
// handleTransferBatch1155 share.
func (r *logRun) transfer1155(ctx context.Context, from, to []byte, amount *big.Int) error {
	address := r.log.Address

	previous, err := r.getLiquidSplit(ctx, address)
	if err != nil {
		return err
	}

	liquidSplit, err := cloneLiquidSplit(previous)
	if err != nil {
		return err
	}

	if liquidSplit.GetFactoryGenerated() {
		err = r.moveFactoryOwnership(ctx, liquidSplit, from, to, amount)
	} else {
		err = r.updateHolderOwnershipNonFactoryLiquidSplit(ctx, address, liquidSplit, from, to)
	}

	if err != nil {
		return err
	}

	if err := r.saveLiquidSplit(ctx, address, previous, liquidSplit); err != nil {
		return err
	}

	r.saveTransferEvents(address, from, to, amount)

	return nil
}

// handleTransferSingle1155 is handleTransferSingle1155 of
// liquid-split.mapping.ts.
//
// TransferSingle(address indexed operator, address indexed from,
// address indexed to, uint256 id, uint256 amount).
func handleTransferSingle1155(ctx context.Context, r *logRun, args abi.Args) error {
	from, err := argAddress(args, "from")
	if err != nil {
		return err
	}

	to, err := argAddress(args, "to")
	if err != nil {
		return err
	}

	amount, err := argUint(args, "amount")
	if err != nil {
		return err
	}

	return r.transfer1155(ctx, from, to, amount)
}

// handleTransferBatch1155 is handleTransferBatch1155 of
// liquid-split.mapping.ts: the amounts of all token ids count together.
//
// TransferBatch(address indexed operator, address indexed from,
// address indexed to, uint256[] ids, uint256[] amounts).
func handleTransferBatch1155(ctx context.Context, r *logRun, args abi.Args) error {
	from, err := argAddress(args, "from")
	if err != nil {
		return err
	}

	to, err := argAddress(args, "to")
	if err != nil {
		return err
	}

	amounts, err := argUintList(args, "amounts")
	if err != nil {
		return err
	}

	total := new(big.Int)
	for _, amount := range amounts {
		total.Add(total, amount)
	}

	return r.transfer1155(ctx, from, to, total)
}

// handleTransfer721 is handleTransfer721 of liquid-split.mapping.ts: an
// ERC-721 liquid split of somebody else. Unlike the ERC-1155 handlers the
// original does not look at isFactoryGenerated (the factory's clones are
// ERC-1155 and do not emit this event).
//
// Transfer(address indexed from, address indexed to, uint256 indexed id).
func handleTransfer721(ctx context.Context, r *logRun, args abi.Args) error {
	from, err := argAddress(args, "from")
	if err != nil {
		return err
	}

	to, err := argAddress(args, "to")
	if err != nil {
		return err
	}

	address := r.log.Address

	// The original dereferences LiquidSplit.load(id) only for a mint or
	// burn; the event comes from a followed contract, so the record exists.
	previous, err := r.getLiquidSplit(ctx, address)
	if err != nil {
		return err
	}

	liquidSplit, err := cloneLiquidSplit(previous)
	if err != nil {
		return err
	}

	err = r.updateHolderOwnershipNonFactoryLiquidSplit(ctx, address, liquidSplit, from, to)
	if err != nil {
		return err
	}

	if err := r.saveLiquidSplit(ctx, address, previous, liquidSplit); err != nil {
		return err
	}

	r.saveTransferEvents(address, from, to, bigOne)

	return nil
}

// superchargeBalance is the second contract read of the mapping
// (ChaosSplit.bind in handleTransferChaos721): superchargeBalances(account),
// from which the holder's ownership follows as balance * 1e6 / 1000.
//
// Like scaledPercentBalanceOf this is a balance, not a constant, and what is
// said there holds here: read at the latest block it is the holder's balance
// of today. The subgraph refreshed a holder only at a Transfer of one of the
// first 1000 tokens that names it; if the contract changes a supercharge
// balance at any other time, the dump holds the value of the holder's last
// such transfer and a replay holds today's.
func (r *logRun) superchargeBalance(
	ctx context.Context,
	chaos, accountAddress []byte,
) (*big.Int, error) {
	answer, err := r.readContract(ctx, chaos, abiChaosSplit,
		"superchargeBalances(address)", accountAddress)
	if err != nil {
		return nil, err
	}

	return uintValue(answer, "superchargeBalances")
}

// handleTransferChaos721 is handleTransferChaos721 of
// liquid-split.mapping.ts: the Chaos contract, which emits no creation event
// and becomes a liquid split with its first transfer.
//
// Transfer(address indexed from, address indexed to,
// uint256 indexed tokenId).
func handleTransferChaos721(ctx context.Context, r *logRun, args abi.Args) error {
	tokenID, err := argUint(args, "tokenId")
	if err != nil {
		return err
	}

	// "Only the first 1000 tokens are part of the chaos liquid split."
	if tokenID.Cmp(chaosLastToken) > 0 {
		return nil
	}

	from, err := argAddress(args, "from")
	if err != nil {
		return err
	}

	to, err := argAddress(args, "to")
	if err != nil {
		return err
	}

	address := r.log.Address

	previous, err := r.liquidSplitRecord(ctx, address)
	if err != nil {
		return err
	}

	if previous == nil {
		terms, err := r.readLiquidSplitTerms(ctx, address)
		if err != nil {
			return err
		}

		previous, err = r.handleLiquidSplitCreation(ctx, address, terms,
			liquidSplitOrigin{chaos: true})
		if err != nil {
			return err
		}
	}

	liquidSplit, err := cloneLiquidSplit(previous)
	if err != nil {
		return err
	}

	for _, side := range [][]byte{from, to} {
		if isZeroAddress(side) {
			continue
		}

		if _, err := r.getHolder(ctx, liquidSplit, side); err != nil {
			return err
		}

		balance, err := r.superchargeBalance(ctx, address, side)
		if err != nil {
			return err
		}

		ownership := balance.Mul(balance, chaosMultiplier)
		ownership.Quo(ownership, chaosTotalSupply)

		if err := updateHolderOwnership(liquidSplit, side, ownership); err != nil {
			return err
		}
	}

	if err := r.saveLiquidSplit(ctx, address, previous, liquidSplit); err != nil {
		return err
	}

	r.saveTransferEvents(address, from, to, bigOne)

	return nil
}

// saveTransferEvents is saveTransferEvents of liquid-split.mapping.ts: the
// transfer on the liquid split and its copies for the receiver and the
// sender, unless they are the zero address.
func (r *logRun) saveTransferEvents(liquidSplit, from, to []byte, amount *big.Int) {
	id := jointID(prefixNFTTransfer, r.txHash, r.logIdx)

	event := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_NFT_TRANSFER, id, liquidSplit)
	event.event.SetData(encodeData(
		pair{"transferType", transferType(from)},
		pair{"amount", amount.String()},
	))
	r.events.save(event)

	if !isZeroAddress(to) {
		added := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_NFT_ADDED,
			jointID(prefixAdded, id), to)
		added.event.UpstreamAccount = liquidSplit
		added.upstreamID = id

		// The other party is the sender; a mint has none.
		if !isZeroAddress(from) {
			added.event.Counterparty = append([]byte(nil), from...)
		}

		r.events.save(added)
	}

	if !isZeroAddress(from) {
		removed := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_NFT_REMOVED,
			jointID(prefixRemoved, id), from)
		removed.event.UpstreamAccount = liquidSplit
		removed.upstreamID = id

		// The other party is the receiver; a burn has none.
		if !isZeroAddress(to) {
			removed.event.Counterparty = append([]byte(nil), to...)
		}

		r.events.save(removed)
	}
}

// transferType is getTransferType of liquid-split.mapping.ts. The original
// tests the receiver with "toAddress === ZERO_ADDRESS", which in
// AssemblyScript compares the two string objects, not their text, and is
// never true: a burn is stored as "transfer". The dump has no "burn".
func transferType(from []byte) string {
	if isZeroAddress(from) {
		return "mint"
	}

	return "transfer"
}
