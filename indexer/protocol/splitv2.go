package protocol

import (
	"context"
	"fmt"
	"math/big"
	"strconv"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// This file is the port of split-factory-v2.mapping.ts,
// split-factory-v2-1.mapping.ts, split-factory-v2-2.mapping.ts (the
// SplitCreated variants of the six factories) and split-wallet-v2.mapping.ts
// (the events of a split wallet).

// splitParams is the SplitV2Lib.Split tuple of the v2 events:
// (address[] recipients, uint256[] allocations, uint256 totalAllocation,
// uint16 distributionIncentive).
type splitParams struct {
	recipients            [][]byte
	allocations           []*big.Int
	totalAllocation       *big.Int
	distributionIncentive *big.Int
}

func argSplitParams(args abi.Args, name string) (*splitParams, error) {
	tuple, err := argTuple(args, name, 4)
	if err != nil {
		return nil, err
	}

	params := &splitParams{}

	if params.recipients, err = addressList(tuple[0], name+".recipients"); err != nil {
		return nil, err
	}

	if params.allocations, err = uintList(tuple[1], name+".allocations"); err != nil {
		return nil, err
	}

	if params.totalAllocation, err = uintValue(tuple[2], name+".totalAllocation"); err != nil {
		return nil, err
	}

	params.distributionIncentive, err = uintValue(tuple[3], name+".distributionIncentive")
	if err != nil {
		return nil, err
	}

	return params, nil
}

// splitCreatedVariant is what distinguishes the SplitCreated handlers: the
// factory's version and flow, and whether the event carries a salt.
type splitCreatedVariant struct {
	accountType spxpb.AccountType
	push        bool
	// salted is true for SplitCreated(..., bytes32 salt). The variants
	// without a fifth argument and with a nonce store no salt.
	salted bool
}

// handleSplitCreated returns the handler of one SplitCreated variant. It is
// _handleSplitCreated of split-factory-v2.mapping.ts together with the thin
// handlers of the three factory mapping files that call it.
//
// SplitCreated(address indexed split, Split splitParams, address owner,
// address creator[, bytes32 salt | uint256 nonce]).
func handleSplitCreated(variant splitCreatedVariant) applyFunc {
	return func(ctx context.Context, r *logRun, args abi.Args) error {
		splitAddress, err := argAddress(args, "split")
		if err != nil {
			return err
		}

		// The original reads both the owner and the creator of the split
		// from event.params.owner; the event's creator argument is unused.
		owner, err := argAddress(args, "owner")
		if err != nil {
			return err
		}

		params, err := argSplitParams(args, "splitParams")
		if err != nil {
			return err
		}

		var salt []byte

		if variant.salted {
			if salt, err = args.Bytes("salt"); err != nil {
				return fmt.Errorf("protocol: SplitCreated: %w", err)
			}
		}

		if err := r.createAccount(ctx, splitAddress, variant.accountType); err != nil {
			return err
		}

		// "new Split(splitAddress)": a factory creates an address once.
		previous, err := r.splitRecord(ctx, splitAddress)
		if err != nil {
			return err
		}

		split := &spxpb.Split{
			Controller:        owner,
			PendingController: zeroAddress,
			DistributorFee:    account.AmountBytes(params.distributionIncentive),
			Direction:         spxpb.DistributeDirection_DISTRIBUTE_DIRECTION_PULL,
			Creator:           owner,
			Salt:              salt,
		}

		if variant.push {
			split.Direction = spxpb.DistributeDirection_DISTRIBUTE_DIRECTION_PUSH
		}

		// Once for split.controller and once for split.creator.
		for range 2 {
			if err := r.createAndUpdateAccount(ctx, owner); err != nil {
				return err
			}
		}

		r.saveSetSplitEvent(splitAddress, "create")

		err = r.setRecipients(ctx, splitAddress, split, params.recipients, params.allocations,
			recipientHooks{
				before: func(accountAddress []byte) error {
					return r.createAndUpdateAccount(ctx, accountAddress)
				},
				added: func(recipient *spxpb.Recipient) {
					r.saveSplitRecipientAddedEvent(splitAddress, recipient, params.totalAllocation)
				},
			})
		if err != nil {
			return err
		}

		// "SplitWalletV2.create(address)": follow the wallet from now on.
		err = r.trackContract(ctx, splitAddress, chain.KindSplitWalletV2, variant.accountType)
		if err != nil {
			return err
		}

		return r.saveSplit(ctx, splitAddress, previous, split)
	}
}

// handleSplitUpdated is handleSplitUpdated of split-wallet-v2.mapping.ts.
//
// SplitUpdated(Split _split).
func handleSplitUpdated(ctx context.Context, r *logRun, args abi.Args) error {
	splitAddress := r.log.Address

	params, err := argSplitParams(args, "_split")
	if err != nil {
		return err
	}

	r.saveSetSplitEvent(splitAddress, "update")

	previous, err := r.getSplit(ctx, splitAddress)
	if err != nil {
		return err
	}

	split, err := cloneSplit(previous)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, splitAddress); err != nil {
		return err
	}

	err = r.setRecipients(ctx, splitAddress, split, params.recipients, params.allocations,
		recipientHooks{
			before: func(accountAddress []byte) error {
				return r.createAccount(ctx, accountAddress, spxpb.AccountType_ACCOUNT_TYPE_USER)
			},
			added: func(recipient *spxpb.Recipient) {
				r.saveSplitRecipientAddedEvent(splitAddress, recipient, params.totalAllocation)
			},
			removed: func(recipient *spxpb.Recipient) {
				r.saveSplitRecipientRemovedEvent(splitAddress, recipient)
			},
		})
	if err != nil {
		return err
	}

	// The original guards this with "split.distributorFee !== distributeFee",
	// which compares two BigInt objects by reference and is always true: the
	// event is written on every SplitUpdated, changed fee or not.
	event := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTION_FEE_UPDATED,
		jointID(prefixDistributeFeeUpdated, r.txHash, r.logIdx), splitAddress)
	event.event.UpstreamAccount = splitAddress
	event.event.SetData(encodeData(
		pair{"distributorFee", params.distributionIncentive.String()},
	))
	r.events.save(event)

	split.DistributorFee = account.AmountBytes(params.distributionIncentive)

	return r.saveSplit(ctx, splitAddress, previous, split)
}

