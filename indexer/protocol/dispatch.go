package protocol

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"sync"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// applyFunc applies one decoded event: the body of a subgraph handler.
// Decoding the log and applying the event are separate steps, so a handler
// can be run on hand-built arguments.
type applyFunc func(ctx context.Context, r *logRun, args abi.Args) error

// route is one row of the dispatch table: an event of a contract and its
// handler. The rows mirror the eventHandlers of subgraph.template.yaml.
type route struct {
	// source is the fixed contract that emits the event; empty for an
	// event of a followed contract.
	source chain.Source
	// kind is the kind of followed contract that emits the event.
	kind chain.Kind
	// abi is the name of the embedded ABI that declares the event and
	// signature its canonical signature.
	abi       string
	signature string
	// only switches the row off on chains that lack the feature. A row with
	// only may stand beside a row with unless for the same event of the same
	// emitter and the same feature: each chain then has one of the two.
	only chain.Feature
	// unless switches the row off on chains that have the feature.
	unless chain.Feature
	apply  applyFunc
	// creates, if set, is the kind of contract the event creates, and
	// createdArg the argument that holds its address. The discoverer reads
	// these.
	creates    chain.Kind
	createdArg string
	// anyAddress marks an event that is handled whoever emits it (a data
	// source without an address in the manifest); source and kind are empty.
	anyAddress bool
	// createsEmitter says that the contract the event creates is the one
	// that emitted the log; createdArg is empty then.
	createsEmitter bool

	event *abi.Event
}

const (
	abiSplitMain       = "polygon.SplitMain"
	abiSplitFactoryV2  = "SplitFactoryV2"
	abiSplitFactoryV21 = "SplitFactoryV2.1"
	abiSplitFactoryV22 = "SplitFactoryV2.2"
	abiSplitWalletV2   = "PullSplit"
	abiSplitsWarehouse = "SplitsWarehouse"

	sigSplitCreated      = "SplitCreated(address,(address[],uint256[],uint256,uint16),address,address)"
	sigSplitCreatedSalt  = "SplitCreated(address,(address[],uint256[],uint256,uint16),address,address,bytes32)"
	sigSplitCreatedNonce = "SplitCreated(address,(address[],uint256[],uint256,uint16),address,address,uint256)"
)

// splitCreatedRoute is a SplitCreated row of one of the six v2 factories.
func splitCreatedRoute(
	source chain.Source,
	abiName, signature string,
	variant splitCreatedVariant,
) route {
	return route{
		source: source, abi: abiName, signature: signature,
		apply:   handleSplitCreated(variant),
		creates: chain.KindSplitWalletV2, createdArg: "split",
	}
}

