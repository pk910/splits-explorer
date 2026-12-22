package main

import (
	"errors"
	"fmt"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/verify"
)

// errUnexplained makes the command exit non-zero.
var errUnexplained = errors.New("store and chain differ in ways nothing explains")

// newVerifyChainCommand compares samples of a store with the chain.
func newVerifyChainCommand(log *logrus.Logger) *cobra.Command {
	var (
		configPath string
		chainName  string
		sample     int
		seed       uint64
	)

	cmd := &cobra.Command{
		Use:   "chain",
		Short: "Compare samples of a store with the chain",
		Long: "Draws splits from the chain's contract registry and accounts with balances from " +
			"its account files, and compares them with the chain at the latest block: the hash " +
			"of the stored recipients with SplitMain.getHash (v1) or the wallet's splitHash() " +
			"(v2), balances with SplitMain.getETHBalance / getERC20Balance and with the " +
			"warehouse's balanceOf. A value that changed after the store's cursor block is " +
			"expected to differ and is listed apart. The command reads only; its exit status " +
			"is non-zero if a difference stays unexplained.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()

			cfg, err := loadConfig(configPath)
			if err != nil {
				return err
			}

			info, err := chain.ByName(chainName)
			if err != nil {
				return err
			}

			st, err := cfg.OpenStore(ctx, log)
			if err != nil {
				return err
			}

			chainLog := log.WithField("chain", info.Name)

			contracts, client, err := connectChain(ctx, chainLog, cfg, info.Name)
			if err != nil {
				return fmt.Errorf("chain %s: %w", info.Name, err)
			}

			defer func() { _ = client.Stop() }()

			if err := chain.CheckChainID(ctx, client, contracts); err != nil {
				return fmt.Errorf("chain %s: %w", info.Name, err)
			}

			if !cmd.Flags().Changed("seed") {
				seed = uint64(time.Now().UnixNano())
			}

			opts := verify.ChainOptions{Sample: sample, Seed: seed}
			if entry := cfg.Chains[info.Name]; entry != nil {
				opts.MaxLogRange = entry.Fetcher.MaxLogRange
			}

			report, err := verify.Chain(ctx, chainLog, st, info, contracts, client, opts)
			if err != nil {
				return err
			}

			if err := report.Write(cmd.OutOrStdout()); err != nil {
				return err
			}

			if report.Unexplained() > 0 {
				return errUnexplained
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "configuration file")
	cmd.Flags().StringVar(&chainName, "chain", "", "chain to check, by its indexer name")
	cmd.Flags().IntVar(&sample, "sample", 200, "number of values compared per check")
	cmd.Flags().Uint64Var(&seed, "seed", 0, "seed of the sample; the report prints the one used")

	_ = cmd.MarkFlagRequired("chain")

	return cmd
}
