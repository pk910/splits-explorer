package protocol

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math/big"
	"sort"
	"sync"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// This file recovers what the subgraph's call handlers on Ethereum mainnet
// read from the inputs of SplitMain calls (ethereum.go): the recipients, the
// distributor fee and the controller of a split that CreateSplit or
// UpdateSplit names, the caller of a distribution and the withdrawETH input
// of a withdrawal. The subgraph had call traces; the indexer has the
// transaction's input, its logs and contract reads at the latest block
// (no trace calls: the providers in use do not offer them).
//
// The recipients are found by a ladder, first success
// wins:
//
//  1. the transaction calls SplitMain itself: decode its input;
//  2. the input embeds the call's calldata (a Safe's execTransaction, a
//     multicall): find the selector at any offset and decode from there;
//  3. a contract built the call. Known ones, from what is stored about
//     them and from their own inputs and events in the transaction: a
//     liquid split, the diversifier factory, Recoup. Any other: the two
//     arrays of the call wherever they stand in the input;
//  4. none: the split is stored with recipients_unknown, never with guessed
//     data.
//
// A candidate is checked against the hash SplitMain keeps of a split's
// recipients and distributor fee, read at the latest block (getHash). The
// hash of then is gone once a split has been changed again, in the same
// batch or later. For that case a candidate of rung 1 or 2 is accepted on
// its form alone, since it is the calldata SplitMain itself checked; a
// candidate of rung 3 is not, with the one exception of payoutSplitTerms.

// recoveryRung names the rung of the ladder that found a split's recipients.
type recoveryRung uint8

const (
	// rungUnknown: nothing found, the split has recipients_unknown.
	rungUnknown recoveryRung = iota
	// rungDirect: the transaction's own call of SplitMain.
	rungDirect
	// rungEmbedded: calldata of a SplitMain call inside the input.
	rungEmbedded
	// rungFactory: the rule of a known contract that builds the call.
	rungFactory
	// rungArrays: the call's arrays found in the input of an unknown
	// contract.
	rungArrays
)

// String names the rung by its number on the ladder.
func (rung recoveryRung) String() string {
	switch rung {
	case rungDirect:
		return "1 direct call"
	case rungEmbedded:
		return "2 embedded calldata"
	case rungFactory:
		return "3 known factory"
	case rungArrays:
		return "3 arrays in the input"
	default:
		return "4 unknown"
	}
}

// The rules of rung 3 for the contracts that are known here.
const (
	ruleLiquidSplitPlaceholder = "liquid split, placeholder recipients"
	ruleLiquidSplitHolders     = "liquid split, holders"
	ruleRecoup                 = "Recoup"
	ruleDiversifier            = "diversifier"
)

// splitTerms are the inputs of a SplitMain call that the subgraph's call
// handlers store.
type splitTerms struct {
	accounts       [][]byte
	allocations    []*big.Int
	distributorFee *big.Int
	// controller is set for a createSplit call; nil where the source of
	// the terms does not tell it.
	controller []byte
	rung       recoveryRung
	// rule names the rule of rung 3 the terms come from.
	rule     string
	verified bool
}

// maxDistributorFee is MAX_DISTRIBUTOR_FEE of SplitMain.
var maxDistributorFee = big.NewInt(100_000)

// valid reports whether SplitMain accepts the terms (its validSplit
// modifier): at least two accounts, in strictly ascending order, as many
// allocations, none of them zero, adding up to PERCENTAGE_SCALE, and a
// distributor fee of at most MAX_DISTRIBUTOR_FEE.
func (t *splitTerms) valid() bool {
	if len(t.accounts) < 2 || len(t.accounts) != len(t.allocations) {
		return false
	}

	if t.distributorFee == nil || t.distributorFee.Sign() < 0 ||
		t.distributorFee.Cmp(maxDistributorFee) > 0 {
		return false
	}

	sum := new(big.Int)

	for i, allocation := range t.allocations {
		if len(t.accounts[i]) != 20 || allocation == nil || allocation.Sign() <= 0 ||
			allocation.Cmp(percentageScale) > 0 {
			return false
		}

		if i > 0 && bytes.Compare(t.accounts[i-1], t.accounts[i]) >= 0 {
			return false
		}

		sum.Add(sum, allocation)
	}

	return sum.Cmp(percentageScale) == 0
}

