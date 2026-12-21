package protocol

import (
	"bytes"
	"context"
	"fmt"
	"math/big"
	"sort"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// This file is the port of pass-through-wallet.mapping.ts (the
// PassThroughWalletFactory's CreatePassThroughWallet and the events of a
// pass-through wallet, with the swap accounting of diversifiers) and of
// handleCreateDiversifier of templates.mapping.ts.

// Event id prefixes of pass-through-wallet.mapping.ts.
const (
	prefixCreatePassThroughWallet  = "cptwe"
	prefixUpdatePassThroughAccount = "uptae"
	prefixPassThroughFunds         = "ptfe"
	prefixOwnerSwapDiversifier     = "osdfe"
)

// diversifierFactoryAddress is DIVERSIFIER_FACTORY_ADDRESS of
// pass-through-wallet.mapping.ts. The original compares a wallet's owner
// with this constant on every chain, and it is the factory's address on
// Ethereum mainnet only (the other chains have their factory elsewhere). So
// only on mainnet do the split and the swappers of a diversifier get their
// parentEntityType; the dump shows the same. The constant is ported as it
// is instead of being replaced by the chain's own factory address.
var diversifierFactoryAddress = []byte{
	0x78, 0x79, 0x19, 0x97, 0x48, 0x3f, 0x25, 0x21, 0x7f, 0x4c,
	0x3f, 0xe2, 0xa5, 0x68, 0xfe, 0x3e, 0xfa, 0xf7, 0x78, 0x84,
}

// walletRecord is PassThroughWallet.load.
func (r *logRun) walletRecord(
	ctx context.Context,
	address []byte,
) (*spxpb.PassThroughWallet, error) {
	file, err := r.file(ctx, address)
	if err != nil {
		return nil, err
	}

	return file.State().PassThroughWallet(), nil
}

// getPassThroughWallet is getPassThroughWallet of helpers.ts. It returns the
// stored wallet and a copy to change.
func (r *logRun) getPassThroughWallet(
	ctx context.Context,
	address []byte,
) (previous, next *spxpb.PassThroughWallet, err error) {
	if previous, err = r.walletRecord(ctx, address); err != nil {
		return nil, nil, err
	}

	if previous == nil {
		return nil, nil, fmt.Errorf("%w: %s", ErrNoPassThroughWallet, hexAddress(address))
	}

	if next, err = cloneRecord(previous); err != nil {
		return nil, nil, err
	}

	return previous, next, nil
}

// walletRowEqual compares the columns of the PassThroughWallet entity
// itself; its swap balances are entities of their own.
func walletRowEqual(a, b *spxpb.PassThroughWallet) bool {
	return a.GetParent() == b.GetParent() &&
		bytes.Equal(a.GetOwner(), b.GetOwner()) &&
		a.GetPaused() == b.GetPaused() &&
		bytes.Equal(a.GetPassThroughAccount(), b.GetPassThroughAccount())
}

// savePassThroughWallet is passThroughWallet.save() together with the saves
// of the wallet's swap balances and their outputs, which live inside its
// record, in the importer's order. It keeps the reverse lookups in step:
// OWNER on the owner's address and PASS_THROUGH on the pass-through
// account's. See saveSwapper for when the relations are written.
func (r *logRun) savePassThroughWallet(
	ctx context.Context,
	address []byte,
	previous, next *spxpb.PassThroughWallet,
) error {
	rowChanged := previous == nil || !walletRowEqual(previous, next)

	sort.SliceStable(next.SwapBalances, func(i, j int) bool {
		return bytes.Compare(next.SwapBalances[i].GetInputToken(),
			next.SwapBalances[j].GetInputToken()) < 0
	})

	for _, balance := range next.GetSwapBalances() {
		sort.SliceStable(balance.Outputs, func(i, j int) bool {
			return bytes.Compare(balance.Outputs[i].GetToken(), balance.Outputs[j].GetToken()) < 0
		})
	}

	if !rowChanged && proto.Equal(previous, next) {
		return nil
	}

	file, err := r.file(ctx, address)
	if err != nil {
		return err
	}

	file.Set(&spxpb.StateRecord{
		Record: &spxpb.StateRecord_PassThroughWallet{PassThroughWallet: next},
	})

	if !rowChanged {
		return nil
	}

	return r.moveRelations(ctx, address, previous != nil, []heldRole{
		{role: spxpb.Role_ROLE_OWNER, old: previous.GetOwner(), new: next.GetOwner()},
		{
			role: spxpb.Role_ROLE_PASS_THROUGH, old: previous.GetPassThroughAccount(),
			new: next.GetPassThroughAccount(), zeroCounts: true,
		},
	})
}

// handleCreatePassThroughWallet is handleCreatePassThroughWallet of
// pass-through-wallet.mapping.ts.
//
// CreatePassThroughWallet(address indexed passThroughWallet,
// (address owner, bool paused, address passThrough) params).
func handleCreatePassThroughWallet(ctx context.Context, r *logRun, args abi.Args) error {
	walletAddress, err := argAddress(args, "passThroughWallet")
	if err != nil {
		return err
	}

	params, err := argTuple(args, "params", 3)
	if err != nil {
		return err
	}

	owner, err := addressValue(params[0], "params.owner")
	if err != nil {
		return err
	}

	paused, err := boolValue(params[1], "params.paused")
	if err != nil {
		return err
	}

	passThrough, err := addressValue(params[2], "params.passThrough")
	if err != nil {
		return err
	}

	err = r.createAccount(ctx, walletAddress, spxpb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET)
	if err != nil {
		return err
	}

	// "new PassThroughWallet(id)": a factory creates an address once. Swap
	// balances are entities of their own and would outlive a second
	// creation.
	previous, err := r.walletRecord(ctx, walletAddress)
	if err != nil {
		return err
	}

	wallet := &spxpb.PassThroughWallet{
		Owner:              owner,
		Paused:             paused,
		PassThroughAccount: passThrough,
	}

	if previous != nil {
		kept, err := cloneRecord(previous)
		if err != nil {
			return err
		}

		wallet.SwapBalances = kept.GetSwapBalances()
	}

	// A diversifier's wallet is created with the zero address as its
	// pass-through account, which gets a user account here like any other.
	for _, user := range [][]byte{owner, passThrough} {
		if err := r.createAccount(ctx, user, spxpb.AccountType_ACCOUNT_TYPE_USER); err != nil {
			return err
		}
	}

	if err := r.savePassThroughWallet(ctx, walletAddress, previous, wallet); err != nil {
		return err
	}

	// "PassThroughWalletTemplate.create(address)": follow the wallet.
	err = r.trackContract(ctx, walletAddress, chain.KindPassThroughWallet,
		spxpb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET)
	if err != nil {
		return err
	}

	event := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_CREATE_PASS_THROUGH_WALLET,
		jointID(prefixCreatePassThroughWallet, r.txHash, r.logIdx), walletAddress)
	event.event.SetData(encodeData(pair{"passThroughAccount", hexAddress(passThrough)}))
	r.events.save(event)

	return nil
}

