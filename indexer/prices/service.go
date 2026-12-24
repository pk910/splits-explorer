package prices

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sirupsen/logrus"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// CachePrices is the cache lifetime of a file of prices.
const CachePrices = "public, max-age=300"

const (
	// refusalPause is how long CoinGecko is left alone after it refused a
	// request; it doubles with every further refusal up to maxRefusalPause.
	refusalPause    = time.Minute
	maxRefusalPause = 30 * time.Minute
	// failedPause is how long a token is not asked about at CoinGecko after
	// a request for it failed, so that one token cannot hold up the rest.
	failedPause = time.Hour
	// othersTurn: every so many requests to CoinGecko, a token it does not
	// price yet goes ahead of those it prices.
	othersTurn = 4
	// writeTimeout bounds the reads and writes of one round.
	writeTimeout = 2 * time.Minute
)

// nativeToken is the address the native token of a chain goes by.
var nativeToken = string(make([]byte, 20))

// Service is the price loop.
type Service struct {
	log    logrus.FieldLogger
	cfg    Config
	store  store.Store
	chains []chain.Info
	src    *sources
	// now is the clock and wait the way to let time pass; tests replace
	// both to run rounds in milliseconds.
	now  func() time.Time
	wait func(ctx context.Context, d time.Duration) bool

	mu sync.Mutex
	// state is what is known of every token, by chain and address; a chain
	// has an entry once its stored state was read.
	state map[uint64]map[string]*splitspb.PriceState_Token
	// failed is when a request to CoinGecko about a token last failed.
	failed map[token]time.Time
	// pageBits is how the last files of a chain were split.
	pageBits map[uint64]uint32

	// lasting is the problem of the rounds while it lasts; it belongs to
	// the goroutine of the rounds.
	lasting trouble

	counted counters
}

type counters struct {
	defiLlamaRequests, defiLlamaFailures     atomic.Uint64
	dexScreenerRequests, dexScreenerFailures atomic.Uint64
	// Why DexScreener had no price for a token it was asked about: it
	// knows no pool, the pool holds too little, or the pool trades against
	// a token without a price.
	noPool, smallPool, unpricedQuote     atomic.Uint64
	coinGeckoRequests, coinGeckoFailures atomic.Uint64
	// When the files were last written after a round and when each
	// service last answered, Unix seconds; zero: not since the start.
	lastRound, lastDefiLlama, lastDexScreener, lastCoinGecko atomic.Int64
	// thinVolume counts the prices of CoinGecko that did not count because
	// too little of the token was traded.
	thinVolume        atomic.Uint64
	promoted, demoted atomic.Uint64
	filesWritten      atomic.Uint64
}

// New returns the price loop for those of the chains that can have prices.
func New(log logrus.FieldLogger, cfg Config, st store.Store, chains []chain.Info) (*Service, error) {
	cfg = cfg.WithDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	priced := make([]chain.Info, 0, len(chains))

	for _, info := range chains {
		if Priced(info.ID) && !info.Testnet {
			priced = append(priced, info)
		}
	}

	sort.Slice(priced, func(i, j int) bool { return priced[i].ID < priced[j].ID })

	return &Service{
		log:      log.WithField("package", "prices"),
		cfg:      cfg,
		store:    st,
		chains:   priced,
		src:      newSources(cfg),
		now:      time.Now,
		wait:     sleep,
		state:    make(map[uint64]map[string]*splitspb.PriceState_Token, len(priced)),
		failed:   make(map[token]time.Time, 16),
		pageBits: make(map[uint64]uint32, len(priced)),
	}, nil
}