// hash is SplitMain's _hashSplit:
// keccak256(abi.encodePacked(accounts, percentAllocations, distributorFee)).
// Packed encoding pads the elements of an array to 32 bytes each, without a
// length, and writes the uint32 fee in its own 4 bytes.
func (t *splitTerms) hash() []byte {
	packed := make([]byte, 0, 64*len(t.accounts)+4)

	var word [32]byte

	for _, accountAddress := range t.accounts {
		clear(word[:])
		copy(word[32-len(accountAddress):], accountAddress)
		packed = append(packed, word[:]...)
	}

	for _, allocation := range t.allocations {
		clear(word[:])
		allocation.FillBytes(word[:])
		packed = append(packed, word[:]...)
	}

	packed = binary.BigEndian.AppendUint32(packed, uint32(t.distributorFee.Uint64()))

	return abi.Keccak256(packed)
}

// inputCall is a call of one of SplitMain's four split-setting functions
// found in a transaction's input.
type inputCall struct {
	// create is true for createSplit; the other three name the split they
	// update.
	create bool
	split  []byte
	terms  *splitTerms
}

// ethereumFunctions are the functions whose calldata the handlers decode.
type ethereumFunctions struct {
	createSplit, updateSplit, updateAndDistributeETH, updateAndDistributeERC20 *abi.Function
	distributeETH, distributeERC20, withdraw                                   *abi.Function
	// Selectors 0x7601f782, 0xecef0ace, 0xa5e3909e, 0x77b1e4e9 for the
	// first four.
	createDiversifier *abi.Function
	createRecoup      *abi.Function
}

var loadEthereumFunctions = sync.OnceValues(func() (*ethereumFunctions, error) {
	var firstErr error

	load := func(abiName, signature string) *abi.Function {
		declared, err := abi.Embedded(abiName)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("protocol: ABI %q: %w", abiName, err)
			}

			return nil
		}

		function, ok := declared.Function(signature)
		if !ok && firstErr == nil {
			firstErr = fmt.Errorf("protocol: ABI %q has no function %s", abiName, signature)
		}

		return function
	}

	const main = abiEthereumSplitMain

	out := &ethereumFunctions{
		createSplit: load(main, "createSplit(address[],uint32[],uint32,address)"),
		updateSplit: load(main, "updateSplit(address,address[],uint32[],uint32)"),
		updateAndDistributeETH: load(main,
			"updateAndDistributeETH(address,address[],uint32[],uint32,address)"),
		updateAndDistributeERC20: load(main,
			"updateAndDistributeERC20(address,address,address[],uint32[],uint32,address)"),
		distributeETH: load(main, "distributeETH(address,address[],uint32[],uint32,address)"),
		distributeERC20: load(main,
			"distributeERC20(address,address,address[],uint32[],uint32,address)"),
		withdraw: load(main, "withdraw(address,uint256,address[])"),
		createDiversifier: load("DiversifierFactory", "createDiversifier("+
			"(address,bool,(address,(address,bytes)),"+
			"(address,(address,address,uint32,((address,address),uint32)[]),uint32)[]))"),
		createRecoup: load(abiRecoup,
			"createRecoup(address,address,uint256,(address[],uint32[],address,uint32)[],uint256[])"),
	}

	return out, firstErr
})

// embeddedCalls decodes every call of a function that an input holds: the
// input itself if it starts with the selector, and calldata embedded at any
// offset. Bytes that happen to equal the selector and do not decode are not
// calls. The result is in the order of the offsets.
func embeddedCalls(function *abi.Function, input []byte) (calls []abi.Args, offsets []int) {
	for offset := 0; offset+len(function.Selector) <= len(input); offset++ {
		found := bytes.Index(input[offset:], function.Selector)
		if found < 0 {
			break
		}

		offset += found

		// DecodeInput would take a second selector at the start of the
		// arguments for the selector itself; cut the first one off here.
		decoded, err := function.DecodeInput(input[offset+len(function.Selector):])
		if err != nil {
			continue
		}

		calls = append(calls, decoded)
		offsets = append(offsets, offset)
	}

	return calls, offsets
}

