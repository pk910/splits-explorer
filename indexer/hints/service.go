package hints

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/sirupsen/logrus"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/engine"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/store"
)

const (
	// pullLimit is the number of reports taken from the receiver at once.
	pullLimit = 500
	// maxAttempts is how often a report is tried, each time at the next
	// endpoint, before it is given up.
	maxAttempts = 5
	// maxRefused is the number of refused reports a chain remembers. The
	// time they are remembered for does not bound them: reports can come
	// in faster than they grow old, and every one would stay in memory and
	// in the stored state. Beyond the number the oldest are forgotten, and
	// such a pair is simply checked again when it is reported again.
	maxRefused = 10000
	// finalizedFor is how long the finalized block of a chain is taken as
	// read before it is asked for again.
	finalizedFor = time.Minute
	// idle is how long the loop rests when no report waits.
	idle = time.Second

	requestTimeout = 20 * time.Second
	writeTimeout   = time.Minute

	// A token is taken at its word only within these bounds.
	maxSymbol   = 32
	maxDecimals = 36
)

// Service is the hint loop. It hands the checked reports to the loops of
// the chains as their engine.HintSource.
type Service struct {
	log    logrus.FieldLogger
	cfg    Config
	store  store.Store
	client *http.Client
	now    func() time.Time

	mu     sync.Mutex
	chains map[uint64]*chainState
	order  []uint64
	// turnAt is when the next read from a public endpoint may go out.
	turnAt time.Time
	// cursor says which chain is checked next.
	cursor int

	// lasting is the problem of taking reports over while it lasts; it
	// belongs to the goroutine of the loop.
	lasting trouble

	counted counters
}

var _ engine.HintSource = (*Service)(nil)

type counters struct {
	pulled, verified, refused, listed atomic.Uint64
	reads, readFailures, pollFailures atomic.Uint64
	dropped                           atomic.Uint64
	// When the receiver last answered and when a report was last checked,
	// Unix seconds; zero: not since the start.
	lastPull, lastCheck atomic.Int64
}

// chainState is the reports of one chain.
type chainState struct {
	info      chain.Info
	endpoints []string
	// endpoint is the one in use; it moves on when a read fails.
	endpoint int

	loaded bool
	dirty  bool

	pending, verified, refused []*splitspb.HintState_Hint
	// attempts counts the failed tries of a pending report.
	attempts map[string]int
	// registry holds the tokens the chain's registry knows.
	registry map[string]bool

	finalized   uint64
	finalizedAt time.Time
}

func pair(contract, token []byte) string { return string(contract) + string(token) }

// New returns the hint loop for those of the chains that are mainnets and
// have endpoints to check reports with.
func New(log logrus.FieldLogger, cfg Config, st store.Store, chains []chain.Info) (*Service, error) {
	cfg = cfg.WithDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	s := &Service{
		log:    log.WithField("package", "hints"),
		cfg:    cfg,
		store:  st,
		client: &http.Client{Timeout: requestTimeout},
		now:    time.Now,
		chains: make(map[uint64]*chainState, len(chains)),
	}

	for _, info := range chains {
		endpoints := cfg.Endpoints[info.Name]
		if info.Testnet || len(endpoints) == 0 {
			continue
		}

		s.chains[info.ID] = &chainState{
			info: info, endpoints: endpoints, attempts: make(map[string]int, 16), registry: map[string]bool{},
		}
		s.order = append(s.order, info.ID)
	}

	sort.Slice(s.order, func(i, j int) bool { return s.order[i] < s.order[j] })

	if len(s.order) == 0 {
		return nil, errors.New("hints: none of the chains is a mainnet with endpoints")
	}

	return s, nil
}

// Run fetches and checks reports until ctx ends, then stores what waits.
func (s *Service) Run(ctx context.Context) {
	s.log.WithFields(logrus.Fields{
		"chains": len(s.order), "poll": s.cfg.PollInterval.String(), "readsPerSecond": s.cfg.ReadsPerSecond,
	}).Info("taking reports of held tokens")

	var nextPoll time.Time

	for ctx.Err() == nil {
		if now := s.now(); !now.Before(nextPoll) {
			s.guarded("taking over reports", func() {
				s.poll(ctx)
				s.persist(ctx)
			})

			nextPoll = now.Add(s.cfg.PollInterval)
		}

		checked := false

		s.guarded("checking a report", func() { checked = s.checkNext(ctx) })

		if checked {
			continue
		}

		timer := time.NewTimer(min(idle, max(time.Until(nextPoll), time.Millisecond)))

		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
		}
	}

	writeCtx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()

	s.persist(writeCtx)
}

