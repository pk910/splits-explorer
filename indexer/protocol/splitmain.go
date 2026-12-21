package protocol

import (
	"bytes"
	"context"
	"fmt"
	"math/big"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// This file is the port of polygon.mapping.ts: Splits v1 (SplitMain) on the
// chains whose CreateSplit and UpdateSplit events carry the recipients. That
// is every chain except Ethereum mainnet.

// handleCreateSplit is handleCreateSplit of polygon.mapping.ts.
//
// CreateSplit(address indexed split, address[] accounts,
// uint32[] percentAllocations, uint32 distributorFee, address controller).
func handleCreateSplit(ctx context.Context, r *logRun, args abi.Args) error {
	splitAddress, err := argAddress(args, "split")
	if err != nil {
		return err
	}

	accounts, err := argAddressList(args, "accounts")
	if err != nil {
		return err
	}

	allocations, err := argUintList(args, "percentAllocations")
	if err != nil {
		return err
	}

	distributorFee, err := argUint(args, "distributorFee")
	if err != nil {
		return err
	}

	controller, err := argAddress(args, "controller")
	if err != nil {
		return err
	}

	r.saveSetSplitEvent(splitAddress, "create")

	if err := r.createAccount(ctx, controller, typeUser); err != nil {
		return err
	}

	if err := r.createAccount(ctx, splitAddress, splitspb.AccountType_ACCOUNT_TYPE_SPLIT); err != nil {
		return err
	}

	// A v1 split emits nothing itself and is not followed; it is a
	// contract of the catalog all the same.
	err = r.trackContract(ctx, splitAddress, chain.KindUnknown,
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT)
	if err != nil {
		return err
	}

	// "new Split(splitId)". SplitMain emits CreateSplit once per address,
	// so there is no earlier split whose recipients would have to go.
	split := &splitspb.Split{
		Controller:        controller,
		PendingController: zeroAddress,
		DistributorFee:    amountBytes(distributorFee),
		Direction:         splitspb.Direction_DIRECTION_PULL,
		Creator:           zeroAddress,
	}

	err = r.setRecipients(ctx, splitAddress, accounts, allocations, recipientHooks{
		before: func(accountAddress []byte) error {
			return r.createAccount(ctx, accountAddress, typeUser)
		},
		added: func(entry *recipient) {
			r.saveSplitRecipientAddedEvent(splitAddress, entry, percentageScale)
		},
	})
	if err != nil {
		return err
	}

	if err := r.saveSplit(ctx, splitAddress, split); err != nil {
		return err
	}

	return r.markPayoutSplit(ctx, splitAddress, controller)
}

// handleUpdateSplit is handleUpdateSplit of polygon.mapping.ts.
//
// UpdateSplit(address indexed split, address[] accounts,
// uint32[] percentAllocations, uint32 distributorFee).
func handleUpdateSplit(ctx context.Context, r *logRun, args abi.Args) error {
	splitAddress, err := argAddress(args, "split")
	if err != nil {
		return err
	}

	accounts, err := argAddressList(args, "accounts")
	if err != nil {
		return err
	}

	allocations, err := argUintList(args, "percentAllocations")
	if err != nil {
		return err
	}

	distributorFee, err := argUint(args, "distributorFee")
	if err != nil {
		return err
	}

	r.saveSetSplitEvent(splitAddress, "update")

	previous, err := r.getSplit(ctx, splitAddress)
	if err != nil {
		return err
	}

	split := clone(previous)

	// A split downstream of a liquid split gets no recipient events.
	eventsAccount, err := r.getAccountIDForSplitEvents(ctx, splitAddress)
	if err != nil {
		return err
	}

	saveRecipientEvents := bytes.Equal(eventsAccount, splitAddress)

	if err := r.updateAccount(ctx, splitAddress); err != nil {
		return err
	}

	split.DistributorFee = amountBytes(distributorFee)

	hooks := recipientHooks{
		before: func(accountAddress []byte) error {
			return r.createAccount(ctx, accountAddress, typeUser)
		},
	}

	if saveRecipientEvents {
		hooks.added = func(entry *recipient) {
			r.saveSplitRecipientAddedEvent(splitAddress, entry, percentageScale)
		}
		hooks.removed = func(entry *recipient) {
			r.saveSplitRecipientRemovedEvent(splitAddress, entry)
		}
	}

	if err := r.setRecipients(ctx, splitAddress, accounts, allocations, hooks); err != nil {
		return err
	}

	return r.saveSplit(ctx, splitAddress, split)
}

// handleDistributeETH is handleDistributeETH of polygon.mapping.ts.
//
// DistributeETH(address indexed split, uint256 amount,
// address indexed distributorAddress).
func handleDistributeETH(ctx context.Context, r *logRun, args abi.Args) error {
	return distributeV1(ctx, r, args, zeroAddress)
}

// handleDistributeERC20 is handleDistributeERC20 of polygon.mapping.ts.
//
// DistributeERC20(address indexed split, address indexed token,
// uint256 amount, address indexed distributorAddress).
func handleDistributeERC20(ctx context.Context, r *logRun, args abi.Args) error {
	token, err := argAddress(args, "token")
	if err != nil {
		return err
	}

	return distributeV1(ctx, r, args, token)
}

func distributeV1(ctx context.Context, r *logRun, args abi.Args, token []byte) error {
	splitAddress, err := argAddress(args, "split")
	if err != nil {
		return err
	}

	amount, err := argUint(args, "amount")
	if err != nil {
		return err
	}

	distributor, err := argAddress(args, "distributorAddress")
	if err != nil {
		return err
	}

	if err := r.saveDistributeEvent(ctx, splitAddress, token, amount, distributor); err != nil {
		return err
	}

	splitMain := r.log.Address
	if err := r.getBasicContract(ctx, splitMain); err != nil {
		return err
	}

	return r.distributeSplit(ctx, splitMain, splitAddress, token, amount, distributor)
}

// tokenValue is an amount of one token.
type tokenValue struct {
	token  []byte
	amount *big.Int
}

// handleWithdrawal is handleWithdrawal of polygon.mapping.ts.
//
// Withdrawal(address indexed account, uint256 ethAmount, address[] tokens,
// uint256[] tokenAmounts).
func handleWithdrawal(ctx context.Context, r *logRun, args abi.Args) error {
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

	splitMain := r.log.Address
	if err := r.getBasicContract(ctx, splitMain); err != nil {
		return err
	}

	withdrawalEventID := r.saveWithdrawalEvent(accountAddress)

	// The original tests "if (ethAmount)", which is true for every BigInt,
	// zero included: the ETH entry is always written.
	withdrawals := make([]tokenValue, 0, 1+len(tokens))
	withdrawals = append(withdrawals, tokenValue{zeroAddress, ethAmount})

	for i, token := range tokens {
		if i >= len(tokenAmounts) {
			return fmt.Errorf("protocol: withdrawal of %s: %d tokens but %d amounts",
				hexAddress(accountAddress), len(tokens), len(tokenAmounts))
		}

		withdrawals = append(withdrawals, tokenValue{token, tokenAmounts[i]})
	}

	for _, w := range withdrawals {
		err := r.handleTokenWithdrawal(ctx, accountAddress, w.token, w.amount)
		if err != nil {
			return err
		}

		r.handleTokenWithdrawalEvent(withdrawalEventID, w.token, w.amount, accountAddress)
	}

	return nil
}

// handleInitiateControlTransfer is handleInitiateControlTransfer of
// polygon.mapping.ts.
//
// InitiateControlTransfer(address indexed split,
// address indexed newPotentialController).
func handleInitiateControlTransfer(ctx context.Context, r *logRun, args abi.Args) error {
	splitAddress, err := argAddress(args, "split")
	if err != nil {
		return err
	}

	newPotentialController, err := argAddress(args, "newPotentialController")
	if err != nil {
		return err
	}

	previous, err := r.getSplit(ctx, splitAddress)
	if err != nil {
		return err
	}

	split := clone(previous)

	err = r.createAccount(ctx, newPotentialController, typeUser)
	if err != nil {
		return err
	}

	split.PendingController = newPotentialController

	if err := r.saveSplit(ctx, splitAddress, split); err != nil {
		return err
	}

	r.saveControlTransferEvents(splitAddress, "initiate",
		split.GetController(), newPotentialController)

	return nil
}

// handleCancelControlTransfer is handleCancelControlTransfer of
// polygon.mapping.ts.
//
// CancelControlTransfer(address indexed split).
func handleCancelControlTransfer(ctx context.Context, r *logRun, args abi.Args) error {
	splitAddress, err := argAddress(args, "split")
	if err != nil {
		return err
	}

	previous, err := r.getSplit(ctx, splitAddress)
	if err != nil {
		return err
	}

	split := clone(previous)

	oldPotentialController := previous.GetPendingController()
	split.PendingController = zeroAddress

	if err := r.saveSplit(ctx, splitAddress, split); err != nil {
		return err
	}

	r.saveControlTransferEvents(splitAddress, "cancel",
		split.GetController(), oldPotentialController)

	return nil
}

// handleControlTransfer is handleControlTransfer of polygon.mapping.ts.
//
// ControlTransfer(address indexed split, address indexed previousController,
// address indexed newController).
func handleControlTransfer(ctx context.Context, r *logRun, args abi.Args) error {
	splitAddress, err := argAddress(args, "split")
	if err != nil {
		return err
	}

	newController, err := argAddress(args, "newController")
	if err != nil {
		return err
	}

	previous, err := r.getSplit(ctx, splitAddress)
	if err != nil {
		return err
	}

	split := clone(previous)

	// The old controller is the stored one, not the event's argument.
	oldController := previous.GetController()
	split.Controller = newController
	split.PendingController = zeroAddress

	if err := r.saveSplit(ctx, splitAddress, split); err != nil {
		return err
	}

	r.saveControlTransferEvents(splitAddress, "transfer", oldController, newController)

	return nil
}
