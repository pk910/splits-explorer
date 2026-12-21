package protocol

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/big"
	"sort"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// This file is the port of swapper.mapping.ts: the SwapperFactory's
// CreateSwapper and the events of a swapper. It also holds the dispatch rows
// of the whole area (indexer-v1.md 7.7) and what its mappings share.

// Embedded ABIs of the area.
const (
	abiSwapperFactory           = "SwapperFactory"
	abiSwapper                  = "Swapper"
	abiUniV3OracleFactory       = "UniV3OracleFactory"
	abiUniV3Oracle              = "UniV3Oracle"
	abiUniV3Pool                = "UniV3Pool"
	abiChainlinkOracleFactory   = "ChainlinkOracleFactory"
	abiChainlinkOracle          = "ChainlinkOracle"
	abiPassThroughWalletFactory = "PassThroughWalletFactory"
	abiPassThroughWallet        = "PassThroughWallet"
	abiDiversifierFactory       = "DiversifierFactory"
)

// Event id prefixes of swapper.mapping.ts.
const (
	prefixCreateSwapper            = "cswe"
	prefixUpdateSwapperBeneficiary = "usbe"
	prefixUpdateSwapperToken       = "uste"
	prefixUpdateSwapperOracle      = "usoe"
	prefixUpdateDefaultOfferFactor = "usdsofe"
	prefixUpdateOfferFactorOverrde = "ussofoe"
	prefixSwapFunds                = "sfe"
)

// Errors of the handlers of this area. As in accounting.go, each stands for
// a situation in which the subgraph throws and stops.
var (
	// ErrNoSwapper is getSwapper's "Swapper must exist".
	ErrNoSwapper = errors.New("protocol: swapper must exist")
	// ErrNoPassThroughWallet is getPassThroughWallet's "Pass through wallet
	// must exist".
	ErrNoPassThroughWallet = errors.New("protocol: pass through wallet must exist")
	// ErrNoOracle is returned where oracle.mapping.ts dereferences a
	// UniswapV3TWAPOracle entity that does not exist.
	ErrNoOracle = errors.New("protocol: oracle must exist")
	// ErrNegativeSwapBalance is returned when the swap accounting of an
	// ExecCalls log would take a swapper's swap balance below zero. The
	// subgraph would store the negative number; the SwapBalance record has
	// no sign. The dump has no such row.
	ErrNegativeSwapBalance = errors.New("protocol: swap balance below zero")
)

// swapperRoutes returns the dispatch rows of swapper.mapping.ts,
// oracle.mapping.ts, chainlink-oracle.mapping.ts,
// pass-through-wallet.mapping.ts and handleCreateDiversifier of
// templates.mapping.ts (indexer-v1.md 7.7).
//
// OwnershipTransferred, SetPaused and ExecCalls have the same signature on
// five kinds of contract; the table keeps them apart by kind.
func swapperRoutes() []route {
	const (
		sigOwnershipTransferred = "OwnershipTransferred(address,address)"
		sigSetPaused            = "SetPaused(bool)"
		sigExecCalls            = "ExecCalls((address,uint256,bytes)[])"
	)

	factory := func(
		source chain.Source,
		abiName, signature string,
		apply applyFunc,
		creates chain.Kind,
		createdArg string,
	) route {
		return route{
			source: source, abi: abiName, signature: signature, apply: apply,
			creates: creates, createdArg: createdArg,
		}
	}

	followed := func(kind chain.Kind, abiName string) func(string, applyFunc) route {
		return func(signature string, apply applyFunc) route {
			return route{kind: kind, abi: abiName, signature: signature, apply: apply}
		}
	}

	swapper := followed(chain.KindSwapper, abiSwapper)
	uniOracle := followed(chain.KindUniV3Oracle, abiUniV3Oracle)
	chainlinkOracle := followed(chain.KindChainlinkOracle, abiChainlinkOracle)
	wallet := followed(chain.KindPassThroughWallet, abiPassThroughWallet)

	return []route{
		// oracle.mapping.ts
		factory(chain.SourceUniV3OracleFactory, abiUniV3OracleFactory,
			"CreateUniV3Oracle(address,(address,bool,uint32,((address,address),(address,uint32))[]))",
			handleCreateUniV3Oracle, chain.KindUniV3Oracle, "oracle"),
		uniOracle("SetDefaultPeriod(uint32)", handleUniV3SetDefaultPeriod),
		uniOracle("SetPairDetails(((address,address),(address,uint32))[])",
			handleUniV3SetPairDetails),
		uniOracle(sigSetPaused, handleUniV3SetPaused),
		uniOracle(sigOwnershipTransferred, handleUniV3OwnershipTransferred),

		// chainlink-oracle.mapping.ts
		factory(chain.SourceChainlinkOracleFactory, abiChainlinkOracleFactory,
			"CreateChainlinkOracle(address,(address,bool,((address,address),(bytes,bool))[]))",
			handleCreateChainlinkOracle, chain.KindChainlinkOracle, "oracle"),
		chainlinkOracle("SetPairDetails(((address,address),(bytes,bool))[])",
			handleChainlinkSetPairDetails),
		chainlinkOracle(sigSetPaused, handleChainlinkSetPaused),
		chainlinkOracle(sigOwnershipTransferred, handleChainlinkOwnershipTransferred),

		// swapper.mapping.ts
		factory(chain.SourceSwapperFactory, abiSwapperFactory,
			"CreateSwapper(address,(address,bool,address,address,address,uint32,"+
				"((address,address),uint32)[]))",
			handleCreateSwapper, chain.KindSwapper, "swapper"),
		swapper("SetBeneficiary(address)", handleSwapperSetBeneficiary),
		swapper("SetTokenToBeneficiary(address)", handleSwapperSetTokenToBeneficiary),
		swapper("SetOracle(address)", handleSwapperSetOracle),
		swapper("SetDefaultScaledOfferFactor(uint32)", handleSwapperSetDefaultScaledOfferFactor),
		swapper("SetPairScaledOfferFactors(((address,address),uint32)[])",
			handleSwapperSetPairScaledOfferFactors),
		swapper(sigSetPaused, handleSwapperSetPaused),
		swapper(sigOwnershipTransferred, handleSwapperOwnershipTransferred),
		swapper(sigExecCalls, handleSwapperExecCalls),
		swapper("Flash(address,address,((address,address),uint128,bytes)[],address,uint256[],uint256)",
			handleSwapperFlash),

		// pass-through-wallet.mapping.ts
		factory(chain.SourcePassThroughWalletFactory, abiPassThroughWalletFactory,
			"CreatePassThroughWallet(address,(address,bool,address))",
			handleCreatePassThroughWallet, chain.KindPassThroughWallet, "passThroughWallet"),
		wallet("SetPassThrough(address)", handleWalletSetPassThrough),
		wallet(sigSetPaused, handleWalletSetPaused),
		wallet(sigOwnershipTransferred, handleWalletOwnershipTransferred),
		wallet(sigExecCalls, handleWalletExecCalls),
		wallet("PassThrough(address,address[],uint256[])", handleWalletPassThrough),

		// templates.mapping.ts. The diversifier is a pass-through wallet the
		// PassThroughWalletFactory has created earlier in the transaction.
		{
			source: chain.SourceDiversifierFactory, abi: abiDiversifierFactory,
			signature: "CreateDiversifier(address)", apply: handleCreateDiversifier,
		},
	}
}

