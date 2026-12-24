package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/engine"
	"github.com/pk910/splits-explorer/indexer/hints"
	"github.com/pk910/splits-explorer/indexer/prices"
	"github.com/pk910/splits-explorer/indexer/rpc"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
)

func init() {
	commands = append(commands, newRunCommand)
}

// defaultCacheBytes is the size of the local cache if the configuration
// names a directory for it but no size.
const defaultCacheBytes = 2 << 30

func newRunCommand(log *logrus.Logger) *cobra.Command {
	var (
		configPath string
		chains     []string
		untilBlock []string
	)

	cmd := &cobra.Command{
		Use:   "run",
		Short: "Follow the chains and write what happens into the store",
		Long: "Indexes the chains of the configuration from where their cursor stands, using " +
			"finalized blocks only, and keeps the status and the feed over all chains up to " +
			"date. SIGTERM finishes the commit in progress and exits. A chain whose endpoints " +
			"fail keeps trying on its own and does not hold up the others; the process ends " +
			"by itself only when the configuration is wrong.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()

			// A line before anything that can take time: a start that
			// prints nothing looks like one that hangs.
			log.WithFields(logrus.Fields{"version": version, "config": configPath}).Info("splits-indexer starting")

			cfg, err := loadConfig(configPath)
			if err != nil {
				return err
			}

			loop := cfg.Indexer.WithDefaults()

			if loop.UntilBlock, err = parseUntilBlocks(loop.UntilBlock, untilBlock); err != nil {
				return err
			}

			log.WithField("store", cfg.Store.Type).Info("opening the store")

			st, err := cfg.OpenStore(ctx, log)
			if err != nil {
				return err
			}

			if err := store.CheckWritable(ctx, st); err != nil {
				return err
			}

			// A batch reads the files it changes. With the cache it reads
			// the bucket only for those this process has not seen.
			var cache cacheStats

			if cfg.CacheDir != "" {
				maxBytes := cfg.CacheMaxBytes
				if maxBytes <= 0 {
					maxBytes = defaultCacheBytes
				}

				log.WithField("dir", cfg.CacheDir).Info("reading the local cache")

				started := time.Now()

				cached, err := store.NewCached(ctx, st, cfg.CacheDir, maxBytes, engine.Cacheable)
				if err != nil {
					return err
				}

				st, cache = cached, cached

				objects, size := cached.Stats()
				log.WithFields(logrus.Fields{
					"objects": objects, "bytes": size, "took": time.Since(started).Round(time.Millisecond).String(),
				}).Info("local cache read")
			}

			statsInterval := defaultStatsInterval
			if cfg.StatsInterval != nil {
				statsInterval = *cfg.StatsInterval
			}

			if statsInterval < 0 {
				return fmt.Errorf("statsInterval must not be negative, is %s", statsInterval)
			}

			names, err := selectRunChains(cfg, chains)
			if err != nil {
				return err
			}

			clients := make([]rpc.Client, 0, len(names))

			defer func() {
				for _, client := range clients {
					_ = client.Stop()
				}
			}()

			targets := make([]engine.Chain, 0, len(names))
			endpoints := make(map[string]rpc.StatsReader, len(names))

			for _, name := range names {
				target, client, err := buildChain(ctx, log, cfg, name)
				if err != nil {
					return fmt.Errorf("chain %s: %w", name, err)
				}

				clients = append(clients, client)
				targets = append(targets, *target)

				if reader, ok := client.(rpc.StatsReader); ok {
					endpoints[name] = reader
				}
			}

			// The reports of held tokens are a loop of their own too; the
			// chains only take what it has checked.
			var hintLoop *hints.Service

			hintsDone := make(chan struct{})

			if cfg.Hints.Enabled {
				if cfg.Hints.Token, err = cfg.secret(hints.TokenEnv); err != nil {
					return err
				}

				infos := make([]chain.Info, 0, len(targets))
				for i := range targets {
					infos = append(infos, targets[i].Info)
				}

				if hintLoop, err = hints.New(log, cfg.Hints, st, infos); err != nil {
					return err
				}

				for i := range targets {
					targets[i].Hints = hintLoop
				}

				go func() {
					defer close(hintsDone)

					hintLoop.Run(ctx)
				}()
			} else {
				close(hintsDone)
			}

			go syncOtherTokenLists(ctx, log, st, targets)

			log.WithField("chains", len(targets)).Info("starting the chains")

			service := engine.NewService(log, loop, st, targets, newHandlers)

			// The prices are a loop of their own: nothing of the chains waits
			// for it, and it ends with the same signal.
			var priceLoop *prices.Service

			pricesDone := make(chan struct{})

			if cfg.Prices.Enabled {
				infos := make([]chain.Info, 0, len(targets))
				for i := range targets {
					infos = append(infos, targets[i].Info)
				}

				if priceLoop, err = prices.New(log, cfg.Prices, st, infos); err != nil {
					return err
				}

				go func() {
					defer close(pricesDone)

					priceLoop.Run(ctx)
				}()
			} else {
				close(pricesDone)
			}

			// The status says who writes it and how the loops beside the
			// chains are getting on.
			if reporter, ok := service.(engine.StatusParts); ok {
				started := uint64(time.Now().Unix())

				reporter.SetStatusParts(func() status.Parts {
					return statusParts(started, cache, priceLoop, hintLoop)
				})
			}

			if err := service.Start(ctx); err != nil {
				return err
			}

			if chains, ok := service.(engine.StatsReader); ok && statsInterval > 0 {
				statsCtx, stopStats := context.WithCancel(ctx)
				defer stopStats()

				reporter := newStatsReporter(log, statsInterval, endpoints, chains, cache)
				reporter.bucket = store.S3Of(st)
				if priceLoop != nil {
					reporter.prices = priceLoop
				}

				if hintLoop != nil {
					reporter.hints = hintLoop
				}

				go reporter.run(statsCtx)
			}

			// Start's context ends on SIGTERM, which stops the service like
			// Stop does; Wait returns once every chain has finished its
			// commit.
			err = service.Wait()

			<-pricesDone
			<-hintsDone

			return err
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "configuration file")
	cmd.Flags().StringArrayVar(&chains, "chain", nil, "index only this chain (repeatable)")
	cmd.Flags().StringArrayVar(&untilBlock, "until-block", nil,
		"stop a chain after this block, as <chain>=<block> (repeatable)")

	return cmd
}

