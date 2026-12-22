package chain

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/pk910/splits-explorer/indexer/rpc"
)

// FetcherConfig tunes the log fetcher of one chain. The YAML names follow
// the chain section of the indexer configuration.
type FetcherConfig struct {
	// MaxLogRange is the largest number of blocks asked for in one
	// eth_getLogs query. Zero means 10,000.
	MaxLogRange uint64 `yaml:"maxLogRange"`
	// MaxAddressesPerQuery is the largest number of addresses in one
	// query. Zero means 500, which is also the upper bound.
	MaxAddressesPerQuery int `yaml:"maxAddressesPerQuery"`
	// Queries is the query plan. Nil means DefaultQueries.
	Queries []Query `yaml:"-"`
}

const (
	defaultMaxLogRange = 10_000
	maxAddressGroup    = 500
)

// Validate checks the configuration.
func (c *FetcherConfig) Validate() error {
	if c.MaxAddressesPerQuery < 0 || c.MaxAddressesPerQuery > maxAddressGroup {
		return fmt.Errorf("chain: maxAddressesPerQuery must be between 1 and %d", maxAddressGroup)
	}

	for i := range c.Queries {
		if err := c.Queries[i].validate(); err != nil {
			return err
		}
	}

	return nil
}

// LogSource is the part of rpc.Client the fetcher uses.
type LogSource interface {
	Logs(ctx context.Context, filter *rpc.LogFilter) ([]rpc.Log, error)
	BlocksByNumber(ctx context.Context, numbers []uint64) ([]*rpc.Block, error)
}

// fetcher implements LogFetcher: two passes per range, a range width that
// adapts to what the provider accepts and to how many logs the blocks hold.
type fetcher struct {
	log        logrus.FieldLogger
	source     LogSource
	contracts  Contracts
	discoverer Discoverer
	queries    []Query
	maxRange   uint64
	groupSize  int

	mu sync.Mutex
	// width is the number of blocks asked for at once. It is narrowed when
	// a provider refuses a range or a range holds more logs than the caller
	// takes at once, and grows back slowly; it is kept between calls of
	// Fetch.
	//
	// A source that knows what each of its endpoints accepts says so with
	// its refusal (rpc.Error.Accepted). Such a refusal narrows the next
	// query only and is not remembered here: which endpoint answers changes
	// from one query to the next, and the limit of a fallback must not
	// become the width asked of the others.
	width uint64
	// good is the widest range that worked since the last refusal, and
	// tooWide the narrowest one a provider refused for its width alone
	// (zero: none yet). A width limit is a fixed number, so the fetcher
	// closes in on it instead of running into it again and again.
	good    uint64
	tooWide uint64
	// kept is what the last Fetch has fetched, for a Fetch that starts
	// inside its blocks: the one after a batch that took a part of the
	// logs, or after a failure part of the way.
	kept *progress
	// byAddressUntil is until when queries by signature are asked by
	// address, after a node said that it takes none without an address.
	byAddressUntil time.Time
	now            func() time.Time
}

// progress is the part of a Fetch that is done: the logs of the blocks
// from..next-1 and the contracts found in them.
type progress struct {
	from, next uint64
	collected  []rpc.Log
	followed   *overlay
}

// since returns the logs of the blocks from block on.
func (p *progress) since(block uint64) []rpc.Log {
	if block <= p.from {
		return p.collected
	}

	rest := make([]rpc.Log, 0, len(p.collected)/2)

	for i := range p.collected {
		if p.collected[i].BlockNumber >= block {
			rest = append(rest, p.collected[i])
		}
	}

	return rest
}

const (
	// narrowRange is the block range at which a query by signature whose
	// answer is still too large is asked by address instead.
	narrowRange = 32
	// byAddressFor is how long queries by signature are asked by address
	// after a node refused one for want of an address.
	byAddressFor = 10 * time.Minute
)

var _ LogFetcher = (*fetcher)(nil)

