package protocol

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"sync"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// This file is the port of oracle.mapping.ts (Uniswap V3 TWAP oracles) and
// chainlink-oracle.mapping.ts (Chainlink oracles). Oracles are not accounts
// of the protocol: their settings are in the head of their address, whose
// account part says "oracle", and they save no events.

// embeddedFunction returns a function of an embedded ABI.
func embeddedFunction(abiName, signature string) (*abi.Function, error) {
	contract, err := abi.Embedded(abiName)
	if err != nil {
		return nil, fmt.Errorf("protocol: ABI %q: %w", abiName, err)
	}

	function, ok := contract.Function(signature)
	if !ok {
		return nil, fmt.Errorf("protocol: ABI %q has no function %s", abiName, signature)
	}

	return function, nil
}

var (
	poolFeeFunction = sync.OnceValues(func() (*abi.Function, error) {
		return embeddedFunction(abiUniV3Pool, "fee()")
	})
	sequencerFeedFunction = sync.OnceValues(func() (*abi.Function, error) {
		return embeddedFunction(abiChainlinkOracle, "sequencerFeed()")
	})
)

// tryCall is a "try_" call of the subgraph: it calls a function without
// arguments and returns its single result. ok is false if the call reverts,
// if the address has no code, or if the result cannot be decoded (graph-node
// counts a result it cannot decode as a revert).
func (r *logRun) tryCall(
	ctx context.Context,
	to []byte,
	function *abi.Function,
) (result any, ok bool, err error) {
	input, err := function.EncodeInput()
	if err != nil {
		return nil, false, fmt.Errorf("protocol: encode %s: %w", function.Signature, err)
	}

	output, err := r.txn.Call(ctx, to, input)
	if errors.Is(err, chain.ErrReverted) {
		return nil, false, nil
	}

	if err != nil {
		return nil, false, fmt.Errorf("protocol: %s of %s: %w", function.Signature,
			hexAddress(to), err)
	}

	decoded, err := function.DecodeOutput(output)
	if err != nil || decoded.Len() != 1 {
		return nil, false, nil //nolint:nilerr // an undecodable result is a revert
	}

	return decoded.At(0), true, nil
}

// The original moves latestBlock and latestActivity of an oracle forward
// with every event; the files keep neither.

// oracleOf returns the account of an oracle and its settings if they are
// those of an oracle of the kind, nil otherwise.
func (r *logRun) oracleOf(
	ctx context.Context,
	address []byte,
	kind splitspb.OracleKind,
) (*ledger.Account, *splitspb.Oracle, error) {
	account, err := r.account(ctx, address)
	if err != nil {
		return nil, nil, err
	}

	if stored := account.Oracle(); stored.GetKind() == kind {
		return account, stored, nil
	}

	return account, nil, nil
}

// saveOracle is oracle.save() together with the saves of the oracle's pair
// details and feeds, which are part of its settings. Pairs are ordered by
// base and quote token. The feeds of a pair are entities with the
// aggregator in their id; they are ordered by that id. Settings equal to
// the stored ones are not written again.
func (r *logRun) saveOracle(ctx context.Context, account *ledger.Account, next *splitspb.Oracle) error {
	sort.SliceStable(next.Pairs, func(i, j int) bool {
		a, b := next.Pairs[i], next.Pairs[j]

		c := bytes.Compare(account.TokenAddress(a.GetBase()), account.TokenAddress(b.GetBase()))
		if c != 0 {
			return c < 0
		}

		return bytes.Compare(account.TokenAddress(a.GetQuote()), account.TokenAddress(b.GetQuote())) < 0
	})

	for _, detail := range next.GetPairs() {
		sort.SliceStable(detail.Feeds, func(i, j int) bool {
			return hexAddress(detail.Feeds[i].GetAggregator()) < hexAddress(detail.Feeds[j].GetAggregator())
		})
	}

	return r.setSettings(ctx, account, next)
}

