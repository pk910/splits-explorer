package protocol

import (
	"bytes"
	"context"
	"fmt"
	"math/big"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// This file is the port of ethereum.mapping.ts: Splits v1 (SplitMain) on
// Ethereum mainnet, the one chain whose CreateSplit and UpdateSplit events
// carry no recipients (chain.FeatureEthereum).
//
// The subgraph splits the work between event handlers and call handlers
// there. An event handler saves the event; the handler of the call that
// emitted it (createSplit, updateSplit, updateAndDistributeETH,
// updateAndDistributeERC20, distributeETH, distributeERC20, withdraw) does
// the rest: the split and its recipients, the accounting. The indexer has no
// call traces: the providers in use do not offer them. Each handler here does both halves when the
// event arrives, and takes what the call handler read from the call's inputs
// from elsewhere: the recipients through the ladder of
// ethereum_recipients.go, the rest from the event and the transaction.
//
// graph-node runs the call handlers of a transaction after all its event
// handlers. Doing both halves at the event's place in the log order gives
// the same store except where an event handler of the same transaction
// looked at something a call handler wrote later. Those places are kept as
// the subgraph had them:
//
//   - a split created in the transaction did not exist yet for the event
//     handlers: a distribution of it in the same transaction is saved on the
//     split even if a liquid split controls it (distributeEthereum), a
//     Recoup created in the transaction does not mark it
//     (setSplitParentRecoup) and a CreateLiquidSplit that names it is
//     skipped (handleCreateLiquidSplit);
//   - a call handler found its event by searching the transaction's events
//     for the first one of the same split (and token), or of the same
//     account. If a transaction sets a split twice, distributes the same
//     token of a split twice or withdraws for an account twice, every call
//     handler found the first event: it used that event's log index and
//     amounts. ethereumTx keeps what is needed to do the same.
//
// Two things are not kept, because nothing shows them here without traces:
// the handler of a call whose effects a reverted parent call undid still ran
// in the subgraph (and found the event of another call, or none), and
// _updateSplit decided whether to save recipient events from the split's
// controller as it was after all events of the transaction, where this file
// uses the controller as it is when the event arrives.
//
// Where the subgraph would stop for good because an event handler needs a
// split that a call handler of the same transaction creates (a control
// transfer of a split in the transaction that creates it), the handlers here
// find the split and go on.

const abiEthereumSplitMain = "ethereum.SplitMain"

// ethereumRoutes returns the dispatch rows of ethereum.mapping.ts. They replace the rows of polygon.mapping.ts on chains
// with chain.FeatureEthereum.
func ethereumRoutes() []route {
	row := func(signature string, apply applyFunc) route {
		return route{
			source: chain.SourceSplitMain, abi: abiEthereumSplitMain, signature: signature,
			only: chain.FeatureEthereum, apply: apply,
		}
	}

	return []route{
		row("CreateSplit(address)", handleCreateSplitEthereum),
		row("UpdateSplit(address)", handleUpdateSplitEthereum),
		row("DistributeETH(address,uint256,address)", handleDistributeETHEthereum),
		row("DistributeERC20(address,address,uint256,address)", handleDistributeERC20Ethereum),
		row("Withdrawal(address,uint256,address[],uint256[])", handleWithdrawalEthereum),
		// The three control transfer handlers are the same in both
		// mappings.
		row("InitiateControlTransfer(address,address)", handleInitiateControlTransfer),
		row("CancelControlTransfer(address)", handleCancelControlTransfer),
		row("ControlTransfer(address,address,address)", handleControlTransfer),
	}
}

// scratchEthereum is the scratch key of a transaction's ethereumTx.
const scratchEthereum = "ethereumSplitMain"

// ethereumTx is what the handlers of this file keep about one transaction:
// the part of the subgraph's Transaction entity and of its events that the
// call handlers read back.
type ethereumTx struct {
	// setSplits holds, per split, the transaction's setSplitEvents.
	setSplits map[string]*setSplitSeen
	// creates counts the CreateSplit events handled so far.
	creates int
	// distributions holds the first distributionEvent per split and token.
	distributions map[string]*distributionSeen
	// withdrawals holds, per account, the transaction's Withdrawal events.
	withdrawals map[string][]*withdrawalSeen
	// saved holds the ids of the events saved so far. A call handler that
	// saves an id again overwrote the entity in the subgraph; here the
	// first one stays, because an event that is emitted cannot be changed.
	saved map[string]struct{}
	// calls are the SplitMain calls found in the transaction's input.
	calls       []inputCall
	callsParsed bool
	// recoveries records how the recipients of each CreateSplit and
	// UpdateSplit event were found, in log order.
	recoveries []splitRecovery
}

// setSplitSeen is _getSetSplitEvent's answer for a split: the log index of
// the transaction's first setSplitEvent of the split, and how many
// UpdateSplit events of it have been handled.
type setSplitSeen struct {
	logIndex uint64
	updates  int
}

// distributionSeen is _getDistributionEvent's answer: the transaction's
// first distributionEvent of a split and token.
type distributionSeen struct {
	logIndex uint64
	amount   *big.Int
}

// withdrawalSeen is one withdrawalEvent with its tokenWithdrawalEvents.
type withdrawalSeen struct {
	eth    *big.Int
	tokens map[string]*big.Int
}

// splitRecovery says how the recipients of one event were found.
type splitRecovery struct {
	split    []byte
	logIndex uint64
	rung     recoveryRung
	// rule names the rule of rung 3 that applied.
	rule     string
	verified bool
}

// ethereumTx returns the state of the log's transaction.
func (r *logRun) ethereumTx() *ethereumTx {
	scratch := r.txn.Tx(r.log.TxHash)

	if scratch != nil {
		if stored, ok := scratch.Get(scratchEthereum); ok {
			if state, ok := stored.(*ethereumTx); ok {
				return state
			}
		}
	}

	state := &ethereumTx{
		setSplits:     make(map[string]*setSplitSeen, 1),
		distributions: make(map[string]*distributionSeen, 1),
		withdrawals:   make(map[string][]*withdrawalSeen, 1),
		saved:         make(map[string]struct{}, 8),
	}

	if scratch != nil {
		scratch.Set(scratchEthereum, state)
	}

	return state
}

// callRun returns the run a call handler works in: the log's own run if the
// call handler found this log's event, and otherwise a run that stands at
// the log index of the event it found, with an event set of its own.
func (r *logRun) callRun(logIndex uint64) *logRun {
	if logIndex == r.log.LogIndex {
		return r
	}

	log := *r.log
	log.LogIndex = logIndex

	return newLogRun(r.txn, &log)
}

// finishCall ends the call handler's half: the events of a call run that is
// not the log's own are taken over, unless the transaction has saved their
// id before, and every event of the log is remembered as saved.
//
// An event taken over this way belongs to an upstream event of an earlier
// log, which is emitted already: it carries the upstream event's id but no
// copy of it, and the upstream event does not list it among its children.
func (r *logRun) finishCall(state *ethereumTx, call *logRun) {
	if call != r {
		for _, event := range call.events.order {
			if _, known := state.saved[event.id]; !known {
				r.events.save(event)
			}
		}
	}

	for _, event := range r.events.order {
		state.saved[event.id] = struct{}{}
	}
}

// handleCreateSplitEthereum is handleCreateSplit of ethereum.mapping.ts
// followed by handleCreateSplitCall.
//
// CreateSplit(address indexed split).
func handleCreateSplitEthereum(ctx context.Context, r *logRun, args abi.Args) error {
	splitAddress, err := argAddress(args, "split")
	if err != nil {
		return err
	}

	r.saveSetSplitEvent(splitAddress, "create")

	state := r.ethereumTx()
	ordinal := state.creates
	state.creates++

	// _getSetSplitEvent: the first setSplitEvent of the split. SplitMain
	// creates an address once, so that is this log's.
	seen, ok := state.setSplits[string(splitAddress)]
	if !ok {
		seen = &setSplitSeen{logIndex: r.log.LogIndex}
		state.setSplits[string(splitAddress)] = seen
	}

	terms, err := r.recoverSplitTerms(ctx, state, splitAddress, nil, ordinal)
	if err != nil {
		return err
	}

	call := r.callRun(seen.logIndex)

	if err := call.createSplitByCall(ctx, splitAddress, terms); err != nil {
		return err
	}

	r.finishCall(state, call)

	// The event handlers of this transaction did not see the split.
	r.noteSplitCreatedByCall(splitAddress)

	return nil
}

// createSplitByCall is handleCreateSplitCall of ethereum.mapping.ts with the
// call's inputs in terms. Without terms the split is stored with
// recipients_unknown and no recipients.
func (r *logRun) createSplitByCall(
	ctx context.Context,
	splitAddress []byte,
	terms *splitTerms,
) error {
	split := &spxpb.Split{
		PendingController: zeroAddress,
		Direction:         spxpb.DistributeDirection_DISTRIBUTE_DIRECTION_PULL,
		Creator:           zeroAddress,
	}

	var (
		accounts    [][]byte
		allocations []*big.Int
	)

	if terms != nil {
		split.Controller = terms.controller
		split.DistributorFee = account.AmountBytes(terms.distributorFee)
		accounts, allocations = terms.accounts, terms.allocations
	} else {
		// The controller was an input of the call too. SplitMain still
		// knows it; the distributor fee it keeps only inside the hash.
		controller, err := r.readSplitController(ctx, splitAddress)
		if err != nil {
			return err
		}

		split.Controller = controller
		split.RecipientsUnknown = true
	}

	err := r.createAccount(ctx, split.GetController(), spxpb.AccountType_ACCOUNT_TYPE_USER)
	if err != nil {
		return err
	}

	if err := r.createAccount(ctx, splitAddress, spxpb.AccountType_ACCOUNT_TYPE_SPLIT); err != nil {
		return err
	}

	// A v1 split emits nothing itself and is not followed; it is a
	// contract of the registry all the same.
	err = r.trackContract(ctx, splitAddress, chain.KindUnknown,
		spxpb.AccountType_ACCOUNT_TYPE_SPLIT)
	if err != nil {
		return err
	}

	previous, err := r.splitRecord(ctx, splitAddress)
	if err != nil {
		return err
	}

	err = r.setRecipients(ctx, splitAddress, split, accounts, allocations, recipientHooks{
		before: func(accountAddress []byte) error {
			return r.createAccount(ctx, accountAddress, spxpb.AccountType_ACCOUNT_TYPE_USER)
		},
		added: func(recipient *spxpb.Recipient) {
			r.saveSplitRecipientAddedEvent(splitAddress, recipient, percentageScale)
		},
	})
	if err != nil {
		return err
	}

	// The call handler ran after every event of the transaction. The one
	// liquid split whose creation shares a transaction with its split's and
	// that the subgraph stores, the factory's clone, is announced before
	// the split is created, so it is here already.
	liquid, err := r.isLiquidSplit(ctx, split.GetController())
	if err != nil {
		return err
	}

	if liquid {
		split.Parent = spxpb.ParentEntityType_PARENT_ENTITY_TYPE_LIQUID_SPLIT
	}

	return r.saveSplit(ctx, splitAddress, previous, split)
}

// handleUpdateSplitEthereum is handleUpdateSplit of ethereum.mapping.ts
// followed by _updateSplit, which the handlers of the calls updateSplit,
// updateAndDistributeETH and updateAndDistributeERC20 share. (The
// distribution of the latter two has its own event and is handled there.)
//
// UpdateSplit(address indexed split).
func handleUpdateSplitEthereum(ctx context.Context, r *logRun, args abi.Args) error {
	splitAddress, err := argAddress(args, "split")
	if err != nil {
		return err
	}

	r.saveSetSplitEvent(splitAddress, "update")

	state := r.ethereumTx()

	// _getSetSplitEvent: the first setSplitEvent of the split in the
	// transaction, which is not this log's if the transaction sets the
	// split more than once.
	seen, ok := state.setSplits[string(splitAddress)]
	if !ok {
		seen = &setSplitSeen{logIndex: r.log.LogIndex}
		state.setSplits[string(splitAddress)] = seen
	}

	ordinal := seen.updates
	seen.updates++

	previous, err := r.getSplit(ctx, splitAddress)
	if err != nil {
		return err
	}

	terms, err := r.recoverSplitTerms(ctx, state, splitAddress, previous, ordinal)
	if err != nil {
		return err
	}

	call := r.callRun(seen.logIndex)

	if err := call.updateSplitByCall(ctx, splitAddress, previous, terms); err != nil {
		return err
	}

	r.finishCall(state, call)

	return nil
}

// updateSplitByCall is _updateSplit of ethereum.mapping.ts with the call's
// inputs in terms. Without terms the split loses its recipients and is
// stored with recipients_unknown: the old ones are no longer the split's.
func (r *logRun) updateSplitByCall(
	ctx context.Context,
	splitAddress []byte,
	previous *spxpb.Split,
	terms *splitTerms,
) error {
	if err := r.updateAccount(ctx, splitAddress); err != nil {
		return err
	}

	split, err := cloneSplit(previous)
	if err != nil {
		return err
	}

	if terms == nil {
		split.RecipientsUnknown = true

		err := r.setRecipients(ctx, splitAddress, split, nil, nil, recipientHooks{})
		if err != nil {
			return err
		}

		return r.saveSplit(ctx, splitAddress, previous, split)
	}

	split.DistributorFee = account.AmountBytes(terms.distributorFee)
	split.RecipientsUnknown = false

	// A split downstream of a liquid split gets no recipient events.
	eventsAccount, err := r.getAccountIDForSplitEvents(ctx, splitAddress)
	if err != nil {
		return err
	}

	hooks := recipientHooks{
		before: func(accountAddress []byte) error {
			return r.createAccount(ctx, accountAddress, spxpb.AccountType_ACCOUNT_TYPE_USER)
		},
	}

	if bytes.Equal(eventsAccount, splitAddress) {
		hooks.added = func(recipient *spxpb.Recipient) {
			r.saveSplitRecipientAddedEvent(splitAddress, recipient, percentageScale)
		}
		hooks.removed = func(recipient *spxpb.Recipient) {
			r.saveSplitRecipientRemovedEvent(splitAddress, recipient)
		}
	}

	err = r.setRecipients(ctx, splitAddress, split, terms.accounts, terms.allocations, hooks)
	if err != nil {
		return err
	}

	return r.saveSplit(ctx, splitAddress, previous, split)
}

// handleDistributeETHEthereum is handleDistributeETH of ethereum.mapping.ts
// followed by the distribution of handleDistributeETHCall or
// handleUpdateAndDistributeETHCall.
//
// DistributeETH(address indexed split, uint256 amount,
// address indexed distributorAddress).
func handleDistributeETHEthereum(ctx context.Context, r *logRun, args abi.Args) error {
	return distributeEthereum(ctx, r, args, zeroAddress)
}

// handleDistributeERC20Ethereum is handleDistributeERC20 of
// ethereum.mapping.ts followed by the distribution of
// handleDistributeERC20Call or handleUpdateAndDistributeERC20Call.
//
// DistributeERC20(address indexed split, address indexed token,
// uint256 amount, address indexed distributorAddress).
func handleDistributeERC20Ethereum(ctx context.Context, r *logRun, args abi.Args) error {
	token, err := argAddress(args, "token")
	if err != nil {
		return err
	}

	return distributeEthereum(ctx, r, args, token)
}

func distributeEthereum(ctx context.Context, r *logRun, args abi.Args, token []byte) error {
	splitAddress, err := argAddress(args, "split")
	if err != nil {
		return err
	}

	amount, err := argUint(args, "amount")
	if err != nil {
		return err
	}

	// SplitMain emits the distributorAddress argument of the call as it
	// came, the zero address included.
	distributor, err := argAddress(args, "distributorAddress")
	if err != nil {
		return err
	}

	transaction, err := r.transaction(ctx)
	if err != nil {
		return err
	}

	// The event handler. A split created in this transaction did not exist
	// for it, and the event went to the split itself.
	eventsAccount := splitAddress

	existing, err := r.splitRecord(ctx, splitAddress)
	if err != nil {
		return err
	}

	if existing != nil && !r.splitCreatedByCall(splitAddress) {
		if eventsAccount, err = r.getAccountIDForSplitEvents(ctx, splitAddress); err != nil {
			return err
		}
	}

	// The event names the sender of the transaction as distributor, not
	// the event's argument.
	r.saveDistributeEventOn(eventsAccount, splitAddress, token, amount, transaction.From)

	// The call handler.
	splitMain := r.log.Address
	if err := r.getBasicContract(ctx, splitMain); err != nil {
		return err
	}

	// _getDistributionEvent: the transaction's first distributionEvent of
	// the split and token, whose amount and log index every call handler
	// used.
	state := r.ethereumTx()
	key := string(splitAddress) + string(token)

	first, ok := state.distributions[key]
	if !ok {
		first = &distributionSeen{logIndex: r.log.LogIndex, amount: amount}
		state.distributions[key] = first
	}

	// "call.inputs.distributorAddress != Address.zero() ? ... : call.from".
	if isZeroAddress(distributor) {
		distributor = distributeCaller(transaction, splitMain, splitAddress, token)
	}

	call := r.callRun(first.logIndex)

	err = call.distributeSplit(ctx, splitMain, splitAddress, token, first.amount, distributor)
	if err != nil {
		return err
	}

	r.finishCall(state, call)

	return nil
}

// handleWithdrawalEthereum is handleWithdrawal of ethereum.mapping.ts
// followed by handleWithdrawCall.
//
// Withdrawal(address indexed account, uint256 ethAmount, address[] tokens,
// uint256[] tokenAmounts).
func handleWithdrawalEthereum(ctx context.Context, r *logRun, args abi.Args) error {
	accountAddress, err := argAddress(args, "account")
	if err != nil {
		return err
	}

	ethAmount, err := argUint(args, "ethAmount")
	if err != nil {
		return err
	}

	tokens, err := argAddressList(args, "tokens")
	if err != nil {
		return err
	}

	tokenAmounts, err := argUintList(args, "tokenAmounts")
	if err != nil {
		return err
	}

	if len(tokens) != len(tokenAmounts) {
		return fmt.Errorf("protocol: withdrawal of %s: %d tokens but %d amounts",
			hexAddress(accountAddress), len(tokens), len(tokenAmounts))
	}

	// The event handler. The original tests "if (ethAmount)", which is true
	// for every BigInt, zero included: the ETH entry is always written.
	withdrawalEventID := r.saveWithdrawalEvent(accountAddress)
	r.handleTokenWithdrawalEvent(withdrawalEventID, zeroAddress, ethAmount, accountAddress)

	// A token listed twice has one tokenWithdrawalEvent, the last one.
	seen := &withdrawalSeen{eth: ethAmount, tokens: make(map[string]*big.Int, len(tokens))}

	for i, token := range tokens {
		r.handleTokenWithdrawalEvent(withdrawalEventID, token, tokenAmounts[i], accountAddress)
		seen.tokens[string(token)] = tokenAmounts[i]
	}

	// The call handler.
	splitMain := r.log.Address
	if err := r.getBasicContract(ctx, splitMain); err != nil {
		return err
	}

	state := r.ethereumTx()
	earlier := len(state.withdrawals[string(accountAddress)])
	state.withdrawals[string(accountAddress)] = append(
		state.withdrawals[string(accountAddress)], seen)
	events := state.withdrawals[string(accountAddress)]

	// "if (withdrawEth != ZERO)": the call's withdrawETH input. An amount
	// above zero proves it; a zero amount is also what a withdrawal of a
	// balance of exactly 1 emits, and then only the call's input tells.
	withdrawETH := ethAmount.Sign() != 0
	if !withdrawETH {
		if withdrawETH, err = r.withdrawETHRequested(ctx, accountAddress, tokens, earlier); err != nil {
			return err
		}
	}

	// _getWithdrawEvent returns the first withdrawalEvent of the account
	// in the transaction; its ETH entry always exists.
	if withdrawETH {
		err := r.handleTokenWithdrawal(ctx, splitMain, accountAddress, zeroAddress, events[0].eth)
		if err != nil {
			return err
		}
	}

	// A token's amount comes from that first event too, or else
	// (_getTokenWithdrawalEvent) from the first event that has the token.
	for _, token := range tokens {
		for _, event := range events {
			amount, ok := event.tokens[string(token)]
			if !ok {
				continue
			}

			err := r.handleTokenWithdrawal(ctx, splitMain, accountAddress, token, amount)
			if err != nil {
				return err
			}

			break
		}
	}

	r.finishCall(state, r)

	return nil
}