// termsOfArgs reads accounts, percentAllocations and distributorFee of a
// decoded SplitMain call. ok is false if SplitMain would not accept them.
func termsOfArgs(args abi.Args) (terms *splitTerms, ok bool) {
	accounts, err := argAddressList(args, "accounts")
	if err != nil {
		return nil, false
	}

	allocations, err := argUintList(args, "percentAllocations")
	if err != nil {
		return nil, false
	}

	distributorFee, err := argUint(args, "distributorFee")
	if err != nil {
		return nil, false
	}

	terms = &splitTerms{accounts: accounts, allocations: allocations, distributorFee: distributorFee}

	return terms, terms.valid()
}

// splitCalls returns the SplitMain calls that set a split and stand in the
// transaction's input, in the order of their offsets: rungs 1 and 2 of the
// ladder. The transaction's own call, if it is one to SplitMain, comes
// first by its offset of zero.
func (state *ethereumTx) splitCalls(
	transaction *chain.Transaction,
	splitMain []byte,
) ([]inputCall, error) {
	if state.callsParsed {
		return state.calls, nil
	}

	functions, err := loadEthereumFunctions()
	if err != nil {
		return nil, err
	}

	type found struct {
		offset int
		call   inputCall
	}

	direct := bytes.Equal(transaction.To, splitMain)
	all := make([]found, 0, 2)

	for _, function := range []*abi.Function{
		functions.createSplit, functions.updateSplit,
		functions.updateAndDistributeETH, functions.updateAndDistributeERC20,
	} {
		calls, offsets := embeddedCalls(function, transaction.Input)

		for i, args := range calls {
			terms, ok := termsOfArgs(args)
			if !ok {
				continue
			}

			terms.rung = rungEmbedded
			if direct && offsets[i] == 0 {
				terms.rung = rungDirect
			}

			call := inputCall{create: function == functions.createSplit, terms: terms}

			if call.create {
				if terms.controller, err = argAddress(args, "controller"); err != nil {
					continue
				}
			} else if call.split, err = argAddress(args, "split"); err != nil {
				continue
			}

			all = append(all, found{offset: offsets[i], call: call})
		}
	}

	sort.SliceStable(all, func(i, j int) bool { return all[i].offset < all[j].offset })

	state.calls = make([]inputCall, 0, len(all))
	for _, item := range all {
		state.calls = append(state.calls, item.call)
	}

	state.callsParsed = true

	return state.calls, nil
}

// readSplitMain is a read of SplitMain that cannot revert.
func (r *logRun) readSplitMain(
	ctx context.Context,
	signature string,
	splitAddress []byte,
) (any, error) {
	return r.readContract(ctx, r.log.Address, abiEthereumSplitMain, signature, splitAddress)
}

// readSplitHash is SplitMain.getHash(split): the hash of the split's
// recipients and distributor fee as they are at the latest block.
func (r *logRun) readSplitHash(ctx context.Context, splitAddress []byte) ([]byte, error) {
	value, err := r.readSplitMain(ctx, "getHash(address)", splitAddress)
	if err != nil {
		return nil, err
	}

	hash, ok := value.([]byte)
	if !ok || len(hash) != 32 {
		return nil, fmt.Errorf("protocol: getHash of %s is not a hash (%T)",
			hexAddress(splitAddress), value)
	}

	return hash, nil
}

// readSplitController is SplitMain.getController(split) at the latest
// block. It is the controller the split was created with unless control has
// been transferred since; for a split whose controller is a contract of
// Splits (a liquid split) or the zero address it cannot have been.
func (r *logRun) readSplitController(ctx context.Context, splitAddress []byte) ([]byte, error) {
	value, err := r.readSplitMain(ctx, "getController(address)", splitAddress)
	if err != nil {
		return nil, err
	}

	return addressValue(value, "getController")
}