// createOracle stores an oracle a factory has created and has it followed
// ("Template.create(address)"). The head of its address says that it is an
// oracle and when it was created, unless the address is an account of the
// protocol already.
func (r *logRun) createOracle(
	ctx context.Context,
	account *ledger.Account,
	oracle *splitspb.Oracle,
	kind chain.Kind,
) error {
	if accountRecord(account) == nil {
		err := r.setInfo(ctx, account, &splitspb.Account{Type: typeOracle, CreatedBlock: r.log.Block})
		if err != nil {
			return err
		}
	}

	if err := r.saveOracle(ctx, account, oracle); err != nil {
		return err
	}

	err := r.txn.Track(chain.NewContract{Address: account.Address(), Kind: kind}, typeOracle, r.log.Block)
	if err != nil {
		return fmt.Errorf("protocol: track %s: %w", hexAddress(account.Address()), err)
	}

	return nil
}

// pairOf returns the pair of a base and a quote token in an oracle's
// settings, adding it if it is new.
func pairOf(account *ledger.Account, oracle *splitspb.Oracle, base, quote []byte) *splitspb.OraclePair {
	basePosition, quotePosition := account.Token(base), account.Token(quote)

	for _, candidate := range oracle.GetPairs() {
		if candidate.GetBase() == basePosition && candidate.GetQuote() == quotePosition {
			return candidate
		}
	}

	stored := &splitspb.OraclePair{Base: basePosition, Quote: quotePosition}
	oracle.Pairs = append(oracle.Pairs, stored)

	return stored
}

// uniPairDetail is one element of the pairDetails lists of the Uniswap
// oracle's events:
// ((address base, address quote) quotePair, (address pool, uint32 period) pairDetail).
type uniPairDetail struct {
	base, quote, pool []byte
	period            *big.Int
}

func uniPairDetails(list []any, what string) ([]uniPairDetail, error) {
	out := make([]uniPairDetail, 0, len(list))

	for _, item := range list {
		tuple, err := tupleValue(item, what, 2)
		if err != nil {
			return nil, err
		}

		var detail uniPairDetail

		if detail.base, detail.quote, err = quotePairValue(tuple[0], what+".quotePair"); err != nil {
			return nil, err
		}

		inner, err := tupleValue(tuple[1], what+".pairDetail", 2)
		if err != nil {
			return nil, err
		}

		if detail.pool, err = addressValue(inner[0], what+".pairDetail.pool"); err != nil {
			return nil, err
		}

		if detail.period, err = uintValue(inner[1], what+".pairDetail.period"); err != nil {
			return nil, err
		}

		out = append(out, detail)
	}

	return out, nil
}

// poolFee is the pool's fee as updatePairDetail of oracle.mapping.ts reads
// it: "try_fee()", zero if the call reverts ("need to handle the case of a
// non-univ3 pool").
//
// The subgraph read at the block of the event, this reads at the latest
// block. For a Uniswap V3 pool that is the same: fee is an immutable of the
// pool contract. The results can differ
//   - for an address that had no code at the event's block and has a pool
//     now (pool addresses are known before the pool is deployed), or the
//     reverse (a contract that has self-destructed since): zero then, the
//     fee now, or the reverse;
//   - for a contract that is not a Uniswap V3 pool and whose fee() is not
//     constant;
//   - for a result that does not fit uint24, which graph-node truncates and
//     this takes as a revert.
func (r *logRun) poolFee(ctx context.Context, pool []byte) (uint32, error) {
	function, err := poolFeeFunction()
	if err != nil {
		return 0, err
	}

	result, ok, err := r.tryCall(ctx, pool, function)
	if err != nil || !ok {
		return 0, err
	}

	fee, isNumber := result.(*big.Int)
	if !isNumber || !fee.IsUint64() || fee.Uint64() > 1<<32-1 {
		return 0, nil
	}

	return uint32(fee.Uint64()), nil
}

// updateUniPairDetails is the pair loop the create and the update handler of
// oracle.mapping.ts share: saveToken for both tokens, then updatePairDetail
// for the pair and for its reverse ("for easier lookup").
func (r *logRun) updateUniPairDetails(
	ctx context.Context,
	account *ledger.Account,
	oracle *splitspb.Oracle,
	details []uniPairDetail,
) error {
	// One read per pool and log: the original reads the fee for each of the
	// two directions, with the same result.
	fees := make(map[string]uint32, len(details))

	set := func(base, quote []byte, detail *uniPairDetail, fee uint32) {
		stored := pairOf(account, oracle, base, quote)
		stored.Pool = detail.pool
		stored.Period = amountBytes(detail.period)
		stored.Fee = fee
	}

	for i := range details {
		detail := &details[i]

		if err := r.saveToken(ctx, detail.base); err != nil {
			return err
		}

		if err := r.saveToken(ctx, detail.quote); err != nil {
			return err
		}

		fee, known := fees[string(detail.pool)]
		if !known {
			var err error

			if fee, err = r.poolFee(ctx, detail.pool); err != nil {
				return err
			}

			fees[string(detail.pool)] = fee
		}

		set(detail.base, detail.quote, detail, fee)
		set(detail.quote, detail.base, detail, fee)
	}

	return nil
}

