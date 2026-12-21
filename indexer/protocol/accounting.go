package protocol

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strconv"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// This file is the port of the accounting core of the subgraph's helpers.ts.
// Function names follow the original so that the two can be read side by
// side.

// Errors of the handlers. The subgraph throws in these situations, which
// stops its indexing; a handler returns the error and changes nothing more.
var (
	// ErrContractToContract is createAccount's "Cannot convert contract to
	// another contract".
	ErrContractToContract = errors.New("protocol: cannot convert contract to another contract")
	// ErrNoSplit is getSplit's "Split must exist".
	ErrNoSplit = errors.New("protocol: split must exist")
	// ErrNoAccount is returned where the subgraph dereferences an Account
	// entity that does not exist (updateAccount).
	ErrNoAccount = errors.New("protocol: account must exist")
)

var (
	// percentageScale is PERCENTAGE_SCALE of helpers.ts.
	percentageScale = big.NewInt(1_000_000)
	bigOne          = big.NewInt(1)
	zeroAddress     = make([]byte, 20)
)

// isZeroAddress reports whether an address is the zero address. An address
// field that was never set counts as zero.
func isZeroAddress(address []byte) bool {
	return len(address) == 0 || bytes.Equal(address, zeroAddress)
}

// logRun is the handling of one log: what the subgraph's handler gets as
// "event", plus the events it saves.
type logRun struct {
	txn Txn
	log *chain.Log
	// txHash is event.transaction.hash.toHexString().
	txHash string
	// logIdx is event.logIndex.toString().
	logIdx string
	events eventSet
}

func newLogRun(txn Txn, log *chain.Log) *logRun {
	return &logRun{
		txn:    txn,
		log:    log,
		txHash: hexAddress(log.TxHash),
		logIdx: strconv.FormatUint(log.LogIndex, 10),
	}
}

// file returns the batch's file of an address.
func (r *logRun) file(ctx context.Context, address []byte) (*account.File, error) {
	file, err := r.txn.Account(ctx, address)
	if err != nil {
		return nil, fmt.Errorf("protocol: account %s: %w", hexAddress(address), err)
	}

	return file, nil
}

// newEvent starts an AccountEvent entity: id, type, account and the fields
// every handler sets from the log (timestamp, logIndex, transaction).
func (r *logRun) newEvent(
	typ spxpb.AccountEventType,
	id string,
	accountAddress []byte,
) *pendingEvent {
	event := &spxpb.Event{
		Type:      typ,
		Block:     r.log.Block,
		Timestamp: r.log.Timestamp,
		LogIndex:  r.log.LogIndex,
	}
	event.SetID(id)

	return &pendingEvent{
		id:      id,
		account: append([]byte(nil), accountAddress...),
		event:   event,
	}
}

// Scratch keys under which the event ids of a transaction are kept
// (Transaction.setSplitEvents, .distributionEvents and .withdrawEvents of
// the subgraph schema). The values are []string.
const (
	ScratchSetSplitEvents     = "setSplitEvents"
	ScratchDistributionEvents = "distributionEvents"
	ScratchWithdrawEvents     = "withdrawEvents"
)

// noteTransactionEvent appends an event id to one of the transaction's lists.
func (r *logRun) noteTransactionEvent(list, id string) {
	scratch := r.txn.Tx(r.log.TxHash)
	if scratch == nil {
		return
	}

	var ids []string

	if stored, ok := scratch.Get(list); ok {
		if typed, ok := stored.([]string); ok {
			ids = typed
		}
	}

	scratch.Set(list, append(ids, id))
}

// accountRecord is Account.load.
func (r *logRun) accountRecord(ctx context.Context, address []byte) (*spxpb.Account, error) {
	file, err := r.file(ctx, address)
	if err != nil {
		return nil, err
	}

	return file.State().Account(), nil
}