// Run asks and writes, round after round, until ctx ends. It then stores
// what it knows once more.
func (s *Service) Run(ctx context.Context) {
	if len(s.chains) == 0 {
		return
	}

	s.log.WithFields(logrus.Fields{
		"chains": len(s.chains), "round": s.cfg.RoundInterval.String(),
		"defiLlama": s.cfg.defiLlama(), "dexScreener": s.cfg.DexScreener, "coinGecko": s.cfg.CoinGecko,
	}).Info("keeping token prices")

	done := make(chan struct{})

	go func() {
		defer close(done)

		// It ends with ctx; after a panic it starts again.
		for s.cfg.CoinGecko && ctx.Err() == nil {
			s.guarded("asking CoinGecko", func() { s.coinGecko(ctx) })

			if !s.wait(ctx, time.Minute) {
				return
			}
		}
	}()

	for ctx.Err() == nil {
		started := s.now()

		s.guarded("a round of prices", func() { s.round(ctx) })

		if !s.wait(ctx, s.cfg.RoundInterval-s.now().Sub(started)) {
			break
		}
	}

	<-done

	writeCtx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()

	for _, info := range s.chains {
		if err := s.writeState(writeCtx, info.ID); err != nil {
			s.log.WithError(err).WithField("chain", info.Name).Warn("could not store the state of the prices")
		}
	}
}

// guarded runs a part of the loop and keeps a panic in it from ending the
// process: the prices are an extra, and a fault in them must not stop the
// chains. The part is run again at its next turn.
func (s *Service) guarded(what string, part func()) {
	defer func() {
		if cause := recover(); cause != nil {
			s.log.WithFields(logrus.Fields{"cause": fmt.Sprint(cause), "stack": string(debug.Stack())}).
				Error(what + " panicked")
		}
	}()

	part()
}

// sleep waits for a duration; false if ctx ended first.
func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}

	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// round reads the token registries, asks the two batch services about
// every token that is due, each with its requests spread over the round,
// and writes the files.
func (s *Service) round(ctx context.Context) {
	started := s.now()
	problems := make([]string, 0, 4)

	for _, info := range s.chains {
		if err := s.readTokens(ctx, info.ID); err != nil {
			problems = append(problems, fmt.Sprintf("tokens of %s: %v", info.Name, err))
		}
	}

	s.dropUnbacked()

	var (
		group    sync.WaitGroup
		mu       sync.Mutex
		requests int
		failures int
	)

	// note keeps the first failure of a service for the round's one line.
	note := func(service string, asked, failed int, first error) {
		mu.Lock()
		defer mu.Unlock()

		requests += asked
		failures += failed

		if first != nil {
			problems = append(problems, fmt.Sprintf("%s: %d of %d requests failed, the first: %v",
				service, failed, asked, first))
		}
	}

	if s.cfg.defiLlama() {
		group.Add(1)

		go func() {
			defer group.Done()

			batches := defiLlamaBatches(s.dueAtDefiLlama(started), s.src.defiLlama)
			failed, first := s.spread(ctx, started, batches, 0, &s.counted.defiLlamaRequests,
				&s.counted.defiLlamaFailures, s.askDefiLlama)
			note("DefiLlama", len(batches), failed, first)
		}()
	}

	if s.cfg.DexScreener {
		group.Add(1)

		go func() {
			defer group.Done()

			pace := time.Duration(float64(time.Minute) / s.cfg.DexScreenerPerMinute)
			batches := dexScreenerBatches(s.dueAtDexScreener(started))

			// What does not fit the round at the pace waits for the next.
			if most := int(s.cfg.RoundInterval / pace); len(batches) > most {
				batches = batches[:most]
			}

			failed, first := s.spread(ctx, started, batches, pace, &s.counted.dexScreenerRequests,
				&s.counted.dexScreenerFailures, s.askDexScreener)
			note("DexScreener", len(batches), failed, first)
		}()
	}

	group.Wait()

	if ctx.Err() != nil {
		return
	}

	writeCtx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()

	for _, info := range s.chains {
		if err := s.writePrices(writeCtx, info.ID); err != nil {
			problems = append(problems, fmt.Sprintf("prices of %s: %v", info.Name, err))
		}

		if err := s.writeState(writeCtx, info.ID); err != nil {
			problems = append(problems, fmt.Sprintf("state of %s: %v", info.Name, err))
		}
	}

	written := true

	for _, problem := range problems {
		if strings.HasPrefix(problem, "prices of ") {
			written = false
		}
	}

	if written {
		s.counted.lastRound.Store(s.now().Unix())
	}

	fields := logrus.Fields{
		"requests": requests, "failed": failures, "took": s.now().Sub(started).Round(time.Second).String(),
	}

	if ctx.Err() != nil {
		return
	}

	s.log.WithFields(fields).Debug("round of prices")
	s.lasting.report(s.log, s.now(), problems, "round of prices with problems", "the rounds of prices are without problems again")
}