// boolValue reads a decoded bool.
func boolValue(value any, what string) (bool, error) {
	flag, ok := value.(bool)
	if !ok {
		return false, fmt.Errorf("protocol: %s is not a bool (%T)", what, value)
	}

	return flag, nil
}

// bytesValue reads a decoded bytes value.
func bytesValue(value any, what string) ([]byte, error) {
	data, ok := value.([]byte)
	if !ok {
		return nil, fmt.Errorf("protocol: %s is not bytes (%T)", what, value)
	}

	return data, nil
}

// tupleValue reads a decoded tuple with exactly size components.
func tupleValue(value any, what string, size int) ([]any, error) {
	tuple, err := sliceValue(value, what)
	if err != nil {
		return nil, err
	}

	if len(tuple) != size {
		return nil, fmt.Errorf("protocol: %s has %d components, want %d", what, len(tuple), size)
	}

	return tuple, nil
}

// argList returns a list argument.
func argList(args abi.Args, name string) ([]any, error) {
	value, ok := args.Get(name)
	if !ok {
		return nil, fmt.Errorf("protocol: no argument %q", name)
	}

	return sliceValue(value, name)
}

// argPaused returns the argument of a SetPaused event.
func argPaused(args abi.Args) (bool, error) {
	value, ok := args.Get("paused")
	if !ok {
		return false, fmt.Errorf("protocol: no argument %q", "paused")
	}

	return boolValue(value, "paused")
}

// quotePairValue reads a QuotePair tuple: (address base, address quote).
func quotePairValue(value any, what string) (base, quote []byte, err error) {
	tuple, err := tupleValue(value, what, 2)
	if err != nil {
		return nil, nil, err
	}

	if base, err = addressValue(tuple[0], what+".base"); err != nil {
		return nil, nil, err
	}

	if quote, err = addressValue(tuple[1], what+".quote"); err != nil {
		return nil, nil, err
	}

	return base, quote, nil
}

// cloneRecord returns a deep copy of a state record's message.
func cloneRecord[T proto.Message](record T) (T, error) {
	clone, ok := proto.Clone(record).(T)
	if !ok {
		var zero T

		return zero, fmt.Errorf("protocol: clone of %T has the wrong type", record)
	}

	return clone, nil
}

// heldRole is one reverse lookup of a contract's record: the address that
// has a role in the contract before and after a change.
type heldRole struct {
	role     spxpb.Role
	old, new []byte
	// zeroCounts says that the zero address holds the role like any other
	// address. The importer writes BENEFICIARY and PASS_THROUGH for every
	// row and OWNER only for an owner that is not the zero address.
	zeroCounts bool
}

