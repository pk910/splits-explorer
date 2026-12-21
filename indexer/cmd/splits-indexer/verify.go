package main

import (
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
)

func init() {
	commands = append(commands, newVerifyCommand)
}

// newVerifyCommand groups the checks of a store that need no dump: against
// another store and against the chain. Checking against the dump is part of
// splits-import.
func newVerifyCommand(log *logrus.Logger) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Check a store against another store or against the chain",
	}

	cmd.AddCommand(newVerifyStoresCommand(log), newVerifyChainCommand(log))

	return cmd
}
