package engine

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/pk910/splits-explorer/indexer/catalog"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/status"
)

// maxRetryPause is the longest pause between two passes of a chain that
// keeps failing.
const maxRetryPause = 5 * time.Minute

// outcome is what one pass of a chain's loop achieved.
type outcome uint8

const (
	// progressed: a block range was processed and the chain is still
	// behind; go on at once.
	progressed outcome = iota
	// idle: the chain stands at the finalized block it was told; sleep
	// before asking for it again.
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
	// poll is how long the chain sleeps when there is no new block.
	poll time.Duration
	// checked is true once Chain.Check has passed.
	checked bool

	// ready is false until the state below has been read from the store,
	// and again once the handlers of a batch have started, until the batch
	// is committed: a failed commit may have left a journal behind that
	// must be applied before anything is computed, and a dropped batch may
	// have changed the catalog and the feed in memory. A pass that fails
	// before that (no head, no logs) leaves the state as it is.
	ready bool
	// next is the first block that is not indexed yet.
	next uint64
	// cursor is the chain's cursor as the store holds it; without one it
	// is the zero cursor.
	cursor status.Cursor
	// cursorBehind is true if the stored cursor is behind next-1 because
	// empty ranges were passed without writing it.
	cursorBehind bool
	// cursorWritten is when the cursor was last written by this runner.
	cursorWritten time.Time
	// logLimit, if not zero, replaces Config.MaxBatchLogs: a batch whose
	// files did not fit a journal is computed again from fewer logs.
	logLimit int
	catalog  *catalog.Catalog
	tracked  *Tracked
	feed     *ledger.Feed

	counted chainCounters
	// oversized is when each oversized file was last reported.
	oversized map[string]time.Time
	// stage is what the pass in progress is doing; the goroutine that
	// reports slow passes reads it.
	stage atomic.Pointer[stage]
}

// stage is one step of a pass, as a slow pass is reported.
type stage struct {
	name string
	// from and to are the blocks the pass works on, zero before it has
	// chosen them; logs is their number of logs once they are fetched.
	from, to uint64
	logs     int
}

// slowPassInterval is how long a pass may run without a line in the log.
const slowPassInterval = time.Minute

// enter notes the step the pass has reached.
func (r *runner) enter(name string, from, to uint64, logs int) {
	r.stage.Store(&stage{name: name, from: from, to: to, logs: logs})
}

// watch reports a pass that takes long, once per slowPass, with the step it
// is at: a pass that waits for an endpoint or for the store says so. It
// returns when ctx ends.
func (r *runner) watch(ctx context.Context) {
	started := time.Now()

	ticker := time.NewTicker(r.svc.slowPass)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		at := r.stage.Load()
		if at == nil {
			continue
		}

		fields := logrus.Fields{
			"stage": at.name, "running_for": time.Since(started).Round(time.Second).String(),
		}

		if at.to > 0 {
			fields["from"], fields["to"] = at.from, at.to
		}

		if at.logs > 0 {
			fields["logs"] = at.logs
		}

		r.log.WithFields(fields).Info("pass is still running")
	}
}

func newRunner(svc *service, c Chain) *runner {
	poll := svc.cfg.PollInterval
	if c.PollInterval > 0 {
		poll = c.PollInterval
	}

	return &runner{
		svc:   svc,
		chain: c,
		log:   svc.log.WithFields(logrus.Fields{"chain": c.Info.Name, "chain_id": c.Info.ID}),
		until: svc.cfg.UntilBlock[c.Info.Name],
		poll:  poll,
	}
}

func (r *runner) journalOptions() journal.Options {
	return journal.Options{Concurrency: r.svc.cfg.WriteConcurrency}
}