// guarded runs a part of the loop and keeps a panic in it from ending the
// process: the reports are an extra, and a fault in them must not stop the
// chains. A report that was being checked is lost with it.
func (s *Service) guarded(what string, part func()) {
	defer func() {
		if cause := recover(); cause != nil {
			s.log.WithFields(logrus.Fields{"cause": fmt.Sprint(cause), "stack": string(debug.Stack())}).
				Error(what + " panicked")
		}
	}()

	part()
}

// turn waits until the next read from a public endpoint may go out.
func (s *Service) turn(ctx context.Context) error {
	s.mu.Lock()

	now := time.Now()
	if s.turnAt.Before(now) {
		s.turnAt = now
	}

	wait := s.turnAt.Sub(now)
	s.turnAt = s.turnAt.Add(time.Duration(float64(time.Second) / s.cfg.ReadsPerSecond))
	s.mu.Unlock()

	s.counted.reads.Add(1)

	if wait <= 0 {
		return ctx.Err()
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()

	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// poll reads what the chains' registries know, forgets old refusals and
// takes over the reports that wait at the receiver.
func (s *Service) poll(ctx context.Context) {
	problems := make([]string, 0, 2)

	for _, id := range s.order {
		if err := s.refresh(ctx, id); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", s.chains[id].info.Name, err))
		}
	}

	if err := s.pull(ctx); err != nil && ctx.Err() == nil {
		s.counted.pollFailures.Add(1)

		problems = append(problems, fmt.Sprintf("receiver: %v", err))
	}

	if ctx.Err() != nil {
		return
	}

	s.lasting.report(s.log, s.now(), problems, "could not take over all reports of held tokens",
		"reports of held tokens are taken over again")
}

// refresh reads the stored state of a chain once, and its registry.
func (s *Service) refresh(ctx context.Context, id uint64) error {
	cs := s.chains[id]

	var stored *splitspb.HintState

	if !cs.loaded {
		stored = &splitspb.HintState{}

		body, _, err := s.store.Get(ctx, files.HintStateKey(id))
		if err == nil {
			err = files.Decode(files.KindHintState, body, stored)
		}

		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}

	registry := make(map[string]bool, len(cs.registry))

	cursor, err := journal.ReadCursor(ctx, s.store, id)
	if err != nil {
		return err
	}

	if cursor != nil {
		for n := uint32(0); n < cursor.Catalog.TokenChunks; n++ {
			var chunk splitspb.TokensChunk

			body, _, err := s.store.Get(ctx, files.TokensKey(id, n))
			if err == nil {
				err = files.Decode(files.KindTokens, body, &chunk)
			}

			if err != nil {
				return err
			}

			for _, token := range chunk.GetTokens() {
				registry[string(token.GetAddress())] = true
			}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if stored != nil {
		cs.pending, cs.verified, cs.refused = stored.GetPending(), stored.GetVerified(), stored.GetRefused()
		cs.loaded = true
	}

	cs.registry = registry

	// Refusals that have had their time.
	before := uint64(s.now().Add(-s.cfg.RefusedFor).Unix())
	kept := cs.refused[:0]

	for _, hint := range cs.refused {
		if hint.GetTime() > before {
			kept = append(kept, hint)
		}
	}

	if len(kept) != len(cs.refused) {
		cs.refused = kept
		cs.dirty = true
	}

	return nil
}

// pull takes the reports that wait at the receiver into the state of
// their chains, stores them and only then has the receiver remove them.
func (s *Service) pull(ctx context.Context) error {
	var answer struct {
		Hints []struct {
			ID       uint64 `json:"id"`
			Chain    uint64 `json:"chain"`
			Contract string `json:"contract"`
			Token    string `json:"token"`
		} `json:"hints"`
	}

	if err := s.receiver(ctx, http.MethodGet, fmt.Sprintf("/api/hints?after=0&limit=%d", pullLimit), nil, &answer); err != nil {
		return err
	}

	s.counted.lastPull.Store(s.now().Unix())

	if len(answer.Hints) == 0 {
		return nil
	}

	upto := uint64(0)
	now := uint64(s.now().Unix())

	s.mu.Lock()

	for _, row := range answer.Hints {
		upto = max(upto, row.ID)

		contract, token := address(row.Contract), address(row.Token)

		cs := s.chains[row.Chain]
		if cs == nil || !cs.loaded || contract == nil || token == nil || cs.has(contract, token) {
			s.counted.dropped.Add(1)

			continue
		}

		// An address that stands for the native currency is no token to
		// list; no read is spent on it.
		if chain.IsNativeAlias(row.Chain, token) {
			s.counted.refused.Add(1)

			continue
		}

		cs.pending = append(cs.pending, &splitspb.HintState_Hint{Contract: contract, Token: token, Time: now})
		cs.dirty = true

		s.counted.pulled.Add(1)

		// The oldest make room.
		if over := len(cs.pending) - s.cfg.MaxPending; over > 0 {
			for _, gone := range cs.pending[:over] {
				delete(cs.attempts, pair(gone.GetContract(), gone.GetToken()))
			}

			cs.pending = append([]*splitspb.HintState_Hint(nil), cs.pending[over:]...)

			s.counted.dropped.Add(uint64(over))
		}
	}
	s.mu.Unlock()

	// What was taken over must be in the store before the receiver lets go
	// of it.
	if !s.persist(ctx) {
		return errors.New("the reports could not be stored, they stay at the receiver")
	}

	return s.receiver(ctx, http.MethodPost, "/api/hints/ack", map[string]uint64{"upto": upto}, nil)
}

// address decodes 0x and 40 hex digits.
func address(text string) []byte {
	raw, err := hex.DecodeString(strings.TrimPrefix(text, "0x"))
	if err != nil || len(raw) != 20 || !strings.HasPrefix(text, "0x") {
		return nil
	}

	return raw
}

// refuse remembers a refused report, forgetting the oldest beyond what a
// chain remembers.
func (cs *chainState) refuse(hint *splitspb.HintState_Hint) {
	cs.refused = append(cs.refused, hint)

	if over := len(cs.refused) - maxRefused; over > 0 {
		cs.refused = append([]*splitspb.HintState_Hint(nil), cs.refused[over:]...)
	}
}

// has reports whether the chain knows the pair in any of its lists.
func (cs *chainState) has(contract, token []byte) bool {
	for _, list := range [][]*splitspb.HintState_Hint{cs.pending, cs.verified, cs.refused} {
		for _, hint := range list {
			if bytes.Equal(hint.GetContract(), contract) && bytes.Equal(hint.GetToken(), token) {
				return true
			}
		}
	}

	return false
}

// receiver sends one request to the receiver of the reports.
func (s *Service) receiver(ctx context.Context, method, path string, body, out any) error {
	var payload io.Reader

	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}

		payload = bytes.NewReader(encoded)
	}

	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(s.cfg.URL, "/")+path, payload)
	if err != nil {
		return err
	}

	req.Header.Set("Authorization", "Bearer "+s.cfg.Token)

	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}

	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return err
	}

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("the receiver answered %d", resp.StatusCode)
	}

	if out == nil {
		return nil
	}

	return json.Unmarshal(raw, out)
}