// createAccount is createAccount of helpers.ts. An address first seen as a
// user may later become a contract (CREATE2); a contract keeps its type when
// it is seen as a user; a contract becoming another contract is an error.
func (r *logRun) createAccount(
	ctx context.Context,
	address []byte,
	typ spxpb.AccountType,
) error {
	file, err := r.file(ctx, address)
	if err != nil {
		return err
	}

	current := file.State().Account()
	if current == nil {
		file.SetAccount(&spxpb.Account{
			Type:           typ,
			CreatedBlock:   r.log.Block,
			LatestBlock:    r.log.Block,
			LatestActivity: r.log.Timestamp,
		})

		return nil
	}

	if current.GetType() == typ || typ == spxpb.AccountType_ACCOUNT_TYPE_USER {
		return nil
	}

	if current.GetType() != spxpb.AccountType_ACCOUNT_TYPE_USER {
		return fmt.Errorf("%w: %s is %s, not %s", ErrContractToContract,
			hexAddress(address), current.GetType().SubgraphName(), typ.SubgraphName())
	}

	file.SetAccount(&spxpb.Account{
		Type:           typ,
		CreatedBlock:   current.GetCreatedBlock(),
		LatestBlock:    r.log.Block,
		LatestActivity: r.log.Timestamp,
	})

	return nil
}

// trackContract records a contract account in the chain's contract registry
// and, if it has a kind, has it followed from now on (the subgraph's
// "Template.create(address)").
//
// The subgraph has no registry. The importer builds one from the accounts
// table, every account that is not a user with the block its account was
// created in, and the handlers keep it the same way, so that a store built
// from the chain has the registry of a store built from the dump. That
// includes contracts nobody follows, like the splits of v1 (kind unknown).
func (r *logRun) trackContract(
	ctx context.Context,
	address []byte,
	kind chain.Kind,
	typ spxpb.AccountType,
) error {
	current, err := r.accountRecord(ctx, address)
	if err != nil {
		return err
	}

	createdBlock := r.log.Block
	if current != nil {
		createdBlock = current.GetCreatedBlock()
	}

	err = r.txn.Track(chain.NewContract{Address: address, Kind: kind}, typ, createdBlock)
	if err != nil {
		return fmt.Errorf("protocol: track %s: %w", hexAddress(address), err)
	}

	return nil
}

// updateAccount is updateAccount of helpers.ts: latestBlock and
// latestActivity only move forward.
func (r *logRun) updateAccount(ctx context.Context, address []byte) error {
	file, err := r.file(ctx, address)
	if err != nil {
		return err
	}

	current := file.State().Account()
	if current == nil {
		return fmt.Errorf("%w: %s", ErrNoAccount, hexAddress(address))
	}

	if r.log.Block > current.GetLatestBlock() {
		file.SetAccount(&spxpb.Account{
			Type:           current.GetType(),
			CreatedBlock:   current.GetCreatedBlock(),
			LatestBlock:    r.log.Block,
			LatestActivity: r.log.Timestamp,
		})
	}

	return nil
}

// createAndUpdateAccount is createAndUpdateAccount of helpers.ts.
func (r *logRun) createAndUpdateAccount(ctx context.Context, address []byte) error {
	current, err := r.accountRecord(ctx, address)
	if err != nil {
		return err
	}

	if current == nil {
		return r.createAccount(ctx, address, spxpb.AccountType_ACCOUNT_TYPE_USER)
	}

	return r.updateAccount(ctx, address)
}

// addAmount adds a signed delta to one token amount of an account. The
// arithmetic is signed like the subgraph's: a balance may go below zero (the
// zero address's balance in the warehouse does, with every deposit).
func (r *logRun) addAmount(
	ctx context.Context,
	kind spxpb.TokenAmountKind,
	contract, accountAddress, token []byte,
	delta *big.Int,
) error {
	file, err := r.file(ctx, accountAddress)
	if err != nil {
		return err
	}

	file.AddAmount(kind, contract, token, delta)

	return nil
}

