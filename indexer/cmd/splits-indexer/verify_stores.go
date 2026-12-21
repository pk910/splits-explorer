package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/pk910/splits-explorer/indexer/config"
	"github.com/pk910/splits-explorer/indexer/store"
	"github.com/pk910/splits-explorer/indexer/verify"
)

// errStoresDiffer makes the process exit non-zero after the result was
// printed.
var errStoresDiffer = errors.New("the stores differ")

// openStoreSpec opens a store named on the command line as
// <configuration file>[@<prefix>]. The file is any configuration of
// splits-indexer or splits-import; only its store section is read, so the
// settings of either binary may be in it. The prefix replaces store.prefix:
// one file can name several copies of a store in the same bucket.
func openStoreSpec(ctx context.Context, log logrus.FieldLogger, spec string) (store.Store, error) {
	path, prefix, hasPrefix := strings.Cut(spec, "@")

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read configuration: %w", err)
	}

	// Unknown keys are not refused here, unlike everywhere else: the file
	// belongs to another command and is only looked into.
	shared := &config.Shared{}
	if err := yaml.Unmarshal(data, shared); err != nil {
		return nil, fmt.Errorf("parse configuration %s: %w", path, err)
	}

	if hasPrefix {
		if shared.Store.Type != store.TypeS3 {
			return nil, fmt.Errorf("%s: only an s3 store has a prefix", spec)
		}

		shared.Store.Prefix = prefix
	}

	return shared.OpenStore(ctx, log)
}

// newVerifyStoresCommand compares two stores.
func newVerifyStoresCommand(log *logrus.Logger) *cobra.Command {
	var (
		specA, specB string
		chains       []string
		resultPath   string
		workers      int
		samples      int
	)

	cmd := &cobra.Command{
		Use:   "stores",
		Short: "Compare the content of two stores address by address",
		Long: "Reads both stores and compares, chain by chain and address by address, the account " +
			"part, the contract settings, the totals, members, relations, every line and detail " +
			"of the log, and per chain the feed, the catalog and the cursor block. --a is the " +
			"store under test, --b the reference (for example the store imported from the " +
			"dump). Each is named as <configuration file>[@<prefix>]: the store section of that " +
			"file, with store.prefix replaced if a prefix is given.\n\n" +
			"Per part the result counts the entries that are equal, changed, only in a and only " +
			"in b, and shows some of the differences.\n\n" +
			"  splits-indexer verify stores --a c.yaml@reindex-xdai/ --b c.yaml --chain xdai",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()

			if specA == "" || specB == "" {
				return errors.New("both stores must be named (--a, --b)")
			}

			storeA, err := openStoreSpec(ctx, log, specA)
			if err != nil {
				return fmt.Errorf("store a: %w", err)
			}

			storeB, err := openStoreSpec(ctx, log, specB)
			if err != nil {
				return fmt.Errorf("store b: %w", err)
			}

			comparer := verify.NewComparer(log, &verify.StoresConfig{
				Chains: chains, Workers: workers, Samples: samples,
			}, storeA, storeB)

			result, err := comparer.Compare(ctx)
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
				return errStoresDiffer
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&specA, "a", "", "store under test, as <configuration file>[@<prefix>]")
	cmd.Flags().StringVar(&specB, "b", "", "reference store, as <configuration file>[@<prefix>]")
	cmd.Flags().StringArrayVar(&chains, "chain", nil,
		"compare only this chain (repeatable; default: the chains the status of both stores lists)")
	cmd.Flags().StringVar(&resultPath, "result", "", "also write the result as JSON to this path")
	cmd.Flags().IntVar(&workers, "workers", 0, "addresses read in parallel (default 64)")
	cmd.Flags().IntVar(&samples, "samples", 0, "differences shown per part (default 15)")

	return cmd
}