// routes lists every event the handlers know. Adding a protocol part means
// adding rows here.
func routes() []route {
	const (
		v2   = splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2
		v2o1 = splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1
		v2o2 = splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2
	)

	splitMain := func(signature string, apply applyFunc) route {
		// Mainnet's SplitMain has its own mapping (ethereum.mapping.ts).
		return route{
			source: chain.SourceSplitMain, abi: abiSplitMain, signature: signature,
			unless: chain.FeatureEthereum, apply: apply,
		}
	}

	wallet := func(signature string, apply applyFunc) route {
		return route{
			kind: chain.KindSplitWalletV2, abi: abiSplitWalletV2, signature: signature, apply: apply,
		}
	}

	warehouse := func(signature string, apply applyFunc) route {
		return route{
			source: chain.SourceSplitsWarehouse, abi: abiSplitsWarehouse, signature: signature,
			apply: apply,
		}
	}

	rows := make([]route, 0, 96)
	rows = append(rows, []route{
		// polygon.mapping.ts
		splitMain("CreateSplit(address,address[],uint32[],uint32,address)", handleCreateSplit),
		splitMain("UpdateSplit(address,address[],uint32[],uint32)", handleUpdateSplit),
		splitMain("DistributeETH(address,uint256,address)", handleDistributeETH),
		splitMain("DistributeERC20(address,address,uint256,address)", handleDistributeERC20),
		splitMain("Withdrawal(address,uint256,address[],uint256[])", handleWithdrawal),
		splitMain("InitiateControlTransfer(address,address)", handleInitiateControlTransfer),
		splitMain("CancelControlTransfer(address)", handleCancelControlTransfer),
		splitMain("ControlTransfer(address,address,address)", handleControlTransfer),

		// split-factory-v2.mapping.ts
		splitCreatedRoute(chain.SourcePullSplitFactory, abiSplitFactoryV2, sigSplitCreated,
			splitCreatedVariant{accountType: v2}),
		splitCreatedRoute(chain.SourcePushSplitFactory, abiSplitFactoryV2, sigSplitCreated,
			splitCreatedVariant{accountType: v2, push: true}),

		// split-factory-v2-1.mapping.ts
		splitCreatedRoute(chain.SourcePullSplitFactoryV2o1, abiSplitFactoryV21, sigSplitCreated,
			splitCreatedVariant{accountType: v2o1}),
		splitCreatedRoute(chain.SourcePullSplitFactoryV2o1, abiSplitFactoryV21, sigSplitCreatedSalt,
			splitCreatedVariant{accountType: v2o1}),
		splitCreatedRoute(chain.SourcePushSplitFactoryV2o1, abiSplitFactoryV21, sigSplitCreated,
			splitCreatedVariant{accountType: v2o1, push: true}),
		splitCreatedRoute(chain.SourcePushSplitFactoryV2o1, abiSplitFactoryV21, sigSplitCreatedSalt,
			splitCreatedVariant{accountType: v2o1, push: true}),

		// split-factory-v2-2.mapping.ts
		splitCreatedRoute(chain.SourcePullSplitFactoryV2o2, abiSplitFactoryV22, sigSplitCreatedNonce,
			splitCreatedVariant{accountType: v2o2}),
		splitCreatedRoute(chain.SourcePullSplitFactoryV2o2, abiSplitFactoryV22, sigSplitCreatedSalt,
			splitCreatedVariant{accountType: v2o2}),
		splitCreatedRoute(chain.SourcePushSplitFactoryV2o2, abiSplitFactoryV22, sigSplitCreatedNonce,
			splitCreatedVariant{accountType: v2o2, push: true}),
		splitCreatedRoute(chain.SourcePushSplitFactoryV2o2, abiSplitFactoryV22, sigSplitCreatedSalt,
			splitCreatedVariant{accountType: v2o2, push: true}),

		// split-wallet-v2.mapping.ts
		wallet("SplitUpdated((address[],uint256[],uint256,uint16))", handleSplitUpdated),
		wallet("SplitDistributed(address,address,uint256)", handleSplitDistributed),
		wallet("OwnershipTransferred(address,address)", handleOwnershipTransferred),
		wallet("SetPaused(bool)", handleSetPaused),
		wallet("ExecCalls((address,uint256,bytes)[])", handleExecCalls),

		// splits-warehouse.mapping.ts
		warehouse("Transfer(address,address,address,uint256,uint256)", handleWarehouseTransfer),
		warehouse("Withdraw(address,address,address,uint256,uint256)", handleWarehouseWithdraw),
		warehouse("Approval(address,address,uint256,uint256)", handleWarehouseApproval),
		warehouse("OperatorSet(address,address,bool)", handleWarehouseOperatorSet),
		warehouse("NonceInvalidation(address,uint256)", handleWarehouseNonceInvalidation),
		warehouse("WithdrawConfigUpdated(address,(uint16,bool))",
			handleWarehouseWithdrawConfigUpdated),
	}...)

	// Each of these lives in the file of its mapping, so that the areas can
	// be built independently.
	rows = append(rows, moduleRoutes()...)
	rows = append(rows, liquidSplitRoutes()...)
	rows = append(rows, swapperRoutes()...)
	rows = append(rows, ethereumRoutes()...)

	return rows
}

