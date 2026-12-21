package protocol

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/big"
	"sort"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// This file is the port of swapper.mapping.ts: the SwapperFactory's
// CreateSwapper and the events of a swapper. It also holds the dispatch rows
// of the swapper, oracle and pass-through wallet mappings and what they share.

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
	// ExecCalls log would take one of a swapper's swap totals below zero.
	// The subgraph would store the negative number; a swap total has no
	// sign. The dump has no such row.
	ErrNegativeSwapBalance = errors.New("protocol: swap balance below zero")
)

// swapperRoutes returns the dispatch rows of swapper.mapping.ts,
// oracle.mapping.ts, chainlink-oracle.mapping.ts,
// pass-through-wallet.mapping.ts and handleCreateDiversifier of
// templates.mapping.ts.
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

// getSwapper is getSwapper of helpers.ts. It returns the swapper's account,
// its stored settings and a copy of them to change.
func (r *logRun) getSwapper(
	ctx context.Context,
	address []byte,
) (account *ledger.Account, previous, next *splitspb.Swapper, err error) {
	if account, err = r.account(ctx, address); err != nil {
		return nil, nil, nil, err
	}

	if previous = account.Swapper(); previous == nil {
		return nil, nil, nil, fmt.Errorf("%w: %s", ErrNoSwapper, hexAddress(address))
	}

	return account, previous, clone(previous), nil
}

// sortSwapTotals orders swap totals by input token and their outputs by
// token.
func sortSwapTotals(account *ledger.Account, totals []*splitspb.SwapTotal) {
	less := func(a, b uint32) bool {
		return bytes.Compare(account.TokenAddress(a), account.TokenAddress(b)) < 0
	}

	sort.SliceStable(totals, func(i, j int) bool {
		return less(totals[i].GetInputToken(), totals[j].GetInputToken())
	})

	for _, total := range totals {
		outputs := total.GetOutputs()

		sort.SliceStable(outputs, func(i, j int) bool {
			return less(outputs[i].GetToken(), outputs[j].GetToken())
		})
	}
}

// saveSwapper is swapper.save() together with the saves of the swapper's
// pair overrides and swap balances, which are part of its settings.
// Overrides are ordered by base and quote token, swap totals by input token.
// Settings equal to the stored ones are not written again.
func (r *logRun) saveSwapper(ctx context.Context, account *ledger.Account, next *splitspb.Swapper) error {
	sort.SliceStable(next.Overrides, func(i, j int) bool {
		a, b := next.Overrides[i], next.Overrides[j]

		c := bytes.Compare(account.TokenAddress(a.GetBase()), account.TokenAddress(b.GetBase()))
		if c != 0 {
			return c < 0
		}

		return bytes.Compare(account.TokenAddress(a.GetQuote()), account.TokenAddress(b.GetQuote())) < 0
	})

	sortSwapTotals(account, next.GetSwapTotals())

	return r.setSettings(ctx, account, next)
}

