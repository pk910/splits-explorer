package protocol

import (
	"context"
	"fmt"
	"math/big"
	"strconv"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// This file is the port of waterfall.mapping.ts: the WaterfallModuleFactory
// and the waterfall modules it creates.
//
// The mapping makes no contract read of its own; token metadata comes
// through saveToken (see there for what reading at the latest block can
// change).

// Event id prefixes of waterfall.mapping.ts.
const (
	prefixCreateWaterfallModule    = "cwme"
	prefixWaterfallFunds           = "wfe"
	prefixRecoverNonWaterfallFunds = "rnwfe"
)

// getWaterfallModule is getWaterfallModule of helpers.ts.
func (r *logRun) getWaterfallModule(
	ctx context.Context,
	module []byte,
) (*splitspb.Waterfall, error) {
	account, err := r.account(ctx, module)
	if err != nil {
		return nil, err
	}

	waterfall := account.Waterfall()
	if waterfall == nil {
		return nil, fmt.Errorf("%w: %s", ErrNoWaterfall, hexAddress(module))
	}

	return waterfall, nil
}

// trancheID is the id of a WaterfallTranche entity.
func trancheID(module []byte, idx uint32) string {
	return jointID(hexAddress(module), strconv.FormatUint(uint64(idx), 10))
}

// trancheAt is WaterfallTranche.load: the tranche at a position, or nil.
// Tranches are stored in the order of their positions.
func trancheAt(waterfall *splitspb.Waterfall, idx uint32) *splitspb.Tranche {
	if tranches := waterfall.GetTranches(); int(idx) < len(tranches) {
		return tranches[idx]
	}

	return nil
}

// saveWaterfall is waterfallModule.save() together with the save() of every
// tranche: it stores the settings of a waterfall. Settings equal to the
// stored ones are not written again.
func (r *logRun) saveWaterfall(ctx context.Context, module []byte, next *splitspb.Waterfall) error {
	account, err := r.account(ctx, module)
	if err != nil {
		return err
	}

	return r.setSettings(ctx, account, next)
}

// handleCreateWaterfallModule is handleCreateWaterfallModule of
// waterfall.mapping.ts.
//
// CreateWaterfallModule(address indexed waterfallModule, address token,
// address nonWaterfallRecipient, address[] recipients, uint256[] thresholds).
func handleCreateWaterfallModule(ctx context.Context, r *logRun, args abi.Args) error {
	module, err := argAddress(args, "waterfallModule")
	if err != nil {
		return err
	}

	token, err := argAddress(args, "token")
	if err != nil {
		return err
	}

	nonWaterfallRecipient, err := argAddress(args, "nonWaterfallRecipient")
	if err != nil {
		return err
	}

	recipients, err := argAddressList(args, "recipients")
	if err != nil {
		return err
	}

	thresholds, err := argUintList(args, "thresholds")
	if err != nil {
		return err
	}

	// One recipient per threshold and one for the residual. The original
	// stops on an index out of range otherwise.
	if len(recipients) != len(thresholds)+1 {
		return fmt.Errorf("protocol: waterfall %s: %d recipients for %d thresholds",
			hexAddress(module), len(recipients), len(thresholds))
	}

	if err := r.createAccount(ctx, module, splitspb.AccountType_ACCOUNT_TYPE_WATERFALL); err != nil {
		return err
	}

	// "WaterfallModuleTemplate.create(waterfallModule)".
	err = r.trackContract(ctx, module, chain.KindWaterfallModule,
		splitspb.AccountType_ACCOUNT_TYPE_WATERFALL)
	if err != nil {
		return err
	}

	if err := r.saveToken(ctx, token); err != nil {
		return err
	}

	// The zero address ("none") gets an account like any other.
	err = r.createAccount(ctx, nonWaterfallRecipient, typeUser)
	if err != nil {
		return err
	}

	// "new WaterfallModule(id)". The factory deploys a module once, so there
	// is no earlier module whose tranches would have to go.
	account, err := r.account(ctx, module)
	if err != nil {
		return err
	}

	waterfall := &splitspb.Waterfall{
		Token:                 account.Token(token),
		NonWaterfallRecipient: nonWaterfallRecipient,
		Tranches:              make([]*splitspb.Tranche, 0, len(recipients)),
	}

	createEventID := jointID(prefixCreateWaterfallModule, r.txHash, r.logIdx)
	previousThreshold := new(big.Int)

	for i, recipient := range recipients {
		tranche := &splitspb.Tranche{
			Start:     amountBytes(previousThreshold),
			Recipient: recipient,
		}

		// The last recipient takes the residual: a tranche without a size.
		if i < len(thresholds) {
			size := new(big.Int).Sub(thresholds[i], previousThreshold)
			if size.Sign() < 0 {
				return fmt.Errorf("protocol: waterfall %s: threshold %d is below the one before",
					hexAddress(module), i)
			}

			// A size is present even when it is zero.
			tranche.Size = append([]byte{}, amountBytes(size)...)
			previousThreshold = thresholds[i]
		}

		err := r.createAccount(ctx, recipient, typeUser)
		if err != nil {
			return err
		}

		if tranche.RecipientType, err = r.accountType(ctx, recipient); err != nil {
			return err
		}

		waterfall.Tranches = append(waterfall.Tranches, tranche)

		// saveWaterfallRecipientAddedEvent. The id has no position: a
		// recipient of several tranches has one event, saved once per
		// tranche.
		added := r.newEvent(activity.WaterfallRecipientAdded,
			jointID(prefixAdded, createEventID, hexAddress(recipient)), recipient)
		added.event.UpstreamAccount = module
		added.upstreamID = createEventID
		r.events.save(added)
	}

	if err := r.saveWaterfall(ctx, module, waterfall); err != nil {
		return err
	}

	r.events.save(r.newEvent(activity.CreateWaterfallModule,
		createEventID, module))

	return nil
}

// handleWaterfallFunds is handleWaterfallFunds of waterfall.mapping.ts.
//
// WaterfallFunds(address[] recipients, uint256[] payouts,
// uint256 pullFlowFlag).
//
// The handler does not use the event's recipients: it replays the sum of the
// payouts over the stored tranches.
func handleWaterfallFunds(ctx context.Context, r *logRun, args abi.Args) error {
	module := r.log.Address

	payouts, err := argUintList(args, "payouts")
	if err != nil {
		return err
	}

	previous, err := r.getWaterfallModule(ctx, module)
	if err != nil {
		return err
	}

	waterfall := clone(previous)

	if err := r.updateAccount(ctx, module); err != nil {
		return err
	}

	totalPayout := new(big.Int)
	for _, payout := range payouts {
		totalPayout.Add(totalPayout, payout)
	}

	totalClaimed := amountOf(waterfall.GetTotalClaimed())
	waterfall.TotalClaimed = amountBytes(totalClaimed.Add(totalClaimed, totalPayout))

	fundsEventID := jointID(prefixWaterfallFunds, r.txHash, r.logIdx)
	account, err := r.account(ctx, module)
	if err != nil {
		return err
	}

	token := account.TokenAddress(waterfall.GetToken())
	remainingPayout := new(big.Int).Set(totalPayout)

	for idx := uint32(0); remainingPayout.Sign() > 0; idx++ {
		tranche := trancheAt(waterfall, idx)
		if tranche == nil {
			return fmt.Errorf("%w: %s", ErrNoTranche, trancheID(module, idx))
		}

		recipientPayout := updateWaterfallTrancheAmount(tranche, remainingPayout)

		// A tranche that is full already takes nothing and is not saved.
		if recipientPayout.Sign() == 0 {
			continue
		}

		remainingPayout.Sub(remainingPayout, recipientPayout)

		err := r.saveWaterfallRecipientReceivedFunds(ctx, fundsEventID, module, token,
			tranche.GetRecipient(), recipientPayout)
		if err != nil {
			return err
		}
	}

	if err := r.saveWaterfall(ctx, module, waterfall); err != nil {
		return err
	}

	// A payout of zero leaves a distribution row of zero behind.
	if err := r.updateDistributionAmount(ctx, module, token, totalPayout); err != nil {
		return err
	}

	// The event does not name the token; the line takes it from here.
	event := r.newEvent(activity.WaterfallFunds, fundsEventID, module)
	event.event.Token = token
	event.setData(pair{"amount", totalPayout.String()})
	r.events.save(event)

	return nil
}

// updateWaterfallTrancheAmount is updateWaterfallTrancheAmount of
// waterfall.mapping.ts with the result turned around: it adds to the
// tranche's claimed amount what the tranche takes of the remaining payout
// and returns that part (the original returns what is left).
//
// The original's test for a full tranche compares two BigInt objects with
// "===", which is never true; the arithmetic that follows gives the same
// result for a full tranche, nothing taken.
func updateWaterfallTrancheAmount(tranche *splitspb.Tranche, remainingPayout *big.Int) *big.Int {
	claimed := amountOf(tranche.GetClaimed())
	taken := new(big.Int).Set(remainingPayout)

	// A tranche without a size is the residual and takes everything.
	if tranche.Size != nil {
		fundsRemaining := new(big.Int).Sub(amountOf(tranche.GetSize()), claimed)
		if fundsRemaining.Cmp(taken) < 0 {
			taken = fundsRemaining
		}
	}

	tranche.Claimed = amountBytes(claimed.Add(claimed, taken))

	return taken
}

// saveWaterfallRecipientReceivedFunds is the function of that name in
// waterfall.mapping.ts. The module pays its recipients directly, so a payout
// counts as earned and withdrawn at once.
//
// The event's id has no tranche position: a recipient paid from several
// tranches by one log has one event, with the amount of the last tranche.
func (r *logRun) saveWaterfallRecipientReceivedFunds(
	ctx context.Context,
	fundsEventID string,
	module, token, recipient []byte,
	amount *big.Int,
) error {
	if err := r.addContractEarnings(ctx, module, recipient, token, amount); err != nil {
		return err
	}

	if err := r.addContractWithdrawals(ctx, recipient, token, amount); err != nil {
		return err
	}

	event := r.newEvent(activity.ReceiveWaterfallFunds,
		jointID(prefixReceive, fundsEventID, hexAddress(recipient)), recipient)
	event.event.UpstreamAccount = module
	event.upstreamID = fundsEventID
	event.setData(
		pair{"token", hexAddress(token)},
		pair{"amount", amount.String()},
	)
	r.events.save(event)

	return nil
}

// handleRecoverNonWaterfallFunds is handleRecoverNonWaterfallFunds of
// waterfall.mapping.ts.
//
// RecoverNonWaterfallFunds(address nonWaterfallToken, address recipient,
// uint256 amount).
func handleRecoverNonWaterfallFunds(ctx context.Context, r *logRun, args abi.Args) error {
	module := r.log.Address

	token, err := argAddress(args, "nonWaterfallToken")
	if err != nil {
		return err
	}

	recipient, err := argAddress(args, "recipient")
	if err != nil {
		return err
	}

	amount, err := argUint(args, "amount")
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, module); err != nil {
		return err
	}

	if err := r.saveToken(ctx, token); err != nil {
		return err
	}

	if err := r.updateDistributionAmount(ctx, module, token, amount); err != nil {
		return err
	}

	// The two events name each other as upstream event: the module's event
	// points at the recipient's and the recipient's at the module's.
	recoverID := jointID(prefixRecoverNonWaterfallFunds, r.txHash, r.logIdx)
	receiveID := jointID(prefixReceive, recoverID, hexAddress(recipient))

	recoverEvent := r.newEvent(
		activity.RecoverNonWaterfallFunds, recoverID, module)
	recoverEvent.event.UpstreamAccount = recipient
	recoverEvent.upstreamID = receiveID
	recoverEvent.setData(
		pair{"amount", amount.String()},
		pair{"nonWaterfallToken", hexAddress(token)},
	)
	r.events.save(recoverEvent)

	// The recipient gets no account here: it is the module's non-waterfall
	// recipient or one of its tranche recipients, which have one.
	receiveEvent := r.newEvent(
		activity.ReceiveNonWaterfallFunds, receiveID, recipient)
	receiveEvent.event.UpstreamAccount = module
	receiveEvent.upstreamID = recoverID
	r.events.save(receiveEvent)

	// A direct transfer: earned and withdrawn at once.
	if err := r.addContractEarnings(ctx, module, recipient, token, amount); err != nil {
		return err
	}

	return r.addContractWithdrawals(ctx, recipient, token, amount)
}
