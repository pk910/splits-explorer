package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/feed"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/registry"
)

// outcome is what one pass of a chain's loop achieved.
type outcome uint8

const (
	// progressed: a block range was processed; go on at once.
	progressed outcome = iota
	// idle: there is no new finalized block; sleep.
	idle
	// finished: the chain is frozen or has reached its until-block.
	finished
)

// runner is the loop of one chain. It is used by one goroutine.
type runner struct {
	svc   *service
	chain Chain
	log   logrus.FieldLogger
	// until is the last block to index; 0 means no limit.
	until uint64

	// ready is false until the state below has been read from the store,
	// and again after any failure: a failed commit may have left a journal
	// behind that must be applied before anything is computed, and a
	// dropped batch may have changed the registry in memory.
	ready bool
	// next is the first block that is not indexed yet.
	next uint64
	// batch is the number of the last committed batch.
	batch uint64
	// cursorBehind is true if the stored cursor is behind next-1 because
	// empty ranges were passed without writing it.
	cursorBehind bool
	// cursorWritten is when the cursor was last written by this runner.
	cursorWritten time.Time
	registry      *registry.Registry
	tracked       *Tracked
}

func newRunner(svc *service, c Chain) *runner {
	return &runner{
		svc:   svc,
		chain: c,
		log:   svc.log.WithFields(logrus.Fields{"chain": c.Info.Name, "chain_id": c.Info.ID}),
		until: svc.cfg.UntilBlock[c.Info.Name],
	}
}

func (r *runner) cursors() Cursors {
	return Cursors{BlockTimes: r.chain.BlockTimes}
}

func (r *runner) journalOptions() journal.Options {
	return journal.Options{
		Cursors:     r.cursors(),
		Concurrency: r.svc.cfg.WriteConcurrency,
		Now:         r.svc.now,
	}
}

// sleep waits for d or until ctx is cancelled.
func sleep(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// stopping reports whether the stop signal has been given.
func stopping(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return true
	default:
		return false
	}
}

// run is the loop of the chain. ctx is the stop signal. It returns nil when
// the chain is done or the service stops, and an error that wraps ErrStalled
// when the chain made no progress for Config.StallTimeout.
func (r *runner) run(ctx context.Context) error {
	stall := r.svc.cfg.StallTimeout
	lastProgress := time.Now()

	// lastErr is the failure of the latest pass since lastProgress.
	var lastErr error

	for {
		if stopping(ctx) {
			r.shutdown(ctx)

			return nil
		}

		if since := time.Since(lastProgress); lastErr != nil && since >= stall {
			return fmt.Errorf("%w: chain %s made no progress for %s (limit %s): %w",
				ErrStalled, r.chain.Info.Name, since.Round(time.Millisecond), stall, lastErr)
		}

		// One pass may take as long as the chain may stay without progress,
		// not longer: a call that hangs is a stall like any other.
		passCtx, cancel := context.WithDeadline(ctx, lastProgress.Add(stall))
		result, err := r.pass(passCtx, ctx)

		cancel()

		if err == nil {
			lastProgress, lastErr = time.Now(), nil

			switch result {
			case finished:
				return nil
			case idle:
				sleep(ctx, r.svc.cfg.PollInterval)
			case progressed:
			}

			continue
		}

		r.ready = false

		if stopping(ctx) {
			if errors.Is(err, context.Canceled) {
				r.log.Debug("pass ended by the stop")
			} else {
				r.log.WithError(err).Warn("pass failed while stopping")
			}

			r.shutdown(ctx)

			return nil
		}

		// A pass that only ran into the stall deadline says less than the
		// failure before it.
		if lastErr == nil || !errors.Is(err, context.DeadlineExceeded) {
			lastErr = err
		}

		r.log.WithError(err).Warn("pass failed, retrying")
		sleep(ctx, r.svc.cfg.RetryInterval)
	}
}

// shutdown runs when the service stops: it stores the cursor if empty ranges
// moved it since it was last written, so that a restart does not fetch them
// again.
func (r *runner) shutdown(ctx context.Context) {
	if !r.cursorBehind {
		return
	}

	flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.svc.cfg.StallTimeout)
	defer cancel()

	if err := r.writeCursor(flushCtx); err != nil {
		r.log.WithError(err).Warn("could not store the cursor while stopping")
	}
}

