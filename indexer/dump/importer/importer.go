package importer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"

	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/catalog"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/status"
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
	// warehouse is the address of the warehouse, which is the same on
	// every chain.
	warehouse []byte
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

// imported is a chain after its import: what the files over all chains need
// of it.
type imported struct {
	info   chain.Info
	feed   *ledger.Feed
	tokens ledger.TokenSource
	entry  status.Chain
}

func (i *importer) Run(ctx context.Context, input io.Reader) (*Report, error) {
	report := &Report{Started: time.Now(), Shared: make(map[string]*KindStats, 2)}

	if i.cfg.WorkDir == "" {
		return nil, errors.New("importer: no work directory configured")
	}

	if err := os.MkdirAll(i.cfg.WorkDir, 0o755); err != nil {
		return nil, fmt.Errorf("importer: create work directory: %w", err)
	}

	if err := store.CheckWritable(ctx, i.st); err != nil {
		return nil, err
	}

	if err := i.findWarehouse(); err != nil {
		return nil, err
	}

	var (
		stats *splitStats
		err   error
	)

	if input != nil {
		i.log.Info("pass 1: splitting the dump by chain and table")

		if stats, err = splitDump(ctx, input, i.cfg.WorkDir); err != nil {
			return nil, err
		}
	} else {
		if stats, err = loadSplit(i.cfg.WorkDir); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrNoSplit, err)
		}

		i.log.Info("pass 1 skipped: reusing the table files in the work directory")
	}

	report.Split = time.Since(report.Started)
	report.RowsInDump = stats.Total
	i.log.WithFields(logrus.Fields{"rows": stats.Total, "chains": len(stats.Rows)}).
		Info("dump split")

	chains, err := i.selectChains(stats)
	if err != nil {
		return nil, err
	}

	done := make([]*imported, 0, len(chains))

	for _, info := range chains {
		chainReport, result, err := i.importChain(ctx, info, stats)
		if err != nil {
			return nil, fmt.Errorf("importer: chain %s: %w", info.Name, err)
		}

		report.Chains = append(report.Chains, chainReport)
		done = append(done, result)

		if !i.cfg.KeepWork {
			if err := os.RemoveAll(filepath.Join(i.cfg.WorkDir, info.Name)); err != nil {
				return nil, fmt.Errorf("importer: remove work files: %w", err)
			}
		}
	}

	if err := i.writeShared(ctx, done, report); err != nil {
		return nil, err
	}

	if !i.cfg.KeepWork {
		if err := os.RemoveAll(i.cfg.WorkDir); err != nil {
			return nil, fmt.Errorf("importer: remove work directory: %w", err)
		}
	}

	report.Duration = time.Since(report.Started)

	return report, nil
}

// write stores one file. What browsers read is public and says how long it
// may be cached: a file that is never written again for good, the status
// for the shortest time. The indexer's own state is neither.
func (i *importer) write(ctx context.Context, key string, body []byte, sealed bool) error {
	opts := store.PutOptions{Public: !files.IsPrivate(key)}

	switch {
	case !opts.Public:
	case sealed:
		opts.CacheControl = store.CacheSealed
	case key == files.StatusKey:
		opts.CacheControl = store.CacheStatus
	default:
		opts.CacheControl = store.CacheFile
	}

	if _, err := i.st.Put(ctx, key, body, opts); err != nil {
		return fmt.Errorf("importer: write %s: %w", key, err)
	}

	return nil
}

