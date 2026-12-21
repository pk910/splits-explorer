package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"

	"github.com/pk910/splits-explorer/indexer/dump/verify"
)

func newVerifyCommand(log *logrus.Logger) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Check a store against the dump",
	}

	cmd.AddCommand(newVerifyDumpCommand(log))

	return cmd
}

// errVerifyFailed makes the process exit non-zero after the result was
// printed.
var errVerifyFailed = errors.New("the store does not match the dump")

func newVerifyDumpCommand(log *logrus.Logger) *cobra.Command {
	var (
		configPath string
		chains     []string
		inputPath  string
		resultPath string
		workers    int
	)

	cmd := &cobra.Command{
		Use:   "dump",
		Short: "Compare the store with the dump on what the storage format keeps",
		Long: "Reads the store, then the COPY text of the dump from standard input or --input, " +
			"and compares them chain by chain: accounts, contract settings, members and what " +
			"they earned, token totals, current roles and the number of events per address and kind.\n\n" +
			"  pg_restore -a -f - splits-indexer.dump | splits-import verify dump --config c.yaml",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()

			cfg, err := loadConfig(configPath)
			if err != nil {
				return err
			}

			var input io.Reader = os.Stdin

			if inputPath != "" {
				file, err := os.Open(inputPath)
				if err != nil {
					return fmt.Errorf("open input: %w", err)
				}

				defer func() { _ = file.Close() }()

				input = file
			}

			st, err := cfg.OpenStore(ctx, log)
			if err != nil {
				return err
			}

			verifier := verify.New(log, &verify.Config{Chains: chains, Workers: workers}, st)

			result, err := verifier.Dump(ctx, input)
			if err != nil {
				return err
			}

			if err := result.WriteText(cmd.OutOrStdout()); err != nil {
				return err
			}

			if resultPath != "" {
				encoded, err := json.MarshalIndent(result, "", "  ")
				if err != nil {
					return fmt.Errorf("encode result: %w", err)
				}

				if err := os.WriteFile(resultPath, encoded, 0o644); err != nil {
					return fmt.Errorf("write result: %w", err)
				}
			}

			if !result.OK() {
				return errVerifyFailed
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "configuration file")
	cmd.Flags().StringArrayVar(&chains, "chain", nil, "verify only this chain (repeatable)")
	cmd.Flags().StringVar(&inputPath, "input", "", "read the COPY text from this file instead of standard input")
	cmd.Flags().StringVar(&resultPath, "result", "", "also write the result as JSON to this path")
	cmd.Flags().IntVar(&workers, "workers", 0, "addresses read in parallel (default 64)")

	return cmd
}