// load brings the runner's state in line with the store: it completes a
// batch that was committed but not applied, reads the cursor and loads the
// registry.
func (r *runner) load(ctx context.Context) (frozen bool, err error) {
	recovery, err := journal.Recover(ctx, r.svc.store, r.chain.Info.ID, r.journalOptions())
	if err != nil {
		return false, err
	}

	if recovery.Applied {
		r.log.WithFields(logrus.Fields{
			"batch": recovery.Cursor.Batch, "block": recovery.Cursor.Block,
		}).Warn("applied a batch that was committed before the last stop")
	}

	if recovery.Cursor.Frozen {
		return true, nil
	}

	if recovery.HasCursor {
		r.next = recovery.Cursor.Block + 1
	} else {
		r.next = r.chain.StartBlock
		r.log.WithField("block", r.next).Warn("the store has no cursor, indexing from the start block")
	}

	r.batch = recovery.Cursor.Batch
	r.cursorBehind = false

	r.registry, err = registry.Load(ctx, r.svc.store, r.chain.Info.ID, 0)
	if err != nil {
		return false, err
	}

	r.tracked = NewTracked(r.registry)
	r.ready = true

	r.log.WithFields(logrus.Fields{
		"next_block": r.next, "batch": r.batch,
		"contracts": r.registry.ContractCount(), "followed": r.tracked.Len(),
		"tokens": r.registry.TokenCount(),
	}).Info("chain loaded")

	return false, nil
}

// writeCursor stores the runner's position without a journal: the way empty
// ranges are recorded.
func (r *runner) writeCursor(ctx context.Context) error {
	now := r.svc.now()
	pos := journal.Position{Block: r.next - 1, Batch: r.batch}

	if err := r.cursors().Write(ctx, r.svc.store, r.chain.Info.ID, pos, now.UTC()); err != nil {
		return err
	}

	r.cursorBehind = false
	r.cursorWritten = now

	return nil
}

// writeCursorIfDue stores the cursor if empty ranges moved it and the last
// write is a minute old.
func (r *runner) writeCursorIfDue(ctx context.Context) error {
	if !r.cursorBehind || r.svc.now().Sub(r.cursorWritten) < emptyCursorInterval {
		return nil
	}

	return r.writeCursor(ctx)
}

// cutAtBlock shortens logs to at most limit entries without splitting a
// block, and returns the last block that the shortened list covers
// completely. If the first block alone has more logs than limit, it is kept
// whole: a block cannot be split over batches. Logs are ordered by block.
func cutAtBlock(logs []chain.Log, to uint64, limit int) ([]chain.Log, uint64) {
	if len(logs) <= limit {
		return logs, to
	}

	cut := limit
	for cut > 0 && logs[cut].Block == logs[cut-1].Block {
		cut--
	}

	if cut == 0 {
		for cut = 1; cut < len(logs) && logs[cut].Block == logs[0].Block; cut++ {
		}

		if cut == len(logs) {
			return logs, to
		}
	}

	return logs[:cut], logs[cut].Block - 1
}

// checkLogs verifies what the loop relies on: the fetcher returned logs of
// the requested range only, ordered by (block, log index).
func checkLogs(logs []chain.Log, from, to uint64) error {
	for i := range logs {
		if logs[i].Block < from || logs[i].Block > to {
			return fmt.Errorf("engine: log of block %d in the range %d..%d", logs[i].Block, from, to)
		}

		if i == 0 {
			continue
		}

		prev := &logs[i-1]
		if prev.Block > logs[i].Block ||
			(prev.Block == logs[i].Block && prev.LogIndex >= logs[i].LogIndex) {
			return fmt.Errorf("engine: logs out of order: (%d, %d) before (%d, %d)",
				prev.Block, prev.LogIndex, logs[i].Block, logs[i].LogIndex)
		}
	}

	return nil
}