// handleSplitDistributed is handleSplitDistributed of
// split-wallet-v2.mapping.ts.
//
// SplitDistributed(address indexed token, address indexed distributor,
// uint256 amount).
func handleSplitDistributed(ctx context.Context, r *logRun, args abi.Args) error {
	splitAddress := r.log.Address

	token, err := argAddress(args, "token")
	if err != nil {
		return err
	}

	distributor, err := argAddress(args, "distributor")
	if err != nil {
		return err
	}

	amount, err := argUint(args, "amount")
	if err != nil {
		return err
	}

	if err := r.saveDistributeEvent(ctx, splitAddress, token, amount, distributor); err != nil {
		return err
	}

	split, err := r.getSplit(ctx, splitAddress)
	if err != nil {
		return err
	}

	recipients := loadRecipients(splitAddress, split)

	// getTotalAllocation: the sum of the stored allocations.
	totalAllocation := new(big.Int)
	for _, recipient := range recipients {
		totalAllocation.Add(totalAllocation, amountOf(recipient.GetOwnership()))
	}

	if err := r.saveToken(ctx, token); err != nil {
		return err
	}

	if err := r.updateDistributionAmount(ctx, splitAddress, token, amount); err != nil {
		return err
	}

	if err := r.updateAccount(ctx, splitAddress); err != nil {
		return err
	}

	// The original divides by totalAllocation without a check and would
	// stop on a split without allocations.
	if totalAllocation.Sign() == 0 &&
		(len(recipients) > 0 || len(split.GetDistributorFee()) > 0) {
		return fmt.Errorf("protocol: split %s: total allocation is zero", hexAddress(splitAddress))
	}

	amount = new(big.Int).Set(amount)

	if fee := amountOf(split.GetDistributorFee()); fee.Sign() != 0 {
		distributorAmount := new(big.Int).Mul(amount, fee)
		distributorAmount.Quo(distributorAmount, totalAllocation)
		amount.Sub(amount, distributorAmount)

		if !isZeroAddress(distributor) {
			err := r.createAccount(ctx, distributor, spxpb.AccountType_ACCOUNT_TYPE_USER)
			if err != nil {
				return err
			}

			// The distributor gets a receiveDistributionEvent, not a
			// distributeDistributionEvent as in v1. If the distributor is
			// a recipient too, the recipient's event below has the same id
			// and replaces this one.
			r.saveReceiveDistributionEvent(splitAddress, distributor, token, distributorAmount)
		}
	}

	for _, recipient := range recipients {
		recipientAmount := new(big.Int).Mul(amount, amountOf(recipient.GetOwnership()))
		recipientAmount.Quo(recipientAmount, totalAllocation)

		r.saveReceiveDistributionEvent(splitAddress, recipient.GetAccount(), token, recipientAmount)

		// Not ported: for a push split the original goes on with
		//
		//	addContractEarnings(splitId, recipient.id, tokenId, recipientAmount)
		//	addContractWithdrawals(splitId, recipient.id, tokenId, recipientAmount)
		//
		// (split-wallet-v2.mapping.ts, lines 340 and 341). recipient.id is
		// the SplitRecipient entity's id, "{split}-{recipient}-{idx}", not
		// an account, so these rows hang on an account that does not exist
		// and nothing in the old explorer could read them. They are not
		// stored (architecture.md, principle 5); the importer skips the
		// same rows of the dump. In the pull flow the earnings follow from
		// the warehouse's Transfer events.
	}

	return nil
}