// getUniV3Oracle is "Oracle.load(oracleId) as Oracle" of oracle.mapping.ts,
// which stops the subgraph if the oracle does not exist. It returns the
// oracle's account and a copy of its settings to change.
func (r *logRun) getUniV3Oracle(
	ctx context.Context,
	address []byte,
) (*ledger.Account, *splitspb.Oracle, error) {
	account, stored, err := r.oracleOf(ctx, address, splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP)
	if err != nil {
		return nil, nil, err
	}

	if stored == nil {
		return nil, nil, fmt.Errorf("%w: %s", ErrNoOracle, hexAddress(address))
	}

	return account, clone(stored), nil
}

// periodBytes is a default period as the settings hold it: present even
// when it is zero, as the column is not null.
func periodBytes(period *big.Int) []byte {
	if encoded := period.Bytes(); encoded != nil {
		return encoded
	}

	return []byte{}
}

// handleCreateUniV3Oracle is handleCreateUniV3Oracle of oracle.mapping.ts.
//
// CreateUniV3Oracle(address indexed oracle, (address owner, bool paused,
// uint32 defaultPeriod, (QuotePair, (address pool, uint32 period))[]
// pairDetails) params).
func handleCreateUniV3Oracle(ctx context.Context, r *logRun, args abi.Args) error {
	oracleAddress, err := argAddress(args, "oracle")
	if err != nil {
		return err
	}

	params, err := argTuple(args, "params", 4)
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

	defaultPeriod, err := uintValue(params[2], "params.defaultPeriod")
	if err != nil {
		return err
	}

	list, err := sliceValue(params[3], "params.pairDetails")
	if err != nil {
		return err
	}

	details, err := uniPairDetails(list, "params.pairDetails")
	if err != nil {
		return err
	}

	if err := r.createAccount(ctx, owner, typeUser); err != nil {
		return err
	}

	account, previous, err := r.oracleOf(ctx, oracleAddress,
		splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP)
	if err != nil {
		return err
	}

	// "new Oracle(oracleId)": a factory creates an address once. Pair
	// details are entities of their own and would outlive a second
	// creation.
	oracle := &splitspb.Oracle{
		Kind:          splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP,
		Owner:         owner,
		Paused:        proto.Bool(paused),
		DefaultPeriod: periodBytes(defaultPeriod),
		Pairs:         clone(previous).GetPairs(),
	}

	if err := r.updateUniPairDetails(ctx, account, oracle, details); err != nil {
		return err
	}

	return r.createOracle(ctx, account, oracle, chain.KindUniV3Oracle)
}

// handleUniV3SetDefaultPeriod is handleSetDefaultPeriod of oracle.mapping.ts.
//
// SetDefaultPeriod(uint32 defaultPeriod).
func handleUniV3SetDefaultPeriod(ctx context.Context, r *logRun, args abi.Args) error {
	defaultPeriod, err := argUint(args, "defaultPeriod")
	if err != nil {
		return err
	}

	account, oracle, err := r.getUniV3Oracle(ctx, r.log.Address)
	if err != nil {
		return err
	}

	oracle.DefaultPeriod = periodBytes(defaultPeriod)

	return r.saveOracle(ctx, account, oracle)
}

// handleUniV3SetPairDetails is handleSetPairDetails of oracle.mapping.ts.
//
// SetPairDetails((QuotePair quotePair, (address pool, uint32 period)
// pairDetail)[] params).
func handleUniV3SetPairDetails(ctx context.Context, r *logRun, args abi.Args) error {
	list, err := argList(args, "params")
	if err != nil {
		return err
	}

	details, err := uniPairDetails(list, "params")
	if err != nil {
		return err
	}

	account, oracle, err := r.getUniV3Oracle(ctx, r.log.Address)
	if err != nil {
		return err
	}

	if err := r.updateUniPairDetails(ctx, account, oracle, details); err != nil {
		return err
	}

	return r.saveOracle(ctx, account, oracle)
}