// setContractTokenBalance is setContractTokenBalance of helpers.ts.
func (r *logRun) setContractTokenBalance(
	ctx context.Context,
	contract, accountAddress, token []byte,
	amount *big.Int,
) error {
	file, err := r.file(ctx, accountAddress)
	if err != nil {
		return err
	}

	file.SetAmount(spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_BALANCE, contract, token, amount)

	return nil
}

// updateContractTokenBalance is updateContractTokenBalance of helpers.ts
// with the sign of MathOP folded into delta.
func (r *logRun) updateContractTokenBalance(
	ctx context.Context,
	contract, accountAddress, token []byte,
	delta *big.Int,
) error {
	return r.addAmount(ctx, spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_BALANCE,
		contract, accountAddress, token, delta)
}

// addContractEarnings is addContractEarnings of helpers.ts.
func (r *logRun) addContractEarnings(
	ctx context.Context,
	contract, accountAddress, token []byte,
	amount *big.Int,
) error {
	return r.addAmount(ctx, spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_EARNINGS,
		contract, accountAddress, token, amount)
}

// addContractWithdrawals is addContractWithdrawals of helpers.ts.
func (r *logRun) addContractWithdrawals(
	ctx context.Context,
	contract, accountAddress, token []byte,
	amount *big.Int,
) error {
	return r.addAmount(ctx, spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_WITHDRAWN,
		contract, accountAddress, token, amount)
}

// addContractDeposits is addContractDeposits of helpers.ts.
func (r *logRun) addContractDeposits(
	ctx context.Context,
	contract, accountAddress, token []byte,
	amount *big.Int,
) error {
	return r.addAmount(ctx, spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_DEPOSITED,
		contract, accountAddress, token, amount)
}

// updateDistributionAmount is updateDistributionAmount of helpers.ts
// (entity TokenDistribution, which has no contract).
func (r *logRun) updateDistributionAmount(
	ctx context.Context,
	accountAddress, token []byte,
	amount *big.Int,
) error {
	return r.addAmount(ctx, spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_DISTRIBUTED,
		nil, accountAddress, token, amount)
}

// updateTokenBalanceForSplitRecipients is the function of that name in
// helpers.ts: credit an account's balance in SplitMain and, unless the credit
// is the distributor's incentive, its earnings from the split.
func (r *logRun) updateTokenBalanceForSplitRecipients(
	ctx context.Context,
	contract, split, accountAddress, token []byte,
	amount *big.Int,
	isDistributorIncentive bool,
) error {
	if err := r.updateContractTokenBalance(ctx, contract, accountAddress, token, amount); err != nil {
		return err
	}

	if isDistributorIncentive {
		return nil
	}

	switch amount.Sign() {
	case 1:
		return r.addContractEarnings(ctx, split, accountAddress, token, amount)
	case -1:
		return r.addContractWithdrawals(ctx, contract, accountAddress, token, amount)
	default:
		return nil
	}
}

// getBasicContract is getBasicContract of helpers.ts: the BasicContract
// entity of a fixed contract (SplitMain, SplitsWarehouse) and its account.
func (r *logRun) getBasicContract(ctx context.Context, address []byte) error {
	file, err := r.file(ctx, address)
	if err != nil {
		return err
	}

	if file.State().BasicContract() != nil {
		return nil
	}

	if err := r.createAndUpdateAccount(ctx, address); err != nil {
		return err
	}

	file.Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_BasicContract{
		BasicContract: &spxpb.BasicContract{},
	}})

	return nil
}

// saveToken is saveToken of helpers.ts. The subgraph read symbol() and
// decimals() at the block of the event that first mentioned the token; the
// engine reads them at the latest block when the token is first seen. Both
// values are constants in ordinary ERC-20 contracts. They can differ for a
// token behind a proxy whose implementation changed them in between, and for
// an address that had no code (or reverting code) then and has a token now,
// or the reverse (self-destruct, CREATE2 redeploy).
func (r *logRun) saveToken(ctx context.Context, token []byte) error {
	if _, err := r.txn.Token(ctx, token); err != nil {
		return fmt.Errorf("protocol: token %s: %w", hexAddress(token), err)
	}

	return nil
}