// moveRelations keeps the reverse lookups of a contract in step with its
// record after a change of the record's own columns. Every role is written
// again with the block of the change in since_block: that is the lower bound
// of the row's block_range in the Postgres dump, which the importer stores
// there for all relations of the row.
func (r *logRun) moveRelations(
	ctx context.Context,
	contract []byte,
	existed bool,
	roles []heldRole,
) error {
	for _, change := range roles {
		hadOld := existed && (change.zeroCounts || !isZeroAddress(change.old))
		hasNew := change.zeroCounts || !isZeroAddress(change.new)

		if hadOld && (!hasNew || !bytes.Equal(change.old, change.new)) {
			holder, err := r.file(ctx, change.old)
			if err != nil {
				return err
			}

			holder.RemoveRelation(change.role, contract, 0, r.log.Block)
		}

		if hasNew {
			holder, err := r.file(ctx, change.new)
			if err != nil {
				return err
			}

			holder.AddRelation(&spxpb.Relation{
				Role: change.role, Contract: contract, SinceBlock: r.log.Block,
			})
		}
	}

	return nil
}

// swapperRecord is Swapper.load.
func (r *logRun) swapperRecord(ctx context.Context, address []byte) (*spxpb.Swapper, error) {
	file, err := r.file(ctx, address)
	if err != nil {
		return nil, err
	}

	return file.State().Swapper(), nil
}

// getSwapper is getSwapper of helpers.ts. It returns the stored swapper and
// a copy to change.
func (r *logRun) getSwapper(
	ctx context.Context,
	address []byte,
) (previous, next *spxpb.Swapper, err error) {
	if previous, err = r.swapperRecord(ctx, address); err != nil {
		return nil, nil, err
	}

	if previous == nil {
		return nil, nil, fmt.Errorf("%w: %s", ErrNoSwapper, hexAddress(address))
	}

	if next, err = cloneRecord(previous); err != nil {
		return nil, nil, err
	}

	return previous, next, nil
}

// swapperRowEqual compares the columns of the Swapper entity itself; pair
// overrides and swap balances are entities of their own.
func swapperRowEqual(a, b *spxpb.Swapper) bool {
	return a.GetParent() == b.GetParent() &&
		bytes.Equal(a.GetOwner(), b.GetOwner()) &&
		a.GetPaused() == b.GetPaused() &&
		bytes.Equal(a.GetBeneficiary(), b.GetBeneficiary()) &&
		bytes.Equal(a.GetTokenToBeneficiary(), b.GetTokenToBeneficiary()) &&
		bytes.Equal(a.GetDefaultScaledOfferFactor(), b.GetDefaultScaledOfferFactor()) &&
		bytes.Equal(a.GetOracle(), b.GetOracle())
}

// saveSwapper is swapper.save() together with the saves of the swapper's
// pair overrides and swap balances, which live inside its record. It keeps
// the reverse lookups in step: OWNER on the owner's address and BENEFICIARY
// on the beneficiary's.
//
// previous is the swapper as it was loaded, nil for a new one. Like
// graph-node, which writes no new version of an entity that did not change,
// saveSwapper leaves the relations alone unless the swapper's own columns
// changed (see saveSplit). The child rows are kept in the importer's order.
func (r *logRun) saveSwapper(
	ctx context.Context,
	address []byte,
	previous, next *spxpb.Swapper,
) error {
	rowChanged := previous == nil || !swapperRowEqual(previous, next)

	pairLess := func(aFirst, aSecond, bFirst, bSecond []byte) bool {
		if c := bytes.Compare(aFirst, bFirst); c != 0 {
			return c < 0
		}

		return bytes.Compare(aSecond, bSecond) < 0
	}

	sort.SliceStable(next.Overrides, func(i, j int) bool {
		a, b := next.Overrides[i], next.Overrides[j]

		return pairLess(a.GetBase(), a.GetQuote(), b.GetBase(), b.GetQuote())
	})
	sort.SliceStable(next.SwapBalances, func(i, j int) bool {
		a, b := next.SwapBalances[i], next.SwapBalances[j]

		return pairLess(a.GetInputToken(), a.GetOutputToken(), b.GetInputToken(), b.GetOutputToken())
	})

	if !rowChanged && proto.Equal(previous, next) {
		return nil
	}

	file, err := r.file(ctx, address)
	if err != nil {
		return err
	}

	file.Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_Swapper{Swapper: next}})

	if !rowChanged {
		return nil
	}

	return r.moveRelations(ctx, address, previous != nil, []heldRole{
		{role: spxpb.Role_ROLE_OWNER, old: previous.GetOwner(), new: next.GetOwner()},
		{
			role: spxpb.Role_ROLE_BENEFICIARY, old: previous.GetBeneficiary(),
			new: next.GetBeneficiary(), zeroCounts: true,
		},
	})
}

// createOracleIfMissing is createOracleIfMissing of swapper.mapping.ts: an
// oracle a swapper names that none of the oracle factories has created is
// stored as an unknown oracle, with nothing but its type.
func (r *logRun) createOracleIfMissing(ctx context.Context, oracle []byte) error {
	file, err := r.file(ctx, oracle)
	if err != nil {
		return err
	}

	state := file.State()
	if state.UniV3Oracle() != nil || state.ChainlinkOracle() != nil || state.UnknownOracle() != nil {
		return nil
	}

	file.Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_UnknownOracle{
		UnknownOracle: &spxpb.UnknownOracle{
			Base: &spxpb.OracleBase{Type: spxpb.OracleType_ORACLE_TYPE_UNKNOWN},
		},
	}})

	return nil
}