// handleUniV3SetPaused is handleSetPaused of oracle.mapping.ts.
//
// SetPaused(bool paused).
func handleUniV3SetPaused(ctx context.Context, r *logRun, args abi.Args) error {
	paused, err := argPaused(args)
	if err != nil {
		return err
	}

	account, oracle, err := r.getUniV3Oracle(ctx, r.log.Address)
	if err != nil {
		return err
	}

	oracle.Paused = proto.Bool(paused)

	return r.saveOracle(ctx, account, oracle)
}

// handleUniV3OwnershipTransferred is handleOwnershipTransferred of
// oracle.mapping.ts.
//
// OwnershipTransferred(address indexed oldOwner, address indexed newOwner).
func handleUniV3OwnershipTransferred(ctx context.Context, r *logRun, args abi.Args) error {
	newOwner, err := argAddress(args, "newOwner")
	if err != nil {
		return err
	}

	account, oracle, err := r.getUniV3Oracle(ctx, r.log.Address)
	if err != nil {
		return err
	}

	if err := r.createAccount(ctx, newOwner, typeUser); err != nil {
		return err
	}

	oracle.Owner = newOwner

	return r.saveOracle(ctx, account, oracle)
}

// chainlinkPairDetail is one element of the pairDetails lists of the
// Chainlink oracle's events:
// ((address base, address quote) quotePair, (bytes path, bool inverted) pairDetail).
type chainlinkPairDetail struct {
	base, quote, path []byte
	inverted          bool
}

func chainlinkPairDetails(list []any, what string) ([]chainlinkPairDetail, error) {
	out := make([]chainlinkPairDetail, 0, len(list))

	for _, item := range list {
		tuple, err := tupleValue(item, what, 2)
		if err != nil {
			return nil, err
		}

		var detail chainlinkPairDetail

		if detail.base, detail.quote, err = quotePairValue(tuple[0], what+".quotePair"); err != nil {
			return nil, err
		}

		inner, err := tupleValue(tuple[1], what+".pairDetail", 2)
		if err != nil {
			return nil, err
		}

		if detail.path, err = bytesValue(inner[0], what+".pairDetail.path"); err != nil {
			return nil, err
		}

		if detail.inverted, err = boolValue(inner[1], what+".pairDetail.inverted"); err != nil {
			return nil, err
		}

		out = append(out, detail)
	}

	return out, nil
}

// feedSize is FEED_SIZE of chainlink-oracle.mapping.ts: the length of one
// feed of a path in hex digits. A feed is 25 bytes: the aggregator's address
// (20), staleAfter (3), decimals (1) and the operation (1, 1 = multiply).
const feedSize = 50

// substring is String.slice(start, end) for indexes that are not negative.
func substring(s string, start, end int) string {
	start, end = min(start, len(s)), min(end, len(s))
	if start >= end {
		return ""
	}

	return s[start:end]
}

// hexNumber is getBigIntFromString of helpers.ts for hex digits; ok is false
// where the original parses something that is not a number (an empty
// string).
func hexNumber(digits string) (*big.Int, bool) {
	if digits == "" {
		return nil, false
	}

	value, err := strconv.ParseUint(digits, 16, 64)
	if err != nil {
		return nil, false
	}

	return new(big.Int).SetUint64(value), true
}