// emitter identifies who emits an event: a fixed contract or a kind of
// followed contract.
type emitter struct {
	source chain.Source
	kind   chain.Kind
}

// table is the dispatch table, indexed by emitter and event topic.
type table struct {
	byEmitter map[emitter]map[string]*route
	// byFeature holds the rows with only: the handlers an event has on the
	// chains with a feature, in place of the row in byEmitter.
	byFeature map[emitter]map[string]*route
	// followed holds the topics of the events of followed contracts.
	followed map[string]struct{}
	// anyAddress holds the rows of events handled whoever emits them, by
	// topic.
	anyAddress map[string]*route
}

// newTable resolves every row's event in its ABI.
func newTable(rows []route) (*table, error) {
	out := &table{
		byEmitter:  make(map[emitter]map[string]*route, 16),
		byFeature:  make(map[emitter]map[string]*route, 1),
		followed:   make(map[string]struct{}, 16),
		anyAddress: make(map[string]*route, 1),
	}
	parsed := make(map[string]*abi.ABI, 8)

	for i := range rows {
		row := &rows[i]

		contract, ok := parsed[row.abi]
		if !ok {
			var err error

			if contract, err = abi.Embedded(row.abi); err != nil {
				return nil, fmt.Errorf("protocol: ABI %q: %w", row.abi, err)
			}

			parsed[row.abi] = contract
		}

		event, ok := contract.Event(row.signature)
		if !ok {
			return nil, fmt.Errorf("protocol: ABI %q has no event %s", row.abi, row.signature)
		}

		row.event = event

		if row.anyAddress {
			if _, taken := out.anyAddress[string(event.Topic)]; taken {
				return nil, fmt.Errorf("protocol: two handlers for %s of any address", row.signature)
			}

			out.anyAddress[string(event.Topic)] = row

			continue
		}

		key := emitter{source: row.source, kind: row.kind}

		index := out.byEmitter
		if row.only != "" {
			index = out.byFeature
		}

		if index[key] == nil {
			index[key] = make(map[string]*route, 8)
		}

		if _, taken := index[key][string(event.Topic)]; taken {
			return nil, fmt.Errorf("protocol: two handlers for %s of %s%s",
				row.signature, row.source, row.kind)
		}

		index[key][string(event.Topic)] = row

		if row.kind != chain.KindUnknown {
			out.followed[string(event.Topic)] = struct{}{}
		}
	}

	return out, nil
}

var defaultTable = sync.OnceValues(func() (*table, error) { return newTable(routes()) })

// lookup finds the row for a log of an emitter on a chain.
func (t *table) lookup(contracts chain.Contracts, from emitter, log *chain.Log) *route {
	if len(log.Topics) == 0 {
		return nil
	}

	if row := t.byFeature[from][string(log.Topics[0])]; row != nil && contracts.Feature(row.only) {
		return row
	}

	row := t.byEmitter[from][string(log.Topics[0])]
	if row == nil || (row.unless != "" && contracts.Feature(row.unless)) {
		return nil
	}

	return row
}

// lookupAnyAddress finds the row for a log whose event is handled whoever
// emits it. Such a log comes from a contract nobody vouches for, and only its
// first topic is known to match: a log that does not decode as the row's
// event (other indexed arguments, short data) is not that event and has no
// row, where a log of a known contract that does not decode is an error.
// graph-node skips such logs too.
func (t *table) lookupAnyAddress(contracts chain.Contracts, log *chain.Log) *route {
	if len(log.Topics) == 0 {
		return nil
	}

	row := t.anyAddress[string(log.Topics[0])]
	if row == nil || (row.unless != "" && contracts.Feature(row.unless)) {
		return nil
	}

	if _, err := row.event.Decode(log.Topics, log.Data); err != nil {
		return nil
	}

	return row
}

