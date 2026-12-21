package protocol

import (
	"context"
	"fmt"
	"math/big"
	"sort"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// This file is the port of vesting.mapping.ts: the VestingModuleFactory and
// the vesting modules it creates.
//
// The mapping makes no contract read of its own; token metadata comes
// through saveToken (see there for what reading at the latest block can
// change).

// Event id prefixes of vesting.mapping.ts.
const (
	prefixCreateVestingModule = "cvme"
	prefixCreateVestingStream = "cvse"
	prefixReleaseVestingFunds = "rvfe"
)

// getVestingModule is getVestingModule of helpers.ts.
func (r *logRun) getVestingModule(ctx context.Context, module []byte) (*splitspb.Vesting, error) {
	account, err := r.account(ctx, module)
	if err != nil {
		return nil, err
	}

	vesting := account.Vesting()
	if vesting == nil {
		return nil, fmt.Errorf("%w: %s", ErrNoVesting, hexAddress(module))
	}

	return vesting, nil
}

// saveVesting stores the settings of a vesting module with its streams.
func (r *logRun) saveVesting(ctx context.Context, module []byte, vesting *splitspb.Vesting) error {
	account, err := r.account(ctx, module)
	if err != nil {
		return err
	}

	return r.setSettings(ctx, account, vesting)
}

// streamID reads a stream id. The module numbers its streams from zero, so
// an id that does not fit the 64 bits a stream's id has does not occur.
func streamID(id *big.Int) (uint64, error) {
	if id.Sign() < 0 || !id.IsUint64() {
		return 0, fmt.Errorf("protocol: vesting stream id %s does not fit 64 bits", id)
	}

	return id.Uint64(), nil
}

// handleCreateVestingModule is handleCreateVestingModule of
// vesting.mapping.ts.
//
// CreateVestingModule(address indexed vestingModule,
// address indexed beneficiary, uint256 vestingPeriod).
func handleCreateVestingModule(ctx context.Context, r *logRun, args abi.Args) error {
	module, err := argAddress(args, "vestingModule")
	if err != nil {
		return err
	}

	beneficiary, err := argAddress(args, "beneficiary")
	if err != nil {
		return err
	}

	period, err := argUint(args, "vestingPeriod")
	if err != nil {
		return err
	}

	if err := r.createAccount(ctx, beneficiary, typeUser); err != nil {
		return err
	}

	if err := r.createAccount(ctx, module, splitspb.AccountType_ACCOUNT_TYPE_VESTING); err != nil {
		return err
	}

	// "VestingModuleTemplate.create(vestingModule)".
	err = r.trackContract(ctx, module, chain.KindVestingModule,
		splitspb.AccountType_ACCOUNT_TYPE_VESTING)
	if err != nil {
		return err
	}

	beneficiaryType, err := r.accountType(ctx, beneficiary)
	if err != nil {
		return err
	}

	// "new VestingModule(id)". The factory deploys a module per beneficiary
	// and period once, so there is no earlier module whose streams or
	// beneficiary would have to be kept in step.
	err = r.saveVesting(ctx, module, &splitspb.Vesting{
		Period:          amountBytes(period),
		Beneficiary:     beneficiary,
		BeneficiaryType: beneficiaryType,
	})
	if err != nil {
		return err
	}

	r.events.save(r.newEvent(activity.CreateVestingModule,
		jointID(prefixCreateVestingModule, r.txHash, r.logIdx), module))

	return nil
}

// handleCreateVestingStream is handleCreateVestingStream of
// vesting.mapping.ts.
//
// CreateVestingStream(uint256 indexed id, address indexed token,
// uint256 amount).
func handleCreateVestingStream(ctx context.Context, r *logRun, args abi.Args) error {
	module := r.log.Address

	id, err := argUint(args, "id")
	if err != nil {
		return err
	}

	token, err := argAddress(args, "token")
	if err != nil {
		return err
	}

	amount, err := argUint(args, "amount")
	if err != nil {
		return err
	}

	stream, err := streamID(id)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, module); err != nil {
		return err
	}

	if err := r.saveToken(ctx, token); err != nil {
		return err
	}

	// The original saves the stream without looking at the module. Streams
	// are part of the module's settings here, so the module has to exist; a
	// followed vesting module always does.
	previous, err := r.getVestingModule(ctx, module)
	if err != nil {
		return err
	}

	vesting := clone(previous)

	account, err := r.account(ctx, module)
	if err != nil {
		return err
	}

	created := &splitspb.VestingStream{
		Id:        stream,
		Token:     account.Token(token),
		Total:     amountBytes(amount),
		StartTime: r.log.Timestamp,
	}

	// "new VestingStream(id)" replaces a stream of the same id.
	if at := streamIndex(vesting, stream); at >= 0 {
		vesting.Streams[at] = created
	} else {
		vesting.Streams = append(vesting.Streams, created)
	}

	sort.SliceStable(vesting.Streams, func(i, j int) bool {
		return vesting.Streams[i].GetId() < vesting.Streams[j].GetId()
	})

	if err := r.saveVesting(ctx, module, vesting); err != nil {
		return err
	}

	event := r.newEvent(activity.CreateVestingStream,
		jointID(prefixCreateVestingStream, r.txHash, r.logIdx), module)
	event.setData(
		pair{"token", hexAddress(token)},
		pair{"amount", amount.String()},
	)
	r.events.save(event)

	return nil
}

// streamIndex returns the position of a stream in the module's settings, or
// -1.
func streamIndex(vesting *splitspb.Vesting, id uint64) int {
	for i, stream := range vesting.GetStreams() {
		if stream.GetId() == id {
			return i
		}
	}

	return -1
}

// handleReleaseFromVestingStream is handleReleaseFromVestingStream of
// vesting.mapping.ts.
//
// ReleaseFromVestingStream(uint256 indexed id, uint256 amount).
func handleReleaseFromVestingStream(ctx context.Context, r *logRun, args abi.Args) error {
	module := r.log.Address

	id, err := argUint(args, "id")
	if err != nil {
		return err
	}

	amount, err := argUint(args, "amount")
	if err != nil {
		return err
	}

	stream, err := streamID(id)
	if err != nil {
		return err
	}

	previous, err := r.getVestingModule(ctx, module)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, module); err != nil {
		return err
	}

	vesting := clone(previous)

	at := streamIndex(vesting, stream)
	if at < 0 {
		return fmt.Errorf("%w: %s", ErrNoVestingStream, jointID(hexAddress(module), id.String()))
	}

	account, err := r.account(ctx, module)
	if err != nil {
		return err
	}

	released := vesting.Streams[at]
	claimed := amountOf(released.GetClaimed())
	released.Claimed = amountBytes(claimed.Add(claimed, amount))

	if err := r.saveVesting(ctx, module, vesting); err != nil {
		return err
	}

	releaseID := jointID(prefixReleaseVestingFunds, r.txHash, r.logIdx)

	release := r.newEvent(activity.ReleaseVestingFunds,
		releaseID, module)
	release.setData(
		pair{"token", hexAddress(account.TokenAddress(released.GetToken()))},
		pair{"amount", amount.String()},
	)
	r.events.save(release)

	beneficiary := vesting.GetBeneficiary()

	receive := r.newEvent(activity.ReceiveVestedFunds,
		jointID(prefixReceive, releaseID, hexAddress(beneficiary)), beneficiary)
	receive.event.UpstreamAccount = module
	receive.upstreamID = releaseID
	r.events.save(receive)

	return nil
}