// pathFeeds is the feed loop of updatePairDetail and createChainlinkFeed of
// chainlink-oracle.mapping.ts. The original works on the path's hex string
// "0x…" and cuts feed i out of it as slice(50*i, 50*(i+1)+2), then reads the
// aggregator from the first 42 characters of the cut. For the first feed
// those are "0x" and the address. Every later cut starts two digits before
// its feed, at the operation byte of the feed before, so the aggregator of
// every feed but the first of a path is 21 bytes: the operation byte of the
// feed before, then the address. staleAfter, decimals and the operation are
// read at fixed offsets behind the 42 characters and are right for all
// feeds.
//
// The dump holds the feeds like that (178 of its 435 aggregators have 21
// bytes), and so does this.
func pathFeeds(path []byte) ([]*splitspb.ChainlinkFeed, error) {
	text := "0x" + hex.EncodeToString(path)
	count := len(text) / feedSize
	feeds := make([]*splitspb.ChainlinkFeed, 0, count)

	for i := range count {
		feed := substring(text, feedSize*i, feedSize*(i+1)+2)

		// Address.fromHexString: with or without "0x".
		digits := substring(feed, 0, 42)
		if len(digits) >= 2 && digits[:2] == "0x" {
			digits = digits[2:]
		}

		aggregator, err := hex.DecodeString(digits)
		if err != nil {
			return nil, fmt.Errorf("protocol: chainlink feed %d of path 0x%x: %w", i, path, err)
		}

		staleAfter, _ := hexNumber(substring(feed, 42, 48))
		decimals, _ := hexNumber(substring(feed, 48, 50))
		operation, ok := hexNumber(substring(feed, 50, 52))

		feeds = append(feeds, &splitspb.ChainlinkFeed{
			Aggregator: aggregator,
			Decimals:   amountBytes(decimals),
			StaleAfter: amountBytes(staleAfter),
			Mul:        ok && operation.Cmp(bigOne) == 0,
		})
	}

	return feeds, nil
}

// updateChainlinkPairDetail is updatePairDetail of
// chainlink-oracle.mapping.ts. Feeds are entities of their own, with the
// aggregator in their id: a pair keeps the feeds of an earlier path that the
// new path does not name.
func updateChainlinkPairDetail(
	account *ledger.Account,
	oracle *splitspb.Oracle,
	base, quote, path []byte,
	inverted bool,
) error {
	stored := pairOf(account, oracle, base, quote)
	stored.Inverted = inverted

	feeds, err := pathFeeds(path)
	if err != nil {
		return err
	}

	for _, feed := range feeds {
		replaced := false

		for i, existing := range stored.GetFeeds() {
			if bytes.Equal(existing.GetAggregator(), feed.GetAggregator()) {
				stored.Feeds[i] = feed
				replaced = true

				break
			}
		}

		if !replaced {
			stored.Feeds = append(stored.Feeds, feed)
		}
	}

	return nil
}

// updateChainlinkPairDetails is the pair loop of the create and the update
// handler of chainlink-oracle.mapping.ts: saveToken for both tokens, then
// updatePairDetail for the pair and for its reverse. The create handler
// saves the reverse pair as the inverse of the pair, the update handler with
// the same flag as the pair; both are ported as they are.
func (r *logRun) updateChainlinkPairDetails(
	ctx context.Context,
	account *ledger.Account,
	oracle *splitspb.Oracle,
	details []chainlinkPairDetail,
	invertReverse bool,
) error {
	for _, detail := range details {
		if err := r.saveToken(ctx, detail.base); err != nil {
			return err
		}

		if err := r.saveToken(ctx, detail.quote); err != nil {
			return err
		}

		err := updateChainlinkPairDetail(account, oracle, detail.base, detail.quote, detail.path,
			detail.inverted)
		if err != nil {
			return err
		}

		err = updateChainlinkPairDetail(account, oracle, detail.quote, detail.base, detail.path,
			detail.inverted != invertReverse)
		if err != nil {
			return err
		}
	}

	return nil
}

// getChainlinkOracle is "Oracle.load(oracleId)" of
// chainlink-oracle.mapping.ts. Unlike the Uniswap mapping, this one returns
// without doing anything if the oracle does not exist: the settings are nil
// then.
func (r *logRun) getChainlinkOracle(
	ctx context.Context,
	address []byte,
) (*ledger.Account, *splitspb.Oracle, error) {
	account, stored, err := r.oracleOf(ctx, address, splitspb.OracleKind_ORACLE_KIND_CHAINLINK)
	if err != nil || stored == nil {
		return nil, nil, err
	}

	return account, clone(stored), nil
}

