package main

import (
	"encoding/json"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/inspect"
)

func newInspectCommand(log *logrus.Logger) *cobra.Command {
	var (
		configPath string
		events     int
		raw        bool
	)

	cmd := &cobra.Command{
		Use:   "inspect <chain> <address>|feed",
		Short: "Print one account of the store, or a chain's activity feed, as JSON",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()

			cfg, err := loadConfig(configPath)
			if err != nil {
				return err
			}

			info, err := chain.ByName(args[0])
			if err != nil {
				return err
			}

			encoder := json.NewEncoder(cmd.OutOrStdout())
			encoder.SetIndent("", "  ")

			if args[1] == "feed" {
				st, err := cfg.OpenStore(ctx, log)
				if err != nil {
					return err
				}

				view, err := inspect.Feed(ctx, st, info, events)
				if err != nil {
					return err
				}

				return encoder.Encode(view)
			}

			address, err := inspect.ParseAddress(args[1])
			if err != nil {
				return err
			}

			st, err := cfg.OpenStore(ctx, log)
			if err != nil {
				return err
			}

			view, err := inspect.Account(ctx, st, info, address, events, raw)
			if err != nil {
				return err
			}

			return encoder.Encode(view)
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "configuration file")
	cmd.Flags().IntVar(&events, "events", 10, "number of newest events to print")
	cmd.Flags().BoolVar(&raw, "raw", false, "also list the frames of the head")

	return cmd
}
