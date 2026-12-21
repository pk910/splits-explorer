package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync/atomic"
	"time"

	"github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/copies"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// Importer turns a Splits dump into a store.
type Importer interface {
	// Run imports the COPY text read from input. With a nil input it reuses
	// the table files a previous run left in the work directory.
	Run(ctx context.Context, input io.Reader) (*Report, error)
}

type importer struct {
	log logrus.FieldLogger
	cfg Config
	st  store.Store
}

var _ Importer = (*importer)(nil)

// New returns an importer that writes to st.
func New(log logrus.FieldLogger, cfg *Config, st store.Store) Importer {
	return &importer{
		log: log.WithField("package", "importer"),
		cfg: cfg.withDefaults(),
		st:  st,
	}
}

// ErrNoSplit is returned when an import without input finds no table files
// to reuse.
var ErrNoSplit = errors.New("importer: the work directory holds no finished split of the dump")

func (i *importer) Run(ctx context.Context, input io.Reader) (*Report, error) {
	report := &Report{Started: time.Now()}

	if i.cfg.WorkDir == "" {
		return nil, errors.New("importer: no work directory configured")
	}

	if err := os.MkdirAll(i.cfg.WorkDir, 0o755); err != nil {
		return nil, fmt.Errorf("importer: create work directory: %w", err)
	}

	if err := store.CheckWritable(ctx, i.st); err != nil {
		return nil, err
	}

	var (
		stats *splitStats
		err   error
	)

	if i.cfg.CursorsOnly && i.cfg.FeedOnly {
		return nil, errors.New("importer: choose one of cursors-only and feed-only")
	}

	if i.cfg.CursorsOnly {
		return i.rewriteCursors(ctx, input, report)
	}

	if i.cfg.FeedOnly {
		report, err := i.rewriteFeeds(ctx, input, report)
		if err != nil {
			return nil, err
		}

		report.Duration = time.Since(report.Started)

		return report, nil
	}

	if input != nil {
		i.log.Info("pass 1: splitting the dump by chain and table")

		if stats, err = splitDump(ctx, input, i.cfg.WorkDir, false); err != nil {
			return nil, err
		}
	} else {
		if stats, err = loadSplit(i.cfg.WorkDir); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrNoSplit, err)
		}

		i.log.Info("pass 1 skipped: reusing the table files in the work directory")
	}

	report.RowsInDump = stats.Total
	i.log.WithFields(logrus.Fields{"rows": stats.Total, "chains": len(stats.Rows)}).
		Info("dump split")

	chains, err := i.selectChains(stats)
	if err != nil {
		return nil, err
	}

	for _, info := range chains {
		chainReport, err := i.importChain(ctx, info, stats)
		if err != nil {
			return nil, fmt.Errorf("importer: chain %s: %w", info.Name, err)
		}

		report.Chains = append(report.Chains, chainReport)

		manifest, err := registry.ReadManifest(ctx, i.st)
		if err != nil {
			return nil, fmt.Errorf("importer: read manifest: %w", err)
		}

		manifest.SetChain(registry.ManifestChain{ID: info.ID, Name: info.Name, Frozen: info.Frozen})

		if err := registry.WriteManifest(ctx, i.st, manifest); err != nil {
			return nil, err
		}

		if !i.cfg.KeepWork {
			if err := os.RemoveAll(filepath.Join(i.cfg.WorkDir, info.Name)); err != nil {
				return nil, fmt.Errorf("importer: remove work files: %w", err)
			}
		}
	}

	if !i.cfg.KeepWork {
		if err := os.RemoveAll(i.cfg.WorkDir); err != nil {
			return nil, fmt.Errorf("importer: remove work directory: %w", err)
		}
	}

	report.Duration = time.Since(report.Started)

	return report, nil
}

// ErrChainIndexed is returned when the cursors of an import are to be
// rewritten for a chain that the indexer has moved on since.
var ErrChainIndexed = errors.New("importer: the chain was indexed after its import")

// rewriteCursors brings the cursors of imported chains up to date with what
// the dump says, leaving every other object alone.
func (i *importer) rewriteCursors(ctx context.Context, input io.Reader, report *Report) (*Report, error) {
	if input == nil {
		return nil, errors.New("importer: rewriting cursors needs the dump as input")
	}

	stats, err := splitDump(ctx, input, i.cfg.WorkDir, true)
	if err != nil {
		return nil, err
	}

	report.RowsInDump = stats.Total

	chains, err := i.selectChains(stats)
	if err != nil {
		return nil, err
	}

	for _, info := range chains {
		cursor, err := registry.ReadCursor(ctx, i.st, info.ID)
		if err != nil {
			return nil, fmt.Errorf("importer: cursor of chain %s: %w", info.Name, err)
		}

		if cursor.Batch != 0 || cursor.Block != stats.MaxBlock[info.Name] {
			return nil, fmt.Errorf("%w: %s (cursor at block %d, batch %d)", ErrChainIndexed,
				info.Name, cursor.Block, cursor.Batch)
		}

		cursor.BlockTime = stats.MaxTime[info.Name]

		if err := registry.WriteCursor(ctx, i.st, info.ID, cursor); err != nil {
			return nil, err
		}

		i.log.WithFields(logrus.Fields{
			"chain": info.Name, "block": cursor.Block, "blockTime": cursor.BlockTime,
		}).Info("cursor rewritten")
	}

	report.Duration = time.Since(report.Started)

	return report, nil
}