// outcome is what a check of a report came to.
type outcome int

const (
	isTrue outcome = iota
	isFalse
	tryAgain
)

// checkNext checks the oldest waiting report of the next chain that has
// one. It reports false if none waits.
func (s *Service) checkNext(ctx context.Context) bool {
	s.mu.Lock()

	var (
		cs   *chainState
		hint *splitspb.HintState_Hint
	)

	for range s.order {
		candidate := s.chains[s.order[s.cursor%len(s.order)]]
		s.cursor++

		if candidate.loaded && len(candidate.pending) > 0 {
			cs, hint = candidate, candidate.pending[0]
			cs.pending = cs.pending[1:]

			break
		}
	}
	s.mu.Unlock()

	if cs == nil {
		return false
	}

	result, err := s.check(ctx, cs, hint)

	s.mu.Lock()
	defer s.mu.Unlock()

	key := pair(hint.GetContract(), hint.GetToken())
	cs.dirty = true

	if result == tryAgain && ctx.Err() == nil {
		s.counted.readFailures.Add(1)
		cs.attempts[key]++
		cs.endpoint++

		if cs.attempts[key] < maxAttempts {
			cs.pending = append(cs.pending, hint)

			s.log.WithError(err).WithField("chain", cs.info.Name).Debug("could not check a report, trying again")

			return true
		}

		// Endpoints that fail say nothing about the report: it is let go
		// without being remembered, so that the same report, sent again,
		// is checked.
		delete(cs.attempts, key)
		s.counted.dropped.Add(1)

		s.log.WithError(err).WithField("chain", cs.info.Name).Warn("gave up a report of a held token, the endpoints fail")

		return true
	}

	delete(cs.attempts, key)
	s.counted.lastCheck.Store(s.now().Unix())

	switch result {
	case isTrue:
		cs.verified = append(cs.verified, hint)

		s.counted.verified.Add(1)
	case isFalse:
		hint.Time = uint64(s.now().Unix())
		hint.Block, hint.Known = 0, nil
		cs.refuse(hint)

		s.counted.refused.Add(1)
	default:
		// The loop is ending: the report waits for the next start.
		cs.pending = append([]*splitspb.HintState_Hint{hint}, cs.pending...)
	}

	return true
}