// handleOwnershipTransferred is handleOwnershipTransferred of
// split-wallet-v2.mapping.ts.
//
// OwnershipTransferred(address indexed oldOwner, address indexed newOwner).
func handleOwnershipTransferred(ctx context.Context, r *logRun, args abi.Args) error {
	splitAddress := r.log.Address

	oldOwner, err := argAddress(args, "oldOwner")
	if err != nil {
		return err
	}

	newOwner, err := argAddress(args, "newOwner")
	if err != nil {
		return err
	}

	event := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_OWNERSHIP_TRANSFERRED,
		jointID(prefixOwnershipTransferred, r.txHash, r.logIdx), splitAddress)
	event.event.UpstreamAccount = splitAddress
	event.event.SetData(encodeData(
		pair{"oldOwner", hexAddress(oldOwner)},
		pair{"newOwner", hexAddress(newOwner)},
	))

	if err := r.createAndUpdateAccount(ctx, newOwner); err != nil {
		return err
	}

	r.events.save(event)

	r.saveControlTransferEvents(splitAddress, "transfer", oldOwner, newOwner)

	previous, err := r.getSplit(ctx, splitAddress)
	if err != nil {
		return err
	}

	split, err := cloneSplit(previous)
	if err != nil {
		return err
	}

	split.Controller = newOwner

	return r.saveSplit(ctx, splitAddress, previous, split)
}

// handleSetPaused is handleSetPaused of split-wallet-v2.mapping.ts.
//
// SetPaused(bool paused).
func handleSetPaused(ctx context.Context, r *logRun, args abi.Args) error {
	splitAddress := r.log.Address

	paused, err := args.Bool("paused")
	if err != nil {
		return fmt.Errorf("protocol: SetPaused: %w", err)
	}

	event := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTION_PAUSED,
		jointID(prefixDistributionPaused, r.txHash, r.logIdx), splitAddress)
	event.event.SetData(encodeData(pair{"paused", strconv.FormatBool(paused)}))
	r.events.save(event)

	previous, err := r.getSplit(ctx, splitAddress)
	if err != nil {
		return err
	}

	split, err := cloneSplit(previous)
	if err != nil {
		return err
	}

	split.Paused = paused

	return r.saveSplit(ctx, splitAddress, previous, split)
}

// handleExecCalls is handleExecCalls of split-wallet-v2.mapping.ts.
//
// ExecCalls((address to, uint256 value, bytes data)[] calls).
//
// The original saves each call as a Call entity with the id
// "{tx hash}-{to}-{index}" that points at the event. Here the calls travel
// inside the event. Two ExecCalls logs of one transaction that call the same
// address at the same index give the same Call id in the subgraph, where the
// later one replaces the earlier one; here both events keep their calls.
func handleExecCalls(_ context.Context, r *logRun, args abi.Args) error {
	wallet := r.log.Address

	value, ok := args.Get("calls")
	if !ok {
		return fmt.Errorf("protocol: ExecCalls: no argument %q", "calls")
	}

	calls, err := sliceValue(value, "calls")
	if err != nil {
		return err
	}

	event := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WALLET_EXEC_CALL,
		jointID(prefixWalletExecCall, r.txHash, r.logIdx), wallet)
	event.event.UpstreamAccount = wallet
	event.event.Calls = make([]*spxpb.Call, 0, len(calls))

	for i, item := range calls {
		call, err := sliceValue(item, "call")
		if err != nil {
			return err
		}

		if len(call) != 3 {
			return fmt.Errorf("protocol: ExecCalls: call has %d components, want 3", len(call))
		}

		to, err := addressValue(call[0], "call.to")
		if err != nil {
			return err
		}

		amount, err := uintValue(call[1], "call.value")
		if err != nil {
			return err
		}

		data, ok := call[2].([]byte)
		if !ok {
			return fmt.Errorf("protocol: ExecCalls: call.data is not bytes (%T)", call[2])
		}

		event.event.Calls = append(event.event.Calls, &spxpb.Call{
			Idx:   uint32(i),
			To:    to,
			Data:  data,
			Value: account.AmountBytes(amount),
		})
	}

	r.events.save(event)

	return nil
}