// findWarehouse takes the address of the warehouse from the chain
// configurations, which must agree on it.
func (i *importer) findWarehouse() error {
	names, err := chain.ConfigNames()
	if err != nil {
		return err
	}

	for _, name := range names {
		cfg, err := chain.LoadConfig(name)
		if err != nil {
			return err
		}

		address, _, ok := cfg.Address(chain.SourceSplitsWarehouse)
		if !ok {
			continue
		}

		if i.warehouse != nil && !bytes.Equal(i.warehouse, address) {
			return fmt.Errorf("importer: chain %s has its warehouse at another address than the others", name)
		}

		i.warehouse = address
	}

	return nil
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
// journals in the store.
var ErrJournalsPresent = errors.New("importer: the store already holds journals for this chain")

var errStopListing = errors.New("stop listing")

// checkNoJournals refuses to import a chain over a store in which the chain
// was already indexed. The import sets the cursor to batch 0; the indexer
// would then find the journal of an earlier batch 1 and apply it to the
// imported files. Import into an empty store, or remove the chain's files
// first.
func (i *importer) checkNoJournals(ctx context.Context, info chain.Info) error {
	prefix := files.PrivatePrefix(info.ID) + "j/"

	err := i.st.List(ctx, prefix, func(string) error { return errStopListing })
	if errors.Is(err, errStopListing) {
		return fmt.Errorf("%w (%s)", ErrJournalsPresent, prefix)
	}

	return err
}

func (i *importer) importChain(
	ctx context.Context,
	info chain.Info,
	stats *splitStats,
) (*ChainReport, *imported, error) {
	started := time.Now()
	log := i.log.WithField("chain", info.Name)
	report := newChainReport(info.Name, info.ID)
	report.Frozen = info.Frozen
	report.CursorBlock = stats.MaxBlock[info.Name]
	report.CursorTime = stats.MaxTime[info.Name]

	c := newChainImport(i, info, report)

	if err := i.checkNoJournals(ctx, info); err != nil {
		return nil, nil, err
	}

	// A chain the indexer follows has a configuration that names the two
	// contracts balances are kept in.
	if cfg, err := chain.LoadConfig(info.Name); err == nil {
		c.splitMain, _, _ = cfg.Address(chain.SourceSplitMain)
		c.warehouse, _, _ = cfg.Address(chain.SourceSplitsWarehouse)
	}

	if count := stats.Rows[info.Name][tableTransactions]; count > 0 {
		report.RowsRead[tableTransactions] = count
		report.skip(tableTransactions, reasonNotImported, count)
	}

	log.Info("pass 2: loading state tables")

	// The chain's own currency is the token at the zero address. The dump's
	// tokens table has no symbol for it.
	symbol, decimals := nativeToken(info.Name)
	c.catalog.SetNative(symbol, decimals)

	if err := c.loadState(ctx); err != nil {
		return nil, nil, err
	}

	c.tokens[string(make([]byte, 20))] = catalog.NativeToken(symbol, decimals)

	report.Timings.State = time.Since(started)

	log.WithField("addresses", len(c.addresses)).Info("pass 2: joining events and writing addresses")

	c.feedSort = newSorter(c.dir, "feed", i.cfg.SortMemoryBytes)

	defer c.feedSort.Close()

	if err := c.writeAddresses(ctx, log); err != nil {
		return nil, nil, err
	}

	// The second pass must have seen every row the first pass counted.
	for table, count := range stats.Rows[info.Name] {
		if report.RowsRead[table] != count {
			return nil, nil, fmt.Errorf("table %s: first pass counted %d rows, second pass read %d",
				table, count, report.RowsRead[table])
		}
	}

	report.Timings.Addresses = time.Since(started) - report.Timings.State

	feedStarted := time.Now()

	feed, err := c.writeFeed(ctx)
	if err != nil {
		return nil, nil, err
	}

	outputs, err := c.catalog.Files()
	if err != nil {
		return nil, nil, err
	}

	for n := range outputs {
		if err := c.put(ctx, &outputs[n]); err != nil {
			return nil, nil, err
		}
	}

	now := uint64(time.Now().Unix())

	cursor, err := status.EncodeCursor(&status.Cursor{
		Block: report.CursorBlock, BlockTime: report.CursorTime, Batch: 0, Time: now,
		Frozen: info.Frozen, Catalog: c.catalog.Size(),
	})
	if err != nil {
		return nil, nil, err
	}

	key := files.CursorKey(info.ID)

	// The cursor is written last: it says that the files of the chain are
	// complete.
	if err := i.write(ctx, key, cursor, false); err != nil {
		return nil, nil, err
	}

	report.file(nameCursor, key, len(cursor), 0)
	report.Timings.Feed = time.Since(feedStarted)
	report.Timings.Total = time.Since(started)

	log.WithFields(logrus.Fields{
		"addresses": report.Addresses,
		"lines":     report.Lines,
		"files":     report.Objects,
		"took":      report.Timings.Total.Round(time.Second).String(),
	}).Info("chain imported")

	return report, &imported{
		info: info, feed: feed, tokens: c.tokens,
		entry: status.Chain{
			ID: info.ID, Name: info.Name, Block: report.CursorBlock, BlockTime: report.CursorTime,
			CommitTime: now, Frozen: info.Frozen,
		},
	}, nil
}

// writeAddresses joins the events of the chain and writes the files of
// every address: first those that have events, as the join hands them over,
// then the rest.
func (c *chainImport) writeAddresses(ctx context.Context, log logrus.FieldLogger) error {
	var written atomic.Int64

	group, groupCtx := errgroup.WithContext(ctx)
	jobs := make(chan *accountJob, c.imp.cfg.Workers*2)

	for range c.imp.cfg.Workers {
		group.Go(func() error {
			for job := range jobs {
				if err := c.writeAccount(groupCtx, job); err != nil {
					return err
				}

				if n := written.Add(1); n%20000 == 0 {
					log.WithField("addresses", n).Info("addresses written")
				}
			}

			return nil
		})
	}

	send := func(job *accountJob) error {
		select {
		case jobs <- job:
			return nil
		case <-groupCtx.Done():
			return groupCtx.Err()
		}
	}

	produce := func() error {
		seen := make(map[string]struct{}, len(c.addresses))

		err := c.importEvents(groupCtx, func(address []byte, events []*activity.Event) error {
			seen[string(address)] = struct{}{}

			return send(&accountJob{address: address, events: events})
		})
		if err != nil {
			return err
		}

		rest := make([]string, 0, len(c.addresses))

		for address := range c.addresses {
			if _, ok := seen[address]; !ok {
				rest = append(rest, address)
			}
		}

		sort.Strings(rest)

		for _, address := range rest {
			if err := send(&accountJob{address: []byte(address)}); err != nil {
				return err
			}
		}

		return nil
	}

	produceErr := produce()

	close(jobs)

	if err := group.Wait(); err != nil {
		return err
	}

	if produceErr != nil {
		return produceErr
	}

	c.report.Addresses = written.Load()

	return nil
}

// reader reads files of a store.
type reader struct {
	st store.Store
}

var _ ledger.Reader = reader{}

func (r reader) Read(ctx context.Context, key string) ([]byte, bool, error) {
	data, _, err := r.st.Get(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return nil, false, nil
	}

	if err != nil {
		return nil, false, err
	}

	return data, true, nil
}

// catalogTokens is the token source of a chain that was imported by an
// earlier run: its catalog.
type catalogTokens struct {
	catalog *catalog.Catalog
}

func (t catalogTokens) Token(_ context.Context, address []byte) (*splitspb.Token, error) {
	token, _ := t.catalog.Token(address)

	return token, nil
}

// earlier returns the chains the store holds from earlier runs, as far as
// this run did not import them again.
func (i *importer) earlier(ctx context.Context, done []*imported) ([]*imported, error) {
	data, _, err := i.st.Get(ctx, files.StatusKey)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("importer: read %s: %w", files.StatusKey, err)
	}

	stored, err := status.Decode(data)
	if err != nil {
		return nil, err
	}

	fresh := make(map[uint64]bool, len(done))
	for _, item := range done {
		fresh[item.info.ID] = true
	}

	source := reader{st: i.st}
	out := make([]*imported, 0, len(stored.Chains))

	for _, entry := range stored.Chains {
		if fresh[entry.ID] {
			continue
		}

		raw, found, err := source.Read(ctx, files.CursorKey(entry.ID))
		if err != nil || !found {
			return nil, fmt.Errorf("importer: cursor of chain %s: found %t: %w", entry.Name, found, err)
		}

		cursor, err := status.DecodeCursor(raw)
		if err != nil {
			return nil, err
		}

		known, err := catalog.Load(ctx, source, entry.ID, cursor.Catalog)
		if err != nil {
			return nil, err
		}

		known.SetNative(nativeToken(entry.Name))

		feed, err := ledger.LoadFeed(ctx, source, entry.ID)
		if err != nil {
			return nil, err
		}

		out = append(out, &imported{
			info: chain.Info{ID: entry.ID, Name: entry.Name, Frozen: entry.Frozen},
			feed: feed, tokens: catalogTokens{catalog: known}, entry: entry,
		})
	}

	return out, nil
}