// pass does one round of the loop. ctx carries the stop
// signal and the stall deadline; stopCtx is the stop signal alone, from
// which the commit context is derived.
func (r *runner) pass(ctx, stopCtx context.Context) (outcome, error) {
	if !r.ready {
		frozen, err := r.load(ctx)
		if err != nil {
			return 0, err
		}

		if frozen {
			r.log.Info("chain is frozen, not indexing it")

			return finished, nil
		}
	}

	if r.until > 0 && r.next > r.until {
		if r.cursorBehind {
			if err := r.writeCursor(ctx); err != nil {
				return 0, err
			}
		}

		r.log.WithField("block", r.next-1).Info("until-block reached")

		return finished, nil
	}

	head, err := r.chain.Head.FinalizedBlock(ctx)
	if err != nil {
		return 0, fmt.Errorf("engine: finalized block: %w", err)
	}

	if head < r.next {
		if err := r.writeCursorIfDue(ctx); err != nil {
			return 0, err
		}

		return idle, nil
	}

	from := r.next
	to := head

	// The subtraction keeps the sum from overflowing.
	if maxBlocks := r.svc.cfg.MaxBatchBlocks; to-from >= maxBlocks {
		to = from + maxBlocks - 1
	}

	if r.until > 0 && to > r.until {
		to = r.until
	}

	logs, err := r.chain.Fetcher.Fetch(ctx, from, to, r.tracked)
	if err != nil {
		return 0, fmt.Errorf("engine: fetch logs of %d..%d: %w", from, to, err)
	}

	if err := checkLogs(logs, from, to); err != nil {
		return 0, err
	}

	fetched := len(logs)
	logs, to = cutAtBlock(logs, to, r.svc.cfg.MaxBatchLogs)

	txn := NewTxn(r.log, TxnParams{
		Store:     r.svc.store,
		Contracts: r.chain.Contracts,
		Caller:    r.chain.Caller,
		Receipts:  r.chain.Receipts,
		Inputs:    r.chain.Inputs,
		Registry:  r.registry,
		Tracked:   r.tracked,
		Limits:    r.svc.limits,
		Policy:    r.svc.policy,
	})

	// From here on the registry in memory may differ from the stored one;
	// unless the batch commits and the registry is reloaded below, the next
	// pass starts with load.
	r.ready = false

	handled := 0

	for i := range logs {
		if err := ctx.Err(); err != nil {
			return 0, err
		}

		ok, err := r.svc.dispatch(ctx, txn, &logs[i])
		if err != nil {
			return 0, fmt.Errorf("engine: log %d of block %d (tx 0x%x): %w",
				logs[i].LogIndex, logs[i].Block, logs[i].TxHash, err)
		}

		if ok {
			handled++
		}
	}

	batch, err := txn.Batch(ctx, r.batch+1, from, to)
	if err != nil {
		return 0, err
	}

	// The activity feed gets its entries in the batch that writes the
	// events they point to.
	if entries := txn.FeedEntries(); len(entries) > 0 {
		chainFeed, err := feed.Load(ctx, r.svc.store, r.chain.Info.ID)
		if err != nil {
			return 0, err
		}

		if err := chainFeed.Append(entries...); err != nil {
			return 0, err
		}

		mutations, err := chainFeed.Commit(batch.Number)
		if err != nil {
			return 0, err
		}

		batch.Mutations = append(batch.Mutations, mutations...)
	}

	loaded, written := txn.Accounts()
	fields := logrus.Fields{
		"from": from, "to": to, "logs": len(logs), "handled": handled,
		"mutations": len(batch.Mutations), "accounts": loaded, "accounts_written": written,
	}

	if fetched > len(logs) {
		fields["fetched_logs"] = fetched
	}

	if len(batch.Mutations) == 0 {
		// An empty range: no journal object, and the cursor at most once a
		// minute.
		r.next = to + 1
		r.cursorBehind = true
		r.ready = true

		if err := r.writeCursorIfDue(ctx); err != nil {
			return 0, err
		}

		r.log.WithFields(fields).Debug("empty range")

		return progressed, nil
	}

	// The stop signal ends the pass before the commit or lets the commit
	// finish, never in between.
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	if err := r.commit(stopCtx, batch); err != nil {
		return 0, err
	}

	r.batch = batch.Number
	r.next = to + 1
	r.cursorBehind = false
	r.cursorWritten = r.svc.now()

	fields["batch"] = batch.Number
	r.log.WithFields(fields).Info("batch committed")

	if !txn.RegistryChanged() {
		r.ready = true

		return progressed, nil
	}

	// A committed registry must be read again before it can be committed
	// once more (registry.Registry.Commit).
	r.registry, err = registry.Load(ctx, r.svc.store, r.chain.Info.ID, 0)
	if err != nil {
		return 0, err
	}

	r.tracked = NewTracked(r.registry)
	r.ready = true

	return progressed, nil
}

// commit writes a batch. It runs on a context that the stop signal does not
// cancel, so that a stop finishes the current commit; its own deadline keeps
// a hanging store from blocking the stop for ever.
func (r *runner) commit(stopCtx context.Context, batch *journal.Batch) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(stopCtx), r.svc.cfg.StallTimeout)
	defer cancel()

	return journal.Commit(ctx, r.svc.store, batch, r.journalOptions())
}