// splitRecord is Split.load.
func (r *logRun) splitRecord(ctx context.Context, split []byte) (*spxpb.Split, error) {
	file, err := r.file(ctx, split)
	if err != nil {
		return nil, err
	}

	return file.State().Split(), nil
}

// getSplit is getSplit of helpers.ts.
func (r *logRun) getSplit(ctx context.Context, split []byte) (*spxpb.Split, error) {
	record, err := r.splitRecord(ctx, split)
	if err != nil {
		return nil, err
	}

	if record == nil {
		return nil, fmt.Errorf("%w: %s", ErrNoSplit, hexAddress(split))
	}

	return record, nil
}

// isLiquidSplit is "LiquidSplit.load(address) != null".
func (r *logRun) isLiquidSplit(ctx context.Context, address []byte) (bool, error) {
	file, err := r.file(ctx, address)
	if err != nil {
		return false, err
	}

	return file.State().LiquidSplit() != nil, nil
}

// getAccountIDForSplitEvents is getAccountIdForSplitEvents of helpers.ts: a
// split downstream of a liquid split has its events saved on the liquid
// split.
func (r *logRun) getAccountIDForSplitEvents(
	ctx context.Context,
	splitAddress []byte,
) ([]byte, error) {
	split, err := r.getSplit(ctx, splitAddress)
	if err != nil {
		return nil, err
	}

	if controller := split.GetController(); !isZeroAddress(controller) {
		liquid, err := r.isLiquidSplit(ctx, controller)
		if err != nil {
			return nil, err
		}

		if liquid {
			return controller, nil
		}
	}

	return splitAddress, nil
}

// recipientID is the id of a SplitRecipient entity.
func recipientID(split []byte, recipient *spxpb.Recipient) string {
	return jointID(hexAddress(split), hexAddress(recipient.GetAccount()),
		strconv.FormatUint(uint64(recipient.GetIdx()), 10))
}

// loadRecipients is split.recipients.load(): the split's recipients in the
// order graph-node returns a derived collection, ascending by entity id.
func loadRecipients(splitAddress []byte, split *spxpb.Split) []*spxpb.Recipient {
	out := append([]*spxpb.Recipient(nil), split.GetRecipients()...)

	sort.SliceStable(out, func(i, j int) bool {
		return recipientID(splitAddress, out[i]) < recipientID(splitAddress, out[j])
	})

	return out
}

func amountOf(encoded []byte) *big.Int {
	return new(big.Int).SetBytes(encoded)
}

func cloneSplit(split *spxpb.Split) (*spxpb.Split, error) {
	clone, ok := proto.Clone(split).(*spxpb.Split)
	if !ok {
		return nil, errors.New("protocol: split clone has the wrong type")
	}

	return clone, nil
}

// splitRowEqual compares the columns of the Split entity itself; recipients
// are entities of their own.
func splitRowEqual(a, b *spxpb.Split) bool {
	return a.GetParent() == b.GetParent() &&
		bytes.Equal(a.GetController(), b.GetController()) &&
		bytes.Equal(a.GetPendingController(), b.GetPendingController()) &&
		bytes.Equal(a.GetDistributorFee(), b.GetDistributorFee()) &&
		a.GetPaused() == b.GetPaused() &&
		a.GetDirection() == b.GetDirection() &&
		bytes.Equal(a.GetCreator(), b.GetCreator()) &&
		(a.Salt == nil) == (b.Salt == nil) &&
		bytes.Equal(a.GetSalt(), b.GetSalt()) &&
		bytes.Equal(a.GetTotalAllocation(), b.GetTotalAllocation()) &&
		a.GetRecipientsUnknown() == b.GetRecipientsUnknown()
}