// NewLogFetcher returns the LogFetcher of a chain. contracts is the chain's
// configuration; discoverer tells which contracts a log creates.
func NewLogFetcher(
	log logrus.FieldLogger,
	source LogSource,
	contracts Contracts,
	discoverer Discoverer,
	cfg *FetcherConfig,
) (LogFetcher, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	if source == nil || contracts == nil || discoverer == nil {
		return nil, errors.New("chain: log fetcher needs a log source, the chain's contracts and a discoverer")
	}

	created := &fetcher{
		log: log.WithFields(logrus.Fields{
			"package": "chain",
			"chain":   contracts.ChainID(),
		}),
		source:     source,
		contracts:  contracts,
		discoverer: discoverer,
		queries:    cfg.Queries,
		maxRange:   cfg.MaxLogRange,
		groupSize:  cfg.MaxAddressesPerQuery,
		now:        time.Now,
	}

	if created.maxRange == 0 {
		created.maxRange = defaultMaxLogRange
	}

	if created.groupSize == 0 {
		created.groupSize = maxAddressGroup
	}

	if created.queries == nil {
		lister, ok := contracts.(interface{ Sources() []Source })
		if !ok {
			return nil, errors.New("chain: no queries configured and the contracts do not list their sources")
		}

		created.queries = DefaultQueries(lister)
	}

	for i := range created.queries {
		if err := created.queries[i].validate(); err != nil {
			return nil, err
		}
	}

	created.width = created.maxRange

	return created, nil
}

// Fetch returns the logs of blocks from..reached in order, with timestamps.
func (f *fetcher) Fetch(
	ctx context.Context,
	from, to uint64,
	limit int,
	tracked Tracked,
) (fetched []Log, reached uint64, err error) {
	if from > to {
		return nil, 0, fmt.Errorf("chain: fetch from block %d to block %d", from, to)
	}

	if tracked == nil {
		return nil, 0, errors.New("chain: fetch without the followed contracts")
	}

	// One Fetch at a time: the width is learned state, and the engine
	// processes a chain in order anyway.
	f.mu.Lock()
	defer f.mu.Unlock()

	followed := newOverlay(tracked)
	collected := make([]rpc.Log, 0, 256)
	start := from

	// The last Fetch is taken up where it stopped: what it fetched from
	// this block on is not asked for again.
	if kept := f.kept; kept != nil && kept.from <= from && from <= kept.next && kept.next-1 <= to {
		followed, collected, start = kept.followed.over(tracked), kept.since(from), kept.next
	}

	f.kept = nil

	// once narrows a single query to what the source said it accepts.
	var once uint64

	next := start

	for next <= to && (limit <= 0 || len(collected) < limit) {
		width := f.width
		if once != 0 {
			width, once = min(width, once), 0
		}

		end := to
		if to-next >= width {
			end = next + width - 1
		}

		logs, err := f.fetchRange(ctx, next, end, followed)

		switch {
		case err == nil:
			collected = append(collected, logs...)
			f.adapt(end-next+1, len(logs), limit)
		case rpc.IsLimit(err) && end > next:
			if accepted := acceptedRange(err); accepted != 0 && accepted < end-next+1 {
				once = accepted
			} else {
				f.shrink(next, end, err)
			}

			continue
		default:
			if next > from {
				f.kept = &progress{from: from, next: next, collected: collected, followed: followed}
			}

			return nil, 0, fmt.Errorf("chain: fetch logs of blocks %d..%d: %w", next, end, err)
		}

		next = end + 1
	}

	f.kept = &progress{from: from, next: next, collected: collected, followed: followed}

	if fetched, err = f.finish(ctx, collected); err != nil {
		return nil, 0, err
	}

	return fetched, next - 1, nil
}

// adapt sets the width after a query of asked blocks returned count logs.
// More logs than the caller takes at once: the next range is the part of
// this one that holds as many. Fewer than half: the range may grow.
func (f *fetcher) adapt(asked uint64, count, limit int) {
	switch {
	case limit > 0 && count > limit:
		f.good = 0
		f.width = max(asked*uint64(limit)/uint64(count), 1)
	case limit > 0 && count > limit/2:
		f.good = max(f.good, asked)
	default:
		f.grow(asked)
	}
}

// acceptedRange returns the block range a source said it accepts when it
// refused a wider one, or zero.
func acceptedRange(err error) uint64 {
	var failure *rpc.Error
	if errors.Is(err, rpc.ErrRangeTooLarge) && errors.As(err, &failure) {
		return failure.Accepted
	}

	return 0
}

// grow widens the range after a query of asked blocks worked: by a quarter,
// but only half the way towards a width that is known to be refused, and
// not at all once that is close.
func (f *fetcher) grow(asked uint64) {
	f.good = max(f.good, asked)

	// A range cut short by the end of the request says nothing about wider
	// ones.
	if asked < f.width || f.width >= f.maxRange {
		return
	}

	next := f.width + f.width/4 + 1

	if f.tooWide != 0 {
		gap := f.tooWide - min(f.width, f.tooWide)
		if gap <= max(f.width/8, 1) {
			return
		}

		next = min(next, f.width+gap/2)
	}

	f.width = min(next, f.maxRange)
}