// check decides one report, at the first check that fails: the contract is
// a contract account of the store; the token is not listed for it and it
// has room for another hinted token; the token says a symbol and decimals;
// the contract holds some of it at the finalized block; what it holds is
// not its native balance under another name.
func (s *Service) check(ctx context.Context, cs *chainState, hint *splitspb.HintState_Hint) (outcome, error) {
	contract, token := hint.GetContract(), hint.GetToken()

	account, err := ledger.Load(ctx, engine.NewReader(s.store), cs.info.ID, contract)
	if err != nil {
		return tryAgain, err
	}

	if !engine.HoldsFunds(account.Type()) {
		return isFalse, nil
	}

	totals, err := account.Totals(ctx)
	if err != nil {
		return tryAgain, err
	}

	hinted := 0

	for _, total := range totals {
		if bytes.Equal(account.TokenAddress(total.GetToken()), token) {
			return isFalse, nil
		}

		if total.GetHinted() {
			hinted++
		}
	}

	s.mu.Lock()

	for _, waiting := range cs.verified {
		if bytes.Equal(waiting.GetContract(), contract) {
			hinted++
		}
	}

	known := cs.registry[string(token)]
	endpoint := cs.endpoints[cs.endpoint%len(cs.endpoints)]
	block, fresh := cs.finalized, s.now().Sub(cs.finalizedAt) < finalizedFor
	s.mu.Unlock()

	if hinted >= ledger.HintedTotalsMax {
		return isFalse, nil
	}

	chainReader := &reader{client: s.client, endpoint: endpoint, turn: s.turn}

	if !fresh {
		if block, err = chainReader.finalized(ctx); err != nil {
			return tryAgain, err
		}

		s.mu.Lock()
		cs.finalized, cs.finalizedAt = block, s.now()
		s.mu.Unlock()
	}

	chainReader.block = block

	if !known {
		said, complete, err := engine.ReadToken(ctx, chainReader, token)
		if err != nil {
			return tryAgain, err
		}

		if !complete || !sane(said) {
			return isFalse, nil
		}

		hint.Known = said
	}

	held, err := chainReader.balanceOf(ctx, token, contract)
	if err != nil {
		return tryAgain, err
	}

	if held.Sign() <= 0 {
		return isFalse, nil
	}

	// A contract that shows an account's native balance as the balance of
	// a token is no token the contract holds: listing it would count the
	// native balance twice. Those the chain definitions name are refused
	// before any read; this catches the ones nobody named. Two unrelated
	// balances are not equal to the last unit by chance.
	native, err := chainReader.nativeBalance(ctx, contract)
	if err != nil {
		return tryAgain, err
	}

	if native.Cmp(held) == 0 {
		return isFalse, nil
	}

	hint.Block = block

	return isTrue, nil
}

// sane reports whether what a token says of itself can be shown.
func sane(token *splitspb.Token) bool {
	symbol := token.GetSymbol()
	if strings.TrimSpace(symbol) == "" || len(symbol) > maxSymbol {
		return false
	}

	for _, r := range symbol {
		if !unicode.IsPrint(r) || r == unicode.ReplacementChar {
			return false
		}
	}

	return token.GetDecimals() >= 0 && token.GetDecimals() <= maxDecimals
}

