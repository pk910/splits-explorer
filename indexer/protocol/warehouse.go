package protocol

import (
	"bytes"
	"context"
	"fmt"
	"math/big"
	"strconv"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/activity"
)

// This file is the port of splits-warehouse.mapping.ts: the events of the
// SplitsWarehouse contract.

// tokenOfID is convertIdToToken of splits-warehouse.mapping.ts: the
// warehouse's ERC-6909 token id is the token's address as a number. Ids
// wider than 160 bits do not occur (the contract builds every id from an
// address); the original would stop on one.
func tokenOfID(id *big.Int) ([]byte, error) {
	if id.Sign() < 0 || id.BitLen() > 160 {
		return nil, fmt.Errorf("protocol: warehouse token id %s is not an address", id)
	}

	return id.FillBytes(make([]byte, 20)), nil
}

// handleWarehouseTransfer is handleTransfer of splits-warehouse.mapping.ts.
//
// Transfer(address caller, address indexed sender, address indexed receiver,
// uint256 indexed id, uint256 amount).
func handleWarehouseTransfer(ctx context.Context, r *logRun, args abi.Args) error {
	warehouse := r.log.Address

	caller, err := argAddress(args, "caller")
	if err != nil {
		return err
	}

	sender, err := argAddress(args, "sender")
	if err != nil {
		return err
	}

	receiver, err := argAddress(args, "receiver")
	if err != nil {
		return err
	}

	id, err := argUint(args, "id")
	if err != nil {
		return err
	}

	amount, err := argUint(args, "amount")
	if err != nil {
		return err
	}

	if err := r.getBasicContract(ctx, warehouse); err != nil {
		return err
	}

	for _, address := range [][]byte{caller, sender, receiver} {
		if err := r.createAndUpdateAccount(ctx, address); err != nil {
			return err
		}
	}

	token, err := tokenOfID(id)
	if err != nil {
		return err
	}

	if err := r.saveToken(ctx, token); err != nil {
		return err
	}

	transferEventID := jointID(prefixWarehouseTransfer, r.txHash, r.logIdx)

	transfer := r.newEvent(activity.WarehouseTransfer,
		transferEventID, sender)
	transfer.setData(
		pair{"caller", hexAddress(caller)},
		pair{"sender", hexAddress(sender)},
		pair{"receiver", hexAddress(receiver)},
		pair{"token", hexAddress(token)},
		pair{"amount", amount.String()},
	)
	r.events.save(transfer)

	// The original also builds a warehouseSentTransferEvent ("wste") for the
	// sender but never saves it: no such event exists.

	// The received event is saved without a transaction. Neither of the
	// two events has a line: transfers inside the warehouse are not shown.
	received := r.newEvent(activity.WarehouseReceivedTransfer,
		jointID(prefixReceivedTransfer, r.txHash, r.logIdx), receiver)
	received.event.TxHash = nil
	received.upstreamID = transferEventID
	r.events.save(received)

	// Signed on purpose: a deposit comes from the zero address, whose
	// balance goes below zero.
	err = r.updateContractTokenBalance(ctx, warehouse, sender, token, new(big.Int).Neg(amount))
	if err != nil {
		return err
	}

	if err := r.updateContractTokenBalance(ctx, warehouse, receiver, token, amount); err != nil {
		return err
	}

	switch {
	case !isZeroAddress(sender):
		// Transfer between accounts.
		return r.addContractEarnings(ctx, sender, receiver, token, amount)
	case !bytes.Equal(caller, receiver):
		// Deposit on behalf of the receiver. The original also counts it
		// as a deposit of the receiver; deposits are not kept.
		return r.addContractEarnings(ctx, caller, receiver, token, amount)
	default:
		return nil
	}
}

// handleWarehouseWithdraw is handleWithdraw of splits-warehouse.mapping.ts.
//
// Withdraw(address indexed owner, address indexed token,
// address indexed withdrawer, uint256 amount, uint256 reward).
func handleWarehouseWithdraw(ctx context.Context, r *logRun, args abi.Args) error {
	warehouse := r.log.Address

	owner, err := argAddress(args, "owner")
	if err != nil {
		return err
	}

	token, err := argAddress(args, "token")
	if err != nil {
		return err
	}

	withdrawer, err := argAddress(args, "withdrawer")
	if err != nil {
		return err
	}

	amount, err := argUint(args, "amount")
	if err != nil {
		return err
	}

	reward, err := argUint(args, "reward")
	if err != nil {
		return err
	}

	if err := r.getBasicContract(ctx, warehouse); err != nil {
		return err
	}

	if err := r.createAndUpdateAccount(ctx, owner); err != nil {
		return err
	}

	if err := r.createAndUpdateAccount(ctx, withdrawer); err != nil {
		return err
	}

	if err := r.saveToken(ctx, token); err != nil {
		return err
	}

	event := r.newEvent(activity.WarehouseWithdraw,
		jointID(prefixWarehouseWithdraw, r.txHash, r.logIdx), owner)
	event.setData(
		pair{"withdrawer", hexAddress(withdrawer)},
		pair{"owner", hexAddress(owner)},
		pair{"token", hexAddress(token)},
		pair{"amount", amount.String()},
		pair{"reward", reward.String()},
	)
	r.events.save(event)

	return r.addContractWithdrawals(ctx, owner, token, amount)
}