// handleCreateDiversifier is handleCreateDiversifier of templates.mapping.ts:
// the wallet the DiversifierFactory has created is a diversifier.
//
// CreateDiversifier(address indexed diversifier).
func handleCreateDiversifier(ctx context.Context, r *logRun, args abi.Args) error {
	walletAddress, err := argAddress(args, "diversifier")
	if err != nil {
		return err
	}

	previous, wallet, err := r.getPassThroughWallet(ctx, walletAddress)
	if err != nil {
		return err
	}

	wallet.Parent = spxpb.ParentEntityType_PARENT_ENTITY_TYPE_DIVERSIFIER

	// The split and the swappers behind the wallet get their parent type in
	// handleWalletSetPassThrough.
	return r.savePassThroughWallet(ctx, walletAddress, previous, wallet)
}

// markDiversifierSplit is the block of handleSetPassThrough that names the
// diversifier as the parent of the split the wallet passes funds on to, and
// of the swappers among the split's recipients.
func (r *logRun) markDiversifierSplit(ctx context.Context, splitAddress []byte) error {
	previous, err := r.getSplit(ctx, splitAddress)
	if err != nil {
		return err
	}

	split, err := cloneSplit(previous)
	if err != nil {
		return err
	}

	split.Parent = spxpb.ParentEntityType_PARENT_ENTITY_TYPE_DIVERSIFIER

	if err := r.saveSplit(ctx, splitAddress, previous, split); err != nil {
		return err
	}

	for _, recipient := range loadRecipients(splitAddress, split) {
		stored, err := r.swapperRecord(ctx, recipient.GetAccount())
		if err != nil {
			return err
		}

		if stored == nil {
			continue
		}

		swapper, err := cloneRecord(stored)
		if err != nil {
			return err
		}

		swapper.Parent = spxpb.ParentEntityType_PARENT_ENTITY_TYPE_DIVERSIFIER

		if err := r.saveSwapper(ctx, recipient.GetAccount(), stored, swapper); err != nil {
			return err
		}
	}

	return nil
}