// writeShared writes the files that belong to no chain: the feed over all
// chains and the status. Chains an earlier run imported stay in both.
func (i *importer) writeShared(ctx context.Context, done []*imported, report *Report) error {
	kept, err := i.earlier(ctx, done)
	if err != nil {
		return err
	}

	all := append(append([]*imported(nil), done...), kept...)
	sort.Slice(all, func(a, b int) bool { return all[a].info.ID < all[b].info.ID })

	feeds := make([]*ledger.Feed, 0, len(all))
	sources := make(map[uint64]ledger.TokenSource, len(all))
	entries := make([]status.Chain, 0, len(all))

	for _, item := range all {
		entries = append(entries, item.entry)

		// Testnets stay out of the feed over all chains.
		if chain.IsTestnet(item.info.ID) {
			continue
		}

		feeds = append(feeds, item.feed)
		sources[item.info.ID] = item.tokens
	}

	var mu sync.Mutex

	count := func(name, key string, size int) {
		mu.Lock()
		defer mu.Unlock()

		stats := report.Shared[name]
		if stats == nil {
			stats = &KindStats{}
			report.Shared[name] = stats
		}

		stats.add(key, size, 0)
	}

	feed, err := ledger.GlobalFeed(ctx, feeds, func(id uint64) ledger.TokenSource { return sources[id] })
	if err != nil {
		return err
	}

	if err := i.write(ctx, feed.Key, feed.Body, false); err != nil {
		return err
	}

	count(feedKind, feed.Key, len(feed.Body))

	encoded, err := status.Encode(entries)
	if err != nil {
		return err
	}

	if err := i.write(ctx, files.StatusKey, encoded, false); err != nil {
		return err
	}

	count(nameStatus, files.StatusKey, len(encoded))

	return nil
}

// nativeToken returns symbol and decimals of a chain's own currency: what
// the chain's configuration says, and ether for the chains of the dump the
// indexer has no configuration for, which are all chains of ether.
func nativeToken(name string) (symbol string, decimals uint8) {
	if cfg, err := chain.LoadConfig(name); err == nil && cfg.NativeToken.Symbol != "" {
		return cfg.NativeToken.Symbol, cfg.NativeToken.Decimals
	}

	return "ETH", 18
}
