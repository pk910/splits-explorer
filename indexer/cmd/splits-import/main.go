// Command splits-import is the one-time dump tooling: it imports the Splits
// Postgres dump into an object store, checks the store against the dump, and
// exports golden files. The running indexer is a separate binary,
// splits-indexer, which contains none of this.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
)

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
		Use:           "splits-import",
		Short:         "Import the Splits dump into a store and check the result",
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
	root.AddCommand(newImportCommand(log), newVerifyCommand(log), newGoldenCommand(log))

	return root
}