// pairOverride is one element of the events' pairScaledOfferFactors lists:
// ((address base, address quote) quotePair, uint32 scaledOfferFactor).
type pairOverride struct {
	base, quote       []byte
	scaledOfferFactor *big.Int
}

func pairOverrides(list []any, what string) ([]pairOverride, error) {
	out := make([]pairOverride, 0, len(list))

	for _, item := range list {
		tuple, err := tupleValue(item, what, 2)
		if err != nil {
			return nil, err
		}

		var override pairOverride

		if override.base, override.quote, err = quotePairValue(tuple[0], what+".quotePair"); err != nil {
			return nil, err
		}

		override.scaledOfferFactor, err = uintValue(tuple[1], what+".scaledOfferFactor")
		if err != nil {
			return nil, err
		}

		out = append(out, override)
	}

	return out, nil
}

// updatePairOverrides is the loop the create and the update handler share:
// saveToken for both tokens of every pair, then updatePairOverride of
// swapper.mapping.ts. A factor of zero removes the override.
func (r *logRun) updatePairOverrides(
	ctx context.Context,
	swapper *spxpb.Swapper,
	overrides []pairOverride,
) error {
	for _, override := range overrides {
		if err := r.saveToken(ctx, override.base); err != nil {
			return err
		}

		if err := r.saveToken(ctx, override.quote); err != nil {
			return err
		}

		kept := swapper.Overrides[:0:0]

		for _, existing := range swapper.GetOverrides() {
			if !bytes.Equal(existing.GetBase(), override.base) ||
				!bytes.Equal(existing.GetQuote(), override.quote) {
				kept = append(kept, existing)
			}
		}

		if override.scaledOfferFactor.Sign() != 0 {
			kept = append(kept, &spxpb.PairOverride{
				Base:              override.base,
				Quote:             override.quote,
				ScaledOfferFactor: account.AmountBytes(override.scaledOfferFactor),
			})
		}

		swapper.Overrides = kept
	}

	return nil
}

// handleCreateSwapper is handleCreateSwapper of swapper.mapping.ts.
//
// CreateSwapper(address indexed swapper, (address owner, bool paused,
// address beneficiary, address tokenToBeneficiary, address oracle,
// uint32 defaultScaledOfferFactor, (QuotePair, uint32)[]
// pairScaledOfferFactors) params).
func handleCreateSwapper(ctx context.Context, r *logRun, args abi.Args) error {
	swapperAddress, err := argAddress(args, "swapper")
	if err != nil {
		return err
	}

	params, err := argTuple(args, "params", 7)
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

	beneficiary, err := addressValue(params[2], "params.beneficiary")
	if err != nil {
		return err
	}

	tokenToBeneficiary, err := addressValue(params[3], "params.tokenToBeneficiary")
	if err != nil {
		return err
	}

	oracle, err := addressValue(params[4], "params.oracle")
	if err != nil {
		return err
	}

	defaultFactor, err := uintValue(params[5], "params.defaultScaledOfferFactor")
	if err != nil {
		return err
	}

	list, err := sliceValue(params[6], "params.pairScaledOfferFactors")
	if err != nil {
		return err
	}

	overrides, err := pairOverrides(list, "params.pairScaledOfferFactors")
	if err != nil {
		return err
	}

	err = r.createAccount(ctx, swapperAddress, spxpb.AccountType_ACCOUNT_TYPE_SWAPPER)
	if err != nil {
		return err
	}

	// "new Swapper(swapperId)": a factory creates an address once. Pair
	// overrides and swap balances are entities of their own and would
	// outlive a second creation.
	previous, err := r.swapperRecord(ctx, swapperAddress)
	if err != nil {
		return err
	}

	swapper := &spxpb.Swapper{
		Owner:                    owner,
		Paused:                   paused,
		Beneficiary:              beneficiary,
		TokenToBeneficiary:       tokenToBeneficiary,
		DefaultScaledOfferFactor: account.AmountBytes(defaultFactor),
		Oracle:                   oracle,
	}

	if previous != nil {
		kept, err := cloneRecord(previous)
		if err != nil {
			return err
		}

		swapper.Overrides, swapper.SwapBalances = kept.GetOverrides(), kept.GetSwapBalances()
	}

	for _, user := range [][]byte{owner, beneficiary} {
		if err := r.createAccount(ctx, user, spxpb.AccountType_ACCOUNT_TYPE_USER); err != nil {
			return err
		}
	}

	if err := r.createOracleIfMissing(ctx, oracle); err != nil {
		return err
	}

	if err := r.saveToken(ctx, tokenToBeneficiary); err != nil {
		return err
	}

	if err := r.updatePairOverrides(ctx, swapper, overrides); err != nil {
		return err
	}

	if err := r.saveSwapper(ctx, swapperAddress, previous, swapper); err != nil {
		return err
	}

	// "SwapperTemplate.create(address)": follow the swapper from now on.
	err = r.trackContract(ctx, swapperAddress, chain.KindSwapper,
		spxpb.AccountType_ACCOUNT_TYPE_SWAPPER)
	if err != nil {
		return err
	}

	createID := jointID(prefixCreateSwapper, r.txHash, r.logIdx)

	created := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_CREATE_SWAPPER,
		createID, swapperAddress)
	created.event.SetData(encodeData(pair{"token", hexAddress(tokenToBeneficiary)}))
	r.events.save(created)

	r.saveBeneficiaryEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_SWAPPER_BENEFICIARY_ADDED,
		prefixAdded, createID, swapperAddress, beneficiary)

	return nil
}