// saveSplit is split.save(): it stores the split record and keeps the
// reverse lookups in step, CONTROLLER on the controller's (owner's) address
// and PENDING_CONTROLLER on the pending controller's. The zero address means
// "none" and gets no relation.
//
// previous is the split as it was loaded, nil for a new split. Like
// graph-node, which writes no new version of an entity that did not change,
// saveSplit does nothing if neither the split's own columns nor its
// recipients changed. The relations carry the block of the last change of
// the split's own columns in since_block: that is the lower bound of the
// row's block_range in the Postgres dump, which the importer stores there.
func (r *logRun) saveSplit(
	ctx context.Context,
	address []byte,
	previous, next *spxpb.Split,
) error {
	rowChanged := previous == nil || !splitRowEqual(previous, next)
	if !rowChanged && proto.Equal(previous, next) {
		return nil
	}

	file, err := r.file(ctx, address)
	if err != nil {
		return err
	}

	file.SetSplit(next)

	if !rowChanged {
		return nil
	}

	roles := []struct {
		role     spxpb.Role
		old, new []byte
	}{
		{spxpb.Role_ROLE_CONTROLLER, previous.GetController(), next.GetController()},
		{
			spxpb.Role_ROLE_PENDING_CONTROLLER,
			previous.GetPendingController(), next.GetPendingController(),
		},
	}

	for _, change := range roles {
		hadOld := !isZeroAddress(change.old)
		hasNew := !isZeroAddress(change.new)

		if hadOld && (!hasNew || !bytes.Equal(change.old, change.new)) {
			holder, err := r.file(ctx, change.old)
			if err != nil {
				return err
			}

			holder.RemoveRelation(change.role, address, 0, r.log.Block)
		}

		if hasNew {
			holder, err := r.file(ctx, change.new)
			if err != nil {
				return err
			}

			holder.AddRelation(&spxpb.Relation{
				Role: change.role, Contract: address, SinceBlock: r.log.Block,
			})
		}
	}

	return nil
}

// setRecipients replaces the recipients of a split with accounts and
// allocations (index i is recipient idx i) and keeps the RECIPIENT relations
// on the recipients' addresses in step. It is the recipient loop the create
// and update handlers of v1 and v2 share:
//
//   - every new recipient is saved under the id "{split}-{account}-{idx}";
//     before is called for each, ahead of the save;
//   - a recipient whose id did not exist before is reported through added;
//   - an old recipient whose id is not among the new ones is removed and
//     reported through removed, in the order of loadRecipients.
//
// A recipient that is saved again with the same allocation is left alone, so
// its relation keeps the block it was last changed in (graph-node writes no
// new version of an unchanged entity; the importer takes since_block from
// the row's block_range).
func (r *logRun) setRecipients(
	ctx context.Context,
	address []byte,
	split *spxpb.Split,
	accounts [][]byte,
	allocations []*big.Int,
	hooks recipientHooks,
) error {
	if len(accounts) != len(allocations) {
		return fmt.Errorf("protocol: split %s: %d accounts but %d allocations",
			hexAddress(address), len(accounts), len(allocations))
	}

	old := loadRecipients(address, split)
	oldByID := make(map[string]*spxpb.Recipient, len(old))

	for _, recipient := range old {
		oldByID[recipientID(address, recipient)] = recipient
	}

	next := make([]*spxpb.Recipient, 0, len(accounts))
	nextIDs := make(map[string]struct{}, len(accounts))

	for i, accountAddress := range accounts {
		if hooks.before != nil {
			if err := hooks.before(accountAddress); err != nil {
				return err
			}
		}

		recipient := &spxpb.Recipient{
			Account:   append([]byte(nil), accountAddress...),
			Idx:       uint32(i),
			Ownership: account.AmountBytes(allocations[i]),
		}
		id := recipientID(address, recipient)

		next = append(next, recipient)
		nextIDs[id] = struct{}{}

		previous, existed := oldByID[id]
		if !existed || !bytes.Equal(previous.GetOwnership(), recipient.GetOwnership()) {
			file, err := r.file(ctx, accountAddress)
			if err != nil {
				return err
			}

			file.AddRelation(&spxpb.Relation{
				Role:       spxpb.Role_ROLE_RECIPIENT,
				Contract:   address,
				SinceBlock: r.log.Block,
				Idx:        recipient.GetIdx(),
				Ownership:  recipient.GetOwnership(),
			})
		}

		if !existed && hooks.added != nil {
			hooks.added(recipient)
		}
	}

	for _, recipient := range old {
		if _, kept := nextIDs[recipientID(address, recipient)]; kept {
			continue
		}

		if hooks.removed != nil {
			hooks.removed(recipient)
		}

		file, err := r.file(ctx, recipient.GetAccount())
		if err != nil {
			return err
		}

		file.RemoveRelation(spxpb.Role_ROLE_RECIPIENT, address, recipient.GetIdx(), r.log.Block)
	}

	split.Recipients = next

	return nil
}