// shrink narrows the range after a provider refused blocks from..to.
//
// Refused for its width: back to the widest range that worked, or to half.
// Refused for what it matched (too many results, too slow): to half, or to
// what the provider proposes if that is less; this depends on the blocks,
// so nothing is learned about widths.
func (f *fetcher) shrink(from, to uint64, cause error) {
	asked := to - from + 1
	width := asked / 2

	if errors.Is(cause, rpc.ErrRangeTooLarge) {
		if f.tooWide == 0 || asked < f.tooWide {
			f.tooWide = asked
		}

		if f.good >= asked {
			f.good = 0
		}

		if f.good > width {
			width = f.good
		}
	} else {
		f.good = 0

		var failure *rpc.Error
		if errors.As(cause, &failure) && failure.HasSuggestion &&
			failure.SuggestedFrom == from && failure.SuggestedTo >= from && failure.SuggestedTo < to {
			width = min(width, failure.SuggestedTo-from+1)
		}
	}

	f.width = max(width, 1)

	f.log.WithFields(logrus.Fields{
		"from":  from,
		"to":    to,
		"width": f.width,
	}).WithError(cause).Debug("provider refused the block range, narrowing")
}

// fetchRange runs both passes over one range. Contracts found in pass 1 are
// added to followed and stay there for the ranges after this one.
func (f *fetcher) fetchRange(ctx context.Context, from, to uint64, followed *overlay) ([]rpc.Log, error) {
	// A range that is asked for again after an error starts from the same
	// followed set: what pass 1 found is added only when the range is done.
	attempt := followed.fork()
	collected := make([]rpc.Log, 0, 64)

	for pass := 1; pass <= 2; pass++ {
		found := make([]rpc.Log, 0, 64)

		for i := range f.queries {
			query := &f.queries[i]
			if query.Pass != pass {
				continue
			}

			logs, err := f.run(ctx, query, from, to, attempt)
			if err != nil {
				return nil, fmt.Errorf("query %q: %w", query.Name, err)
			}

			found = append(found, logs...)
		}

		collected = append(collected, found...)

		if pass == 1 {
			if err := f.discover(found, attempt); err != nil {
				return nil, err
			}
		}
	}

	followed.adopt(attempt)

	return collected, nil
}

// discover asks the Discoverer about the logs of pass 1, in chain order.
func (f *fetcher) discover(found []rpc.Log, followed *overlay) error {
	ordered := make([]rpc.Log, len(found))
	copy(ordered, found)
	sortLogs(ordered)

	for i := range ordered {
		if i > 0 && sameLog(&ordered[i], &ordered[i-1]) {
			continue
		}

		log := convertLog(&ordered[i])

		created, err := f.discoverer.Discover(&log)
		if err != nil {
			return fmt.Errorf("discover contracts of log %d in block %d: %w", log.LogIndex, log.Block, err)
		}

		for _, contract := range created {
			if len(contract.Address) != 20 || contract.Kind == KindUnknown {
				return fmt.Errorf("discoverer returned a malformed contract for log %d in block %d",
					log.LogIndex, log.Block)
			}

			if previous, known := followed.Kind(contract.Address); known && previous != contract.Kind {
				f.log.WithFields(logrus.Fields{
					"block":    log.Block,
					"logIndex": log.LogIndex,
					"kind":     contract.Kind.String(),
					"known":    previous.String(),
				}).Warn("created contract is already followed as another kind, keeping the first")

				continue
			}

			followed.add(contract.Address, contract.Kind)
		}
	}

	return nil
}

// run performs one query of the query plan over a range.
func (f *fetcher) run(ctx context.Context, query *Query, from, to uint64, followed *overlay) ([]rpc.Log, error) {
	if query.Since != "" {
		_, startBlock, ok := f.contracts.Address(query.Since)
		if !ok || startBlock > to {
			return nil, nil
		}
	}

	topics := query.topics()

	var filterTopics [][][]byte
	if topics != nil {
		filterTopics = [][][]byte{topics}
	}

	if query.Mode == QueryBySignature {
		// No followed contract of the wanted kinds: nothing can match.
		if len(query.Kinds) > 0 && !followed.any(query.Kinds) {
			return nil, nil
		}

		if len(query.Kinds) == 0 {
			return f.source.Logs(ctx, &rpc.LogFilter{FromBlock: from, ToBlock: to, Topics: filterTopics})
		}

		return f.bySignature(ctx, query, from, to, filterTopics, followed)
	}

	addresses := make([][]byte, 0, len(query.Sources))

	for _, source := range query.Sources {
		address, startBlock, ok := f.contracts.Address(source)
		if ok && startBlock <= to {
			addresses = append(addresses, address)
		}
	}

	for _, kind := range query.Kinds {
		addresses = append(addresses, followed.Addresses(kind)...)
	}

	return f.byAddress(ctx, from, to, addresses, filterTopics)
}

