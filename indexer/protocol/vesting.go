package protocol

import (
	"bytes"
	"context"
	"fmt"
	"math/big"
	"sort"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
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
func (r *logRun) getVestingModule(ctx context.Context, module []byte) (*spxpb.Vesting, error) {
	file, err := r.file(ctx, module)
	if err != nil {
		return nil, err
	}

	vesting := file.State().Vesting()
	if vesting == nil {
		return nil, fmt.Errorf("%w: %s", ErrNoVesting, hexAddress(module))
	}

	return vesting, nil
}

// saveVesting stores the record of a vesting module with its streams.
//
// previous is the module as it was loaded, nil for a new one. changed_block
// is the block of the last change of the module's own columns (streams are
// rows of their own): the lower bound of the row's block_range in the dump.
// The BENEFICIARY relation takes its since_block from it.
func (r *logRun) saveVesting(
	ctx context.Context,
	module []byte,
	previous, vesting *spxpb.Vesting,
) error {
	rowChanged := previous == nil ||
		previous.GetParent() != vesting.GetParent() ||
		!bytes.Equal(previous.GetPeriod(), vesting.GetPeriod()) ||
		!bytes.Equal(previous.GetBeneficiary(), vesting.GetBeneficiary())

	if rowChanged {
		vesting.ChangedBlock = r.log.Block
	} else {
		vesting.ChangedBlock = previous.GetChangedBlock()
	}

	file, err := r.file(ctx, module)
	if err != nil {
		return err
	}

	file.Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_Vesting{Vesting: vesting}})

	return nil
}

// streamID reads a stream id. The module numbers its streams from zero, so
// an id that does not fit the record's 64 bits does not occur.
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

	if err := r.createAccount(ctx, beneficiary, spxpb.AccountType_ACCOUNT_TYPE_USER); err != nil {
		return err
	}

	if err := r.createAccount(ctx, module, spxpb.AccountType_ACCOUNT_TYPE_VESTING); err != nil {
		return err
	}

	// "VestingModuleTemplate.create(vestingModule)".
	err = r.trackContract(ctx, module, chain.KindVestingModule,
		spxpb.AccountType_ACCOUNT_TYPE_VESTING)
	if err != nil {
		return err
	}

	// "new VestingModule(id)". The factory deploys a module per beneficiary
	// and period once, so there is no earlier module whose streams or
	// beneficiary would have to be kept in step.
	// The module's row never changes after this (streams are rows of their
	// own), so the reverse lookup "modules of a beneficiary" keeps the block
	// of the creation, like the row's block_range in the dump.
	err = r.saveVesting(ctx, module, nil, &spxpb.Vesting{
		Period:      account.AmountBytes(period),
		Beneficiary: beneficiary,
	})
	if err != nil {
		return err
	}

	r.events.save(r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_CREATE_VESTING_MODULE,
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
	// are part of the module's record here, so the module has to exist; a
	// followed vesting module always does.
	previous, err := r.getVestingModule(ctx, module)
	if err != nil {
		return err
	}

	vesting, err := cloneModule(previous)
	if err != nil {
		return err
	}

	created := &spxpb.VestingStream{
		StreamId:    stream,
		Token:       token,
		TotalAmount: account.AmountBytes(amount),
		StartTime:   r.log.Timestamp,
	}

	// "new VestingStream(id)" replaces a stream of the same id.
	if at := streamIndex(vesting, stream); at >= 0 {
		vesting.Streams[at] = created
	} else {
		vesting.Streams = append(vesting.Streams, created)
	}

	sort.SliceStable(vesting.Streams, func(i, j int) bool {
		return vesting.Streams[i].GetStreamId() < vesting.Streams[j].GetStreamId()
	})

	if err := r.saveVesting(ctx, module, previous, vesting); err != nil {
		return err
	}

	event := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_CREATE_VESTING_STREAM,
		jointID(prefixCreateVestingStream, r.txHash, r.logIdx), module)
	event.event.SetData(encodeData(
		pair{"token", hexAddress(token)},
		pair{"amount", amount.String()},
	))
	r.events.save(event)

	return nil
}

// streamIndex returns the position of a stream in the module's record, or -1.
func streamIndex(vesting *spxpb.Vesting, id uint64) int {
	for i, stream := range vesting.GetStreams() {
		if stream.GetStreamId() == id {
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

	vesting, err := cloneModule(previous)
	if err != nil {
		return err
	}

	at := streamIndex(vesting, stream)
	if at < 0 {
		return fmt.Errorf("%w: %s", ErrNoVestingStream, jointID(hexAddress(module), id.String()))
	}

	released := vesting.Streams[at]
	claimed := amountOf(released.GetClaimedAmount())
	released.ClaimedAmount = account.AmountBytes(claimed.Add(claimed, amount))

	if err := r.saveVesting(ctx, module, previous, vesting); err != nil {
		return err
	}

	releaseID := jointID(prefixReleaseVestingFunds, r.txHash, r.logIdx)

	release := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RELEASE_VESTING_FUNDS,
		releaseID, module)
	release.event.SetData(encodeData(
		pair{"token", hexAddress(released.GetToken())},
		pair{"amount", amount.String()},
	))
	r.events.save(release)

	beneficiary := vesting.GetBeneficiary()

	receive := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_VESTED_FUNDS,
		jointID(prefixReceive, releaseID, hexAddress(beneficiary)), beneficiary)
	receive.event.UpstreamAccount = module
	receive.upstreamID = releaseID
	r.events.save(receive)

	return nil
}