// recipientHooks are the parts of the recipient loop that differ between
// the handlers.
type recipientHooks struct {
	// before runs for every new recipient's address before it is saved.
	before func(accountAddress []byte) error
	// added runs for a recipient whose id is new.
	added func(recipient *spxpb.Recipient)
	// removed runs for a recipient that is no longer in the split.
	removed func(recipient *spxpb.Recipient)
}

// setSplitEventID is the id of the setSplitEvent of the log.
func (r *logRun) setSplitEventID() string {
	return jointID(prefixSetSplit, r.txHash, r.logIdx)
}

// distributionEventID is the id of the distributionEvent of the log.
func (r *logRun) distributionEventID() string {
	return jointID(prefixDistribution, r.txHash, r.logIdx)
}

// saveSetSplitEvent is saveSetSplitEvent of helpers.ts.
func (r *logRun) saveSetSplitEvent(split []byte, typ string) {
	id := r.setSplitEventID()

	event := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_SET_SPLIT, id, split)
	event.event.SetData(encodeData(pair{"type", typ}))
	r.events.save(event)

	r.noteTransactionEvent(ScratchSetSplitEvents, id)
}

// saveSplitRecipientAddedEvent is saveSplitRecipientAddedEvent of helpers.ts.
func (r *logRun) saveSplitRecipientAddedEvent(
	split []byte,
	recipient *spxpb.Recipient,
	totalAllocation *big.Int,
) {
	idx := strconv.FormatUint(uint64(recipient.GetIdx()), 10)
	id := jointID(prefixAdded, r.setSplitEventID(), hexAddress(recipient.GetAccount()), idx)

	event := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECIPIENT_ADDED,
		id, recipient.GetAccount())
	event.event.UpstreamAccount = split
	event.upstreamID = r.setSplitEventID()
	event.event.SetData(encodeData(
		pair{"ownership", amountOf(recipient.GetOwnership()).String()},
		pair{"totalAllocation", totalAllocation.String()},
		pair{"idx", idx},
	))
	r.events.save(event)
}

// saveSplitRecipientRemovedEvent is saveSplitRecipientRemovedEvent of
// helpers.ts.
func (r *logRun) saveSplitRecipientRemovedEvent(split []byte, recipient *spxpb.Recipient) {
	idx := strconv.FormatUint(uint64(recipient.GetIdx()), 10)
	id := jointID(prefixRemoved, r.setSplitEventID(), hexAddress(recipient.GetAccount()), idx)

	event := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECIPIENT_REMOVED,
		id, recipient.GetAccount())
	event.event.UpstreamAccount = split
	event.upstreamID = r.setSplitEventID()
	event.event.SetData(encodeData(pair{"idx", idx}))
	r.events.save(event)
}