// sequencerFeed is "try_sequencerFeed()" of handleCreateChainlinkOracle: the
// L2 sequencer uptime feed of a Chainlink oracle on a rollup. The oracle
// contract of chains without a sequencer has no such function; the call
// reverts and the column stays null.
//
// The subgraph read at the block of the event, this reads at the latest
// block. That is the same: the oracle is a clone created by the factory in
// the event's transaction, its code never changes, and sequencerFeed is an
// immutable of the implementation (the contract has no function that sets
// it).
func (r *logRun) sequencerFeed(ctx context.Context, oracle []byte) ([]byte, error) {
	function, err := sequencerFeedFunction()
	if err != nil {
		return nil, err
	}

	result, ok, err := r.tryCall(ctx, oracle, function)
	if err != nil || !ok {
		return nil, err
	}

	feed, isAddress := result.([]byte)
	if !isAddress || len(feed) != 20 {
		return nil, nil
	}

	return feed, nil
}

// handleCreateChainlinkOracle is handleCreateChainlinkOracle of
// chainlink-oracle.mapping.ts.
//
// CreateChainlinkOracle(address indexed oracle, (address owner, bool paused,
// (QuotePair, (bytes path, bool inverted))[] pairDetails) params).
func handleCreateChainlinkOracle(ctx context.Context, r *logRun, args abi.Args) error {
	oracleAddress, err := argAddress(args, "oracle")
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

	list, err := sliceValue(params[2], "params.pairDetails")
	if err != nil {
		return err
	}

	details, err := chainlinkPairDetails(list, "params.pairDetails")
	if err != nil {
		return err
	}

	if err := r.createAccount(ctx, owner, typeUser); err != nil {
		return err
	}

	account, previous, err := r.oracleOf(ctx, oracleAddress, splitspb.OracleKind_ORACLE_KIND_CHAINLINK)
	if err != nil {
		return err
	}

	// "new Oracle(oracleId)", see handleCreateUniV3Oracle.
	oracle := &splitspb.Oracle{
		Kind:   splitspb.OracleKind_ORACLE_KIND_CHAINLINK,
		Owner:  owner,
		Paused: proto.Bool(paused),
		Pairs:  clone(previous).GetPairs(),
	}

	if err := r.updateChainlinkPairDetails(ctx, account, oracle, details, true); err != nil {
		return err
	}

	if oracle.SequencerFeed, err = r.sequencerFeed(ctx, oracleAddress); err != nil {
		return err
	}

	return r.createOracle(ctx, account, oracle, chain.KindChainlinkOracle)
}

// handleChainlinkSetPairDetails is handleSetPairDetails of
// chainlink-oracle.mapping.ts.
//
// SetPairDetails((QuotePair quotePair, (bytes path, bool inverted)
// pairDetail)[] params).
func handleChainlinkSetPairDetails(ctx context.Context, r *logRun, args abi.Args) error {
	list, err := argList(args, "params")
	if err != nil {
		return err
	}

	details, err := chainlinkPairDetails(list, "params")
	if err != nil {
		return err
	}

	account, oracle, err := r.getChainlinkOracle(ctx, r.log.Address)
	if err != nil || oracle == nil {
		return err
	}

	if err := r.updateChainlinkPairDetails(ctx, account, oracle, details, false); err != nil {
		return err
	}

	return r.saveOracle(ctx, account, oracle)
}

// handleChainlinkSetPaused is handleSetPaused of chainlink-oracle.mapping.ts.
//
// SetPaused(bool paused).
func handleChainlinkSetPaused(ctx context.Context, r *logRun, args abi.Args) error {
	paused, err := argPaused(args)
	if err != nil {
		return err
	}

	account, oracle, err := r.getChainlinkOracle(ctx, r.log.Address)
	if err != nil || oracle == nil {
		return err
	}

	oracle.Paused = proto.Bool(paused)

	return r.saveOracle(ctx, account, oracle)
}

// handleChainlinkOwnershipTransferred is handleOwnershipTransferred of
// chainlink-oracle.mapping.ts.
//
// OwnershipTransferred(address indexed oldOwner, address indexed newOwner).
func handleChainlinkOwnershipTransferred(ctx context.Context, r *logRun, args abi.Args) error {
	newOwner, err := argAddress(args, "newOwner")
	if err != nil {
		return err
	}

	account, oracle, err := r.getChainlinkOracle(ctx, r.log.Address)
	if err != nil || oracle == nil {
		return err
	}

	if err := r.createAccount(ctx, newOwner, typeUser); err != nil {
		return err
	}

	oracle.Owner = newOwner

	return r.saveOracle(ctx, account, oracle)
}
