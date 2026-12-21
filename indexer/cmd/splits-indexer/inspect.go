package main

import (
	"encoding/json"
	"strconv"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/inspect"
)

func init() {
	commands = append(commands, newInspectCommand)
}

// chainID resolves a chain given on the command line: its name, or its id
// for a chain this binary has no name for.
func chainID(arg string) (uint64, error) {
	if id, err := strconv.ParseUint(arg, 10, 64); err == nil {
		return id, nil
	}

	info, err := chain.ByName(arg)
	if err != nil {
		return 0, err
	}

	return info.ID, nil
}

func newInspectCommand(log *logrus.Logger) *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use: "inspect <key> | status | feed | <chain> feed [n] | <chain> cursor | " +
			"<chain> <address> [ei | e|d|m|r|t <n>]",
		Short: "Print one file of the store as JSON",
		Long: "Reads one file of the store and prints the message it holds as JSON, with the " +
			"kind its header names and its stored size.\n\n" +
			"  inspect v1/100/x/contracts/0      any file, by its key\n" +
			"  inspect status                    the status of all chains\n" +
			"  inspect feed                      the feed over all chains\n" +
			"  inspect xdai feed                 a chain's feed; with a number, that chunk\n" +
			"  inspect xdai cursor               a chain's cursor\n" +
			"  inspect xdai 0xab..cd             the head of an address\n" +
			"  inspect xdai 0xab..cd ei          the index of its activity chunks\n" +
			"  inspect xdai 0xab..cd e 3         activity chunk 3; likewise d (the detail of\n" +
			"                                    an event), m (members page), r (relations\n" +
			"                                    chunk), t (totals page)\n\n" +
			"A chain is given by its name or its id. In a folder store the file of key K is " +
			"<path>/K.obj.",
		Args: cobra.RangeArgs(1, 4),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()

			key, err := inspect.Key(args, chainID)
			if err != nil {
				return err
			}

			cfg, err := loadConfig(configPath)
			if err != nil {
				return err
			}

			st, err := cfg.OpenStore(ctx, log)
			if err != nil {
				return err
			}

			view, err := inspect.File(ctx, st, key)
			if err != nil {
				return err
			}

			encoder := json.NewEncoder(cmd.OutOrStdout())
			encoder.SetIndent("", "  ")

			return encoder.Encode(view)
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "configuration file")

	return cmd
}
