package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
)

// emptyCursorInterval is the shortest time between two cursor writes that
// only record empty block ranges.
const emptyCursorInterval = time.Minute

// Batch is the handlers' side of one batch: what turns the logs of a range
// of blocks into changes of the accounts of a Txn.
type Batch interface {
	// Dispatch routes one log to its handler. The logs of a batch arrive in
	// the order of (block, log index). handled is false for a log nobody
	// handles.
	Dispatch(ctx context.Context, log *chain.Log) (handled bool, err error)
	// Finish is called once when every log of the batch is dispatched and
	// before any file is computed. It may load further accounts and change
	// those already loaded.
	Finish(ctx context.Context) error
	// FeedLines returns, after Finish, the lines the batch appended to the
	// logs of contract accounts, in the order of ledger.FeedLess: what the
	// chain's feed gains.
	FeedLines() []FeedLine
}

// Handlers starts the handlers' side of a batch over its view. If Dispatch
// or Finish fails, the batch is dropped whole: its view and what the
// handlers kept of it are not used again.
type Handlers func(txn *Txn) Batch

// Chain is one chain the service follows, with its collaborators.
type Chain struct {
	// Info names the chain. Config.UntilBlock refers to Info.Name.
	Info chain.Info
	// Contracts describes the fixed contracts of the chain.
	Contracts chain.Contracts
	// Native is the chain's own currency, the token at the zero address.
	Native chain.NativeToken
	// Fetcher returns the logs of a block range.
	Fetcher chain.LogFetcher
	// Head tells how far the chain can be indexed.
	Head chain.HeadReader
	// Caller performs contract reads.
	Caller chain.Caller
	// BlockTimes returns the time of a block, for the cursor and the status,
	// where a range ends in a block without logs. Optional.
	BlockTimes chain.BlockTimeReader
	// Receipts returns the logs of a transaction, for the handlers that
	// need more than the event they handle. Optional.
	Receipts chain.ReceiptReader
	// Inputs returns sender, target and input of a transaction, for
	// the handlers of Ethereum mainnet's SplitMain. Optional.
	Inputs chain.TransactionReader
	// Check, if set, tells whether the chain's endpoints serve this chain.
	// It runs before the first block is indexed and again after every
	// failure until it passes.
	Check func(ctx context.Context) error
	// Hints, if set, hands the chain the checked reports of visitors that
	// a contract holds a token; they are listed with the chain's batches.
	Hints HintSource
	// PollInterval, if not zero, replaces Config.PollInterval for this
	// chain.
	PollInterval time.Duration
	// StartBlock is the first block to index if the store holds no cursor
	// for the chain (an index from the chain's deploy blocks instead of a
	// dump import). It is ignored when there is a cursor.
	StartBlock uint64
}

// Service indexes chains: one loop per chain, until it is stopped or every
// chain has reached its until-block.
type Service interface {
	// Start validates the configuration and starts one goroutine per chain.
	// Cancelling ctx has the effect of Stop.
	Start(ctx context.Context) error
	// Stop ends the loops and waits for them. A chain that is in the middle
	// of a commit finishes it; a batch that is not committed yet is dropped.
	// The status and the feed over all chains are written if they are
	// behind. It returns what Wait returns.
	Stop() error
	// Wait blocks until every chain has ended: all of them reached their
	// until-block or are frozen, or the service was stopped. A chain that
	// fails does not end: it keeps trying and the others go on.
	Wait() error
}

// StatusParts is implemented by the service: SetStatusParts, called before
// Start, names the source of the parts of the status that are not about a
// chain (who writes it, how the prices and the reports are getting on, the
// cache). The service adds what it counts itself.
type StatusParts interface {
	SetStatusParts(source func() status.Parts)
}

type service struct {
	log logrus.FieldLogger
	// statusParts is the source SetStatusParts named, or nil.
	statusParts func() status.Parts
	cfg         Config
	store       store.Store
	reader      ledger.Reader
	chains      []Chain
	handlers    Handlers

	// now is the clock behind the cursor's time and the once-a-minute rule.
	now func() time.Time
	// commit writes a batch: journal.Commit.
	commit func(ctx context.Context, st store.Store, batch *journal.Batch, opts journal.Options) error
	// statusEvery and feedEvery are the shortest times between two writes
	// of the status and of the feed over all chains.
	statusEvery time.Duration
	feedEvery   time.Duration
	// slowPass is how long a pass runs before it is reported, and how long
	// between two reports of the same pass.
	slowPass time.Duration

	mu        sync.Mutex
	started   bool
	cancel    context.CancelFunc
	done      chan struct{}
	runners   []*runner
	publisher *publisher
}