// saveBeneficiaryEvent saves a swapperBeneficiaryAddedEvent or a
// swapperBeneficiaryRemovedEvent, which differ in type and id prefix only.
func (r *logRun) saveBeneficiaryEvent(
	typ spxpb.AccountEventType,
	prefix, upstreamID string,
	swapperAddress, beneficiary []byte,
) {
	event := r.newEvent(typ, jointID(prefix, upstreamID), beneficiary)
	event.event.UpstreamAccount = swapperAddress
	event.upstreamID = upstreamID
	r.events.save(event)
}

// handleSwapperSetBeneficiary is handleSetBeneficiary of swapper.mapping.ts.
//
// SetBeneficiary(address beneficiary).
func handleSwapperSetBeneficiary(ctx context.Context, r *logRun, args abi.Args) error {
	swapperAddress := r.log.Address

	newBeneficiary, err := argAddress(args, "beneficiary")
	if err != nil {
		return err
	}

	previous, swapper, err := r.getSwapper(ctx, swapperAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, swapperAddress); err != nil {
		return err
	}

	err = r.createAccount(ctx, newBeneficiary, spxpb.AccountType_ACCOUNT_TYPE_USER)
	if err != nil {
		return err
	}

	oldBeneficiary := previous.GetBeneficiary()
	swapper.Beneficiary = newBeneficiary

	if err := r.saveSwapper(ctx, swapperAddress, previous, swapper); err != nil {
		return err
	}

	updateID := jointID(prefixUpdateSwapperBeneficiary, r.txHash, r.logIdx)

	r.events.save(r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_UPDATE_SWAPPER_BENEFICIARY,
		updateID, swapperAddress))

	// If the beneficiary is set to the one it already is, both events are
	// saved on the same account, as in the original.
	r.saveBeneficiaryEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_SWAPPER_BENEFICIARY_ADDED,
		prefixAdded, updateID, swapperAddress, newBeneficiary)
	r.saveBeneficiaryEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_SWAPPER_BENEFICIARY_REMOVED,
		prefixRemoved, updateID, swapperAddress, oldBeneficiary)

	return nil
}

// handleSwapperSetTokenToBeneficiary is handleSetTokenToBeneficiary of
// swapper.mapping.ts.
//
// SetTokenToBeneficiary(address tokenToBeneficiary).
func handleSwapperSetTokenToBeneficiary(ctx context.Context, r *logRun, args abi.Args) error {
	swapperAddress := r.log.Address

	newToken, err := argAddress(args, "tokenToBeneficiary")
	if err != nil {
		return err
	}

	previous, swapper, err := r.getSwapper(ctx, swapperAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, swapperAddress); err != nil {
		return err
	}

	if err := r.saveToken(ctx, newToken); err != nil {
		return err
	}

	swapper.TokenToBeneficiary = newToken

	if err := r.saveSwapper(ctx, swapperAddress, previous, swapper); err != nil {
		return err
	}

	event := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_UPDATE_SWAPPER_TOKEN,
		jointID(prefixUpdateSwapperToken, r.txHash, r.logIdx), swapperAddress)
	event.event.SetData(encodeData(
		pair{"newToken", hexAddress(newToken)},
		pair{"oldToken", hexAddress(previous.GetTokenToBeneficiary())},
	))
	r.events.save(event)

	return nil
}

// handleSwapperSetOracle is handleSetOracle of swapper.mapping.ts.
//
// SetOracle(address oracle).
func handleSwapperSetOracle(ctx context.Context, r *logRun, args abi.Args) error {
	swapperAddress := r.log.Address

	oracle, err := argAddress(args, "oracle")
	if err != nil {
		return err
	}

	previous, swapper, err := r.getSwapper(ctx, swapperAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, swapperAddress); err != nil {
		return err
	}

	if err := r.createOracleIfMissing(ctx, oracle); err != nil {
		return err
	}

	swapper.Oracle = oracle

	if err := r.saveSwapper(ctx, swapperAddress, previous, swapper); err != nil {
		return err
	}

	event := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_UPDATE_SWAPPER_ORACLE,
		jointID(prefixUpdateSwapperOracle, r.txHash, r.logIdx), swapperAddress)
	event.event.SetData(encodeData(
		pair{"newOracle", hexAddress(oracle)},
		pair{"oldOracle", hexAddress(previous.GetOracle())},
	))
	r.events.save(event)

	return nil
}