// bySignature asks for the events of the followed contracts of a query's
// kinds without naming them, and drops the logs of every other contract.
// That is one request whatever the number of contracts. The contracts are
// asked for by address instead, with the same topics, where that cannot
// work: a node that takes no log query without an address, or an answer
// that is too large although the block range is narrow already.
func (f *fetcher) bySignature(
	ctx context.Context,
	query *Query,
	from, to uint64,
	topics [][][]byte,
	followed *overlay,
) ([]rpc.Log, error) {
	named := func() ([]rpc.Log, error) {
		addresses := make([][]byte, 0, 64)
		for _, kind := range query.Kinds {
			addresses = append(addresses, followed.Addresses(kind)...)
		}

		return f.byAddress(ctx, from, to, addresses, topics)
	}

	if f.now().Before(f.byAddressUntil) {
		return named()
	}

	logs, err := f.source.Logs(ctx, &rpc.LogFilter{FromBlock: from, ToBlock: to, Topics: topics})

	switch {
	case err == nil:
	case errors.Is(err, rpc.ErrAddressRequired):
		f.byAddressUntil = f.now().Add(byAddressFor)

		f.log.WithField("query", query.Name).WithError(err).
			Warn("node takes no log query without an address, asking by address for a while")

		return named()
	case errors.Is(err, rpc.ErrTooManyResults) && to-from < narrowRange:
		f.log.WithFields(logrus.Fields{"query": query.Name, "from": from, "to": to}).WithError(err).
			Debug("answer by signature is too large, asking by address")

		return named()
	default:
		return nil, err
	}

	kept := logs[:0]

	for i := range logs {
		kind, ok := followed.Kind(logs[i].Address)
		if ok && containsKind(query.Kinds, kind) {
			kept = append(kept, logs[i])
		}
	}

	return kept, nil
}

// byAddress asks for the logs of addresses, in groups.
func (f *fetcher) byAddress(
	ctx context.Context,
	from, to uint64,
	addresses [][]byte,
	topics [][][]byte,
) ([]rpc.Log, error) {
	collected := make([]rpc.Log, 0, 64)

	for start := 0; start < len(addresses); start += f.groupSize {
		group := addresses[start:min(start+f.groupSize, len(addresses))]

		logs, err := f.source.Logs(ctx, &rpc.LogFilter{
			FromBlock: from, ToBlock: to, Addresses: group, Topics: topics,
		})
		if err != nil {
			return nil, err
		}

		collected = append(collected, logs...)
	}

	return collected, nil
}

func containsKind(kinds []Kind, kind Kind) bool {
	for _, candidate := range kinds {
		if candidate == kind {
			return true
		}
	}

	return false
}

func sortLogs(logs []rpc.Log) {
	sort.SliceStable(logs, func(i, j int) bool {
		if logs[i].BlockNumber != logs[j].BlockNumber {
			return logs[i].BlockNumber < logs[j].BlockNumber
		}

		return logs[i].LogIndex < logs[j].LogIndex
	})
}

func sameLog(a, b *rpc.Log) bool {
	return a.BlockNumber == b.BlockNumber && a.LogIndex == b.LogIndex
}

func convertLog(log *rpc.Log) Log {
	return Log{
		Address:   log.Address,
		Topics:    log.Topics,
		Data:      log.Data,
		Block:     log.BlockNumber,
		Timestamp: log.Timestamp,
		TxHash:    log.TxHash,
		TxIndex:   log.TxIndex,
		LogIndex:  log.LogIndex,
	}
}