// created returns the address of the contract a log of the row creates.
func (row *route) created(log *chain.Log, args abi.Args) ([]byte, error) {
	if row.createsEmitter {
		return log.Address, nil
	}

	return argAddress(args, row.createdArg)
}

// emitterOf tells who emitted a log: one of the chain's fixed contracts or a
// followed contract.
func emitterOf(txn Txn, log *chain.Log) (emitter, bool) {
	if source, ok := txn.Chain().Source(log.Address); ok {
		return emitter{source: source}, true
	}

	if kind, ok := txn.Tracked(log.Address); ok {
		return emitter{kind: kind}, true
	}

	return emitter{}, false
}

// Dispatch routes a log to the handler of its event. It finds the emitting
// contract among the chain's fixed contracts and the followed contracts and
// picks the handler by the log's first topic. A few events are handled
// whoever emits them (route.anyAddress); they are tried when the emitter has
// no handler of its own for the log. A log nobody handles is not an error:
// handled is false and nothing changes.
//
// Logs must come in (block, log index) order. One case needs more than that
// order: a contract can emit before the log that creates it. Every Splits
// v2 wallet does (its SplitUpdated and OwnershipTransferred come before the
// factory's SplitCreated). graph-node scans the block again for a data
// source created in it, so the subgraph has handled those logs, after the
// creation. Dispatch does the same: a log with a followed contract's event
// from an address nobody follows yet is kept until the end of its block (the
// call reports it as not handled), and when a later log of the block creates
// that address, the kept logs are handled right after the creating log, in
// log order.
//
// The lines of the kept logs are written before those of the creating log,
// so that the log of every address stays in the order of the chain's logs.
//
// graph-node runs such logs after all other logs of the block, not right
// after the creating one. The handlers between the two positions are those
// of fixed contracts and of older followed contracts; none of them reads
// what a newly created contract's handlers write, so both orders give the
// same store. Whoever adds a handler has to keep that true.
//
// If a handler fails, the files of the batch may hold part of its changes;
// the batch must not be committed.
func Dispatch(ctx context.Context, txn Txn, log *chain.Log) (handled bool, err error) {
	routing, err := defaultTable()
	if err != nil {
		return false, err
	}

	var row *route

	from, known := emitterOf(txn, log)
	if known {
		row = routing.lookup(txn.Chain(), from, log)
	}

	// An event that is handled whoever emits it: the emitter may be
	// unknown, a followed contract or a fixed one.
	if row == nil {
		row = routing.lookupAnyAddress(txn.Chain(), log)
	}

	if row == nil {
		if !known && len(log.Topics) > 0 {
			if _, followed := routing.followed[string(log.Topics[0])]; followed {
				keepForLater(txn, log)
			}
		}

		return false, nil
	}

	args, run, err := row.dispatch(ctx, txn, log)
	if err != nil {
		return false, err
	}

	if row.creates != chain.KindUnknown {
		created, err := row.created(log, args)
		if err != nil {
			return false, err
		}

		for _, earlier := range takeKept(txn, log.Block, created) {
			if _, err := Dispatch(ctx, txn, earlier); err != nil {
				return false, err
			}
		}
	}

	if err := run.events.flush(ctx, run); err != nil {
		return false, row.failure(log, err)
	}

	return true, nil
}

// failure names the log a handler failed on.
func (row *route) failure(log *chain.Log, err error) error {
	return fmt.Errorf("protocol: %s in block %d, log %d of %s: %w",
		row.event.Name, log.Block, log.LogIndex, hexAddress(log.TxHash), err)
}

// dispatch decodes a log of the row's event and applies it. The changes of
// roles the log made are recorded; its lines are still to be written.
func (row *route) dispatch(ctx context.Context, txn Txn, log *chain.Log) (abi.Args, *logRun, error) {
	args, err := row.event.Decode(log.Topics, log.Data)
	if err != nil {
		return abi.Args{}, nil, row.failure(log, err)
	}

	run := newLogRun(txn, log)

	if err := row.apply(ctx, run, args); err != nil {
		return abi.Args{}, nil, row.failure(log, err)
	}

	if err := run.recordRoles(ctx); err != nil {
		return abi.Args{}, nil, row.failure(log, err)
	}

	return args, run, nil
}