// handleSwapperSetDefaultScaledOfferFactor is
// handleSetDefaultScaledOfferFactor of swapper.mapping.ts.
//
// SetDefaultScaledOfferFactor(uint32 defaultScaledOfferFactor).
func handleSwapperSetDefaultScaledOfferFactor(
	ctx context.Context,
	r *logRun,
	args abi.Args,
) error {
	swapperAddress := r.log.Address

	factor, err := argUint(args, "defaultScaledOfferFactor")
	if err != nil {
		return err
	}

	previous, swapper, err := r.getSwapper(ctx, swapperAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, swapperAddress); err != nil {
		return err
	}

	swapper.DefaultScaledOfferFactor = account.AmountBytes(factor)

	if err := r.saveSwapper(ctx, swapperAddress, previous, swapper); err != nil {
		return err
	}

	event := r.newEvent(
		spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_UPDATE_DEFAULT_SCALED_OFFER_FACTOR,
		jointID(prefixUpdateDefaultOfferFactor, r.txHash, r.logIdx), swapperAddress)
	event.event.SetData(encodeData(
		pair{"newScaledOfferFactor", factor.String()},
		pair{"oldScaledOfferFactor", amountOf(previous.GetDefaultScaledOfferFactor()).String()},
	))
	r.events.save(event)

	return nil
}

// handleSwapperSetPairScaledOfferFactors is handleSetPairScaledOfferFactors
// of swapper.mapping.ts.
//
// SetPairScaledOfferFactors((QuotePair quotePair, uint32 scaledOfferFactor)[]
// params).
func handleSwapperSetPairScaledOfferFactors(
	ctx context.Context,
	r *logRun,
	args abi.Args,
) error {
	swapperAddress := r.log.Address

	list, err := argList(args, "params")
	if err != nil {
		return err
	}

	overrides, err := pairOverrides(list, "params")
	if err != nil {
		return err
	}

	previous, swapper, err := r.getSwapper(ctx, swapperAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, swapperAddress); err != nil {
		return err
	}

	if err := r.updatePairOverrides(ctx, swapper, overrides); err != nil {
		return err
	}

	if err := r.saveSwapper(ctx, swapperAddress, previous, swapper); err != nil {
		return err
	}

	r.events.save(r.newEvent(
		spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_UPDATE_SCALED_OFFER_FACTOR_OVERRIDES,
		jointID(prefixUpdateOfferFactorOverrde, r.txHash, r.logIdx), swapperAddress))

	return nil
}

// handleSwapperSetPaused is handleSetPaused of swapper.mapping.ts. The
// original saves no event ("TODO: Save event").
//
// SetPaused(bool paused).
func handleSwapperSetPaused(ctx context.Context, r *logRun, args abi.Args) error {
	swapperAddress := r.log.Address

	paused, err := argPaused(args)
	if err != nil {
		return err
	}

	previous, swapper, err := r.getSwapper(ctx, swapperAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, swapperAddress); err != nil {
		return err
	}

	swapper.Paused = paused

	return r.saveSwapper(ctx, swapperAddress, previous, swapper)
}

// handleSwapperOwnershipTransferred is handleOwnershipTransferred of
// swapper.mapping.ts. The original saves no event ("TODO: Save event").
//
// OwnershipTransferred(address indexed oldOwner, address indexed newOwner).
func handleSwapperOwnershipTransferred(ctx context.Context, r *logRun, args abi.Args) error {
	swapperAddress := r.log.Address

	newOwner, err := argAddress(args, "newOwner")
	if err != nil {
		return err
	}

	previous, swapper, err := r.getSwapper(ctx, swapperAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, swapperAddress); err != nil {
		return err
	}

	if err := r.createAccount(ctx, newOwner, spxpb.AccountType_ACCOUNT_TYPE_USER); err != nil {
		return err
	}

	swapper.Owner = newOwner

	return r.saveSwapper(ctx, swapperAddress, previous, swapper)
}

// handleSwapperFlash is handleFlash of swapper.mapping.ts: a trader has
// swapped tokens of the swapper for the beneficiary's token.
//
// Flash(address indexed beneficiary, address indexed trader,
// (QuotePair quotePair, uint128 baseAmount, bytes data)[] quoteParams,
// address tokenToBeneficiary, uint256[] amountsToBeneficiary,
// uint256 excessToBeneficiary).
func handleSwapperFlash(ctx context.Context, r *logRun, args abi.Args) error {
	swapperAddress := r.log.Address

	tokenToBeneficiary, err := argAddress(args, "tokenToBeneficiary")
	if err != nil {
		return err
	}

	amounts, err := argUintList(args, "amountsToBeneficiary")
	if err != nil {
		return err
	}

	excess, err := argUint(args, "excessToBeneficiary")
	if err != nil {
		return err
	}

	quoteParams, err := argList(args, "quoteParams")
	if err != nil {
		return err
	}

	previous, swapper, err := r.getSwapper(ctx, swapperAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, swapperAddress); err != nil {
		return err
	}

	for i, item := range quoteParams {
		quote, err := tupleValue(item, "quoteParams", 3)
		if err != nil {
			return err
		}

		inputToken, _, err := quotePairValue(quote[0], "quoteParams.quotePair")
		if err != nil {
			return err
		}

		inputAmount, err := uintValue(quote[1], "quoteParams.baseAmount")
		if err != nil {
			return err
		}

		// The contract emits one amount per quote; the original would
		// stop on a shorter list.
		if i >= len(amounts) {
			return fmt.Errorf("protocol: Flash: %d quotes but %d amounts", len(quoteParams),
				len(amounts))
		}

		if err := r.saveToken(ctx, inputToken); err != nil {
			return err
		}

		err = r.updateSwapBalance(ctx, swapperAddress, swapper, inputToken, inputAmount,
			tokenToBeneficiary, amounts[i])
		if err != nil {
			return err
		}
	}

	if excess.Sign() > 0 {
		// The excess amount was "swapped" for itself.
		err := r.updateSwapBalance(ctx, swapperAddress, swapper, tokenToBeneficiary, excess,
			tokenToBeneficiary, excess)
		if err != nil {
			return err
		}
	}

	return r.saveSwapper(ctx, swapperAddress, previous, swapper)
}

