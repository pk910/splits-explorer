package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/protocol"
	"github.com/pk910/splits-explorer/indexer/store"
)

// emptyCursorInterval is the shortest time between two cursor writes that
// only record empty block ranges (indexer-v1.md 6.4).
const emptyCursorInterval = time.Minute

// ErrStalled is the reason Wait and Stop report when a chain could not make
// progress for longer than Config.StallTimeout.
var ErrStalled = errors.New("engine: chain stalled")

// DispatchFunc routes one log to its handler. It has the signature of
// protocol.Dispatch.
type DispatchFunc func(ctx context.Context, txn protocol.Txn, log *chain.Log) (handled bool, err error)

// Chain is one chain the service follows, with its collaborators.
type Chain struct {
	// Info names the chain. Config.UntilBlock refers to Info.Name.
	Info chain.Info
	// Contracts describes the fixed contracts of the chain.
	Contracts chain.Contracts
	// Fetcher returns the logs of a block range.
	Fetcher chain.LogFetcher
	// Head tells how far the chain can be indexed.
	Head chain.HeadReader
	// Caller performs contract reads.
	Caller chain.Caller
	// BlockTimes returns the time of a block, for the cursor. Optional.
	BlockTimes chain.BlockTimeReader
	// Receipts returns the logs of a transaction, for the handlers that
	// need more than the event they handle. Optional.
	Receipts chain.ReceiptReader
	// Inputs returns sender, target and input of a transaction, for
	// the handlers of Ethereum mainnet's SplitMain. Optional.
	Inputs chain.TransactionReader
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
	// It returns what Wait returns.
	Stop() error
	// Wait blocks until every chain has ended: all of them reached their
	// until-block or are frozen, the service was stopped, or one chain
	// failed, which stops the others. It returns the failure, if any; an
	// error that wraps ErrStalled means the process should exit non-zero.
	Wait() error
}

type service struct {
	log      logrus.FieldLogger
	cfg      Config
	store    store.Store
	chains   []Chain
	limits   account.Limits
	policy   account.EventPolicy
	dispatch DispatchFunc

	// now is the clock behind the cursor's time and the once-a-minute rule.
	now func() time.Time

	mu      sync.Mutex
	started bool
	cancel  context.CancelFunc
	done    chan struct{}
	err     error
}

var _ Service = (*service)(nil)

// NewService returns the indexing service for the given chains. dispatch is
// called for every log, in order; nil means protocol.Dispatch.
func NewService(
	log logrus.FieldLogger,
	cfg Config,
	st store.Store,
	chains []Chain,
	limits account.Limits,
	policy account.EventPolicy,
	dispatch DispatchFunc,
) Service {
	if dispatch == nil {
		dispatch = protocol.Dispatch
	}

	return &service{
		log:      log.WithField("package", "indexer"),
		cfg:      cfg.WithDefaults(),
		store:    st,
		chains:   chains,
		limits:   limits,
		policy:   policy,
		dispatch: dispatch,
		now:      time.Now,
		done:     make(chan struct{}),
	}
}

func (s *service) validate() error {
	if err := s.cfg.Validate(); err != nil {
		return err
	}

	if s.store == nil {
		return errors.New("engine: no store")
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

	var wg sync.WaitGroup

	for _, c := range s.chains {
		run := newRunner(s, c)

		wg.Add(1)

		go func() {
			defer wg.Done()

			if err := run.run(loopCtx); err != nil {
				run.log.WithError(err).Error("chain failed, stopping the service")
				s.fail(err)
				cancel()
			}
		}()
	}

	go func() {
		wg.Wait()
		cancel()
		close(s.done)
	}()

	return nil
}

// fail records the first failure.
func (s *service) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.err == nil {
		s.err = err
	}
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

	s.mu.Lock()
	defer s.mu.Unlock()

	return s.err
}