// statusParts returns the parts of the status that are not about a chain,
// each only if the process has it.
func statusParts(started uint64, cache cacheStats, priceLoop *prices.Service, hintLoop *hints.Service) status.Parts {
	parts := status.Parts{Indexer: &status.Indexer{Version: version, Started: started}}

	if cache != nil {
		parts.Cache = &status.Cache{WriteFailures: cache.WriteFailures()}
	}

	if priceLoop != nil {
		now := priceLoop.Stats()
		parts.Prices = &status.Prices{
			Time: now.LastRound, DefiLlama: now.LastDefiLlama,
			DexScreener: now.LastDexScreener, CoinGecko: now.LastCoinGecko,
		}
	}

	if hintLoop != nil {
		now := hintLoop.Stats()
		parts.Hints = &status.Hints{
			Pulled: now.LastPull, Checked: now.LastCheck, Pending: now.Pending, Waiting: now.Waiting,
		}
	}

	return parts
}

// syncOtherTokenLists writes the public token lists of the chains the store
// holds and this process does not index: nothing else would.
func syncOtherTokenLists(ctx context.Context, log logrus.FieldLogger, st store.Store, own []engine.Chain) {
	indexed := make(map[uint64]bool, len(own))
	for i := range own {
		indexed[own[i].Info.ID] = true
	}

	for _, info := range chain.All() {
		if indexed[info.ID] || ctx.Err() != nil {
			continue
		}

		var native chain.NativeToken

		// A chain without a configuration has no native token to list.
		if contracts, err := chain.LoadConfig(info.Name); err == nil {
			native = contracts.NativeToken
		}

		if err := engine.SyncTokenList(ctx, st, info.ID, native); err != nil {
			log.WithError(err).WithField("chain", info.Name).Warn("could not write the list of the chain's tokens")
		}
	}
}

// parseUntilBlocks adds the --until-block flags to the blocks of the
// configuration file.
func parseUntilBlocks(base map[string]uint64, flags []string) (map[string]uint64, error) {
	out := make(map[string]uint64, len(base)+len(flags))
	for name, block := range base {
		out[name] = block
	}

	for _, flag := range flags {
		name, value, ok := strings.Cut(flag, "=")
		if !ok {
			return nil, fmt.Errorf("--until-block %q is not <chain>=<block>", flag)
		}

		if _, err := chain.ByName(name); err != nil {
			return nil, err
		}

		block, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("--until-block %q: block is not a number", flag)
		}

		out[name] = block
	}

	return out, nil
}