// recoverSplitTerms runs the ladder for the CreateSplit or UpdateSplit event
// of the log. previous is the stored split of an UpdateSplit and nil for a
// CreateSplit; ordinal is the number of earlier events of the same kind in
// the transaction (CreateSplit events, or UpdateSplit events of this split).
// The result is nil if no rung finds the recipients.
func (r *logRun) recoverSplitTerms(
	ctx context.Context,
	state *ethereumTx,
	splitAddress []byte,
	previous *spxpb.Split,
	ordinal int,
) (*splitTerms, error) {
	terms, err := r.runLadder(ctx, state, splitAddress, previous, ordinal)
	if err != nil {
		return nil, err
	}

	recovery := splitRecovery{split: splitAddress, logIndex: r.log.LogIndex, rung: rungUnknown}

	if terms != nil {
		recovery.rung, recovery.rule, recovery.verified = terms.rung, terms.rule, terms.verified

		// A create whose terms do not come from createSplit calldata.
		if previous == nil && terms.controller == nil {
			if terms.controller, err = r.readSplitController(ctx, splitAddress); err != nil {
				return nil, err
			}
		}
	}

	state.recoveries = append(state.recoveries, recovery)

	return terms, nil
}

func (r *logRun) runLadder(
	ctx context.Context,
	state *ethereumTx,
	splitAddress []byte,
	previous *spxpb.Split,
	ordinal int,
) (*splitTerms, error) {
	create := previous == nil

	transaction, err := r.transaction(ctx)
	if err != nil {
		return nil, err
	}

	calls, err := state.splitCalls(transaction, r.log.Address)
	if err != nil {
		return nil, err
	}

	onChain, err := r.readSplitHash(ctx, splitAddress)
	if err != nil {
		return nil, err
	}

	// Rungs 1 and 2: the calls in the input that can have emitted the
	// event, in the order they stand there.
	own := make([]*splitTerms, 0, 1)

	for _, call := range calls {
		if call.create == create && (create || bytes.Equal(call.split, splitAddress)) {
			own = append(own, call.terms)
		}
	}

	verified := func(terms *splitTerms) *splitTerms {
		out := *terms
		out.verified = true

		return &out
	}

	// The n-th event belongs to the n-th call.
	if ordinal < len(own) && bytes.Equal(own[ordinal].hash(), onChain) {
		return verified(own[ordinal]), nil
	}

	for i, terms := range own {
		if !bytes.Equal(terms.hash(), onChain) {
			continue
		}

		// A later call of the same transaction that sets the split again
		// explains why the hash is not the one of this event's call.
		if !create && i > ordinal && ordinal < len(own) {
			return own[ordinal], nil
		}

		// The calls are not one per event (one of them failed inside a
		// call that caught it): take the call the chain confirms.
		return verified(terms), nil
	}

	// Rung 3.
	built, err := r.contractBuiltTerms(ctx, transaction, previous, onChain)
	if err != nil || built != nil {
		return built, err
	}

	// No candidate has the hash of the latest block. If the split can
	// have been changed since (a split created without a controller
	// cannot), the call of rung 1 or 2 stands on its own.
	if ordinal < len(own) && (!create || !isZeroAddress(own[ordinal].controller)) {
		return own[ordinal], nil
	}

	if create {
		return r.payoutSplitTerms(ctx, splitAddress)
	}

	return nil, nil
}

// payoutSplitTerms returns the placeholder terms for a new split that a
// liquid split of the factory names as its payout split. Such a split has
// another hash as soon as the liquid split has distributed once, which may
// be before the indexer gets to its creation; but the clone's initializer
// is the only code that can have created it, and it creates it with the
// placeholder recipients. This is the one case in which terms of rung 3
// are accepted without the hash: they rest on the factory's code, not on a
// reading of an input.
func (r *logRun) payoutSplitTerms(ctx context.Context, splitAddress []byte) (*splitTerms, error) {
	controller, err := r.readSplitController(ctx, splitAddress)
	if err != nil || isZeroAddress(controller) {
		return nil, err
	}

	liquidSplit, err := r.liquidSplitRecord(ctx, controller)
	if err != nil || liquidSplit == nil {
		return nil, err
	}

	if !liquidSplit.GetFactoryGenerated() || !bytes.Equal(liquidSplit.GetSplit(), splitAddress) {
		return nil, nil
	}

	terms := placeholderTerms()
	terms.controller = controller
	terms.rung = rungFactory

	return terms, nil
}

// placeholderTerms are the terms every liquid split creates its payout
// split with: the recipients 0x00..00 and 0x00..01, half each, and no
// distributor fee (LiquidSplit.sol; the first distributeFunds replaces
// them).
func placeholderTerms() *splitTerms {
	return &splitTerms{
		accounts:       [][]byte{zeroAddress, {19: 1}},
		allocations:    []*big.Int{big.NewInt(500_000), big.NewInt(500_000)},
		distributorFee: new(big.Int),
		rule:           ruleLiquidSplitPlaceholder,
	}
}

