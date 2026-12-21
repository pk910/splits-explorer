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

	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// This file is the port of the accounting core of the subgraph's helpers.ts.
// Function names follow the original so that the two can be read side by
// side.
//
// The subgraph keeps one row per (kind of amount, contract, account, token).
// The files hold, per address and token, the sums over all contracts
// (splitspb.Total), and per split what each address earned from it
// (Member.earned). Every helper here therefore applies a change, never a
// state: an amount the original sets is set by the difference to what is
// stored.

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
	// ErrNegativeDistribution is returned when a contract's distributed sum
	// would go below zero. The total has no sign for it; the corrections of
	// the swap accounting are the only negative amounts, and they never
	// outweigh what they correct.
	ErrNegativeDistribution = errors.New("protocol: distributed amount below zero")
)

// addressSize is the length of an address. A field that holds anything else
// names nobody.
const addressSize = 20

const (
	typeUnspecified = splitspb.AccountType_ACCOUNT_TYPE_UNSPECIFIED
	typeUser        = splitspb.AccountType_ACCOUNT_TYPE_USER
	typeOracle      = splitspb.AccountType_ACCOUNT_TYPE_ORACLE
)

var (
	// percentageScale is PERCENTAGE_SCALE of helpers.ts.
	percentageScale = big.NewInt(1_000_000)
	bigOne          = big.NewInt(1)
	zeroAddress     = make([]byte, addressSize)
)

// isZeroAddress reports whether an address is the zero address. An address
// field that was never set counts as zero.
func isZeroAddress(address []byte) bool {
	return len(address) == 0 || bytes.Equal(address, zeroAddress)
}

// isSplitType reports whether an account type is one of the split kinds.
func isSplitType(accountType splitspb.AccountType) bool {
	switch accountType {
	case splitspb.AccountType_ACCOUNT_TYPE_SPLIT,
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1,
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2:
		return true
	default:
		return false
	}
}

// amountBytes is an amount as the files hold it: big-endian without leading
// zeros, empty for zero.
func amountBytes(value *big.Int) []byte {
	if value == nil || value.Sign() == 0 {
		return nil
	}

	return new(big.Int).Abs(value).Bytes()
}

func amountOf(encoded []byte) *big.Int {
	return new(big.Int).SetBytes(encoded)
}

// clone returns a copy of a message that a handler may change; the messages
// an account hands out are the stored ones.
func clone[T proto.Message](message T) T {
	copied, _ := proto.Clone(message).(T)

	return copied
}

// logRun is the handling of one log: what the subgraph's handler gets as
// "event", plus the events it saves and the contracts whose roles it may
// have changed.
type logRun struct {
	txn Txn
	log *chain.Log
	// txHash is event.transaction.hash.toHexString().
	txHash string
	// logIdx is event.logIndex.toString().
	logIdx string
	events eventSet
	// touched are the contracts whose settings, members or account part
	// the log changed, in the order it first did.
	touched [][]byte
}

func newLogRun(txn Txn, log *chain.Log) *logRun {
	return &logRun{
		txn:    txn,
		log:    log,
		txHash: hexAddress(log.TxHash),
		logIdx: strconv.FormatUint(log.LogIndex, 10),
	}
}

// account returns the batch's account of an address.
func (r *logRun) account(ctx context.Context, address []byte) (*ledger.Account, error) {
	account, err := r.txn.Account(ctx, address)
	if err != nil {
		return nil, fmt.Errorf("protocol: account %s: %w", hexAddress(address), err)
	}

	r.txn.Batch().accounts[string(address)] = account

	return account, nil
}

// finish ends the handling of the log: the changes of roles it made are
// recorded and its lines are written.
func (r *logRun) finish(ctx context.Context) error {
	if err := r.recordRoles(ctx); err != nil {
		return err
	}

	return r.events.flush(ctx, r)
}