// saveDistributeEvent is saveDistributeEvent of helpers.ts. The event is
// saved on the split, or on the liquid split that controls it.
func (r *logRun) saveDistributeEvent(
	ctx context.Context,
	split, token []byte,
	amount *big.Int,
	distributor []byte,
) error {
	accountAddress := split

	existing, err := r.splitRecord(ctx, split)
	if err != nil {
		return err
	}

	if existing != nil {
		if accountAddress, err = r.getAccountIDForSplitEvents(ctx, split); err != nil {
			return err
		}
	}

	r.saveDistributeEventOn(accountAddress, split, token, amount, distributor)

	return nil
}

// saveDistributeEventOn is the second half of saveDistributeEvent: the
// event itself, saved on the account the first half has chosen.
func (r *logRun) saveDistributeEventOn(
	accountAddress, split, token []byte,
	amount *big.Int,
	distributor []byte,
) {
	id := r.distributionEventID()

	event := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTION, id, accountAddress)
	event.event.UpstreamAccount = split
	event.event.SetData(encodeData(
		pair{"token", hexAddress(token)},
		pair{"amount", amount.String()},
		pair{"distributor", hexAddress(distributor)},
	))
	r.events.save(event)

	r.noteTransactionEvent(ScratchDistributionEvents, id)
}

// saveDistributionShareEvent is saveDistributeDistributionEvent and
// saveReceiveDistributionEvent of helpers.ts, which differ in type and id
// prefix only.
func (r *logRun) saveDistributionShareEvent(
	typ spxpb.AccountEventType,
	prefix string,
	split, accountAddress, token []byte,
	amount *big.Int,
) {
	id := jointID(prefix, r.distributionEventID(), hexAddress(accountAddress))

	event := r.newEvent(typ, id, accountAddress)
	event.event.UpstreamAccount = split
	event.upstreamID = r.distributionEventID()
	event.event.SetData(encodeData(
		pair{"token", hexAddress(token)},
		pair{"amount", amount.String()},
	))
	r.events.save(event)
}

// saveDistributeDistributionEvent is the function of that name in helpers.ts.
func (r *logRun) saveDistributeDistributionEvent(
	split, accountAddress, token []byte,
	amount *big.Int,
) {
	r.saveDistributionShareEvent(
		spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTE_DISTRIBUTION, prefixDistribute,
		split, accountAddress, token, amount)
}

// saveReceiveDistributionEvent is the function of that name in helpers.ts.
func (r *logRun) saveReceiveDistributionEvent(
	split, accountAddress, token []byte,
	amount *big.Int,
) {
	r.saveDistributionShareEvent(
		spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_DISTRIBUTION, prefixReceive,
		split, accountAddress, token, amount)
}

// distributeSplit is distributeSplit of helpers.ts: the accounting of a
// Splits v1 distribution.
func (r *logRun) distributeSplit(
	ctx context.Context,
	splitMain, splitAddress, token []byte,
	amount *big.Int,
	distributor []byte,
) error {
	split, err := r.getSplit(ctx, splitAddress)
	if err != nil {
		return err
	}

	if err := r.saveToken(ctx, token); err != nil {
		return err
	}

	if err := r.setContractTokenBalance(ctx, splitMain, splitAddress, token, bigOne); err != nil {
		return err
	}

	if err := r.addContractWithdrawals(ctx, splitMain, splitAddress, token, amount); err != nil {
		return err
	}

	if err := r.updateDistributionAmount(ctx, splitAddress, token, amount); err != nil {
		return err
	}

	if err := r.updateAccount(ctx, splitAddress); err != nil {
		return err
	}

	// The distributor's fee is taken first; the recipients share the rest.
	amount = new(big.Int).Set(amount)

	if fee := amountOf(split.GetDistributorFee()); fee.Sign() != 0 {
		distributorAmount := new(big.Int).Mul(amount, fee)
		distributorAmount.Quo(distributorAmount, percentageScale)
		amount.Sub(amount, distributorAmount)

		// A zero address means the sender is not known: nobody is credited.
		if !isZeroAddress(distributor) {
			err := r.createAccount(ctx, distributor, spxpb.AccountType_ACCOUNT_TYPE_USER)
			if err != nil {
				return err
			}

			err = r.updateTokenBalanceForSplitRecipients(ctx, splitMain, splitAddress,
				distributor, token, distributorAmount, true)
			if err != nil {
				return err
			}

			r.saveDistributeDistributionEvent(splitAddress, distributor, token, distributorAmount)
		}
	}

	for _, recipient := range loadRecipients(splitAddress, split) {
		recipientAmount := new(big.Int).Mul(amount, amountOf(recipient.GetOwnership()))
		recipientAmount.Quo(recipientAmount, percentageScale)

		err := r.updateTokenBalanceForSplitRecipients(ctx, splitMain, splitAddress,
			recipient.GetAccount(), token, recipientAmount, false)
		if err != nil {
			return err
		}

		r.saveReceiveDistributionEvent(splitAddress, recipient.GetAccount(), token, recipientAmount)
	}

	return nil
}