// spread sends the requests of a round to one service, evenly over the
// round and no faster than pace, and returns how many failed and the first
// failure.
func (s *Service) spread(
	ctx context.Context,
	started time.Time,
	batches [][]token,
	pace time.Duration,
	requests, failures *atomic.Uint64,
	ask func(ctx context.Context, batch []token) error,
) (failed int, first error) {
	gap := max(s.cfg.RoundInterval/time.Duration(len(batches)+1), pace)

	for i, batch := range batches {
		if !s.wait(ctx, started.Add(time.Duration(i)*gap).Sub(s.now())) {
			return failed, first
		}

		requests.Add(1)

		if err := ask(ctx, batch); err != nil {
			if ctx.Err() != nil {
				return failed, first
			}

			failures.Add(1)
			failed++

			if first == nil {
				first = err
			}
		}
	}

	return failed, first
}

// askDefiLlama asks DefiLlama about a batch and notes what it says.
func (s *Service) askDefiLlama(ctx context.Context, batch []token) error {
	found, err := s.src.askDefiLlama(ctx, batch)
	if err != nil {
		return err
	}

	s.counted.lastDefiLlama.Store(s.now().Unix())

	s.mu.Lock()
	defer s.mu.Unlock()

	at := uint64(s.now().Unix())

	for _, t := range batch {
		entry := s.state[t.chain][t.address]
		entry.AskedDefillama = at

		if price, ok := found[t]; ok {
			s.priced(entry, price, at, splitspb.PriceSource_PRICE_SOURCE_DEFILLAMA)
		} else if entry.GetPriced() && entry.GetSource() == splitspb.PriceSource_PRICE_SOURCE_DEFILLAMA {
			s.missed(entry)
		}
	}

	return nil
}

// askDexScreener asks DexScreener about a batch of one chain and notes what
// it says. The price of a pool counts if the pool holds the least liquidity
// asked for and trades the token against one that has a price from another
// service: a pool against a token nobody prices proves nothing. The other
// token of a pool that is not known yet becomes known, as a reference, so
// that it can be judged from the next round on; until then the token is
// asked about again.
func (s *Service) askDexScreener(ctx context.Context, batch []token) error {
	found, err := s.src.askDexScreener(ctx, batch)
	if err != nil {
		return err
	}

	s.counted.lastDexScreener.Store(s.now().Unix())

	s.mu.Lock()
	defer s.mu.Unlock()

	at := uint64(s.now().Unix())

	for _, t := range batch {
		entry := s.state[t.chain][t.address]
		pool, ok := found[t]
		accepted := false

		switch {
		case !ok:
			s.counted.noPool.Add(1)
		case pool.liquidity < s.cfg.DexScreenerMinLiquidity:
			s.counted.smallPool.Add(1)
		}

		if ok && pool.liquidity >= s.cfg.DexScreenerMinLiquidity {
			quote, known := s.state[t.chain][pool.quote]

			switch {
			case !known:
				s.state[t.chain][pool.quote] = &splitspb.PriceState_Token{Address: []byte(pool.quote), Reference: true}

				continue
			case quote.GetAskedDefillama() == 0 && s.cfg.defiLlama():
				continue
			}

			accepted = quote.GetPriced() && quote.GetSource() != splitspb.PriceSource_PRICE_SOURCE_DEXSCREENER
			if !accepted {
				s.counted.unpricedQuote.Add(1)
			}
		}

		entry.AskedDexscreener = at

		if accepted {
			s.priced(entry, pool.price, at, splitspb.PriceSource_PRICE_SOURCE_DEXSCREENER)
		} else if entry.GetPriced() && entry.GetSource() == splitspb.PriceSource_PRICE_SOURCE_DEXSCREENER {
			s.missed(entry)
		}
	}

	return nil
}