// selectChains returns the chains to import, ordered by chain id, with the
// frozen flag the configuration asks for.
func (i *importer) selectChains(stats *splitStats) ([]chain.Info, error) {
	wanted := make(map[string]bool, len(i.cfg.Chains))
	for _, name := range i.cfg.Chains {
		if _, ok := stats.Rows[name]; !ok {
			return nil, fmt.Errorf("importer: the dump has no rows for chain %q", name)
		}

		wanted[name] = true
	}

	out := make([]chain.Info, 0, len(stats.Rows))

	for name := range stats.Rows {
		info, err := chain.ByName(name)
		if err != nil {
			return nil, fmt.Errorf("importer: the dump names a chain this build does not know: %w", err)
		}

		if len(wanted) > 0 && !wanted[name] {
			continue
		}

		if frozen, ok := i.cfg.Frozen[name]; ok {
			info.Frozen = frozen
		}

		out = append(out, info)
	}

	sort.Slice(out, func(a, b int) bool { return out[a].ID < out[b].ID })

	return out, nil
}

// ErrJournalsPresent is returned when a chain to be imported already has
// journal objects in the store.
var ErrJournalsPresent = errors.New("importer: the store already holds journals for this chain")

var errStopListing = errors.New("stop listing")

// checkNoJournals refuses to import a chain over a store in which the chain
// was already indexed. The import resets the cursor to batch 0; the indexer's
// recovery would then find the old journal of batch 1 and apply it to the
// fresh data. Import into an empty prefix, or remove the chain's objects
// first.
func (i *importer) checkNoJournals(ctx context.Context, info chain.Info) error {
	prefix := fmt.Sprintf("%s%d/j/", spx.KeyPrefix, info.ID)

	err := i.st.List(ctx, prefix, func(string) error { return errStopListing })
	if errors.Is(err, errStopListing) {
		return fmt.Errorf("%w (%s)", ErrJournalsPresent, prefix)
	}

	return err
}

type accountJob struct {
	address []byte
	state   *builder
	events  [][]byte
	// activity is the time of the account's last event through each
	// contract, for its relations.
	activity copies.Activity
}