// handleWalletSetPassThrough is handleSetPassThrough of
// pass-through-wallet.mapping.ts.
//
// SetPassThrough(address passThrough).
func handleWalletSetPassThrough(ctx context.Context, r *logRun, args abi.Args) error {
	walletAddress := r.log.Address

	newPassThrough, err := argAddress(args, "passThrough")
	if err != nil {
		return err
	}

	previous, wallet, err := r.getPassThroughWallet(ctx, walletAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, walletAddress); err != nil {
		return err
	}

	err = r.createAccount(ctx, newPassThrough, spxpb.AccountType_ACCOUNT_TYPE_USER)
	if err != nil {
		return err
	}

	oldPassThrough := previous.GetPassThroughAccount()
	wallet.PassThroughAccount = newPassThrough

	if err := r.savePassThroughWallet(ctx, walletAddress, previous, wallet); err != nil {
		return err
	}

	// The diversifier factory owns the wallet while it sets it up and
	// points it at the split it has just created.
	if bytes.Equal(wallet.GetOwner(), diversifierFactoryAddress) && isZeroAddress(oldPassThrough) {
		if err := r.markDiversifierSplit(ctx, newPassThrough); err != nil {
			return err
		}
	}

	event := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_UPDATE_PASS_THROUGH_ACCOUNT,
		jointID(prefixUpdatePassThroughAccount, r.txHash, r.logIdx), walletAddress)
	event.event.SetData(encodeData(
		pair{"oldPassThroughAccount", hexAddress(oldPassThrough)},
		pair{"newPassThroughAccount", hexAddress(newPassThrough)},
	))
	r.events.save(event)

	return nil
}

// handleWalletSetPaused is handleSetPaused of pass-through-wallet.mapping.ts.
// The original saves no event.
//
// SetPaused(bool paused).
func handleWalletSetPaused(ctx context.Context, r *logRun, args abi.Args) error {
	walletAddress := r.log.Address

	paused, err := argPaused(args)
	if err != nil {
		return err
	}

	previous, wallet, err := r.getPassThroughWallet(ctx, walletAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, walletAddress); err != nil {
		return err
	}

	wallet.Paused = paused

	return r.savePassThroughWallet(ctx, walletAddress, previous, wallet)
}

// handleWalletOwnershipTransferred is handleOwnershipTransferred of
// pass-through-wallet.mapping.ts. The original saves no event.
//
// OwnershipTransferred(address indexed oldOwner, address indexed newOwner).
func handleWalletOwnershipTransferred(ctx context.Context, r *logRun, args abi.Args) error {
	walletAddress := r.log.Address

	newOwner, err := argAddress(args, "newOwner")
	if err != nil {
		return err
	}

	previous, wallet, err := r.getPassThroughWallet(ctx, walletAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, walletAddress); err != nil {
		return err
	}

	if err := r.createAccount(ctx, newOwner, spxpb.AccountType_ACCOUNT_TYPE_USER); err != nil {
		return err
	}

	wallet.Owner = newOwner

	return r.savePassThroughWallet(ctx, walletAddress, previous, wallet)
}

