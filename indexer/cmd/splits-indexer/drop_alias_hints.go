package main

import (
	"encoding/hex"
	"fmt"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/engine"
	"github.com/pk910/splits-explorer/indexer/store"
)

func init() {
	commands = append(commands, newDropAliasHintsCommand)
}

func newDropAliasHintsCommand(log *logrus.Logger) *cobra.Command {
	var (
		configPath string
		chains     []string
		apply      bool
	)

	cmd := &cobra.Command{
		Use:   "drop-alias-hints",
		Short: "Take back tokens listed on a report that are the native currency under another address",
		Long: "Some chains have a contract that shows an account's native balance as the balance " +
			"of a token. Such an address is no token a contract holds; reports naming one are " +
			"refused, but one that was listed before the indexer knew the address stays listed. " +
			"This command looks at every contract of the chains given, or of every mainnet chain " +
			"of the configuration that has such an address, and takes those listings back: the " +
			"hinted total leaves the contract's files, nothing else changes.\n\n" +
			"Without --apply it only prints what it would take back; it then reads the store " +
			"directly and needs no local cache. With --apply it writes files of a chain outside " +
			"a batch: stop the indexer first, and run it with the indexer's configuration and " +
			"its cache directory writable, so that the cache holds what was written.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()

			cfg, err := loadConfig(configPath)
			if err != nil {
				return err
			}

			names, err := selectRunChains(cfg, chains)
			if err != nil {
				return err
			}

			st, err := cfg.OpenStore(ctx, log)
			if err != nil {
				return err
			}

			// Only what is written has to pass through the indexer's local
			// cache; printing needs none, and works where the cache
			// cannot be written.
			if cfg.CacheDir != "" && apply {
				maxBytes := cfg.CacheMaxBytes
				if maxBytes <= 0 {
					maxBytes = defaultCacheBytes
				}

				if st, err = store.NewCached(ctx, st, cfg.CacheDir, maxBytes, engine.Cacheable); err != nil {
					return err
				}
			}

			out := cmd.OutOrStdout()

			for _, name := range names {
				info, err := chain.ByName(name)
				if err != nil {
					return err
				}

				// Without a contract of the kind nothing can have been
				// listed: the warehouse's id answers no balance.
				if len(info.NativeAliases) == 0 && len(chains) == 0 {
					continue
				}

				var native chain.NativeToken

				if contracts, err := chain.LoadConfig(name); err == nil {
					native = contracts.NativeToken
				}

				found, err := engine.DropNativeAliasHints(ctx, st, info, native, apply)
				if err != nil {
					return fmt.Errorf("chain %s: %w", name, err)
				}

				verb := "would take back"
				if apply {
					verb = "took back"
				}

				_, _ = fmt.Fprintf(out, "%s: %d contracts read, %s %d listings, %d reports forgotten\n",
					name, found.Contracts, verb, len(found.Dropped), found.Forgotten)

				for _, dropped := range found.Dropped {
					_, _ = fmt.Fprintf(out, "  contract 0x%s token 0x%s\n",
						hex.EncodeToString(dropped.Contract), hex.EncodeToString(dropped.Token))
				}
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "configuration file")
	cmd.Flags().StringArrayVar(&chains, "chain", nil, "look at this chain only (repeatable)")
	cmd.Flags().BoolVar(&apply, "apply", false, "write the changes; without it they are only printed")

	return cmd
}