// newEvent starts an AccountEvent entity: id, type, account and the fields
// every handler sets from the log (timestamp, logIndex, transaction).
func (r *logRun) newEvent(
	typ activity.Type,
	id string,
	accountAddress []byte,
) *pendingEvent {
	return &pendingEvent{
		id: id,
		event: &activity.Event{
			Type:      typ,
			Account:   append([]byte(nil), accountAddress...),
			Block:     r.log.Block,
			Timestamp: r.log.Timestamp,
			TxHash:    r.log.TxHash,
			LogIndex:  uint32(r.log.LogIndex),
		},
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

// accountRecord is Account.load: the account part of an address. An oracle
// is no account of the protocol; its head says what it is all the same, and
// for the accounting it has no account.
func accountRecord(account *ledger.Account) *splitspb.Account {
	if info := account.Info(); info != nil && info.GetType() != typeOracle {
		return info
	}

	return nil
}

// accountType returns the account type of an address as the batch has it.
func (r *logRun) accountType(ctx context.Context, address []byte) (splitspb.AccountType, error) {
	account, err := r.account(ctx, address)
	if err != nil {
		return typeUnspecified, err
	}

	return account.Type(), nil
}

// setInfo sets the account part of an address. It may change the type or
// the parent kind of a contract, which its holders' relations carry.
func (r *logRun) setInfo(ctx context.Context, account *ledger.Account, info *splitspb.Account) error {
	if err := r.touch(ctx, account); err != nil {
		return err
	}

	account.SetInfo(info)

	return nil
}

// createAccount is createAccount of helpers.ts. An address first seen as a
// user may later become a contract (CREATE2); a contract keeps its type when
// it is seen as a user; a contract becoming another contract is an error.
func (r *logRun) createAccount(
	ctx context.Context,
	address []byte,
	typ splitspb.AccountType,
) error {
	account, err := r.account(ctx, address)
	if err != nil {
		return err
	}

	current := accountRecord(account)
	if current == nil {
		return r.setInfo(ctx, account, &splitspb.Account{Type: typ, CreatedBlock: r.log.Block})
	}

	if current.GetType() == typ || typ == typeUser {
		return nil
	}

	if current.GetType() != typeUser {
		return fmt.Errorf("%w: %s is %s, not %s", ErrContractToContract,
			hexAddress(address), current.GetType(), typ)
	}

	return r.setInfo(ctx, account, &splitspb.Account{
		Type: typ, Parent: current.GetParent(), CreatedBlock: current.GetCreatedBlock(),
	})
}

// setParent names the larger construction a contract is a part of.
func (r *logRun) setParent(ctx context.Context, address []byte, parent splitspb.ParentKind) error {
	account, err := r.account(ctx, address)
	if err != nil {
		return err
	}

	current := account.Info()
	if current == nil {
		return fmt.Errorf("%w: %s", ErrNoAccount, hexAddress(address))
	}

	if current.GetParent() == parent {
		return nil
	}

	return r.setInfo(ctx, account, &splitspb.Account{
		Type: current.GetType(), Parent: parent, CreatedBlock: current.GetCreatedBlock(),
	})
}

// trackContract records a contract account in the chain's catalog and, if
// it has a kind, has it followed from now on (the subgraph's
// "Template.create(address)").
//
// The subgraph has no catalog. It holds every account that is not a user,
// with the block its account was created in, contracts nobody follows
// included, like the splits of v1 (kind unknown).
func (r *logRun) trackContract(
	ctx context.Context,
	address []byte,
	kind chain.Kind,
	typ splitspb.AccountType,
) error {
	account, err := r.account(ctx, address)
	if err != nil {
		return err
	}

	createdBlock := r.log.Block
	if current := accountRecord(account); current != nil {
		createdBlock = current.GetCreatedBlock()
	}

	err = r.txn.Track(chain.NewContract{Address: address, Kind: kind}, typ, createdBlock)
	if err != nil {
		return fmt.Errorf("protocol: track %s: %w", hexAddress(address), err)
	}

	return nil
}

// updateAccount is updateAccount of helpers.ts, which moves latestBlock and
// latestActivity of the account forward and stops if there is no account.
// The files keep neither of the two; what remains is that the account has
// to exist.
func (r *logRun) updateAccount(ctx context.Context, address []byte) error {
	account, err := r.account(ctx, address)
	if err != nil {
		return err
	}

	if accountRecord(account) == nil {
		return fmt.Errorf("%w: %s", ErrNoAccount, hexAddress(address))
	}

	return nil
}

// createAndUpdateAccount is createAndUpdateAccount of helpers.ts.
func (r *logRun) createAndUpdateAccount(ctx context.Context, address []byte) error {
	account, err := r.account(ctx, address)
	if err != nil {
		return err
	}

	if accountRecord(account) == nil {
		return r.createAccount(ctx, address, typeUser)
	}

	return nil
}

// updateTotal changes the sums of an address in a token. A change that
// alters nothing writes nothing, as graph-node writes no new version of an
// entity that did not change; a total that did not exist is created, as the
// original creates its row, with zero too.
func (r *logRun) updateTotal(
	ctx context.Context,
	address, token []byte,
	change func(total *splitspb.Total),
) error {
	account, err := r.account(ctx, address)
	if err != nil {
		return err
	}

	if err := account.UpdateTotal(ctx, token, r.log.Block, change); err != nil {
		return fmt.Errorf("protocol: totals of %s: %w", hexAddress(address), err)
	}

	return nil
}

// inWarehouse tells which of an address's two balances a contract holds:
// the one inside the warehouse or the one inside SplitMain. A chain has one
// of each, so the sum over all contracts is the balance in that contract.
func (r *logRun) inWarehouse(contract []byte) bool {
	source, ok := r.txn.Chain().Source(contract)

	return ok && source == chain.SourceSplitsWarehouse
}

// setContractTokenBalance is setContractTokenBalance of helpers.ts: the
// balance of an account inside SplitMain becomes amount.
func (r *logRun) setContractTokenBalance(
	ctx context.Context,
	accountAddress, token []byte,
	amount *big.Int,
) error {
	return r.updateTotal(ctx, accountAddress, token, func(total *splitspb.Total) {
		total.SplitMainBalance, total.SplitMainBalanceNegative = ledger.Unsigned(amount)
	})
}

// updateContractTokenBalance is updateContractTokenBalance of helpers.ts
// with the sign of MathOP folded into delta. The arithmetic is signed like
// the subgraph's: a balance may go below zero (the zero address's balance
// in the warehouse does, with every deposit).
func (r *logRun) updateContractTokenBalance(
	ctx context.Context,
	contract, accountAddress, token []byte,
	delta *big.Int,
) error {
	warehouse := r.inWarehouse(contract)

	return r.updateTotal(ctx, accountAddress, token, func(total *splitspb.Total) {
		if warehouse {
			total.WarehouseBalance, total.WarehouseBalanceNegative = ledger.Add(
				total.GetWarehouseBalance(), total.GetWarehouseBalanceNegative(), delta)

			return
		}

		total.SplitMainBalance, total.SplitMainBalanceNegative = ledger.Add(
			total.GetSplitMainBalance(), total.GetSplitMainBalanceNegative(), delta)
	})
}

// addContractEarnings is addContractEarnings of helpers.ts: an account
// earned an amount of a token from a contract. The account's total grows,
// and if the contract is a split, so does what the split's member list says
// the account earned from it, and the list of the liquid split the split
// pays out for.
func (r *logRun) addContractEarnings(
	ctx context.Context,
	contract, accountAddress, token []byte,
	amount *big.Int,
) error {
	err := r.updateTotal(ctx, accountAddress, token, func(total *splitspb.Total) {
		total.Earned, total.EarnedNegative = ledger.Add(
			total.GetEarned(), total.GetEarnedNegative(), amount)
	})
	if err != nil {
		return err
	}

	if len(contract) != addressSize {
		return nil
	}

	payer, err := r.account(ctx, contract)
	if err != nil {
		return err
	}

	if !isSplitType(payer.Type()) {
		return nil
	}

	earnerType, err := r.accountType(ctx, accountAddress)
	if err != nil {
		return err
	}

	lists := []*ledger.Account{payer}

	if liquid := payer.Split().GetLiquidSplit(); len(liquid) == addressSize {
		liquidSplit, err := r.account(ctx, liquid)
		if err != nil {
			return err
		}

		lists = append(lists, liquidSplit)
	}

	for _, list := range lists {
		if err := list.AddEarned(ctx, accountAddress, token, earnerType, amount); err != nil {
			return fmt.Errorf("protocol: members of %s: %w", hexAddress(list.Address()), err)
		}
	}

	return nil
}

// addContractWithdrawals is addContractWithdrawals of helpers.ts. The
// total is the sum over all contracts, so the contract is not asked for.
func (r *logRun) addContractWithdrawals(
	ctx context.Context,
	accountAddress, token []byte,
	amount *big.Int,
) error {
	return r.updateTotal(ctx, accountAddress, token, func(total *splitspb.Total) {
		total.Withdrawn, total.WithdrawnNegative = ledger.Add(
			total.GetWithdrawn(), total.GetWithdrawnNegative(), amount)
	})
}

// updateDistributionAmount is updateDistributionAmount of helpers.ts
// (entity TokenDistribution). A liquid split carries what the split behind
// it distributed, so the amount goes to the liquid split a split names too.
func (r *logRun) updateDistributionAmount(
	ctx context.Context,
	accountAddress, token []byte,
	amount *big.Int,
) error {
	account, err := r.account(ctx, accountAddress)
	if err != nil {
		return err
	}

	targets := [][]byte{accountAddress}
	if liquid := account.Split().GetLiquidSplit(); len(liquid) == addressSize {
		targets = append(targets, liquid)
	}

	for _, target := range targets {
		negative := false

		err := r.updateTotal(ctx, target, token, func(total *splitspb.Total) {
			sum := new(big.Int).Add(amountOf(total.GetDistributed()), amount)
			if negative = sum.Sign() < 0; !negative {
				total.Distributed = amountBytes(sum)
			}
		})
		if err != nil {
			return err
		}

		if negative {
			return fmt.Errorf("%w: %s, token %s", ErrNegativeDistribution,
				hexAddress(target), hexAddress(token))
		}
	}

	return nil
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
		return r.addContractWithdrawals(ctx, accountAddress, token, amount)
	default:
		return nil
	}
}

// getBasicContract is getBasicContract of helpers.ts: the BasicContract
// entity of a fixed contract (SplitMain, SplitsWarehouse), of which only
// its account remains.
func (r *logRun) getBasicContract(ctx context.Context, address []byte) error {
	return r.createAndUpdateAccount(ctx, address)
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

// setSettings replaces the settings of a contract.
func (r *logRun) setSettings(ctx context.Context, account *ledger.Account, settings proto.Message) error {
	if err := r.touch(ctx, account); err != nil {
		return err
	}

	account.SetContract(settings)

	return nil
}

// setMembers replaces the current members of a split or liquid split.
func (r *logRun) setMembers(
	ctx context.Context,
	account *ledger.Account,
	members []*splitspb.Member,
) error {
	if err := r.touch(ctx, account); err != nil {
		return err
	}

	if err := account.SetMembers(ctx, members); err != nil {
		return fmt.Errorf("protocol: members of %s: %w", hexAddress(account.Address()), err)
	}

	return nil
}

// currentMembers returns the current members of a contract.
func (r *logRun) currentMembers(ctx context.Context, address []byte) ([]*splitspb.Member, error) {
	account, err := r.account(ctx, address)
	if err != nil {
		return nil, err
	}

	all, err := account.Members(ctx)
	if err != nil {
		return nil, fmt.Errorf("protocol: members of %s: %w", hexAddress(address), err)
	}

	current := make([]*splitspb.Member, 0, len(all))

	for _, member := range all {
		if !member.GetFormer() {
			current = append(current, member)
		}
	}

	return current, nil
}

// splitRecord is Split.load.
func (r *logRun) splitRecord(ctx context.Context, split []byte) (*splitspb.Split, error) {
	account, err := r.account(ctx, split)
	if err != nil {
		return nil, err
	}

	return account.Split(), nil
}

// getSplit is getSplit of helpers.ts.
func (r *logRun) getSplit(ctx context.Context, split []byte) (*splitspb.Split, error) {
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
	account, err := r.account(ctx, address)
	if err != nil {
		return false, err
	}

	return account.LiquidSplit() != nil, nil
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

// recipient is a SplitRecipient entity: a current member of a split.
type recipient struct {
	account   []byte
	idx       uint32
	ownership []byte
}

// recipientID is the id of a SplitRecipient entity.
func recipientID(split []byte, entry *recipient) string {
	return jointID(hexAddress(split), hexAddress(entry.account),
		strconv.FormatUint(uint64(entry.idx), 10))
}

// loadRecipients is split.recipients.load(): the split's recipients in the
// order graph-node returns a derived collection, ascending by entity id.
func (r *logRun) loadRecipients(ctx context.Context, splitAddress []byte) ([]*recipient, error) {
	members, err := r.currentMembers(ctx, splitAddress)
	if err != nil {
		return nil, err
	}

	out := make([]*recipient, 0, len(members))

	for _, member := range members {
		out = append(out, &recipient{
			account: member.GetAddress(), idx: member.GetIndex(), ownership: member.GetShare(),
		})
	}

	sort.SliceStable(out, func(i, j int) bool {
		return recipientID(splitAddress, out[i]) < recipientID(splitAddress, out[j])
	})

	return out, nil
}

// saveSplit is split.save(): it stores the settings of a split. Settings
// equal to the stored ones are not written again, as graph-node writes no
// new version of an entity that did not change.
//
// The total allocation is the sum of the shares of the members as they are
// now, so the members are set before the settings are saved. Which liquid
// split a split pays out for is not the split's to change; settings built
// anew keep it.
func (r *logRun) saveSplit(ctx context.Context, address []byte, next *splitspb.Split) error {
	account, err := r.account(ctx, address)
	if err != nil {
		return err
	}

	previous := account.Split()
	if previous != nil {
		next.LiquidSplit = previous.GetLiquidSplit()
	}

	members, err := r.currentMembers(ctx, address)
	if err != nil {
		return err
	}

	total := new(big.Int)
	for _, member := range members {
		total.Add(total, amountOf(member.GetShare()))
	}

	next.TotalAllocation = amountBytes(total)

	if err := r.setSettings(ctx, account, next); err != nil {
		return err
	}

	if previous != nil {
		return nil
	}

	return r.linkNewSplit(ctx, account)
}

// markPayoutSplit gives a split whose controller is a liquid split the
// parent kind of one.
func (r *logRun) markPayoutSplit(ctx context.Context, splitAddress, controller []byte) error {
	liquid, err := r.isLiquidSplit(ctx, controller)
	if err != nil || !liquid {
		return err
	}

	return r.setParent(ctx, splitAddress, splitspb.ParentKind_PARENT_KIND_LIQUID_SPLIT)
}

// setRecipients replaces the recipients of a split with accounts and
// allocations (index i is recipient idx i). It is the recipient loop the
// create and update handlers of v1 and v2 share:
//
//   - every new recipient is saved under the id "{split}-{account}-{idx}";
//     before is called for each, ahead of the save;
//   - a recipient whose id did not exist before is reported through added;
//   - an old recipient whose id is not among the new ones is removed and
//     reported through removed, in the order of loadRecipients.
//
// The recipients become the split's current members. What an address earned
// from the split stays with it; one that leaves and earned stays in the
// list as a former member.
func (r *logRun) setRecipients(
	ctx context.Context,
	address []byte,
	accounts [][]byte,
	allocations []*big.Int,
	hooks recipientHooks,
) error {
	if len(accounts) != len(allocations) {
		return fmt.Errorf("protocol: split %s: %d accounts but %d allocations",
			hexAddress(address), len(accounts), len(allocations))
	}

	old, err := r.loadRecipients(ctx, address)
	if err != nil {
		return err
	}

	oldIDs := make(map[string]struct{}, len(old))
	for _, entry := range old {
		oldIDs[recipientID(address, entry)] = struct{}{}
	}

	next := make([]*splitspb.Member, 0, len(accounts))
	nextIDs := make(map[string]struct{}, len(accounts))

	for i, accountAddress := range accounts {
		if hooks.before != nil {
			if err := hooks.before(accountAddress); err != nil {
				return err
			}
		}

		entry := &recipient{
			account:   append([]byte(nil), accountAddress...),
			idx:       uint32(i),
			ownership: amountBytes(allocations[i]),
		}
		id := recipientID(address, entry)

		memberType, err := r.accountType(ctx, accountAddress)
		if err != nil {
			return err
		}

		next = append(next, &splitspb.Member{
			Address: entry.account, Type: memberType, Share: entry.ownership, Index: entry.idx,
		})
		nextIDs[id] = struct{}{}

		if _, existed := oldIDs[id]; !existed && hooks.added != nil {
			hooks.added(entry)
		}
	}

	for _, entry := range old {
		if _, kept := nextIDs[recipientID(address, entry)]; kept {
			continue
		}

		if hooks.removed != nil {
			hooks.removed(entry)
		}
	}

	account, err := r.account(ctx, address)
	if err != nil {
		return err
	}

	return r.setMembers(ctx, account, next)
}

// recipientHooks are the parts of the recipient loop that differ between
// the handlers.
type recipientHooks struct {
	// before runs for every new recipient's address before it is saved.
	before func(accountAddress []byte) error
	// added runs for a recipient whose id is new.
	added func(entry *recipient)
	// removed runs for a recipient that is no longer in the split.
	removed func(entry *recipient)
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

	event := r.newEvent(activity.SetSplit, id, split)
	event.setData(pair{"type", typ})
	r.events.save(event)

	r.noteTransactionEvent(ScratchSetSplitEvents, id)
}

// saveSplitRecipientAddedEvent is saveSplitRecipientAddedEvent of helpers.ts.
func (r *logRun) saveSplitRecipientAddedEvent(
	split []byte,
	entry *recipient,
	totalAllocation *big.Int,
) {
	idx := strconv.FormatUint(uint64(entry.idx), 10)
	id := jointID(prefixAdded, r.setSplitEventID(), hexAddress(entry.account), idx)

	event := r.newEvent(activity.RecipientAdded, id, entry.account)
	event.event.UpstreamAccount = split
	event.upstreamID = r.setSplitEventID()
	event.setData(
		pair{"ownership", amountOf(entry.ownership).String()},
		pair{"totalAllocation", totalAllocation.String()},
		pair{"idx", idx},
	)
	r.events.save(event)
}

// saveSplitRecipientRemovedEvent is saveSplitRecipientRemovedEvent of
// helpers.ts.
func (r *logRun) saveSplitRecipientRemovedEvent(split []byte, entry *recipient) {
	idx := strconv.FormatUint(uint64(entry.idx), 10)
	id := jointID(prefixRemoved, r.setSplitEventID(), hexAddress(entry.account), idx)

	event := r.newEvent(activity.RecipientRemoved, id, entry.account)
	event.event.UpstreamAccount = split
	event.upstreamID = r.setSplitEventID()
	event.setData(pair{"idx", idx})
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

	event := r.newEvent(activity.Distribution, id, accountAddress)
	event.event.UpstreamAccount = split
	event.setData(
		pair{"token", hexAddress(token)},
		pair{"amount", amount.String()},
		pair{"distributor", hexAddress(distributor)},
	)
	r.events.save(event)

	r.noteTransactionEvent(ScratchDistributionEvents, id)
}

// saveDistributionShareEvent is saveDistributeDistributionEvent and
// saveReceiveDistributionEvent of helpers.ts, which differ in type and id
// prefix only.
func (r *logRun) saveDistributionShareEvent(
	typ activity.Type,
	prefix string,
	split, accountAddress, token []byte,
	amount *big.Int,
) {
	id := jointID(prefix, r.distributionEventID(), hexAddress(accountAddress))

	event := r.newEvent(typ, id, accountAddress)
	event.event.UpstreamAccount = split
	event.upstreamID = r.distributionEventID()
	event.setData(
		pair{"token", hexAddress(token)},
		pair{"amount", amount.String()},
	)
	r.events.save(event)
}

// saveDistributeDistributionEvent is the function of that name in helpers.ts.
func (r *logRun) saveDistributeDistributionEvent(
	split, accountAddress, token []byte,
	amount *big.Int,
) {
	r.saveDistributionShareEvent(activity.DistributeDistribution, prefixDistribute,
		split, accountAddress, token, amount)
}

// saveReceiveDistributionEvent is the function of that name in helpers.ts.
func (r *logRun) saveReceiveDistributionEvent(
	split, accountAddress, token []byte,
	amount *big.Int,
) {
	r.saveDistributionShareEvent(activity.ReceiveDistribution, prefixReceive,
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

	if err := r.setContractTokenBalance(ctx, splitAddress, token, bigOne); err != nil {
		return err
	}

	if err := r.addContractWithdrawals(ctx, splitAddress, token, amount); err != nil {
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
			if err := r.createAccount(ctx, distributor, typeUser); err != nil {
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

	recipients, err := r.loadRecipients(ctx, splitAddress)
	if err != nil {
		return err
	}

	for _, entry := range recipients {
		recipientAmount := new(big.Int).Mul(amount, amountOf(entry.ownership))
		recipientAmount.Quo(recipientAmount, percentageScale)

		err := r.updateTokenBalanceForSplitRecipients(ctx, splitMain, splitAddress,
			entry.account, token, recipientAmount, false)
		if err != nil {
			return err
		}

		r.saveReceiveDistributionEvent(splitAddress, entry.account, token, recipientAmount)
	}

	return nil
}

// saveWithdrawalEvent is saveWithdrawalEvent of helpers.ts. It returns the
// event's id.
func (r *logRun) saveWithdrawalEvent(accountAddress []byte) string {
	id := jointID(prefixWithdrawal, r.txHash, r.logIdx, hexAddress(accountAddress))

	r.events.save(r.newEvent(activity.Withdrawal, id, accountAddress))
	r.noteTransactionEvent(ScratchWithdrawEvents, id)

	return id
}

// handleTokenWithdrawalEvent is handleTokenWithdrawalEvent of helpers.ts.
// The event has no line of its own: it is a part of its withdrawal's line.
func (r *logRun) handleTokenWithdrawalEvent(
	withdrawalEventID string,
	token []byte,
	amount *big.Int,
	accountAddress []byte,
) {
	id := jointID(prefixToken, withdrawalEventID, hexAddress(token))

	event := r.newEvent(activity.TokenWithdrawal, id, accountAddress)
	event.upstreamID = withdrawalEventID
	event.setData(
		pair{"token", hexAddress(token)},
		pair{"amount", amount.String()},
	)
	r.events.save(event)
}

// handleTokenWithdrawal is handleTokenWithdrawal of helpers.ts: what an
// account takes out of SplitMain is withdrawn, and SplitMain keeps 1 of the
// token as the account's balance.
func (r *logRun) handleTokenWithdrawal(
	ctx context.Context,
	accountAddress, token []byte,
	amount *big.Int,
) error {
	if err := r.addContractWithdrawals(ctx, accountAddress, token, amount); err != nil {
		return err
	}

	return r.setContractTokenBalance(ctx, accountAddress, token, bigOne)
}

// saveControlTransferEvents is saveControlTransferEvents of helpers.ts: the
// event on the split and its copies for the user control passes from and,
// unless that is the zero address, the user it passes to.
func (r *logRun) saveControlTransferEvents(split []byte, typ string, fromUser, toUser []byte) {
	id := jointID(prefixControlTransfer, r.txHash, r.logIdx)

	event := r.newEvent(activity.ControlTransfer, id, split)
	event.setData(pair{"type", typ})
	r.events.save(event)

	from := r.newEvent(activity.FromUserControlTransfer,
		jointID(prefixFromUser, id, hexAddress(fromUser)), fromUser)
	from.event.UpstreamAccount = split
	from.upstreamID = id
	r.events.save(from)

	if isZeroAddress(toUser) {
		return
	}

	to := r.newEvent(activity.ToUserControlTransfer,
		jointID(prefixToUser, id, hexAddress(toUser)), toUser)
	to.event.UpstreamAccount = split
	to.upstreamID = id
	r.events.save(to)
}