// handleWalletPassThrough is handlePassThrough of
// pass-through-wallet.mapping.ts: the wallet has sent its balances of some
// tokens on to its pass-through account.
//
// PassThrough(address indexed passThrough, address[] tokens,
// uint256[] amounts).
func handleWalletPassThrough(ctx context.Context, r *logRun, args abi.Args) error {
	walletAddress := r.log.Address

	tokens, err := argAddressList(args, "tokens")
	if err != nil {
		return err
	}

	amounts, err := argUintList(args, "amounts")
	if err != nil {
		return err
	}

	// The contract emits one amount per token; the original would stop on
	// a shorter list.
	if len(amounts) < len(tokens) {
		return fmt.Errorf("protocol: PassThrough: %d tokens but %d amounts", len(tokens),
			len(amounts))
	}

	wallet, err := r.walletRecord(ctx, walletAddress)
	if err != nil {
		return err
	}

	if wallet == nil {
		return fmt.Errorf("%w: %s", ErrNoPassThroughWallet, hexAddress(walletAddress))
	}

	if err := r.updateAccount(ctx, walletAddress); err != nil {
		return err
	}

	fundsID := jointID(prefixPassThroughFunds, r.txHash, r.logIdx)

	funds := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_PASS_THROUGH_FUNDS,
		fundsID, walletAddress)
	funds.event.Balances = make([]*spxpb.TokenValue, 0, len(tokens))

	for i, token := range tokens {
		if err := r.saveToken(ctx, token); err != nil {
			return err
		}

		if err := r.updateDistributionAmount(ctx, walletAddress, token, amounts[i]); err != nil {
			return err
		}

		// A PassThroughFundsBalance entity per token of the event: a token
		// named twice keeps its last amount.
		balance := &spxpb.TokenValue{Token: token, Amount: account.AmountBytes(amounts[i])}
		replaced := false

		for at, existing := range funds.event.GetBalances() {
			if bytes.Equal(existing.GetToken(), token) {
				funds.event.Balances[at] = balance
				replaced = true

				break
			}
		}

		if !replaced {
			funds.event.Balances = append(funds.event.Balances, balance)
		}
	}

	// The importer keeps these rows in the order of the dump, which within
	// a block is whatever order graph-node wrote them in and cannot be
	// derived from the event; here they are ordered by their id, that is
	// by token.
	sort.SliceStable(funds.event.Balances, func(i, j int) bool {
		return bytes.Compare(funds.event.Balances[i].GetToken(),
			funds.event.Balances[j].GetToken()) < 0
	})

	r.events.save(funds)

	received := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_PASS_THROUGH_FUNDS,
		jointID(prefixReceive, fundsID), wallet.GetPassThroughAccount())
	received.event.UpstreamAccount = walletAddress
	received.upstreamID = fundsID
	r.events.save(received)

	return nil
}

// handleWalletExecCalls is handleExecCalls of pass-through-wallet.mapping.ts:
// the owner of a diversifier has swapped the wallet's funds himself and sent
// the proceeds to the recipients. What was swapped for whom is worked out
// from the calls and from the other logs of the transaction
// (handleOwnerSwap).
//
// ExecCalls((address to, uint256 value, bytes data)[] calls).
func handleWalletExecCalls(ctx context.Context, r *logRun, args abi.Args) error {
	walletAddress := r.log.Address

	calls, err := execCalls(args)
	if err != nil {
		return err
	}

	previous, wallet, err := r.getPassThroughWallet(ctx, walletAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, walletAddress); err != nil {
		return err
	}

	swap := &diversifierSwap{run: r, walletAddress: walletAddress, wallet: wallet}

	if err := swap.handle(ctx, calls); err != nil {
		return err
	}

	return r.savePassThroughWallet(ctx, walletAddress, previous, wallet)
}

// ethTransfer is EthTransferData of pass-through-wallet.mapping.ts.
type ethTransfer struct {
	amount      *big.Int
	beneficiary []byte
}