// saveWithdrawalEvent is saveWithdrawalEvent of helpers.ts. It returns the
// event's id.
func (r *logRun) saveWithdrawalEvent(accountAddress []byte) string {
	id := jointID(prefixWithdrawal, r.txHash, r.logIdx, hexAddress(accountAddress))

	r.events.save(r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WITHDRAWAL,
		id, accountAddress))
	r.noteTransactionEvent(ScratchWithdrawEvents, id)

	return id
}

// handleTokenWithdrawalEvent is handleTokenWithdrawalEvent of helpers.ts.
func (r *logRun) handleTokenWithdrawalEvent(
	withdrawalEventID string,
	token []byte,
	amount *big.Int,
	accountAddress []byte,
) {
	id := jointID(prefixToken, withdrawalEventID, hexAddress(token))

	event := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_TOKEN_WITHDRAWAL,
		id, accountAddress)
	event.upstreamID = withdrawalEventID
	event.event.SetData(encodeData(
		pair{"token", hexAddress(token)},
		pair{"amount", amount.String()},
	))
	r.events.save(event)
}

// handleTokenWithdrawal is handleTokenWithdrawal of helpers.ts.
func (r *logRun) handleTokenWithdrawal(
	ctx context.Context,
	contract, accountAddress, token []byte,
	amount *big.Int,
) error {
	if err := r.addContractWithdrawals(ctx, contract, accountAddress, token, amount); err != nil {
		return err
	}

	if err := r.setContractTokenBalance(ctx, contract, accountAddress, token, bigOne); err != nil {
		return err
	}

	current, err := r.accountRecord(ctx, accountAddress)
	if err != nil {
		return err
	}

	if current != nil && current.GetType() == spxpb.AccountType_ACCOUNT_TYPE_USER {
		return r.updateAccount(ctx, accountAddress)
	}

	return nil
}

// saveControlTransferEvents is saveControlTransferEvents of helpers.ts: the
// event on the split and its copies for the user control passes from and,
// unless that is the zero address, the user it passes to.
func (r *logRun) saveControlTransferEvents(split []byte, typ string, fromUser, toUser []byte) {
	id := jointID(prefixControlTransfer, r.txHash, r.logIdx)

	event := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_CONTROL_TRANSFER, id, split)
	event.event.SetData(encodeData(pair{"type", typ}))
	r.events.save(event)

	from := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_FROM_USER_CONTROL_TRANSFER,
		jointID(prefixFromUser, id, hexAddress(fromUser)), fromUser)
	from.event.UpstreamAccount = split
	from.upstreamID = id
	r.events.save(from)

	if isZeroAddress(toUser) {
		return
	}

	to := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_TO_USER_CONTROL_TRANSFER,
		jointID(prefixToUser, id, hexAddress(toUser)), toUser)
	to.event.UpstreamAccount = split
	to.upstreamID = id
	r.events.save(to)
}
