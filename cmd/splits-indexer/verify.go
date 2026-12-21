package main

import (
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
)

func newVerifyCommand(log *logrus.Logger) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Check a store against the dump, another store or the chain",
	}

	cmd.AddCommand(newVerifyDumpCommand(log))

	return cmd
}

func newVerifyDumpCommand(_ *logrus.Logger) *cobra.Command {
	return &cobra.Command{
		Use:   "dump",
		Short: "Decode the store into rows and compare them with the dump",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return nil
		},
	}
}