// handleSwapperExecCalls is handleExecCalls of swapper.mapping.ts: the owner
// has moved funds out of the swapper himself. What was swapped for what is
// worked out from the calls and from the other logs of the transaction
// (handleOwnerSwap).
//
// ExecCalls((address to, uint256 value, bytes data)[] calls).
func handleSwapperExecCalls(ctx context.Context, r *logRun, args abi.Args) error {
	swapperAddress := r.log.Address

	calls, err := execCalls(args)
	if err != nil {
		return err
	}

	previous, swapper, err := r.getSwapper(ctx, swapperAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, swapperAddress); err != nil {
		return err
	}

	if err := r.handleSwapperOwnerSwap(ctx, swapperAddress, swapper, calls); err != nil {
		return err
	}

	return r.saveSwapper(ctx, swapperAddress, previous, swapper)
}

// swapOutput is one output token of a swapTotal.
type swapOutput struct {
	token  []byte
	amount *big.Int
}

// swapTotal is SwapBalanceData of swapper.mapping.ts: what one ExecCalls log
// swapped of one input token.
type swapTotal struct {
	inputToken  []byte
	inputAmount *big.Int
	outputs     []*swapOutput
}

// swapTotals is the Map<string, SwapBalanceData> of handleOwnerSwap. Like
// the original map it keeps its keys in the order they were first set.
type swapTotals struct {
	inputs []*swapTotal
}

// update is updateSwapBalanceData of swapper.mapping.ts.
func (s *swapTotals) update(inputToken, outputToken []byte, inputAmount, outputAmount *big.Int) {
	var total *swapTotal

	for _, candidate := range s.inputs {
		if bytes.Equal(candidate.inputToken, inputToken) {
			total = candidate

			break
		}
	}

	if total == nil {
		total = &swapTotal{
			inputToken:  inputToken,
			inputAmount: new(big.Int),
			outputs:     []*swapOutput{{token: outputToken, amount: new(big.Int)}},
		}
		s.inputs = append(s.inputs, total)
	}

	total.inputAmount.Add(total.inputAmount, inputAmount)

	for _, output := range total.outputs {
		if bytes.Equal(output.token, outputToken) {
			output.amount.Add(output.amount, outputAmount)

			return
		}
	}

	total.outputs = append(total.outputs, &swapOutput{
		token: outputToken, amount: new(big.Int).Set(outputAmount),
	})
}

// handleSwapperOwnerSwap is handleOwnerSwap of swapper.mapping.ts. The
// original has no way to see what the owner's calls did, so it guesses from
// the transaction's ERC-20 Transfer and WETH Deposit and Withdrawal logs.
// The guesses are ported as they are, including where they count twice.
func (r *logRun) handleSwapperOwnerSwap(
	ctx context.Context,
	swapperAddress []byte,
	swapper *spxpb.Swapper,
	calls []execCall,
) error {
	beneficiary := swapper.GetBeneficiary()
	totals := &swapTotals{}

	for _, call := range calls {
		if bytes.Equal(call.to, beneficiary) {
			// A direct transfer of ETH to the beneficiary. A WETH to ETH
			// swap may be counted here by mistake; its amount is taken
			// off again at the WETH Withdrawal log.
			totals.update(zeroAddress, zeroAddress, call.value, call.value)
		}
	}

	logs, err := r.transactionLogs(ctx)
	if err != nil {
		return err
	}

	var (
		pendingInputToken, pendingOutputToken   []byte
		pendingInputAmount, pendingOutputAmount = new(big.Int), new(big.Int)
	)

	for i := range logs {
		moved, err := movedFunds(&logs[i])
		if err != nil {
			return err
		}

		token, amount := moved.token, moved.amount

		switch moved.kind {
		case fundsTransfer:
			switch {
			case bytes.Equal(moved.from, swapperAddress):
				pendingInputToken, pendingInputAmount = token, amount

				if bytes.Equal(moved.to, beneficiary) {
					// A direct transfer from the swapper to the beneficiary.
					totals.update(token, token, amount, amount)
				} else if pendingOutputToken != nil {
					// The output transfer came first.
					totals.update(token, pendingOutputToken, amount, pendingOutputAmount)

					pendingOutputToken, pendingOutputAmount = nil, new(big.Int)
				}
			case bytes.Equal(moved.to, swapperAddress) && pendingInputToken != nil:
				totals.update(pendingInputToken, token, pendingInputAmount, amount)
			case bytes.Equal(moved.to, beneficiary):
				// The output comes before the input.
				pendingOutputToken, pendingOutputAmount = token, amount
			}
		case fundsWethDeposit:
			if bytes.Equal(moved.from, swapperAddress) {
				// An ETH to WETH trade, which the transfer branch counts
				// as WETH to WETH.
				totals.update(zeroAddress, token, amount, amount)
				totals.update(token, token, new(big.Int).Neg(amount), new(big.Int).Neg(amount))
			} else if pendingOutputToken != nil {
				totals.update(zeroAddress, pendingOutputToken, amount, pendingOutputAmount)

				pendingOutputToken, pendingOutputAmount = nil, new(big.Int)
			}
		case fundsWethWithdrawal:
			if bytes.Equal(moved.from, swapperAddress) {
				// Counted above as ETH to ETH instead of WETH to ETH.
				totals.update(token, zeroAddress, amount, amount)
				totals.update(zeroAddress, zeroAddress, new(big.Int).Neg(amount),
					new(big.Int).Neg(amount))
			} else if pendingInputToken != nil {
				totals.update(pendingInputToken, zeroAddress, pendingInputAmount, amount)
			}
		case fundsNone:
		}
	}

	for _, total := range totals.inputs {
		if err := r.saveToken(ctx, total.inputToken); err != nil {
			return err
		}

		for _, output := range total.outputs {
			if err := r.saveToken(ctx, output.token); err != nil {
				return err
			}

			// The whole input amount is booked once per output token, as
			// in the original.
			err := r.updateSwapBalance(ctx, swapperAddress, swapper, total.inputToken,
				total.inputAmount, output.token, output.amount)
			if err != nil {
				return err
			}
		}
	}

	return nil
}