// contractBuiltTerms is rung 3 of the ladder: the split's terms where a
// contract built the SplitMain call. Every result has the hash SplitMain
// has for the split.
func (r *logRun) contractBuiltTerms(
	ctx context.Context,
	transaction *chain.Transaction,
	previous *spxpb.Split,
	onChain []byte,
) (*splitTerms, error) {
	functions, err := loadEthereumFunctions()
	if err != nil {
		return nil, err
	}

	var candidates []*splitTerms

	if previous != nil {
		candidates, err = r.liquidSplitTerms(ctx, previous)
	} else {
		candidates, err = r.factoryTerms(ctx, functions, transaction)
	}

	if err != nil {
		return nil, err
	}

	for _, terms := range candidates {
		if terms.valid() && bytes.Equal(terms.hash(), onChain) {
			terms.rung, terms.verified = rungFactory, true

			return terms, nil
		}
	}

	if terms := arraysWithHash(transaction.Input, onChain); terms != nil {
		terms.rung, terms.verified = rungArrays, true

		return terms, nil
	}

	return nil, nil
}

// liquidSplitTerms is the rule of a liquid split's payout split. The liquid
// split is the split's controller; its distributeFunds(token, accounts,
// distributorAddress) updates the split to the given accounts, each with
// scaledPercentBalanceOf(account) as allocation, and its own distributor
// fee, and distributes (LiquidSplit.sol). SplitMain accepts that update only
// if the accounts are in ascending order and their allocations add up to
// the whole, so the accounts are all holders, and the handlers of the liquid
// split keep each holder's ownership by the formula of
// scaledPercentBalanceOf: the terms are the stored holders, whatever built
// the call.
func (r *logRun) liquidSplitTerms(ctx context.Context, split *spxpb.Split) ([]*splitTerms, error) {
	if isZeroAddress(split.GetController()) {
		return nil, nil
	}

	liquidSplit, err := r.liquidSplitRecord(ctx, split.GetController())
	if err != nil || liquidSplit == nil {
		return nil, err
	}

	holders := append([]*spxpb.Holder(nil), liquidSplit.GetHolders()...)

	sort.SliceStable(holders, func(i, j int) bool {
		return bytes.Compare(holders[i].GetAccount(), holders[j].GetAccount()) < 0
	})

	terms := &splitTerms{
		accounts:       make([][]byte, 0, len(holders)),
		allocations:    make([]*big.Int, 0, len(holders)),
		distributorFee: amountOf(liquidSplit.GetDistributorFee()),
		rule:           ruleLiquidSplitHolders,
	}

	// A holder who has given all tokens away stays in the record, with
	// nothing.
	for _, holder := range holders {
		if share := amountOf(holder.GetOwnership()); share.Sign() > 0 {
			terms.accounts = append(terms.accounts, holder.GetAccount())
			terms.allocations = append(terms.allocations, share)
		}
	}

	return []*splitTerms{terms}, nil
}

// factoryTerms returns the terms the known factories can have created a
// split with in the transaction:
//
//   - a liquid split creates its payout split with the placeholder terms
//     and itself as controller;
//   - Recoup.createRecoup creates one split per tranche that has more than
//     one recipient, with the tranche's recipients, allocations, controller
//     and distributor fee, all in its calldata;
//   - DiversifierFactory.createDiversifier creates one split without a
//     distributor fee, controlled by the pass-through wallet it has just
//     created. Its recipients are the accounts in the calldata, or where
//     the calldata gives none the swapper the factory creates for that
//     recipient, sorted by address.
func (r *logRun) factoryTerms(
	ctx context.Context,
	functions *ethereumFunctions,
	transaction *chain.Transaction,
) ([]*splitTerms, error) {
	out := []*splitTerms{placeholderTerms()}

	recoups, _ := embeddedCalls(functions.createRecoup, transaction.Input)
	for _, args := range recoups {
		out = append(out, recoupTerms(args)...)
	}

	diversifiers, _ := embeddedCalls(functions.createDiversifier, transaction.Input)
	if len(diversifiers) == 0 {
		return out, nil
	}

	wallet, swappers, err := r.diversifierParts(ctx)
	if err != nil {
		return nil, err
	}

	for _, args := range diversifiers {
		if terms := diversifierTerms(args, wallet, swappers); terms != nil {
			out = append(out, terms)
		}
	}

	return out, nil
}