// finish orders the logs, drops the ones that two queries both returned,
// and fills in the block timestamps the node did not supply.
func (f *fetcher) finish(ctx context.Context, collected []rpc.Log) ([]Log, error) {
	sortLogs(collected)

	logs := make([]Log, 0, len(collected))
	missing := make([]uint64, 0, 16)

	for i := range collected {
		log := &collected[i]

		if log.Removed {
			return nil, fmt.Errorf("chain: node returned a removed log (block %d, log %d): "+
				"the range is not final", log.BlockNumber, log.LogIndex)
		}

		if i > 0 && sameLog(log, &collected[i-1]) {
			previous := &collected[i-1]
			if !bytes.Equal(log.TxHash, previous.TxHash) || !bytes.Equal(log.Address, previous.Address) {
				return nil, fmt.Errorf("chain: two different logs at block %d, log index %d",
					log.BlockNumber, log.LogIndex)
			}

			continue
		}

		if !log.HasTimestamp && (len(missing) == 0 || missing[len(missing)-1] != log.BlockNumber) {
			missing = append(missing, log.BlockNumber)
		}

		logs = append(logs, convertLog(log))
	}

	if len(missing) == 0 {
		return logs, nil
	}

	// One batched eth_getBlockByNumber per distinct block.
	blocks, err := f.source.BlocksByNumber(ctx, missing)
	if err != nil {
		return nil, fmt.Errorf("chain: fetch timestamps of %d blocks: %w", len(missing), err)
	}

	timestamps := make(map[uint64]uint64, len(blocks))
	for _, block := range blocks {
		timestamps[block.Number] = block.Timestamp
	}

	// The node's own timestamps are kept where it gave them; a block that
	// has both must agree.
	stamped := make(map[uint64]uint64, 16)

	for i := range collected {
		if collected[i].HasTimestamp {
			stamped[collected[i].BlockNumber] = collected[i].Timestamp
		}
	}

	for i := range logs {
		fetched, ok := timestamps[logs[i].Block]
		if !ok {
			continue
		}

		if own, has := stamped[logs[i].Block]; has && own != fetched {
			return nil, fmt.Errorf("chain: block %d has timestamp %d in a log and %d in its header",
				logs[i].Block, own, fetched)
		}

		logs[i].Timestamp = fetched
	}

	for i := range logs {
		if logs[i].Timestamp == 0 {
			return nil, fmt.Errorf("chain: no timestamp for block %d", logs[i].Block)
		}
	}

	return logs, nil
}

// overlay is the followed contracts during one Fetch: those the caller
// passed in plus those created inside the range.
type overlay struct {
	base   Tracked
	added  map[[20]byte]Kind
	byKind map[Kind][][]byte
}

var _ Tracked = (*overlay)(nil)

func newOverlay(base Tracked) *overlay {
	return &overlay{
		base:   base,
		added:  make(map[[20]byte]Kind, 16),
		byKind: make(map[Kind][][]byte, 8),
	}
}

// fork returns a copy that can be thrown away.
func (o *overlay) fork() *overlay {
	copied := newOverlay(o.base)

	for address, kind := range o.added {
		copied.added[address] = kind
	}

	for kind, addresses := range o.byKind {
		copied.byKind[kind] = append(make([][]byte, 0, len(addresses)), addresses...)
	}

	return copied
}

// over returns the overlay with the same added contracts over another view
// of the followed contracts. Those the view holds by now are left out.
func (o *overlay) over(base Tracked) *overlay {
	moved := newOverlay(base)

	for kind, addresses := range o.byKind {
		for _, address := range addresses {
			moved.add(address, kind)
		}
	}

	return moved
}

// adopt takes over what a fork has found.
func (o *overlay) adopt(fork *overlay) {
	o.added, o.byKind = fork.added, fork.byKind
}

func (o *overlay) add(address []byte, kind Kind) {
	key := [20]byte(address)
	if _, known := o.added[key]; known {
		return
	}

	if _, known := o.base.Kind(address); known {
		return
	}

	o.added[key] = kind
	o.byKind[kind] = append(o.byKind[kind], bytes.Clone(address))
}

// Kind returns the kind of a followed contract.
func (o *overlay) Kind(address []byte) (Kind, bool) {
	if len(address) != 20 {
		return KindUnknown, false
	}

	if kind, ok := o.base.Kind(address); ok {
		return kind, true
	}

	kind, ok := o.added[[20]byte(address)]

	return kind, ok
}

// Addresses returns the addresses of all followed contracts of a kind.
func (o *overlay) Addresses(kind Kind) [][]byte {
	base := o.base.Addresses(kind)
	added := o.byKind[kind]

	out := make([][]byte, 0, len(base)+len(added))
	out = append(out, base...)

	return append(out, added...)
}

// any reports whether a contract of one of the kinds is followed.
func (o *overlay) any(kinds []Kind) bool {
	for _, kind := range kinds {
		if len(o.byKind[kind]) > 0 || len(o.base.Addresses(kind)) > 0 {
			return true
		}
	}

	return false
}