// eventAmount is getBigIntFromAccountEventData of helpers.ts.
func eventAmount(event *pendingEvent, field string) (*big.Int, error) {
	text, ok := event.event.DataValue(field)
	if !ok {
		return nil, fmt.Errorf("protocol: event %s: no %s in its data", event.id, field)
	}

	amount, ok := new(big.Int).SetString(text, 10)
	if !ok {
		return nil, fmt.Errorf("protocol: event %s: %s is not a number (%q)", event.id, field, text)
	}

	return amount, nil
}

// updateSwapBalance is updateSwapBalance of swapper.mapping.ts: it adds a
// swap to the swapper's balance of the token pair, to its distributed amount
// and to the beneficiary's earnings and withdrawals, and saves the
// swapFundsEvent and receiveSwappedFundsEvent.
//
// A log has one swapFundsEvent per input token. Further swaps of the same
// input token add to its amounts and overwrite its output token.
func (r *logRun) updateSwapBalance(
	ctx context.Context,
	swapperAddress []byte,
	swapper *spxpb.Swapper,
	inputToken []byte,
	inputAmount *big.Int,
	outputToken []byte,
	outputAmount *big.Int,
) error {
	beneficiary := swapper.GetBeneficiary()

	var balance *spxpb.SwapBalance

	for _, candidate := range swapper.GetSwapBalances() {
		if bytes.Equal(candidate.GetInputToken(), inputToken) &&
			bytes.Equal(candidate.GetOutputToken(), outputToken) {
			balance = candidate

			break
		}
	}

	if balance == nil {
		balance = &spxpb.SwapBalance{InputToken: inputToken, OutputToken: outputToken}
		swapper.SwapBalances = append(swapper.SwapBalances, balance)
	}

	newInput := new(big.Int).Add(amountOf(balance.GetInputAmount()), inputAmount)
	newOutput := new(big.Int).Add(amountOf(balance.GetOutputAmount()), outputAmount)

	if newInput.Sign() < 0 || newOutput.Sign() < 0 {
		return fmt.Errorf("%w: swapper %s, %s for %s", ErrNegativeSwapBalance,
			hexAddress(swapperAddress), hexAddress(inputToken), hexAddress(outputToken))
	}

	balance.InputAmount = account.AmountBytes(newInput)
	balance.OutputAmount = account.AmountBytes(newOutput)

	if err := r.updateDistributionAmount(ctx, swapperAddress, inputToken, inputAmount); err != nil {
		return err
	}

	// A direct transfer: for the beneficiary it is earned and withdrawn at
	// once.
	err := r.addContractEarnings(ctx, swapperAddress, beneficiary, outputToken, outputAmount)
	if err != nil {
		return err
	}

	err = r.addContractWithdrawals(ctx, swapperAddress, beneficiary, outputToken, outputAmount)
	if err != nil {
		return err
	}

	swapID := jointID(prefixSwapFunds, hexAddress(inputToken), r.txHash, r.logIdx)
	eventInput, eventOutput := new(big.Int), new(big.Int)

	swap, exists := r.events.byID[swapID]
	if exists {
		if eventInput, err = eventAmount(swap, "inputAmount"); err != nil {
			return err
		}

		if eventOutput, err = eventAmount(swap, "outputAmount"); err != nil {
			return err
		}
	} else {
		swap = r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_SWAP_FUNDS, swapID,
			swapperAddress)
	}

	swap.event.SetData(encodeData(
		pair{"inputToken", hexAddress(inputToken)},
		pair{"outputToken", hexAddress(outputToken)},
		pair{"inputAmount", eventInput.Add(eventInput, inputAmount).String()},
		pair{"outputAmount", eventOutput.Add(eventOutput, outputAmount).String()},
	))
	r.events.save(swap)

	received := r.newEvent(spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_SWAPPED_FUNDS,
		jointID(prefixReceive, swapID), beneficiary)
	received.event.UpstreamAccount = swapperAddress
	received.upstreamID = swapID
	r.events.save(received)

	return nil
}