// recoupTerms reads the tranches of a createRecoup call:
// (address[] recipients, uint32[] percentAllocations, address controller,
// uint32 distributorFee)[] tranches.
func recoupTerms(args abi.Args) []*splitTerms {
	tranches, err := argList(args, "tranches")
	if err != nil {
		return nil
	}

	out := make([]*splitTerms, 0, len(tranches))

	for _, item := range tranches {
		tranche, err := tupleValue(item, "tranche", 4)
		if err != nil {
			return nil
		}

		terms := &splitTerms{rule: ruleRecoup}

		if terms.accounts, err = addressList(tranche[0], "recipients"); err != nil {
			return nil
		}

		if terms.allocations, err = uintList(tranche[1], "percentAllocations"); err != nil {
			return nil
		}

		if terms.controller, err = addressValue(tranche[2], "controller"); err != nil {
			return nil
		}

		if terms.distributorFee, err = uintValue(tranche[3], "distributorFee"); err != nil {
			return nil
		}

		out = append(out, terms)
	}

	return out
}

// Topics of the events diversifierParts reads; both name the created
// contract in their first indexed argument.
var (
	topicCreateSwapper = abi.Keccak256([]byte("CreateSwapper(address," +
		"(address,bool,address,address,address,uint32,((address,address),uint32)[]))"))
	topicCreatePassThroughWallet = abi.Keccak256(
		[]byte("CreatePassThroughWallet(address,(address,bool,address))"))
	topicCreateSplitEthereum = abi.Keccak256([]byte("CreateSplit(address)"))
)

// diversifierParts reads from the transaction's logs what
// createDiversifier's calldata lacks: the pass-through wallet and the
// swappers the factories have created since the transaction's previous
// CreateSplit, in log order.
func (r *logRun) diversifierParts(ctx context.Context) (wallet []byte, swappers [][]byte, err error) {
	logs, err := r.transactionLogs(ctx)
	if err != nil {
		return nil, nil, err
	}

	contracts := r.txn.Chain()

	for i := range logs {
		log := &logs[i]
		if log.LogIndex >= r.log.LogIndex {
			break
		}

		source, ok := contracts.Source(log.Address)
		if !ok || len(log.Topics) == 0 {
			continue
		}

		switch {
		case source == chain.SourceSplitMain && bytes.Equal(log.Topics[0], topicCreateSplitEthereum):
			wallet, swappers = nil, swappers[:0]
		case source == chain.SourceSwapperFactory && bytes.Equal(log.Topics[0], topicCreateSwapper):
			created, err := topicAddress(log, 1)
			if err != nil {
				return nil, nil, err
			}

			swappers = append(swappers, created)
		case source == chain.SourcePassThroughWalletFactory &&
			bytes.Equal(log.Topics[0], topicCreatePassThroughWallet):
			if wallet, err = topicAddress(log, 1); err != nil {
				return nil, nil, err
			}
		}
	}

	return wallet, swappers, nil
}

// diversifierTerms builds the terms of the split of a createDiversifier
// call: params is (owner, paused, oracleParams, recipientParams[]) and a
// recipient (account, createSwapperParams, percentAllocation).
func diversifierTerms(args abi.Args, wallet []byte, swappers [][]byte) *splitTerms {
	if args.Len() != 1 || wallet == nil {
		return nil
	}

	params, err := tupleValue(args.At(0), "params", 4)
	if err != nil {
		return nil
	}

	recipients, err := sliceValue(params[3], "recipientParams")
	if err != nil {
		return nil
	}

	type share struct {
		account    []byte
		allocation *big.Int
	}

	shares := make([]share, 0, len(recipients))
	created := 0

	for _, item := range recipients {
		recipient, err := tupleValue(item, "recipient", 3)
		if err != nil {
			return nil
		}

		var next share

		if next.account, err = addressValue(recipient[0], "account"); err != nil {
			return nil
		}

		if next.allocation, err = uintValue(recipient[2], "percentAllocation"); err != nil {
			return nil
		}

		if isZeroAddress(next.account) {
			if created >= len(swappers) {
				return nil
			}

			next.account = swappers[created]
			created++
		}

		shares = append(shares, next)
	}

	if created != len(swappers) {
		return nil
	}

	sort.SliceStable(shares, func(i, j int) bool {
		return bytes.Compare(shares[i].account, shares[j].account) < 0
	})

	terms := &splitTerms{
		accounts:       make([][]byte, 0, len(shares)),
		allocations:    make([]*big.Int, 0, len(shares)),
		distributorFee: new(big.Int),
		controller:     wallet,
		rule:           ruleDiversifier,
	}

	for _, item := range shares {
		terms.accounts = append(terms.accounts, item.account)
		terms.allocations = append(terms.allocations, item.allocation)
	}

	return terms
}