// diversifierSwap is the state of handleOwnerSwap of
// pass-through-wallet.mapping.ts for one ExecCalls log.
type diversifierSwap struct {
	run           *logRun
	walletAddress []byte
	// wallet is the copy of the wallet's record that is being changed.
	wallet *spxpb.PassThroughWallet

	// event is the log's ownerSwapDiversifierFundsEvent, once there is one.
	event *pendingEvent
	// balances are the event's SwapDiversifierFundsBalance entities by id.
	balances map[string]*spxpb.SwapDiversifierBalance
}

// handle is handleOwnerSwap of pass-through-wallet.mapping.ts. Like its
// counterpart for swappers it guesses the swaps from the transaction's
// ERC-20 Transfer and WETH Deposit and Withdrawal logs; the guesses are
// ported as they are.
func (s *diversifierSwap) handle(ctx context.Context, calls []execCall) error {
	r := s.run

	if s.wallet.GetParent() != spxpb.ParentEntityType_PARENT_ENTITY_TYPE_DIVERSIFIER {
		return nil
	}

	split, err := r.splitRecord(ctx, s.wallet.GetPassThroughAccount())
	if err != nil || split == nil {
		return err
	}

	// The beneficiary behind every recipient of the split: the recipient
	// itself or, if it is a swapper, the swapper's beneficiary.
	recipients := loadRecipients(s.wallet.GetPassThroughAccount(), split)
	beneficiaries := make([][]byte, 0, len(recipients))
	swapperBeneficiaries := make([][]byte, 0, len(recipients))

	for _, recipient := range recipients {
		swapper, err := r.swapperRecord(ctx, recipient.GetAccount())
		if err != nil {
			return err
		}

		if swapper == nil {
			beneficiaries = append(beneficiaries, recipient.GetAccount())

			continue
		}

		beneficiaries = append(beneficiaries, swapper.GetBeneficiary())
		swapperBeneficiaries = append(swapperBeneficiaries, swapper.GetBeneficiary())
	}

	isBeneficiary := func(address []byte) bool {
		for _, beneficiary := range beneficiaries {
			if bytes.Equal(address, beneficiary) {
				return true
			}
		}

		return false
	}

	// Direct transfers of ETH to a beneficiary. Their swap balances are
	// written at the end; a WETH Withdrawal log may claim one before.
	ethTransfers := make([]ethTransfer, 0, len(calls))

	for _, call := range calls {
		if isBeneficiary(call.to) {
			ethTransfers = append(ethTransfers, ethTransfer{amount: call.value, beneficiary: call.to})
		}
	}

	logs, err := r.transactionLogs(ctx)
	if err != nil {
		return err
	}

	var (
		pendingInputToken, pendingOutputToken   []byte
		pendingInputAmount, pendingOutputAmount = new(big.Int), new(big.Int)
		pendingOutputBeneficiary                []byte
		pendingSwapperBeneficiary               int
		ethToWethToken                          []byte
		ethToWethAmount                         = new(big.Int)
	)

	clearOutput := func() {
		pendingOutputToken, pendingOutputAmount, pendingOutputBeneficiary = nil, new(big.Int), nil
	}

	clearInput := func() {
		pendingInputToken, pendingInputAmount = nil, new(big.Int)
	}

	for i := range logs {
		moved, err := movedFunds(&logs[i])
		if err != nil {
			return err
		}

		token, amount := moved.token, moved.amount

		switch moved.kind {
		case fundsTransfer:
			if bytes.Equal(moved.from, s.walletAddress) {
				pendingInputToken, pendingInputAmount = token, amount

				// A direct transfer from the wallet to a beneficiary.
				if isBeneficiary(moved.to) {
					if bytes.Equal(token, ethToWethToken) && amount.Cmp(ethToWethAmount) == 0 {
						// An ETH to WETH trade, not WETH to WETH.
						err = s.update(ctx, moved.to, zeroAddress, amount, token, amount)
						ethToWethToken, ethToWethAmount = nil, new(big.Int)
					} else {
						err = s.update(ctx, moved.to, pendingInputToken, pendingInputAmount,
							token, amount)

						clearInput()
					}

					if err != nil {
						return err
					}
				}

				if pendingInputToken != nil && pendingOutputToken != nil {
					// Not a direct transfer, and the output is known: the
					// swap is complete.
					err := s.update(ctx, pendingOutputBeneficiary, pendingInputToken,
						pendingInputAmount, pendingOutputToken, pendingOutputAmount)
					if err != nil {
						return err
					}

					clearInput()
					clearOutput()
				}
			} else if isBeneficiary(moved.to) {
				// The output; the input may come later.
				pendingOutputToken, pendingOutputAmount = token, amount
				pendingOutputBeneficiary = moved.to

				if pendingInputToken != nil {
					err := s.update(ctx, pendingOutputBeneficiary, pendingInputToken,
						pendingInputAmount, pendingOutputToken, pendingOutputAmount)
					if err != nil {
						return err
					}

					clearInput()
					clearOutput()
				}
			}
		case fundsWethWithdrawal:
			if bytes.Equal(moved.from, s.walletAddress) {
				// Counted above as ETH to ETH instead of WETH to ETH: take
				// the newest ETH transfer of that amount off the list.
				var beneficiary []byte

				for at := len(ethTransfers) - 1; at >= 0; at-- {
					if ethTransfers[at].amount.Cmp(amount) == 0 {
						beneficiary = ethTransfers[at].beneficiary
						ethTransfers = append(ethTransfers[:at], ethTransfers[at+1:]...)

						break
					}
				}

				if beneficiary != nil {
					err := s.update(ctx, beneficiary, token, amount, zeroAddress, amount)
					if err != nil {
						return err
					}
				}
			} else if pendingInputToken != nil {
				// A swap with ETH as its output. The original guesses the
				// beneficiary from the order of the events: the swappers'
				// beneficiaries take turns.
				if pendingSwapperBeneficiary >= len(swapperBeneficiaries) {
					// The original reads past the end of an empty list
					// here and stops.
					return fmt.Errorf("protocol: diversifier %s: a swap for ETH but no swapper "+
						"among the recipients", hexAddress(s.walletAddress))
				}

				err := s.update(ctx, swapperBeneficiaries[pendingSwapperBeneficiary],
					pendingInputToken, pendingInputAmount, zeroAddress, amount)
				if err != nil {
					return err
				}

				clearInput()

				pendingSwapperBeneficiary++
				if pendingSwapperBeneficiary >= len(swapperBeneficiaries) {
					pendingSwapperBeneficiary = 0
				}
			}
		case fundsWethDeposit:
			switch {
			case bytes.Equal(moved.from, s.walletAddress):
				// An ETH to WETH trade; the transfer branch sees it as
				// WETH to WETH.
				ethToWethToken, ethToWethAmount = token, amount
			case pendingOutputToken != nil:
				err := s.update(ctx, pendingOutputBeneficiary, zeroAddress, amount,
					pendingOutputToken, pendingOutputAmount)
				if err != nil {
					return err
				}

				clearOutput()
			case pendingInputToken == nil:
				// An ETH to something trade.
				pendingInputToken, pendingInputAmount = zeroAddress, amount
			}
		case fundsNone:
		}
	}

	// The ETH transfers no WETH Withdrawal has claimed: ETH for ETH.
	for _, transfer := range ethTransfers {
		err := s.update(ctx, transfer.beneficiary, zeroAddress, transfer.amount, zeroAddress,
			transfer.amount)
		if err != nil {
			return err
		}
	}

	s.finish()

	return nil
}

