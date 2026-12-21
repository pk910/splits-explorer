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

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/config"
	"github.com/pk910/splits-explorer/indexer/store"
	"github.com/pk910/splits-explorer/indexer/verify"
)

var errNotBuilt = errors.New("not built yet")

// errStoresDiffer makes the process exit non-zero after the result was
// printed.
var errStoresDiffer = errors.New("the stores differ")

// Values of --accept besides a file name.
const (
	acceptBuiltin = "builtin"
	acceptNone    = "none"
)

// openStoreSpec opens a store named on the command line as
// <configuration file>[@<prefix>]. The file is any configuration of
// splits-indexer or splits-import; only what describes the store is read
// from it (store, events), so the settings of either binary may be in it.
// The prefix replaces store.prefix: one file can name several copies of a
// store in the same bucket.
func openStoreSpec(
	ctx context.Context,
	log logrus.FieldLogger,
	spec string,
) (store.Store, account.EventPolicy, error) {
	path, prefix, hasPrefix := strings.Cut(spec, "@")

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, account.EventPolicy{}, fmt.Errorf("read configuration: %w", err)
	}

	// Unknown keys are not refused here, unlike everywhere else: the file
	// belongs to another command and is only looked into.
	shared := &config.Shared{}
	if err := yaml.Unmarshal(data, shared); err != nil {
		return nil, account.EventPolicy{}, fmt.Errorf("parse configuration %s: %w", path, err)
	}

	if hasPrefix {
		if shared.Store.Type != store.TypeS3 {
			return nil, account.EventPolicy{}, fmt.Errorf("%s: only an s3 store has a prefix", spec)
		}

		shared.Store.Prefix = prefix
	}

	policy, err := shared.Events.Policy()
	if err != nil {
		return nil, account.EventPolicy{}, err
	}

	st, err := shared.OpenStore(ctx, log)
	if err != nil {
		return nil, account.EventPolicy{}, err
	}

	return st, policy, nil
}

func loadAccepted(value string) (*verify.Accepted, error) {
	switch value {
	case acceptNone:
		return nil, nil //nolint:nilnil // no list is a valid choice
	case acceptBuiltin:
		return verify.BuiltinAccepted()
	default:
		return verify.LoadAccepted(value)
	}
}

// newVerifyStoresCommand compares two stores.
func newVerifyStoresCommand(log *logrus.Logger) *cobra.Command {
	var (
		specA, specB string
		chains       []string
		acceptPath   string
		resultPath   string
		workers      int
		samples      int
	)

	cmd := &cobra.Command{
		Use:   "stores",
		Short: "Compare two stores record by record",
		Long: "Decodes both stores into rows and compares them table by table and chain by chain, " +
			"together with the cursor block. --a is the store under test, --b the reference " +
			"(for example the store imported from the dump). Each is named as " +
			"<configuration file>[@<prefix>]: the store section of that file, with store.prefix " +
			"replaced if a prefix is given.\n\n" +
			"A row is missing if only b has it, extra if only a has it, changed if both have a row " +
			"with that key and other values. Differences that match an entry of the " +
			"accepted-differences list are counted under the entry and do not fail the check. " +
			"--accept takes a file, \"builtin\" (verify/accepted.yaml as compiled in) or \"none\".\n\n" +
			"  splits-indexer verify stores --a c.yaml@reindex-xdai/ --b c.yaml --chain xdai",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()

			if specA == "" || specB == "" {
				return errors.New("both stores must be named (--a, --b)")
			}

			accepted, err := loadAccepted(acceptPath)
			if err != nil {
				return err
			}

			storeA, policyA, err := openStoreSpec(ctx, log, specA)
			if err != nil {
				return fmt.Errorf("store a: %w", err)
			}

			storeB, policyB, err := openStoreSpec(ctx, log, specB)
			if err != nil {
				return fmt.Errorf("store b: %w", err)
			}

			comparer := verify.NewComparer(log, &verify.StoresConfig{
				Chains: chains, EventsA: policyA, EventsB: policyB, Accepted: accepted,
				Workers: workers, Samples: samples,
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
		"compare only this chain (repeatable; default: the chains both manifests list)")
	cmd.Flags().StringVar(&acceptPath, "accept", acceptBuiltin,
		"accepted differences: a file, \"builtin\" or \"none\"")
	cmd.Flags().StringVar(&resultPath, "result", "", "also write the result as JSON to this path")
	cmd.Flags().IntVar(&workers, "workers", 0, "accounts read in parallel (default 64)")
	cmd.Flags().IntVar(&samples, "samples", 0, "differences shown per table (default 15)")

	return cmd
}