// createOracleIfMissing is createOracleIfMissing of swapper.mapping.ts: an
// oracle a swapper names that none of the oracle factories has created is
// stored as an unknown oracle, with nothing but its kind. An address that
// has the settings of another contract already keeps those: a head holds
// the settings of one contract.
func (r *logRun) createOracleIfMissing(ctx context.Context, oracle []byte) error {
	account, err := r.account(ctx, oracle)
	if err != nil {
		return err
	}

	if account.Contract() != nil {
		return nil
	}

	err = r.setSettings(ctx, account, &splitspb.Oracle{Kind: splitspb.OracleKind_ORACLE_KIND_UNKNOWN})
	if err != nil {
		return err
	}

	// Nothing says when an oracle of somebody else was created.
	if account.Info() == nil {
		return r.setInfo(ctx, account, &splitspb.Account{Type: typeOracle})
	}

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
	account *ledger.Account,
	swapper *splitspb.Swapper,
	overrides []pairOverride,
) error {
	for _, override := range overrides {
		if err := r.saveToken(ctx, override.base); err != nil {
			return err
		}

		if err := r.saveToken(ctx, override.quote); err != nil {
			return err
		}

		base, quote := account.Token(override.base), account.Token(override.quote)
		kept := swapper.Overrides[:0:0]

		for _, existing := range swapper.GetOverrides() {
			if existing.GetBase() != base || existing.GetQuote() != quote {
				kept = append(kept, existing)
			}
		}

		if override.scaledOfferFactor.Sign() != 0 {
			kept = append(kept, &splitspb.PairOverride{
				Base: base, Quote: quote, OfferFactor: amountBytes(override.scaledOfferFactor),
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

	err = r.createAccount(ctx, swapperAddress, splitspb.AccountType_ACCOUNT_TYPE_SWAPPER)
	if err != nil {
		return err
	}

	account, err := r.account(ctx, swapperAddress)
	if err != nil {
		return err
	}

	// "new Swapper(swapperId)": a factory creates an address once. Pair
	// overrides and swap balances are entities of their own and would
	// outlive a second creation.
	swapper := &splitspb.Swapper{
		Owner:              owner,
		Paused:             paused,
		Beneficiary:        beneficiary,
		OutputToken:        account.Token(tokenToBeneficiary),
		DefaultOfferFactor: amountBytes(defaultFactor),
		Oracle:             oracle,
	}

	if previous := account.Swapper(); previous != nil {
		kept := clone(previous)

		swapper.Overrides, swapper.SwapTotals = kept.GetOverrides(), kept.GetSwapTotals()
	}

	for _, user := range [][]byte{owner, beneficiary} {
		if err := r.createAccount(ctx, user, typeUser); err != nil {
			return err
		}
	}

	if err := r.createOracleIfMissing(ctx, oracle); err != nil {
		return err
	}

	if err := r.saveToken(ctx, tokenToBeneficiary); err != nil {
		return err
	}

	if err := r.updatePairOverrides(ctx, account, swapper, overrides); err != nil {
		return err
	}

	if err := r.saveSwapper(ctx, account, swapper); err != nil {
		return err
	}

	// "SwapperTemplate.create(address)": follow the swapper from now on.
	err = r.trackContract(ctx, swapperAddress, chain.KindSwapper,
		splitspb.AccountType_ACCOUNT_TYPE_SWAPPER)
	if err != nil {
		return err
	}

	createID := jointID(prefixCreateSwapper, r.txHash, r.logIdx)

	created := r.newEvent(activity.CreateSwapper,
		createID, swapperAddress)
	created.setData(pair{"token", hexAddress(tokenToBeneficiary)})
	r.events.save(created)

	r.saveBeneficiaryEvent(activity.SwapperBeneficiaryAdded,
		prefixAdded, createID, swapperAddress, beneficiary)

	return nil
}

// saveBeneficiaryEvent saves a swapperBeneficiaryAddedEvent or a
// swapperBeneficiaryRemovedEvent, which differ in type and id prefix only.
func (r *logRun) saveBeneficiaryEvent(
	typ activity.Type,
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

	account, previous, swapper, err := r.getSwapper(ctx, swapperAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, swapperAddress); err != nil {
		return err
	}

	err = r.createAccount(ctx, newBeneficiary, typeUser)
	if err != nil {
		return err
	}

	oldBeneficiary := previous.GetBeneficiary()
	swapper.Beneficiary = newBeneficiary

	if err := r.saveSwapper(ctx, account, swapper); err != nil {
		return err
	}

	updateID := jointID(prefixUpdateSwapperBeneficiary, r.txHash, r.logIdx)

	r.events.save(r.newEvent(activity.UpdateSwapperBeneficiary,
		updateID, swapperAddress))

	// If the beneficiary is set to the one it already is, both events are
	// saved on the same account, as in the original.
	r.saveBeneficiaryEvent(activity.SwapperBeneficiaryAdded,
		prefixAdded, updateID, swapperAddress, newBeneficiary)
	r.saveBeneficiaryEvent(activity.SwapperBeneficiaryRemoved,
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

	account, previous, swapper, err := r.getSwapper(ctx, swapperAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, swapperAddress); err != nil {
		return err
	}

	if err := r.saveToken(ctx, newToken); err != nil {
		return err
	}

	swapper.OutputToken = account.Token(newToken)

	if err := r.saveSwapper(ctx, account, swapper); err != nil {
		return err
	}

	event := r.newEvent(activity.UpdateSwapperToken,
		jointID(prefixUpdateSwapperToken, r.txHash, r.logIdx), swapperAddress)
	event.setData(
		pair{"newToken", hexAddress(newToken)},
		pair{"oldToken", hexAddress(account.TokenAddress(previous.GetOutputToken()))},
	)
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

	account, previous, swapper, err := r.getSwapper(ctx, swapperAddress)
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

	if err := r.saveSwapper(ctx, account, swapper); err != nil {
		return err
	}

	event := r.newEvent(activity.UpdateSwapperOracle,
		jointID(prefixUpdateSwapperOracle, r.txHash, r.logIdx), swapperAddress)
	event.setData(
		pair{"newOracle", hexAddress(oracle)},
		pair{"oldOracle", hexAddress(previous.GetOracle())},
	)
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

	account, previous, swapper, err := r.getSwapper(ctx, swapperAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, swapperAddress); err != nil {
		return err
	}

	swapper.DefaultOfferFactor = amountBytes(factor)

	if err := r.saveSwapper(ctx, account, swapper); err != nil {
		return err
	}

	event := r.newEvent(
		activity.UpdateDefaultScaledOfferFactor,
		jointID(prefixUpdateDefaultOfferFactor, r.txHash, r.logIdx), swapperAddress)
	event.setData(
		pair{"newScaledOfferFactor", factor.String()},
		pair{"oldScaledOfferFactor", amountOf(previous.GetDefaultOfferFactor()).String()},
	)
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

	account, _, swapper, err := r.getSwapper(ctx, swapperAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, swapperAddress); err != nil {
		return err
	}

	if err := r.updatePairOverrides(ctx, account, swapper, overrides); err != nil {
		return err
	}

	if err := r.saveSwapper(ctx, account, swapper); err != nil {
		return err
	}

	r.events.save(r.newEvent(
		activity.UpdateScaledOfferFactorOverrides,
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

	account, _, swapper, err := r.getSwapper(ctx, swapperAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, swapperAddress); err != nil {
		return err
	}

	swapper.Paused = paused

	return r.saveSwapper(ctx, account, swapper)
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

	account, _, swapper, err := r.getSwapper(ctx, swapperAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, swapperAddress); err != nil {
		return err
	}

	if err := r.createAccount(ctx, newOwner, typeUser); err != nil {
		return err
	}

	swapper.Owner = newOwner

	return r.saveSwapper(ctx, account, swapper)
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

	account, _, swapper, err := r.getSwapper(ctx, swapperAddress)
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

		err = r.updateSwapBalance(ctx, account, swapper, inputToken, inputAmount,
			tokenToBeneficiary, amounts[i])
		if err != nil {
			return err
		}
	}

	if excess.Sign() > 0 {
		// The excess amount was "swapped" for itself.
		err := r.updateSwapBalance(ctx, account, swapper, tokenToBeneficiary, excess,
			tokenToBeneficiary, excess)
		if err != nil {
			return err
		}
	}

	return r.saveSwapper(ctx, account, swapper)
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

	account, _, swapper, err := r.getSwapper(ctx, swapperAddress)
	if err != nil {
		return err
	}

	if err := r.updateAccount(ctx, swapperAddress); err != nil {
		return err
	}

	if err := r.handleSwapperOwnerSwap(ctx, account, swapper, calls); err != nil {
		return err
	}

	return r.saveSwapper(ctx, account, swapper)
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
	account *ledger.Account,
	swapper *splitspb.Swapper,
	calls []execCall,
) error {
	swapperAddress := account.Address()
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
			err := r.updateSwapBalance(ctx, account, swapper, total.inputToken,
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
	text, ok := event.event.Data[field]
	if !ok {
		return nil, fmt.Errorf("protocol: event %s: no %s in its data", event.id, field)
	}

	amount, ok := new(big.Int).SetString(text, 10)
	if !ok {
		return nil, fmt.Errorf("protocol: event %s: %s is not a number (%q)", event.id, field, text)
	}

	return amount, nil
}

// addSwapTotal adds a swap to the swap totals of a swapper or wallet: to
// the input amount of the input token and to that token's amount of the
// output token. negative is true if either would go below zero.
func addSwapTotal(
	account *ledger.Account,
	totals []*splitspb.SwapTotal,
	inputToken []byte,
	inputAmount *big.Int,
	outputToken []byte,
	outputAmount *big.Int,
) (next []*splitspb.SwapTotal, negative bool) {
	input, output := account.Token(inputToken), account.Token(outputToken)

	var total *splitspb.SwapTotal

	for _, candidate := range totals {
		if candidate.GetInputToken() == input {
			total = candidate

			break
		}
	}

	if total == nil {
		total = &splitspb.SwapTotal{InputToken: input}
		totals = append(totals, total)
	}

	var amount *splitspb.TokenAmount

	for _, candidate := range total.GetOutputs() {
		if candidate.GetToken() == output {
			amount = candidate

			break
		}
	}

	if amount == nil {
		amount = &splitspb.TokenAmount{Token: output}
		total.Outputs = append(total.Outputs, amount)
	}

	newInput := new(big.Int).Add(amountOf(total.GetInputAmount()), inputAmount)
	newOutput := new(big.Int).Add(amountOf(amount.GetAmount()), outputAmount)

	total.InputAmount = amountBytes(newInput)
	amount.Amount = amountBytes(newOutput)

	return totals, newInput.Sign() < 0 || newOutput.Sign() < 0
}

// updateSwapBalance is updateSwapBalance of swapper.mapping.ts: it adds a
// swap to the swapper's swap totals, to its distributed amount and to the
// beneficiary's earnings and withdrawals, and saves the swapFundsEvent and
// receiveSwappedFundsEvent.
//
// The original keeps a balance per pair of input and output token, each
// with an input amount. A swap total holds the input amount of an input
// token once, for all its output tokens: the sum of those of its pairs.
//
// A log has one swapFundsEvent per input token. Further swaps of the same
// input token add to its amounts and overwrite its output token.
func (r *logRun) updateSwapBalance(
	ctx context.Context,
	account *ledger.Account,
	swapper *splitspb.Swapper,
	inputToken []byte,
	inputAmount *big.Int,
	outputToken []byte,
	outputAmount *big.Int,
) error {
	swapperAddress := account.Address()
	beneficiary := swapper.GetBeneficiary()

	var negative bool

	swapper.SwapTotals, negative = addSwapTotal(account, swapper.GetSwapTotals(),
		inputToken, inputAmount, outputToken, outputAmount)
	if negative {
		return fmt.Errorf("%w: swapper %s, %s for %s", ErrNegativeSwapBalance,
			hexAddress(swapperAddress), hexAddress(inputToken), hexAddress(outputToken))
	}

	if err := r.updateDistributionAmount(ctx, swapperAddress, inputToken, inputAmount); err != nil {
		return err
	}

	// A direct transfer: for the beneficiary it is earned and withdrawn at
	// once.
	err := r.addContractEarnings(ctx, swapperAddress, beneficiary, outputToken, outputAmount)
	if err != nil {
		return err
	}

	if err := r.addContractWithdrawals(ctx, beneficiary, outputToken, outputAmount); err != nil {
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
		swap = r.newEvent(activity.SwapFunds, swapID, swapperAddress)
	}

	swap.setData(
		pair{"inputToken", hexAddress(inputToken)},
		pair{"outputToken", hexAddress(outputToken)},
		pair{"inputAmount", eventInput.Add(eventInput, inputAmount).String()},
		pair{"outputAmount", eventOutput.Add(eventOutput, outputAmount).String()},
	)
	r.events.save(swap)

	received := r.newEvent(activity.ReceiveSwappedFunds, jointID(prefixReceive, swapID), beneficiary)
	received.event.UpstreamAccount = swapperAddress
	received.upstreamID = swapID
	r.events.save(received)

	return nil
}