// persist stores the state of every chain that changed. It reports false
// if a write failed.
func (s *Service) persist(ctx context.Context) bool {
	ok := true

	for _, id := range s.order {
		cs := s.chains[id]

		s.mu.Lock()

		if !cs.dirty || !cs.loaded {
			s.mu.Unlock()

			continue
		}

		key := files.HintStateKey(id)
		body, err := files.Encode(files.KindHintState, key, &splitspb.HintState{
			Pending: cs.pending, Verified: cs.verified, Refused: cs.refused,
		})
		cs.dirty = false
		s.mu.Unlock()

		if err == nil {
			_, err = s.store.Put(ctx, key, body, store.PutOptions{})
		}

		if err != nil {
			ok = false

			s.mu.Lock()
			cs.dirty = true
			s.mu.Unlock()

			s.log.WithError(err).WithField("chain", cs.info.Name).Warn("could not store the reports of held tokens")
		}
	}

	return ok
}

// Verified returns the checked reports of a chain that wait for a batch.
func (s *Service) Verified(chainID uint64) []engine.Hint {
	s.mu.Lock()
	defer s.mu.Unlock()

	cs := s.chains[chainID]
	if cs == nil {
		return nil
	}

	out := make([]engine.Hint, 0, len(cs.verified))
	for _, hint := range cs.verified {
		out = append(out, engine.Hint{
			Contract: hint.GetContract(), Token: hint.GetToken(), Block: hint.GetBlock(), Known: hint.GetKnown(),
		})
	}

	return out
}

// Settled takes the reports a committed batch dealt with off the list of
// those that wait, and remembers the ones it refused.
func (s *Service) Settled(chainID uint64, listed, refused []engine.Hint) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cs := s.chains[chainID]
	if cs == nil {
		return
	}

	done := make(map[string]bool, len(listed)+len(refused))
	for _, hint := range listed {
		done[pair(hint.Contract, hint.Token)] = true
	}

	now := uint64(s.now().Unix())

	for _, hint := range refused {
		done[pair(hint.Contract, hint.Token)] = true
		cs.refuse(&splitspb.HintState_Hint{Contract: hint.Contract, Token: hint.Token, Time: now})
	}

	kept := make([]*splitspb.HintState_Hint, 0, len(cs.verified))

	for _, hint := range cs.verified {
		if !done[pair(hint.GetContract(), hint.GetToken())] {
			kept = append(kept, hint)
		}
	}

	cs.verified = kept
	cs.dirty = true

	s.counted.listed.Add(uint64(len(listed)))
	s.counted.refused.Add(uint64(len(refused)))
}

// Stats is what the loop did since it started and what waits.
type Stats struct {
	// Pulled counts the reports taken over, Dropped those thrown away
	// unchecked: known already, for a chain without endpoints or beyond
	// what may wait.
	Pulled, Dropped uint64
	// Verified counts the reports found true, Refused those found false,
	// Listed those a batch listed a token for.
	Verified, Refused, Listed uint64
	// Reads counts the reads from public endpoints, ReadFailures the
	// checks that had to be tried again, PollFailures the failed requests
	// to the receiver.
	Reads, ReadFailures, PollFailures uint64
	// Pending and Waiting are the reports not checked yet and those
	// checked that wait for a batch, over all chains.
	Pending, Waiting int
	// LastPull is when the receiver last answered a request for reports,
	// LastCheck when a report was last checked; Unix seconds, zero if not
	// since the start.
	LastPull, LastCheck uint64
}

// Stats returns the figures of the loop.
func (s *Service) Stats() Stats {
	out := Stats{
		Pulled: s.counted.pulled.Load(), Dropped: s.counted.dropped.Load(),
		Verified: s.counted.verified.Load(), Refused: s.counted.refused.Load(), Listed: s.counted.listed.Load(),
		Reads: s.counted.reads.Load(), ReadFailures: s.counted.readFailures.Load(),
		PollFailures: s.counted.pollFailures.Load(),
		LastPull:     uint64(s.counted.lastPull.Load()), LastCheck: uint64(s.counted.lastCheck.Load()),
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, cs := range s.chains {
		out.Pending += len(cs.pending)
		out.Waiting += len(cs.verified)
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
