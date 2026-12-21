package main

import (
	"errors"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
)

var errNotBuilt = errors.New("not built yet")

// newVerifyStoresCommand compares two stores (indexer-v1.md 9.2, 9.3).
func newVerifyStoresCommand(_ *logrus.Logger) *cobra.Command {
	return &cobra.Command{
		Use:   "stores",
		Short: "Compare two stores record by record",
		RunE:  func(*cobra.Command, []string) error { return errNotBuilt },
	}
}