// report tells the publisher of the status where the chain stands. feed is
// the chain's feed file if it was read or written, otherwise nil.
func (r *runner) report(ctx context.Context, read bool, feed []byte) error {
	var view *feedView

	if read || feed != nil {
		var err error
		if view, err = newFeedView(ctx, r.chain.Info.ID, feed); err != nil {
			return err
		}
	}

	r.svc.publisher.report(status.Chain{
		ID: r.chain.Info.ID, Name: r.chain.Info.Name,
		Block: r.cursor.Block, BlockTime: r.cursor.BlockTime,
		CommitTime: r.cursor.Time, Frozen: r.cursor.Frozen,
	}, view)

	return nil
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

// run is the loop of the chain. ctx is the stop signal. It returns when the
// chain is done or the service stops, never because of a failure: a chain
// whose endpoints or store fail keeps trying on its own, with a pause that
// grows up to maxRetryPause, and leaves the other chains alone.
func (r *runner) run(ctx context.Context) {
	stall := r.svc.cfg.StallTimeout
	pause := r.svc.cfg.RetryInterval

	// failingSince is when the first pass of the current run of failures
	// failed; reported says that the stall was logged as an error.
	var (
		failingSince time.Time
		reported     bool
	)

	for {
		if stopping(ctx) {
			r.shutdown(ctx)

			return
		}

		// One pass may take as long as the chain may stay without progress,
		// not longer: a call that hangs fails like any other.
		passCtx, cancel := context.WithTimeout(ctx, stall)
		watched := make(chan struct{})

		go func() {
			defer close(watched)

			r.watch(passCtx)
		}()

		result, err := r.guardedPass(passCtx, ctx)

		cancel()
		<-watched
		r.stage.Store(nil)
		r.counted.passes.Add(1)

		if r.ready && r.next > 0 {
			r.counted.block.Store(r.next - 1)
		}

		if err == nil {
			pause, failingSince, reported = r.svc.cfg.RetryInterval, time.Time{}, false

			switch result {
			case finished:
				return
			case idle:
				sleep(ctx, r.poll)
			case progressed:
			}

			continue
		}

		if stopping(ctx) {
			if errors.Is(err, context.Canceled) {
				r.log.Debug("pass ended by the stop")
			} else {
				r.log.WithError(err).Warn("pass failed while stopping")
			}

			r.shutdown(ctx)

			return
		}

		r.counted.passesFailed.Add(1)

		if failingSince.IsZero() {
			failingSince = time.Now()
		}

		entry := r.log.WithError(err).WithField("pause", pause.String())

		if since := time.Since(failingSince); since >= stall && !reported {
			reported = true

			entry.WithField("failing_for", since.Round(time.Second).String()).
				Error("chain makes no progress, still retrying")
		} else {
			entry.Warn("pass failed, retrying")
		}

		sleep(ctx, pause)
		pause = min(pause*2, max(maxRetryPause, r.svc.cfg.RetryInterval))
	}
}

// derivedTimeout bounds the writing of the files derived from the registry
// after a batch.
const derivedTimeout = 30 * time.Second

// oversizedEvery is how often the same oversized file is reported again.
const oversizedEvery = time.Hour

// noteOversized counts the files of a batch that are above the size no file
// of their kind should have, and warns about each, at most once an hour
// per file. Such a file is written: the layout keeps files small in every
// case it foresaw, and one it did not foresee must not stop the chain.
func (r *runner) noteOversized(batch []ledger.Output) {
	now := r.svc.now()

	for i := range batch {
		file := &batch[i]
		if file.Remove || !files.Oversized(file.Kind, len(file.Body)) {
			continue
		}

		r.counted.oversized.Add(1)

		if last, ok := r.oversized[file.Key]; ok && now.Sub(last) < oversizedEvery {
			continue
		}

		if r.oversized == nil {
			r.oversized = make(map[string]time.Time, 4)
		}

		// The map holds the files reported within the last hour.
		for key, last := range r.oversized {
			if now.Sub(last) >= oversizedEvery {
				delete(r.oversized, key)
			}
		}

		r.oversized[file.Key] = now

		r.log.WithFields(logrus.Fields{
			"key": file.Key, "kind": file.Kind.String(), "bytes": len(file.Body),
			"limit": files.LimitOf(file.Kind).Hard,
		}).Warn("a file is above the size its kind should have, writing it all the same")
	}
}

// guardedPass runs one pass and turns a panic in it into a failure of the
// pass. A fault in the handling of one chain's data is then that chain's
// alone: without this it would end the process, and with it every other
// chain, again at every restart. What the pass left half done is unknown,
// so the chain's state is loaded again; a batch is in the store as a whole
// or not at all.
func (r *runner) guardedPass(ctx, stopCtx context.Context) (result outcome, err error) {
	defer func() {
		if cause := recover(); cause != nil {
			r.ready = false
			err = fmt.Errorf("engine: the pass panicked: %v", cause)

			r.log.WithField("stack", string(debug.Stack())).Error("a pass panicked")
		}
	}()

	return r.pass(ctx, stopCtx)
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
// catalog and the feed.
func (r *runner) load(ctx context.Context) (frozen bool, err error) {
	id := r.chain.Info.ID

	if err := reconcile(ctx, r.svc.store, id); err != nil {
		return false, err
	}

	recovery, err := journal.Recover(ctx, r.svc.store, id, r.journalOptions())
	if err != nil {
		return false, err
	}

	if recovery.Applied != nil {
		r.log.WithFields(logrus.Fields{
			"batch": recovery.Applied.Number, "block": recovery.Applied.ToBlock,
		}).Warn("applied a batch that was committed before the last stop")
	}

	r.cursor = status.Cursor{}
	r.next = r.chain.StartBlock

	if recovery.Cursor != nil {
		r.cursor = *recovery.Cursor
		r.next = r.cursor.Block + 1
	}

	feed, _, err := r.svc.reader.Read(ctx, files.FeedKey(id))
	if err != nil {
		return false, err
	}

	if recovery.Cursor != nil {
		if err := r.report(ctx, true, feed); err != nil {
			return false, err
		}
	}

	if r.cursor.Frozen {
		if err := SyncTokenList(ctx, r.svc.store, id, r.chain.Native); err != nil {
			r.log.WithError(err).Warn("could not write the list of the chain's tokens")
		}

		return true, nil
	}

	if recovery.Cursor == nil {
		r.log.WithField("block", r.next).Warn("the store has no cursor, indexing from the start block")
	}

	r.cursorBehind = false

	if r.catalog, err = catalog.Load(ctx, r.svc.reader, id, r.cursor.Catalog); err != nil {
		return false, err
	}

	if native := r.chain.Native; native.Symbol != "" {
		r.catalog.SetNative(native.Symbol, native.Decimals)
	}

	if r.feed, err = ledger.LoadFeed(ctx, r.svc.reader, id); err != nil {
		return false, err
	}

	r.tracked = NewTracked(r.catalog)
	r.ready = true

	r.syncTokenList(ctx)

	r.log.WithFields(logrus.Fields{
		"next_block": r.next, "batch": r.cursor.Batch, "followed": r.tracked.Len(),
		"contract_chunks": r.cursor.Catalog.ContractChunks,
		"token_chunks":    r.cursor.Catalog.TokenChunks,
	}).Info("chain loaded")

	return false, nil
}

// blockTime returns the time of the last block of a range: that of a log in
// it, that of the cursor if it stands there already, or what the chain says.
func (r *runner) blockTime(ctx context.Context, block uint64, logs []chain.Log) (uint64, error) {
	if n := len(logs); n > 0 && logs[n-1].Block == block {
		return logs[n-1].Timestamp, nil
	}

	if r.cursor.Block == block && r.cursor.BlockTime != 0 {
		return r.cursor.BlockTime, nil
	}

	if r.chain.BlockTimes == nil {
		return 0, nil
	}

	return r.chain.BlockTimes.BlockTime(ctx, block)
}

// cursorAt returns the cursor of the chain once it stands at block, the
// last block of batch number.
func (r *runner) cursorAt(ctx context.Context, block, number uint64, logs []chain.Log) (*status.Cursor, error) {
	blockTime, err := r.blockTime(ctx, block, logs)
	if err != nil {
		return nil, err
	}

	return &status.Cursor{
		Block: block, BlockTime: blockTime, Batch: number,
		Time: uint64(r.svc.now().Unix()), Catalog: r.catalog.Size(),
	}, nil
}

// writeCursor stores the runner's position without a journal: the way empty
// ranges are recorded.
func (r *runner) writeCursor(ctx context.Context) error {
	cursor, err := r.cursorAt(ctx, r.next-1, r.cursor.Batch, nil)
	if err != nil {
		return err
	}

	if err := journal.WriteCursor(ctx, r.svc.store, r.chain.Info.ID, cursor); err != nil {
		return err
	}

	r.cursor = *cursor
	r.cursorBehind = false
	r.cursorWritten = r.svc.now()

	return r.report(ctx, false, nil)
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
		r.enter("reading the chain's state from the store", 0, 0, 0)

		frozen, err := r.load(ctx)
		if err != nil {
			r.ready = false

			return 0, err
		}

		if frozen {
			r.log.Info("chain is frozen, not indexing it")

			return finished, nil
		}
	}

	// The endpoints are checked once, before the first log is asked for. A
	// chain whose endpoints do not answer yet is checked again by the next
	// pass.
	if !r.checked && r.chain.Check != nil {
		r.enter("checking the endpoints", 0, 0, 0)

		if err := r.chain.Check(ctx); err != nil {
			return 0, fmt.Errorf("engine: check the chain's endpoints: %w", err)
		}

		r.checked = true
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

	r.enter("asking for the finalized block", 0, 0, 0)

	head, err := r.chain.Head.FinalizedBlock(ctx)
	if err != nil {
		return 0, fmt.Errorf("engine: finalized block: %w", err)
	}

	r.counted.finalized.Store(head)

	if head < r.next {
		if err := r.writeCursorIfDue(ctx); err != nil {
			return 0, err
		}

		return idle, nil
	}

	from := r.next
	to := head
	limit := r.svc.cfg.MaxBatchLogs

	// The subtraction keeps the sum from overflowing. A chain with more
	// than a full range ahead of it is catching up and takes more logs
	// into a batch.
	if maxBlocks := r.svc.cfg.MaxBatchBlocks; to-from >= maxBlocks {
		to = from + maxBlocks - 1
		limit = r.svc.cfg.CatchUpBatchLogs
	}

	if r.until > 0 && to > r.until {
		to = r.until
	}

	if r.logLimit > 0 {
		limit = r.logLimit
	}

	r.enter("fetching logs", from, to, 0)

	// The fetcher stops at the block where the batch is full, and keeps
	// what it fetched beyond the cut below for the next pass.
	logs, reached, err := r.chain.Fetcher.Fetch(ctx, from, to, limit, r.tracked)
	if err != nil {
		return 0, fmt.Errorf("engine: fetch logs of %d..%d: %w", from, to, err)
	}

	if reached < from || reached > to {
		return 0, fmt.Errorf("engine: fetcher reached block %d of the range %d..%d", reached, from, to)
	}

	to = reached

	if err := checkLogs(logs, from, to); err != nil {
		return 0, err
	}

	fetched := len(logs)

	logs, to = cutAtBlock(logs, to, limit)

	r.enter("reading accounts from the store", from, to, len(logs))

	heads, err := readHeadsAhead(ctx, r.svc.reader, r.chain.Info.ID, logs)
	if err != nil {
		return 0, fmt.Errorf("engine: read the accounts of blocks %d..%d: %w", from, to, err)
	}

	txn := NewTxn(r.log, TxnParams{
		Reader:    heads,
		Batch:     r.cursor.Batch + 1,
		Contracts: r.chain.Contracts,
		Caller:    r.chain.Caller,
		Receipts:  r.chain.Receipts,
		Inputs:    r.chain.Inputs,
		Catalog:   r.catalog,
		Tracked:   r.tracked,
	})

	// From here on the catalog and the feed in memory may differ from the
	// stored ones; unless the batch commits, the next pass starts with
	// load.
	r.ready = false

	handlers := r.svc.handlers(txn)
	handled := 0

	r.enter("handling logs", from, to, len(logs))

	for i := range logs {
		if err := ctx.Err(); err != nil {
			return 0, err
		}

		ok, err := handlers.Dispatch(ctx, &logs[i])
		if err != nil {
			return 0, fmt.Errorf("engine: log %d of block %d (tx 0x%x): %w",
				logs[i].LogIndex, logs[i].Block, logs[i].TxHash, err)
		}

		if ok {
			handled++
		}
	}

	if err := handlers.Finish(ctx); err != nil {
		return 0, fmt.Errorf("engine: finish the batch of blocks %d..%d: %w", from, to, err)
	}

	// The checked reports of held tokens go with this batch, whether it
	// has logs or not.
	var listed, refused []Hint

	if r.chain.Hints != nil {
		for _, hint := range r.chain.Hints.Verified(r.chain.Info.ID) {
			ok, err := txn.Hint(ctx, hint)
			if err != nil {
				return 0, err
			}

			if ok {
				listed = append(listed, hint)
			} else {
				refused = append(refused, hint)
			}
		}
	}

	// The feed gets its lines in the batch that writes the logs they stand
	// in.
	written, err := txn.Files(ctx, r.feed, handlers.FeedLines())
	if err != nil {
		return 0, err
	}

	r.noteOversized(written)

	loaded, changed := txn.Accounts()
	fields := logrus.Fields{
		"from": from, "to": to, "logs": len(logs), "handled": handled,
		"mutations": len(written), "accounts": loaded, "accounts_written": changed,
	}

	if fetched > len(logs) {
		fields["fetched_logs"] = fetched
	}

	if len(written) == 0 {
		// An empty range: no journal, and the cursor at most once a minute.
		r.counted.blocks.Add(int64(to - from + 1))

		r.next = to + 1
		r.cursorBehind = true
		r.ready = true

		if err := r.writeCursorIfDue(ctx); err != nil {
			return 0, err
		}

		r.log.WithFields(fields).Debug("empty range")

		if len(refused) > 0 {
			r.chain.Hints.Settled(r.chain.Info.ID, nil, refused)
		}

		return r.after(to, head), nil
	}

	batch := &journal.Batch{
		Chain: r.chain.Info.ID, Number: r.cursor.Batch + 1, FromBlock: from, ToBlock: to,
		Files: written,
	}

	if batch.Cursor, err = r.cursorAt(ctx, to, batch.Number, logs); err != nil {
		return 0, err
	}

	batch.BlockTime = batch.Cursor.BlockTime

	// The stop signal ends the pass before the commit or lets the commit
	// finish, never in between.
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	r.enter("writing files", from, to, len(logs))

	if err := r.commit(stopCtx, batch); err != nil {
		if errors.Is(err, journal.ErrTooLarge) && len(logs) > 1 {
			// Nothing was written. Half the logs give about half the files.
			r.logLimit = len(logs) / 2
			r.log.WithError(err).WithField("max_logs", r.logLimit).
				Warn("the batch does not fit a journal, computing it again from fewer logs")
		}

		return 0, err
	}

	r.counted.batches.Add(1)
	r.counted.logs.Add(int64(handled))
	r.counted.files.Add(int64(len(written)))
	r.counted.blocks.Add(int64(to - from + 1))

	r.cursor = *batch.Cursor
	r.next = to + 1
	r.cursorBehind = false
	r.cursorWritten = r.svc.now()
	r.logLimit = 0

	if txn.Followed() {
		r.tracked = NewTracked(r.catalog)
	}

	// The catalog and the feed stand as the files that were committed.
	r.ready = true

	// What is derived from the registry follows the batch also when the
	// service is stopping, within a short time: it is a few small files.
	listCtx, cancelLists := context.WithTimeout(context.WithoutCancel(ctx), derivedTimeout)
	r.syncTokenList(listCtx)
	cancelLists()

	if len(listed)+len(refused) > 0 {
		r.chain.Hints.Settled(r.chain.Info.ID, listed, refused)

		fields["hinted_tokens"] = len(listed)
	}

	fields["batch"] = batch.Number
	countKinds(written, fields)
	r.log.WithFields(fields).Info("batch committed")

	var feed []byte

	for i := range written {
		if written[i].Key == files.FeedKey(batch.Chain) {
			feed = written[i].Body
		}
	}

	if err := r.report(ctx, false, feed); err != nil {
		return 0, err
	}

	return r.after(to, head), nil
}

// after tells how the loop goes on when a pass has indexed the blocks up to
// to and the finalized block was head. A chain that is behind, because the
// pass was cut at the limits of a batch, continues at once. A chain that
// reached the finalized block sleeps before it asks for it again, whether
// or not it has moved by then: on a chain whose finalized block moves every
// few seconds there is always a new one, and the poll interval is what
// bounds the requests. A chain at its until-block is not held up.
func (r *runner) after(to, head uint64) outcome {
	if to < head || (r.until > 0 && to >= r.until) {
		return progressed
	}

	return idle
}

// commit writes a batch. It runs on a context that the stop signal does not
// cancel, so that a stop finishes the current commit; its own deadline keeps
// a hanging store from blocking the stop for ever.
func (r *runner) commit(stopCtx context.Context, batch *journal.Batch) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(stopCtx), r.svc.cfg.StallTimeout)
	defer cancel()

	return r.svc.commit(ctx, r.svc.store, batch, r.journalOptions())
}