// handleWarehouseApproval is handleApproval of splits-warehouse.mapping.ts.
//
// Approval(address indexed owner, address indexed spender,
// uint256 indexed id, uint256 amount).
func handleWarehouseApproval(ctx context.Context, r *logRun, args abi.Args) error {
	owner, err := argAddress(args, "owner")
	if err != nil {
		return err
	}

	spender, err := argAddress(args, "spender")
	if err != nil {
		return err
	}

	amount, err := argUint(args, "amount")
	if err != nil {
		return err
	}

	if err := r.createAndUpdateAccount(ctx, owner); err != nil {
		return err
	}

	if err := r.createAndUpdateAccount(ctx, spender); err != nil {
		return err
	}

	event := r.newEvent(activity.WarehouseApproval,
		jointID(prefixApproval, r.txHash, r.logIdx), owner)
	event.setData(
		pair{"owner", hexAddress(owner)},
		pair{"spender", hexAddress(spender)},
		pair{"amount", amount.String()},
	)
	r.events.save(event)

	return nil
}

// handleWarehouseOperatorSet is handleOperatorSet of
// splits-warehouse.mapping.ts.
//
// OperatorSet(address indexed owner, address indexed spender, bool approved).
func handleWarehouseOperatorSet(ctx context.Context, r *logRun, args abi.Args) error {
	owner, err := argAddress(args, "owner")
	if err != nil {
		return err
	}

	operator, err := argAddress(args, "spender")
	if err != nil {
		return err
	}

	if err := r.createAndUpdateAccount(ctx, owner); err != nil {
		return err
	}

	if err := r.createAndUpdateAccount(ctx, operator); err != nil {
		return err
	}

	// The original fills a data map (owner, operator, approved) but never
	// assigns it to the event: the event has no data.
	r.events.save(r.newEvent(activity.WarehouseOperatorSet,
		jointID(prefixOperatorSet, r.txHash, r.logIdx), owner))

	return nil
}

// handleWarehouseNonceInvalidation is handleNonceInvalidation of
// splits-warehouse.mapping.ts.
//
// NonceInvalidation(address indexed owner, uint256 indexed nonce).
func handleWarehouseNonceInvalidation(ctx context.Context, r *logRun, args abi.Args) error {
	owner, err := argAddress(args, "owner")
	if err != nil {
		return err
	}

	nonce, err := argUint(args, "nonce")
	if err != nil {
		return err
	}

	if err := r.createAndUpdateAccount(ctx, owner); err != nil {
		return err
	}

	event := r.newEvent(activity.WarehouseNonceInvalidation,
		jointID(prefixNonceInvalidation, r.txHash, r.logIdx), owner)
	event.setData(pair{"nonce", nonce.String()})
	r.events.save(event)

	return nil
}

// handleWarehouseWithdrawConfigUpdated is handleWithdrawConfigUpdated of
// splits-warehouse.mapping.ts.
//
// WithdrawConfigUpdated(address indexed owner,
// (uint16 incentive, bool paused) config).
func handleWarehouseWithdrawConfigUpdated(ctx context.Context, r *logRun, args abi.Args) error {
	owner, err := argAddress(args, "owner")
	if err != nil {
		return err
	}

	config, err := argTuple(args, "config", 2)
	if err != nil {
		return err
	}

	incentive, err := uintValue(config[0], "config.incentive")
	if err != nil {
		return err
	}

	paused, ok := config[1].(bool)
	if !ok {
		return fmt.Errorf("protocol: config.paused is not a bool (%T)", config[1])
	}

	if err := r.createAndUpdateAccount(ctx, owner); err != nil {
		return err
	}

	// The original keeps the configuration in an entity of the owner. The
	// files keep the event only.
	event := r.newEvent(
		activity.WarehouseWithdrawConfigUpdate,
		jointID(prefixWithdrawConfigUpdate, r.txHash, r.logIdx), owner)
	event.setData(
		pair{"incentive", incentive.String()},
		pair{"paused", strconv.FormatBool(paused)},
	)
	r.events.save(event)

	return nil
}