// update is updateSwapBalance of pass-through-wallet.mapping.ts: it adds a
// swap to the wallet's swap balance of the input token and its output, to
// the recipient's withdrawals and earnings, and to the log's
// ownerSwapDiversifierFundsEvent, and saves the recipient's
// receiveOwnerSwappedDiversifierFundsEvent.
func (s *diversifierSwap) update(
	ctx context.Context,
	recipient, inputToken []byte,
	inputAmount *big.Int,
	outputToken []byte,
	outputAmount *big.Int,
) error {
	r := s.run

	var balance *spxpb.PassThroughSwapBalance

	for _, candidate := range s.wallet.GetSwapBalances() {
		if bytes.Equal(candidate.GetInputToken(), inputToken) {
			balance = candidate

			break
		}
	}

	if balance == nil {
		if err := r.saveToken(ctx, inputToken); err != nil {
			return err
		}

		balance = &spxpb.PassThroughSwapBalance{InputToken: inputToken}
		s.wallet.SwapBalances = append(s.wallet.SwapBalances, balance)
	}

	balance.InputAmount = account.AmountBytes(
		new(big.Int).Add(amountOf(balance.GetInputAmount()), inputAmount))

	var output *spxpb.TokenValue

	for _, candidate := range balance.GetOutputs() {
		if bytes.Equal(candidate.GetToken(), outputToken) {
			output = candidate

			break
		}
	}

	if output == nil {
		if err := r.saveToken(ctx, outputToken); err != nil {
			return err
		}

		output = &spxpb.TokenValue{Token: outputToken}
		balance.Outputs = append(balance.Outputs, output)
	}

	output.Amount = account.AmountBytes(new(big.Int).Add(amountOf(output.GetAmount()), outputAmount))

	err := r.addContractWithdrawals(ctx, s.walletAddress, recipient, outputToken, outputAmount)
	if err != nil {
		return err
	}

	err = r.addContractEarnings(ctx, s.walletAddress, recipient, outputToken, outputAmount)
	if err != nil {
		return err
	}

	eventID := jointID(prefixOwnerSwapDiversifier, r.txHash, r.logIdx)

	if s.event == nil {
		s.event = r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_OWNER_SWAP_DIVERSIFIER_FUNDS,
			eventID, s.walletAddress)
		s.balances = make(map[string]*spxpb.SwapDiversifierBalance, 4)
		r.events.save(s.event)
	}

	balanceID := jointID(eventID, hexAddress(recipient), hexAddress(inputToken),
		hexAddress(outputToken))

	swapped, known := s.balances[balanceID]
	if !known {
		swapped = &spxpb.SwapDiversifierBalance{
			Account: recipient, InputToken: inputToken, OutputToken: outputToken,
		}
		s.balances[balanceID] = swapped
		s.event.event.SwapBalances = append(s.event.event.SwapBalances, swapped)
	}

	swapped.InputAmount = account.AmountBytes(
		new(big.Int).Add(amountOf(swapped.GetInputAmount()), inputAmount))
	swapped.OutputAmount = account.AmountBytes(
		new(big.Int).Add(amountOf(swapped.GetOutputAmount()), outputAmount))

	// One receive event per swapped amount. It names the amount by id in
	// its data and has neither a transaction nor an upstream event. Where
	// the old server looked the amount up by that id, the event carries the
	// amount itself, as in the importer; it is the same message as in the
	// wallet's event, so it has the final sums when the events are written.
	receiveID := jointID(prefixReceive, balanceID)
	if _, saved := r.events.byID[receiveID]; saved {
		return nil
	}

	received := r.newEvent(
		spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_OWNER_SWAPPED_DIVERSIFIER_FUNDS,
		receiveID, recipient)
	received.event.NoTransaction = true
	received.event.UpstreamAccount = s.walletAddress
	received.event.SetData(encodeData(pair{"swapDiversifierFundsBalance", balanceID}))
	received.event.SwapBalances = []*spxpb.SwapDiversifierBalance{swapped}
	r.events.save(received)

	return nil
}

// finish orders the swapped amounts of the log's event. The importer keeps
// these rows in the order of the dump, which within a block is whatever
// order graph-node wrote them in and cannot be derived from the logs; here
// they are ordered by their id: by recipient, input token and output token.
func (s *diversifierSwap) finish() {
	if s.event == nil {
		return
	}

	balances := s.event.event.SwapBalances

	sort.SliceStable(balances, func(i, j int) bool {
		a, b := balances[i], balances[j]

		if c := bytes.Compare(a.GetAccount(), b.GetAccount()); c != 0 {
			return c < 0
		}

		if c := bytes.Compare(a.GetInputToken(), b.GetInputToken()); c != 0 {
			return c < 0
		}

		return bytes.Compare(a.GetOutputToken(), b.GetOutputToken()) < 0
	})
}
