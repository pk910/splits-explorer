package main

import (
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
)

// newVerifyChainCommand compares samples of a store with the chain
// (indexer-v1.md 9.4).
func newVerifyChainCommand(_ *logrus.Logger) *cobra.Command {
	return &cobra.Command{
		Use:   "chain",
		Short: "Compare samples of a store with the chain",
		RunE:  func(*cobra.Command, []string) error { return errNotBuilt },
	}
}