// selectRunChains returns the chains to index: those of the configuration,
// or the subset named on the command line.
func selectRunChains(cfg *Config, wanted []string) ([]string, error) {
	names := make([]string, 0, len(cfg.Chains))

	if len(wanted) == 0 {
		for name := range cfg.Chains {
			names = append(names, name)
		}
	}

	for _, name := range wanted {
		if _, ok := cfg.Chains[name]; !ok {
			return nil, fmt.Errorf("chain %q is not in the configuration", name)
		}

		names = append(names, name)
	}

	if len(names) == 0 {
		return nil, errors.New("the configuration lists no chain to index")
	}

	sort.Strings(names)

	return names, nil
}

// connectChain loads the fixed contracts of one chain and starts its RPC
// client. No request is sent: whether the endpoints serve the chain is for
// the caller to check. The caller stops the client.
func connectChain(
	ctx context.Context,
	log logrus.FieldLogger,
	cfg *Config,
	name string,
) (*chain.Config, rpc.Client, error) {
	// Only the chains with a configuration can be indexed; the others are
	// imported once and stay frozen.
	contracts, err := chain.LoadConfig(name)
	if err != nil {
		return nil, nil, err
	}

	rpcCfg := rpc.Config{}
	if entry := cfg.Chains[name]; entry != nil {
		rpcCfg = entry.RPC
	}

	if rpcCfg.Endpoints, err = cfg.endpoints(name); err != nil {
		return nil, nil, err
	}

	client, err := rpc.NewClient(log, &rpcCfg)
	if err != nil {
		return nil, nil, err
	}

	if err := client.Start(ctx); err != nil {
		return nil, nil, err
	}

	return contracts, client, nil
}

// buildChain connects one chain: its RPC client, log fetcher, head reader
// and caller.
func buildChain(ctx context.Context, log logrus.FieldLogger, cfg *Config, name string) (*engine.Chain, rpc.Client, error) {
	info, err := chain.ByName(name)
	if err != nil {
		return nil, nil, err
	}

	var (
		fetcherCfg   chain.FetcherConfig
		pollInterval time.Duration
	)

	if entry := cfg.Chains[name]; entry != nil {
		fetcherCfg = entry.Fetcher
		pollInterval = entry.PollInterval
	}

	if pollInterval < 0 {
		return nil, nil, fmt.Errorf("pollInterval must not be negative, is %s", pollInterval)
	}

	chainLog := log.WithField("chain", name)

	contracts, client, err := connectChain(ctx, chainLog, cfg, name)
	if err != nil {
		return nil, nil, err
	}

	var source chain.LogSource = client

	if cfg.LogCacheDir != "" {
		if source, err = chain.NewCachedLogSource(filepath.Join(cfg.LogCacheDir, name), client); err != nil {
			_ = client.Stop()

			return nil, nil, err
		}
	}

	fetcher, err := chain.NewLogFetcher(chainLog, source, contracts, newDiscoverer(contracts), &fetcherCfg)
	if err != nil {
		_ = client.Stop()

		return nil, nil, err
	}

	head, err := chain.NewHeadReader(client, contracts.Finality)
	if err != nil {
		_ = client.Stop()

		return nil, nil, err
	}

	// The head reader has the time of the finalized block it returned: the
	// cursor of a chain at the head needs no request for it.
	known, _ := head.(chain.KnownBlockTimes)

	return &engine.Chain{
		Info:      info,
		Contracts: contracts,
		// A chain whose endpoints are down at the start is not a reason
		// to end the process: its loop checks them until they answer.
		Check: func(ctx context.Context) error {
			return chain.CheckChainID(ctx, client, contracts)
		},
		PollInterval: pollInterval,
		Native:       contracts.NativeToken,
		Fetcher:      fetcher,
		Head:         head,
		Caller:       chain.NewCaller(client),
		Receipts:     chain.NewReceiptReader(client),
		Inputs:       chain.NewTransactionReader(client),
		BlockTimes:   chain.NewBlockTimeReader(client, known),
		StartBlock:   contracts.FirstBlock(),
	}, client, nil
}