var (
	_ Service     = (*service)(nil)
	_ StatsReader = (*service)(nil)
)

// NewService returns the indexing service for the given chains. st is the
// store the files are written to and read from; with a cache in front of it
// (store.NewCached with Cacheable) a batch does not read the bucket for
// files this process wrote. handlers is called once per batch.
func NewService(
	log logrus.FieldLogger,
	cfg Config,
	st store.Store,
	chains []Chain,
	handlers Handlers,
) Service {
	return &service{
		log:         log.WithField("package", "indexer"),
		cfg:         cfg.WithDefaults(),
		store:       st,
		reader:      NewReader(st),
		chains:      chains,
		handlers:    handlers,
		now:         time.Now,
		commit:      journal.Commit,
		statusEvery: StatusInterval,
		feedEvery:   FeedInterval,
		slowPass:    slowPassInterval,
		done:        make(chan struct{}),
	}
}

// SetStatusParts names the source of the parts of the status that are not
// about a chain. It must be called before Start.
func (s *service) SetStatusParts(source func() status.Parts) { s.statusParts = source }

func (s *service) validate() error {
	if err := s.cfg.Validate(); err != nil {
		return err
	}

	if s.store == nil {
		return errors.New("engine: no store")
	}

	if s.handlers == nil {
		return errors.New("engine: no handlers")
	}

	if len(s.chains) == 0 {
		return errors.New("engine: no chains to index")
	}

	names := make(map[string]struct{}, len(s.chains))
	ids := make(map[uint64]struct{}, len(s.chains))

	for _, c := range s.chains {
		if c.Contracts == nil || c.Fetcher == nil || c.Head == nil || c.Caller == nil {
			return fmt.Errorf("engine: chain %s lacks a collaborator", c.Info.Name)
		}

		if c.Contracts.ChainID() != c.Info.ID {
			return fmt.Errorf("engine: chain %s has id %d, its contracts are those of chain %d",
				c.Info.Name, c.Info.ID, c.Contracts.ChainID())
		}

		_, dupName := names[c.Info.Name]
		_, dupID := ids[c.Info.ID]

		if dupName || dupID {
			return fmt.Errorf("engine: chain %s (%d) is listed twice", c.Info.Name, c.Info.ID)
		}

		names[c.Info.Name] = struct{}{}
		ids[c.Info.ID] = struct{}{}
	}

	for name := range s.cfg.UntilBlock {
		if _, ok := names[name]; !ok {
			return fmt.Errorf("engine: until-block names chain %q, which is not indexed", name)
		}
	}

	return nil
}

// Start validates the configuration and starts one goroutine per chain.
func (s *service) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started {
		return errors.New("engine: service already started")
	}

	if err := s.validate(); err != nil {
		return err
	}

	// Cancelling loopCtx is the stop signal. Commits run on a context that
	// is detached from it (see runner.commit), so they are not cut short.
	loopCtx, cancel := context.WithCancel(ctx)

	s.started = true
	s.cancel = cancel
	s.publisher = newPublisher(s.log, s.store, s.chains, s.statusEvery, s.feedEvery)

	if s.statusParts != nil {
		s.publisher.parts = func() status.Parts {
			parts := s.statusParts()

			for _, chain := range s.ChainStats() {
				parts.Oversized += uint64(max(chain.Oversized, 0))
			}

			return parts
		}
	}

	go s.publisher.run()

	var wg sync.WaitGroup

	for _, c := range s.chains {
		run := newRunner(s, c)
		s.runners = append(s.runners, run)

		wg.Add(1)

		go func() {
			defer wg.Done()

			run.run(loopCtx)
		}()
	}

	go func() {
		wg.Wait()
		cancel()
		// The loops have reported their last commits.
		s.publisher.end()
		close(s.done)
	}()

	return nil
}

// Stop ends the loops and waits for them.
func (s *service) Stop() error {
	s.mu.Lock()
	started, cancel := s.started, s.cancel
	s.mu.Unlock()

	if !started {
		return nil
	}

	cancel()

	return s.Wait()
}

// Wait blocks until every chain has ended.
func (s *service) Wait() error {
	s.mu.Lock()
	started := s.started
	s.mu.Unlock()

	if !started {
		return errors.New("engine: service not started")
	}

	<-s.done

	return nil
}