func (i *importer) importChain(ctx context.Context, info chain.Info, stats *splitStats) (*ChainReport, error) {
	started := time.Now()
	log := i.log.WithField("chain", info.Name)
	report := newChainReport(info.Name, info.ID)
	report.Frozen = info.Frozen
	report.CursorBlock = stats.MaxBlock[info.Name]

	c := &chainImport{
		imp:              i,
		info:             info,
		dir:              filepath.Join(i.cfg.WorkDir, info.Name),
		report:           report,
		accounts:         make(map[string]*builder, 1<<16),
		reg:              registry.New(info.ID, i.cfg.RegistryRecordsPerChunk),
		feed:             newFeedSeed(),
		accountRecords:   make(map[string]*spxpb.Account, 1<<16),
		distributed:      make(map[string][]*spxpb.TokenValue, 1<<12),
		unknownOracles:   make(map[string]*spxpb.UnknownOracle, 8),
		recipientAmounts: make(map[string]map[string]*spxpb.RecipientAmount, 1<<12),
		splits:           make(map[string]*spxpb.Split, 1<<12),
		waterfalls:       make(map[string]*spxpb.Waterfall, 16),
		vestings:         make(map[string]*spxpb.Vesting, 64),
		liquidSplits:     make(map[string]*spxpb.LiquidSplit, 16),
		swappers:         make(map[string]*spxpb.Swapper, 64),
		wallets:          make(map[string]*spxpb.PassThroughWallet, 16),
		walletBalances:   make(map[string]*spxpb.PassThroughSwapBalance, 16),
		uniOracles:       make(map[string]*spxpb.UniV3Oracle, 4),
		clOracles:        make(map[string]*spxpb.ChainlinkOracle, 4),
		clPairs:          make(map[string]*spxpb.ChainlinkPairDetail, 16),
	}

	if err := i.checkNoJournals(ctx, info); err != nil {
		return nil, err
	}

	if count := stats.Rows[info.Name][tableTransactions]; count > 0 {
		report.RowsRead[tableTransactions] = count
		report.skip(tableTransactions, reasonNotImported, count)
	}

	log.Info("pass 2: loading state tables")

	if err := c.loadState(ctx); err != nil {
		return nil, err
	}

	log.WithField("addresses", len(c.accounts)).Info("pass 2: joining events and writing accounts")

	var written atomic.Int64

	group, groupCtx := errgroup.WithContext(ctx)
	jobs := make(chan accountJob, i.cfg.Workers*2)

	for range i.cfg.Workers {
		group.Go(func() error {
			for job := range jobs {
				if err := c.writeAccount(groupCtx, job); err != nil {
					return err
				}

				if n := written.Add(1); n%20000 == 0 {
					log.WithField("accounts", n).Info("accounts written")
				}
			}

			return nil
		})
	}

	send := func(job accountJob) error {
		select {
		case jobs <- job:
			return nil
		case <-groupCtx.Done():
			return groupCtx.Err()
		}
	}

	produce := func() error {
		err := c.importEvents(groupCtx, func(address []byte, events [][]byte, activity copies.Activity) error {
			state := c.accounts[string(address)]
			delete(c.accounts, string(address))

			return send(accountJob{address: address, state: state, events: events, activity: activity})
		})
		if err != nil {
			return err
		}

		// Addresses with state but no events.
		for address, state := range c.accounts {
			if err := send(accountJob{address: []byte(address), state: state}); err != nil {
				return err
			}
		}

		c.accounts = nil

		return nil
	}

	produceErr := produce()

	close(jobs)

	if err := group.Wait(); err != nil {
		return nil, err
	}

	if produceErr != nil {
		return nil, produceErr
	}

	// The second pass must have seen every row the first pass counted.
	for table, count := range stats.Rows[info.Name] {
		if report.RowsRead[table] != count {
			return nil, fmt.Errorf("table %s: first pass counted %d rows, second pass read %d",
				table, count, report.RowsRead[table])
		}
	}

	mutations, err := c.reg.Commit(0)
	if err != nil {
		return nil, err
	}

	// The activity feed starts with the chain's newest entries; older
	// history stays reachable through the account pages.
	feedMutations, err := c.feed.mutations(info.ID)
	if err != nil {
		return nil, err
	}

	mutations = append(mutations, feedMutations...)

	for _, m := range mutations {
		if err := c.put(ctx, m); err != nil {
			return nil, err
		}
	}

	cursor := &registry.Cursor{
		Block: report.CursorBlock, BlockTime: stats.MaxTime[info.Name], Batch: 0, Time: time.Now().UTC().Truncate(time.Second),
		Frozen: info.Frozen,
	}

	if err := registry.WriteCursor(ctx, i.st, info.ID, cursor); err != nil {
		return nil, err
	}

	report.object(fmt.Sprintf("v1/%d/cursor", info.ID), 0, 0, 0)
	report.Duration = time.Since(started)

	log.WithFields(logrus.Fields{
		"accounts": written.Load(),
		"events":   report.Events,
		"took":     report.Duration.Round(time.Second).String(),
	}).Info("chain imported")

	return report, nil
}

// put writes one mutation of the import. Everything the import writes is a
// whole object: the store is empty for this chain.
func (c *chainImport) put(ctx context.Context, m journal.Mutation) error {
	if m.Op != journal.OpReplace {
		return fmt.Errorf("importer: unexpected append to %s during an import", m.Key)
	}

	_, err := c.imp.st.Put(ctx, m.Key, m.Data,
		store.PutOptions{CacheControl: m.CacheControl, Public: m.Public})
	if err != nil {
		return fmt.Errorf("importer: write %s: %w", m.Key, err)
	}

	limits := c.imp.cfg.Limits
	c.report.object(m.Key, len(m.Data), limits.HeadTargetBytes, limits.HeadHardCapBytes)

	return nil
}

// writeAccount builds one account from its state, relations and events and
// writes its objects.
func (c *chainImport) writeAccount(ctx context.Context, job accountJob) error {
	file := account.New(c.info.ID, job.address, c.imp.cfg.Limits)

	if job.state != nil {
		for _, record := range job.state.records {
			file.Set(record)
		}

		for _, rel := range job.state.rels {
			rel.LatestActivity = job.activity.Of(rel.GetContract())
			file.AddRelation(rel)
		}
	}

	for _, event := range job.events {
		file.EmitEncoded(event)
	}

	result, err := file.Commit(0)
	if err != nil {
		return fmt.Errorf("importer: account %x: %w", job.address, err)
	}

	eventChunks := 0

	for _, m := range result.Mutations {
		if kindOfKey(m.Key) == KindEventChunk {
			eventChunks++
		}

		if err := c.put(ctx, m); err != nil {
			return err
		}
	}

	c.report.mu.Lock()
	c.report.AccountsByEventChunks[chunkClass(eventChunks)]++
	c.report.mu.Unlock()

	return nil
}