// Bounds of arraysWithHash.
const (
	// maxArrayRecipients bounds the length of an array it reads; the
	// largest split of the dump has 2,000 recipients.
	maxArrayRecipients = 5000
	// maxArrayFees bounds the distributor fees it tries besides zero.
	maxArrayFees = 64
	// maxArrayPairs bounds the pairs of arrays it hashes.
	maxArrayPairs = 4096
)

// wordArray is an ABI-encoded array found in an input: its length word and
// that many words.
type wordArray struct {
	offset int
	words  [][]byte
}

// arraysWithHash looks for the accounts and percentAllocations of a
// SplitMain call in the input of a contract that is not known here and
// builds the call from its own arguments (a factory of somebody else that
// takes "address[] recipients, uint32[] shares" in whatever function). It
// takes every ABI-encoded address[] in strictly ascending order and every
// uint32[] of the same length that adds up to PERCENTAGE_SCALE, with a
// distributor fee of zero or any word of the input that can be one, and
// returns the combination whose hash is want. There is no guessing in
// that: a combination with the hash SplitMain keeps is the split's.
func arraysWithHash(input, want []byte) *splitTerms {
	const word = 32

	var accounts, allocations []wordArray

	// Encoded values start at multiples of four bytes: 32-byte words
	// after one or more 4-byte selectors.
	for offset := 0; offset+3*word <= len(input); offset += 4 {
		count, ok := smallWord(input[offset:offset+word], maxArrayRecipients)
		if !ok || count < 2 || offset+word*(1+count) > len(input) {
			continue
		}

		words := make([][]byte, 0, count)
		for i := 1; i <= count; i++ {
			words = append(words, input[offset+word*i:offset+word*(i+1)])
		}

		if ascendingAddresses(words) {
			accounts = append(accounts, wordArray{offset: offset, words: words})
		}

		if fullAllocations(words) {
			allocations = append(allocations, wordArray{offset: offset, words: words})
		}
	}

	if len(accounts) == 0 || len(allocations) == 0 {
		return nil
	}

	fees := []*big.Int{new(big.Int)}
	seen := map[uint64]struct{}{0: {}}

	for offset := 0; offset+word <= len(input) && len(fees) <= maxArrayFees; offset += 4 {
		fee, ok := smallWord(input[offset:offset+word], int(maxDistributorFee.Int64()))
		if _, known := seen[uint64(fee)]; ok && !known {
			seen[uint64(fee)] = struct{}{}
			fees = append(fees, big.NewInt(int64(fee)))
		}
	}

	pairs := 0

	for _, accountArray := range accounts {
		for _, allocationArray := range allocations {
			if len(accountArray.words) != len(allocationArray.words) {
				continue
			}

			if pairs++; pairs > maxArrayPairs {
				return nil
			}

			terms := &splitTerms{
				accounts:    make([][]byte, 0, len(accountArray.words)),
				allocations: make([]*big.Int, 0, len(allocationArray.words)),
			}

			for i := range accountArray.words {
				terms.accounts = append(terms.accounts, accountArray.words[i][12:])
				terms.allocations = append(terms.allocations,
					new(big.Int).SetBytes(allocationArray.words[i]))
			}

			for _, fee := range fees {
				terms.distributorFee = fee

				if bytes.Equal(terms.hash(), want) {
					return terms
				}
			}
		}
	}

	return nil
}