// keptLogsKey is the scratch key of the logs kept for contracts that may be
// created later in a block. The scratch is the one of a pseudo transaction
// per block (keptLogsScratch).
const keptLogsKey = "keptLogs"

// keptLogsScratch returns the scratch space of a block's kept logs. Handlers
// have per-transaction scratch space only; this uses the entry of a
// transaction hash no transaction has: a fixed text and the block number.
func keptLogsScratch(txn Txn, block uint64) *TxScratch {
	key := make([]byte, 0, 32)
	key = append(key, "splits-indexer/kept-logs/"...)
	key = binary.BigEndian.AppendUint64(key[:24], block)

	return txn.Tx(key)
}

// keepForLater keeps a log of an address that a later log of the same block
// may create.
func keepForLater(txn Txn, log *chain.Log) {
	scratch := keptLogsScratch(txn, log.Block)
	if scratch == nil {
		return
	}

	kept := make([]*chain.Log, 0, 2)

	if stored, ok := scratch.Get(keptLogsKey); ok {
		if earlier, ok := stored.([]*chain.Log); ok {
			kept = earlier
		}
	}

	// The caller owns log; keep a copy.
	copied := *log

	scratch.Set(keptLogsKey, append(kept, &copied))
}

// takeKept removes and returns the kept logs of an address, in log order.
func takeKept(txn Txn, block uint64, address []byte) []*chain.Log {
	scratch := keptLogsScratch(txn, block)
	if scratch == nil {
		return nil
	}

	stored, ok := scratch.Get(keptLogsKey)
	if !ok {
		return nil
	}

	kept, _ := stored.([]*chain.Log)
	taken := make([]*chain.Log, 0, len(kept))
	rest := make([]*chain.Log, 0, len(kept))

	for _, log := range kept {
		if bytes.Equal(log.Address, address) {
			taken = append(taken, log)
		} else {
			rest = append(rest, log)
		}
	}

	scratch.Set(keptLogsKey, rest)

	return taken
}

// NewDiscoverer returns the chain.Discoverer of this protocol: it tells the
// log fetcher which contracts a factory log creates.
func NewDiscoverer(contracts chain.Contracts) chain.Discoverer {
	return &discoverer{contracts: contracts}
}

type discoverer struct {
	contracts chain.Contracts
}

var _ chain.Discoverer = (*discoverer)(nil)

// Discover returns the contracts a log creates: a log of a fixed contract,
// or a log of any contract with an event that is handled whoever emits it.
// For the latter the answer is the emitter itself, whether or not the handler
// will accept it (it reads the store, which the discoverer cannot): the
// fetcher may then follow a contract the handlers never track, and Dispatch
// leaves that contract's logs alone.
func (d *discoverer) Discover(log *chain.Log) ([]chain.NewContract, error) {
	routing, err := defaultTable()
	if err != nil {
		return nil, err
	}

	var row *route

	if source, ok := d.contracts.Source(log.Address); ok {
		row = routing.lookup(d.contracts, emitter{source: source}, log)
	}

	if row == nil {
		row = routing.lookupAnyAddress(d.contracts, log)
	}

	if row == nil || row.creates == chain.KindUnknown {
		return nil, nil
	}

	args, err := row.event.Decode(log.Topics, log.Data)
	if err != nil {
		return nil, fmt.Errorf("protocol: %s in block %d, log %d: %w",
			row.event.Name, log.Block, log.LogIndex, err)
	}

	address, err := row.created(log, args)
	if err != nil {
		return nil, err
	}

	return []chain.NewContract{{Address: address, Kind: row.creates}}, nil
}