// dropUnbacked takes the price from every token whose price the settings
// no longer stand behind: it came from a service that is switched off, or
// from CoinGecko with less traded than is asked for now. A price of
// CoinGecko that came without a volume is asked about again as soon as its
// turn comes.
func (s *Service) dropUnbacked() {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, known := range s.state {
		for _, entry := range known {
			if !entry.GetPriced() {
				continue
			}

			thin := entry.GetSource() == splitspb.PriceSource_PRICE_SOURCE_COINGECKO &&
				entry.GetVolume() < s.cfg.CoinGeckoMinVolume

			if !thin && s.cfg.uses(entry.GetSource()) {
				continue
			}

			if thin && entry.GetVolume() == 0 {
				entry.AskedCoingecko = 0
			}

			entry.Priced = false
			entry.Misses = 0

			s.counted.demoted.Add(1)
		}
	}
}

// priced notes a price a source returned. The caller holds the lock.
func (s *Service) priced(entry *splitspb.PriceState_Token, price float64, at uint64, source splitspb.PriceSource) {
	if !entry.GetPriced() {
		s.counted.promoted.Add(1)
	}

	entry.Priced = true
	entry.Usd = price
	entry.PriceTime = at
	entry.Source = source
	entry.Misses = 0
}

// missed notes that the source of a token's price answered without one.
// The caller holds the lock.
func (s *Service) missed(entry *splitspb.PriceState_Token) {
	entry.Misses++

	if entry.GetMisses() >= s.cfg.misses() {
		entry.Priced = false
		entry.Misses = 0

		s.counted.demoted.Add(1)
	}
}

