// Command splits-indexer follows the chains and writes what happens into the
// object store, and inspects the result. The one-time import of the Splits
// dump is a separate binary, splits-import.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
)

// version names the build; the image sets it to the commit it is built
// from.
var version = "unknown"

// commands are the subcommands of the binary. Each registers itself where
// it is defined.
var commands []func(log *logrus.Logger) *cobra.Command

func main() {
	os.Exit(run())
}

func run() int {
	log := logrus.New()
	log.SetOutput(os.Stderr)
	log.SetFormatter(&logrus.TextFormatter{FullTimestamp: true})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := newRootCommand(log).ExecuteContext(ctx); err != nil {
		log.WithError(err).Error("command failed")

		return 1
	}

	return 0
}

func newRootCommand(log *logrus.Logger) *cobra.Command {
	var level string

	root := &cobra.Command{
		Use:           "splits-indexer",
		Short:         "Indexer and tools for the self-hosted Splits Explorer store",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(*cobra.Command, []string) error {
			parsed, err := logrus.ParseLevel(level)
			if err != nil {
				return err
			}

			log.SetLevel(parsed)

			return nil
		},
	}

	root.PersistentFlags().StringVar(&level, "log-level", "info", "log level (debug, info, warn, error)")
	for _, command := range commands {
		root.AddCommand(command(log))
	}

	return root
}