// smallWord reads a 32-byte word as a number of at most limit.
func smallWord(word []byte, limit int) (int, bool) {
	if !allZeroBytes(word[:24]) {
		return 0, false
	}

	value := binary.BigEndian.Uint64(word[24:])
	if value > uint64(limit) {
		return 0, false
	}

	return int(value), true
}

func allZeroBytes(data []byte) bool {
	for _, b := range data {
		if b != 0 {
			return false
		}
	}

	return true
}

// ascendingAddresses reports whether words are addresses in strictly
// ascending order.
func ascendingAddresses(words [][]byte) bool {
	for i, word := range words {
		if !allZeroBytes(word[:12]) {
			return false
		}

		if i > 0 && bytes.Compare(words[i-1], word) >= 0 {
			return false
		}
	}

	return true
}

// fullAllocations reports whether words are allocations above zero that add
// up to PERCENTAGE_SCALE.
func fullAllocations(words [][]byte) bool {
	sum := 0
	scale := int(percentageScale.Int64())

	for _, word := range words {
		value, ok := smallWord(word, scale)
		if !ok || value == 0 {
			return false
		}

		if sum += value; sum > scale {
			return false
		}
	}

	return sum == scale
}

// distributeCaller is call.from of a distributeETH, distributeERC20,
// updateAndDistributeETH or updateAndDistributeERC20 call: the account the
// subgraph credits with the distributor's fee when the call names none. It
// is known if the call is the transaction itself, and then it is the
// transaction's sender. Where a contract made the call the result is nil
// and nobody is credited, as on the chains whose events the handlers read
// (helpers.ts: "if address is zero, dont give to any account").
func distributeCaller(transaction *chain.Transaction, splitMain, splitAddress, token []byte) []byte {
	if !bytes.Equal(transaction.To, splitMain) {
		return nil
	}

	functions, err := loadEthereumFunctions()
	if err != nil {
		return nil
	}

	candidates := []*abi.Function{functions.distributeERC20, functions.updateAndDistributeERC20}
	if isZeroAddress(token) {
		candidates = []*abi.Function{functions.distributeETH, functions.updateAndDistributeETH}
	}

	for _, function := range candidates {
		if !bytes.HasPrefix(transaction.Input, function.Selector) {
			continue
		}

		args, err := function.DecodeInput(transaction.Input[len(function.Selector):])
		if err != nil {
			return nil
		}

		if called, err := argAddress(args, "split"); err != nil || !bytes.Equal(called, splitAddress) {
			return nil
		}

		if !isZeroAddress(token) {
			if called, err := argAddress(args, "token"); err != nil || !bytes.Equal(called, token) {
				return nil
			}
		}

		return transaction.From
	}

	return nil
}

// withdrawETHRequested tells whether the withdraw call behind a Withdrawal
// event with an ETH amount of zero asked for ETH (its withdrawETH input):
// SplitMain emits zero both when it was not asked and when the balance was
// exactly 1. The answer is in the calldata of withdraw(account,
// withdrawETH, tokens), which is the transaction's input or embedded in it;
// earlier is the number of earlier Withdrawal events of the account in the
// transaction, and picks among several calls for the account. If the
// calldata is not in the input (a contract built the call) the answer is
// no.
func (r *logRun) withdrawETHRequested(
	ctx context.Context,
	accountAddress []byte,
	tokens [][]byte,
	earlier int,
) (bool, error) {
	transaction, err := r.transaction(ctx)
	if err != nil {
		return false, err
	}

	functions, err := loadEthereumFunctions()
	if err != nil {
		return false, err
	}

	calls, _ := embeddedCalls(functions.withdraw, transaction.Input)
	matching := make([]bool, 0, 1)

	for _, args := range calls {
		called, err := argAddress(args, "account")
		if err != nil || !bytes.Equal(called, accountAddress) {
			continue
		}

		calledTokens, err := argAddressList(args, "tokens")
		if err != nil || len(calledTokens) != len(tokens) {
			continue
		}

		same := true
		for i := range tokens {
			same = same && bytes.Equal(calledTokens[i], tokens[i])
		}

		withdrawETH, err := argUint(args, "withdrawETH")
		if err != nil || !same {
			continue
		}

		matching = append(matching, withdrawETH.Sign() != 0)
	}

	if len(matching) == 0 {
		return false, nil
	}

	return matching[min(earlier, len(matching)-1)], nil
}
