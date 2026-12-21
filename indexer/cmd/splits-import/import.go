package main

import (
	"fmt"
	"io"
	"os"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"

	"github.com/pk910/splits-explorer/indexer/dump/importer"
)

func newImportCommand(log *logrus.Logger) *cobra.Command {
	var (
		configPath string
		chains     []string
		inputPath  string
		reuseSplit bool
		keepWork   bool
		cursors    bool
		feedOnly   bool
		reportPath string
	)

	cmd := &cobra.Command{
		Use:   "import",
		Short: "Import the Splits dump (the output of pg_restore -a -f -) into the store",
		Long: "Reads COPY text from standard input or --input and writes account heads, " +
			"sealed chunks, registries, cursors and the manifest.\n\n" +
			"  pg_restore -a -f - splits-indexer.dump | splits-import import --config c.yaml",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()

			cfg, err := loadConfig(configPath)
			if err != nil {
				return err
			}

			policy, err := cfg.Events.Policy()
			if err != nil {
				return err
			}

			importCfg := cfg.Import
			importCfg.Chains = chains
			importCfg.Limits = cfg.Format
			importCfg.Events = policy
			importCfg.KeepWork = importCfg.KeepWork || keepWork
			importCfg.CursorsOnly = cursors
			importCfg.FeedOnly = feedOnly

			var input io.Reader

			switch {
			case reuseSplit:
			case inputPath != "":
				file, err := os.Open(inputPath)
				if err != nil {
					return fmt.Errorf("open input: %w", err)
				}

				defer func() { _ = file.Close() }()

				input = file
			default:
				input = os.Stdin
			}

			st, err := cfg.OpenStore(ctx, log)
			if err != nil {
				return err
			}

			report, err := importer.New(log, &importCfg, st).Run(ctx, input)
			if err != nil {
				return err
			}

			if cursors || feedOnly {
				return nil
			}

			if err := report.WriteText(cmd.OutOrStdout()); err != nil {
				return err
			}

			if reportPath != "" {
				if err := writeReport(reportPath, report); err != nil {
					return err
				}
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "configuration file")
	cmd.Flags().StringArrayVar(&chains, "chain", nil, "import only this chain (repeatable)")
	cmd.Flags().StringVar(&inputPath, "input", "", "read the COPY text from this file instead of standard input")
	cmd.Flags().BoolVar(&reuseSplit, "reuse-split", false,
		"skip the first pass and reuse the table files of an earlier run that kept its work directory")
	cmd.Flags().BoolVar(&keepWork, "keep-work", false, "keep the work directory after the import")
	cmd.Flags().BoolVar(&cursors, "cursors-only", false,
		"rewrite only the cursors of an existing import from the dump (block and blockTime)")
	cmd.Flags().BoolVar(&feedOnly, "feed-only", false,
		"write only the activity feeds of an existing import from the dump (newest 5,000 entries per chain)")
	cmd.Flags().StringVar(&reportPath, "report", "", "also write the report to this path (.txt and .json)")

	return cmd
}