// readTokens makes every token of a chain's registry known, and reads the
// chain's stored state before the first of them.
func (s *Service) readTokens(ctx context.Context, chainID uint64) error {
	s.mu.Lock()
	_, loaded := s.state[chainID]
	s.mu.Unlock()

	known := make(map[string]*splitspb.PriceState_Token, 64)

	bits := uint32(0)

	if !loaded {
		// How the files are split now says which pages a later, smaller
		// split leaves behind.
		var written splitspb.Prices

		if _, err := s.read(ctx, files.KindPrices, files.PricesKey(chainID), &written); err != nil {
			return err
		}

		bits = written.GetPageBits()

		var stored splitspb.PriceState

		if found, err := s.read(ctx, files.KindPriceState, files.PriceStateKey(chainID), &stored); err != nil {
			return err
		} else if found {
			for _, entry := range stored.GetTokens() {
				known[string(entry.GetAddress())] = entry
			}
		}
	}

	cursor, err := journal.ReadCursor(ctx, s.store, chainID)
	if err != nil {
		return err
	}

	addresses := []string{nativeToken}

	if cursor != nil {
		for n := uint32(0); n < cursor.Catalog.TokenChunks; n++ {
			var chunk splitspb.TokensChunk

			key := files.TokensKey(chainID, n)
			if found, err := s.read(ctx, files.KindTokens, key, &chunk); err != nil {
				return err
			} else if !found {
				return fmt.Errorf("prices: %s is missing", key)
			}

			for _, entry := range chunk.GetTokens() {
				// An address that stands for the native token is no token
				// of its own: the zero address is the native token here.
				if len(entry.GetAddress()) == len(nativeToken) && !chain.IsNativeAlias(chainID, entry.GetAddress()) {
					addresses = append(addresses, string(entry.GetAddress()))
				}
			}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if !loaded {
		// A state that holds an address standing for the native token
		// lets go of it: it is not asked about and has no price of its
		// own.
		for address := range known {
			if chain.IsNativeAlias(chainID, []byte(address)) {
				delete(known, address)
			}
		}

		s.state[chainID] = known
		s.pageBits[chainID] = bits
	}

	for _, address := range addresses {
		entry, ok := s.state[chainID][address]
		if !ok {
			entry = &splitspb.PriceState_Token{Address: []byte(address)}
			s.state[chainID][address] = entry
		}

		// A token of the registry is no longer only the other side of a
		// pool.
		entry.Reference = false
	}

	return nil
}

func (s *Service) read(ctx context.Context, kind files.Kind, key string, message proto.Message) (bool, error) {
	body, _, err := s.store.Get(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("prices: read %s: %w", key, err)
	}

	if err := files.Decode(kind, body, message); err != nil {
		return false, fmt.Errorf("prices: %s: %w", key, err)
	}

	return true, nil
}

// tokens returns the known tokens in a fixed order: by chain, then address.
// The caller holds the lock.
func (s *Service) tokens() []token {
	out := make([]token, 0, 1024)

	for _, info := range s.chains {
		first := len(out)

		for address := range s.state[info.ID] {
			out = append(out, token{chain: info.ID, address: address})
		}

		sort.Slice(out[first:], func(i, j int) bool { return out[first+i].address < out[first+j].address })
	}

	return out
}

// dueAtDefiLlama returns the tokens to ask DefiLlama about in a round:
// those it prices, every round; the others when they are new or were last
// asked about an interval ago.
func (s *Service) dueAtDefiLlama(now time.Time) []token {
	s.mu.Lock()
	defer s.mu.Unlock()

	all := s.tokens()
	out := make([]token, 0, len(all))
	before := uint64(now.Add(-s.cfg.UnpricedDefiLlamaInterval).Unix())

	for _, t := range all {
		entry := s.state[t.chain][t.address]

		if (entry.GetPriced() && entry.GetSource() == splitspb.PriceSource_PRICE_SOURCE_DEFILLAMA) ||
			entry.GetAskedDefillama() <= before {
			out = append(out, t)
		}
	}

	return out
}

// dueAtDexScreener returns the tokens to ask DexScreener about in a round,
// the most pressing first: those it prices; then those without a price that
// DefiLlama was asked about, the ones asked about here longest ago first,
// once they are new here or an interval has passed.
func (s *Service) dueAtDexScreener(now time.Time) []token {
	s.mu.Lock()
	defer s.mu.Unlock()

	type waiting struct {
		token token
		asked uint64
	}

	out := make([]token, 0, 256)
	others := make([]waiting, 0, 256)
	before := uint64(now.Add(-s.cfg.UnpricedDexScreenerInterval).Unix())

	for _, t := range s.tokens() {
		if _, ok := dexScreenerChains[t.chain]; !ok || t.address == nativeToken {
			continue
		}

		entry := s.state[t.chain][t.address]

		switch {
		case entry.GetReference():
		case entry.GetPriced() && entry.GetSource() == splitspb.PriceSource_PRICE_SOURCE_DEXSCREENER:
			out = append(out, t)
		case entry.GetPriced() || (s.cfg.defiLlama() && entry.GetAskedDefillama() == 0):
		case entry.GetAskedDexscreener() <= before:
			others = append(others, waiting{token: t, asked: entry.GetAskedDexscreener()})
		}
	}

	sort.SliceStable(others, func(i, j int) bool { return others[i].asked < others[j].asked })

	for _, item := range others {
		out = append(out, item.token)
	}

	return out
}

// coinGecko asks CoinGecko about one token at a time, at its own pace,
// until ctx ends.
func (s *Service) coinGecko(ctx context.Context) {
	interval := time.Duration(float64(time.Minute) / s.cfg.CoinGeckoPerMinute)
	pause := time.Duration(0)

	for turn := 0; s.wait(ctx, interval); turn++ {
		t, ok := s.nextAtCoinGecko(s.now(), turn%othersTurn == othersTurn-1)
		if !ok {
			continue
		}

		s.counted.coinGeckoRequests.Add(1)

		price, volume, found, err := s.src.askCoinGecko(ctx, t)
		if err != nil {
			if ctx.Err() != nil {
				return
			}

			s.counted.coinGeckoFailures.Add(1)

			if !errors.Is(err, errRefused) {
				s.mu.Lock()
				s.failed[t] = s.now()
				s.mu.Unlock()

				continue
			}

			pause = min(max(2*pause, refusalPause), maxRefusalPause)
			s.log.WithField("pause", pause.String()).Debug("CoinGecko refused a request")

			if !s.wait(ctx, pause) {
				return
			}

			continue
		}

		pause = 0

		s.noteCoinGecko(t, price, volume, found)
	}
}

// noteCoinGecko notes what CoinGecko said of a token.
func (s *Service) noteCoinGecko(t token, price, volume float64, found bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry := s.state[t.chain][t.address]
	at := uint64(s.now().Unix())
	entry.AskedCoingecko = at

	s.counted.lastCoinGecko.Store(int64(at))

	delete(s.failed, t)

	fromHere := entry.GetPriced() && entry.GetSource() == splitspb.PriceSource_PRICE_SOURCE_COINGECKO

	switch {
	case found && volume >= s.cfg.CoinGeckoMinVolume:
		s.priced(entry, price, at, splitspb.PriceSource_PRICE_SOURCE_COINGECKO)
		entry.Volume = volume
	case found:
		// A price nobody trades at is none, and is not waited out.
		s.counted.thinVolume.Add(1)

		if fromHere {
			entry.Priced = false
			entry.Misses = 0
			entry.Volume = volume

			s.counted.demoted.Add(1)
		}
	case fromHere:
		s.missed(entry)
	}
}

// nextAtCoinGecko picks the token CoinGecko is asked about next: first
// those it prices, once a round each; then tokens DefiLlama was asked about
// and has no price for and CoinGecko was never asked about; then tokens
// without a price that it was last asked about an interval ago. Within a
// group, the one asked about longest ago. With othersFirst the tokens
// CoinGecko prices come last: however many they are, the others get their
// turn.
func (s *Service) nextAtCoinGecko(now time.Time, othersFirst bool) (token, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	const groups = 3

	var (
		best  [groups]token
		asked [groups]uint64
		have  [groups]bool
	)

	round := uint64(now.Add(-s.cfg.RoundInterval).Unix())
	recheck := uint64(now.Add(-s.cfg.UnpricedCoinGeckoInterval).Unix())

	for _, t := range s.tokens() {
		if _, ok := coinGeckoChains[t.chain]; !ok || t.address == nativeToken {
			continue
		}

		if at, ok := s.failed[t]; ok && now.Sub(at) < failedPause {
			continue
		}

		entry := s.state[t.chain][t.address]
		last := entry.GetAskedCoingecko()
		group := -1

		switch {
		case entry.GetReference():
		case entry.GetPriced() && entry.GetSource() == splitspb.PriceSource_PRICE_SOURCE_COINGECKO:
			if last <= round {
				group = 0
			}
		case entry.GetPriced() || !s.askedBefore(t, entry):
			// Another service prices it, or was not asked yet.
		case last == 0:
			group = 1
		case last <= recheck:
			group = 2
		}

		if group >= 0 && (!have[group] || last < asked[group]) {
			best[group], asked[group], have[group] = t, last, true
		}
	}

	order := [groups]int{0, 1, 2}
	if othersFirst {
		order = [groups]int{1, 2, 0}
	}

	for _, group := range order {
		if have[group] {
			return best[group], true
		}
	}

	return token{}, false
}

// askedBefore reports whether the services that come before CoinGecko were
// asked about a token. The caller holds the lock.
func (s *Service) askedBefore(t token, entry *splitspb.PriceState_Token) bool {
	if s.cfg.defiLlama() && entry.GetAskedDefillama() == 0 {
		return false
	}

	if _, listed := dexScreenerChains[t.chain]; s.cfg.DexScreener && listed && entry.GetAskedDexscreener() == 0 {
		return false
	}

	return true
}

// writePrices writes the files of a chain's prices if they differ from
// what was written last.
func (s *Service) writePrices(ctx context.Context, chainID uint64) error {
	now := uint64(s.now().Unix())

	s.mu.Lock()

	entries := make([]*splitspb.Price, 0, len(s.state[chainID]))

	for _, entry := range s.state[chainID] {
		if !entry.GetPriced() || entry.GetReference() {
			continue
		}

		age := uint64(0)
		if now > entry.GetPriceTime() {
			age = now - entry.GetPriceTime()
		}

		entries = append(entries, &splitspb.Price{
			Token: entry.GetAddress(), Usd: entry.GetUsd(), Age: uint32(min(age, 1<<32-1)), Source: entry.GetSource(),
		})
	}

	earlier, loaded := s.pageBits[chainID]
	s.mu.Unlock()

	// Nothing is written over a state that could not be read. A chain
	// that never had a price has no file; one that lost its last gets an
	// empty one.
	if !loaded || (len(entries) == 0 && !s.hasFile(ctx, chainID)) {
		return nil
	}

	pages, bits, err := priceFiles(chainID, now, entries)
	if err != nil {
		return err
	}

	opts := store.PutOptions{Public: true, CacheControl: CachePrices}

	for _, file := range pages {
		if _, err := s.store.Put(ctx, file.key, file.body, opts); err != nil {
			return fmt.Errorf("prices: write %s: %w", file.key, err)
		}

		s.counted.filesWritten.Add(1)
	}

	// Pages that the file no longer names.
	for n := pageCount(bits); n < pageCount(earlier); n++ {
		if err := s.store.Delete(ctx, files.PricesPageKey(chainID, n)); err != nil {
			return fmt.Errorf("prices: remove %s: %w", files.PricesPageKey(chainID, n), err)
		}
	}

	s.mu.Lock()
	s.pageBits[chainID] = bits
	s.mu.Unlock()

	return nil
}

func (s *Service) hasFile(ctx context.Context, chainID uint64) bool {
	_, _, err := s.store.Get(ctx, files.PricesKey(chainID))

	return err == nil
}

func pageCount(bits uint32) uint32 {
	if bits == 0 {
		return 0
	}

	return 1 << bits
}

// writeState stores what is known of the tokens of a chain.
func (s *Service) writeState(ctx context.Context, chainID uint64) error {
	s.mu.Lock()

	known, ok := s.state[chainID]
	if !ok {
		s.mu.Unlock()

		return nil
	}

	stored := &splitspb.PriceState{Tokens: make([]*splitspb.PriceState_Token, 0, len(known))}
	for _, entry := range known {
		stored.Tokens = append(stored.Tokens, entry)
	}

	sort.Slice(stored.Tokens, func(i, j int) bool {
		return bytes.Compare(stored.Tokens[i].GetAddress(), stored.Tokens[j].GetAddress()) < 0
	})

	key := files.PriceStateKey(chainID)
	body, err := files.Encode(files.KindPriceState, key, stored)
	s.mu.Unlock()

	if err != nil {
		return err
	}

	if _, err := s.store.Put(ctx, key, body, store.PutOptions{}); err != nil {
		return fmt.Errorf("prices: write %s: %w", key, err)
	}

	return nil
}

// Stats is what the loop did since it started and where the tokens stand.
type Stats struct {
	// DefiLlama, DexScreener and CoinGecko say whether each service is
	// switched on.
	DefiLlama, DexScreener, CoinGecko bool
	// LastRound is when the files were last written after a round, and
	// LastDefiLlama, LastDexScreener and LastCoinGecko when each service
	// last answered a request; Unix seconds, zero if not since the start.
	LastRound, LastDefiLlama, LastDexScreener, LastCoinGecko uint64
	DefiLlamaRequests, DefiLlamaFailures                     uint64
	DexScreenerRequests, DexScreenerFailures                 uint64
	CoinGeckoRequests, CoinGeckoFailures                     uint64
	// Answers of DexScreener that gave no price: it knows no pool of the
	// token, the pool holds less than asked for, or the pool trades
	// against a token without a price.
	NoPool, SmallPool, UnpricedQuote uint64
	// ThinVolume counts the prices of CoinGecko that did not count because
	// too little of the token was traded in 24 hours.
	ThinVolume uint64
	// Promoted and Demoted count the tokens that got a price and those
	// that lost theirs.
	Promoted, Demoted uint64
	FilesWritten      uint64
	Chains            []ChainStats
}

// ChainStats is where the tokens of one chain stand: how many have their
// price from each service, and how many have none.
type ChainStats struct {
	Name                              string
	DefiLlama, DexScreener, CoinGecko int
	Unpriced                          int
}

// Priced returns the number of tokens of the chain that have a price.
func (c ChainStats) Priced() int { return c.DefiLlama + c.DexScreener + c.CoinGecko }

// Stats returns the figures of the loop.
func (s *Service) Stats() Stats {
	out := Stats{
		DefiLlama:           s.cfg.defiLlama(),
		DexScreener:         s.cfg.DexScreener,
		CoinGecko:           s.cfg.CoinGecko,
		LastRound:           uint64(s.counted.lastRound.Load()),
		LastDefiLlama:       uint64(s.counted.lastDefiLlama.Load()),
		LastDexScreener:     uint64(s.counted.lastDexScreener.Load()),
		LastCoinGecko:       uint64(s.counted.lastCoinGecko.Load()),
		DefiLlamaRequests:   s.counted.defiLlamaRequests.Load(),
		DefiLlamaFailures:   s.counted.defiLlamaFailures.Load(),
		DexScreenerRequests: s.counted.dexScreenerRequests.Load(),
		DexScreenerFailures: s.counted.dexScreenerFailures.Load(),
		CoinGeckoRequests:   s.counted.coinGeckoRequests.Load(),
		CoinGeckoFailures:   s.counted.coinGeckoFailures.Load(),
		NoPool:              s.counted.noPool.Load(),
		SmallPool:           s.counted.smallPool.Load(),
		UnpricedQuote:       s.counted.unpricedQuote.Load(),
		ThinVolume:          s.counted.thinVolume.Load(),
		Promoted:            s.counted.promoted.Load(),
		Demoted:             s.counted.demoted.Load(),
		FilesWritten:        s.counted.filesWritten.Load(),
		Chains:              make([]ChainStats, 0, len(s.chains)),
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, info := range s.chains {
		line := ChainStats{Name: info.Name}

		for _, entry := range s.state[info.ID] {
			switch {
			case entry.GetReference():
			case !entry.GetPriced():
				line.Unpriced++
			case entry.GetSource() == splitspb.PriceSource_PRICE_SOURCE_COINGECKO:
				line.CoinGecko++
			case entry.GetSource() == splitspb.PriceSource_PRICE_SOURCE_DEXSCREENER:
				line.DexScreener++
			default:
				line.DefiLlama++
			}
		}

		out.Chains = append(out.Chains, line)
	}

	return out
}

// trouble keeps a problem that lasts from being logged at every turn: it
// is a warning when it starts, once an hour while it lasts, and a line when
// it is over. It is used by one goroutine.
type trouble struct {
	since, logged time.Time
}

// repeatEvery is how often a problem that lasts is logged again.
const repeatEvery = time.Hour

// report logs the problems of a turn, or that an earlier problem is over.
func (t *trouble) report(log logrus.FieldLogger, now time.Time, problems []string, what, over string) {
	if len(problems) == 0 {
		if !t.since.IsZero() {
			log.WithField("lasted", now.Sub(t.since).Round(time.Second).String()).Info(over)
		}

		*t = trouble{}

		return
	}

	entry := log.WithField("problems", problems)

	switch {
	case t.since.IsZero():
		t.since, t.logged = now, now

		entry.Warn(what)
	case now.Sub(t.logged) >= repeatEvery:
		t.logged = now

		entry.WithField("for", now.Sub(t.since).Round(time.Second).String()).Warn(what)
	default:
		entry.Debug(what)
	}
}
