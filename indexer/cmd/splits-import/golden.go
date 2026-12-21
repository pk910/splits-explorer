package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/inspect"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/store"
)

// goldenEvents is the number of newest events in a golden inspect file. It
// is larger than a sealed chunk, so that a reader under test has to cross
// from the head into a chunk.
const goldenEvents = 1200

// newGoldenCommand exports accounts as test fixtures for other readers of
// the format: the raw objects under their key paths and, next to each head,
// what inspect prints for it.
func newGoldenCommand(log *logrus.Logger) *cobra.Command {
	var (
		configPath string
		outDir     string
	)

	cmd := &cobra.Command{
		Use:   "golden <chain>:<address>...",
		Short: "Export accounts as golden files: raw objects plus the inspect JSON",
		Long: "Writes, for each account, every object of it under its key path below --out " +
			"(head, sealed chunks, large state object) and the JSON that inspect prints as " +
			"<head key>.inspect.json. Also exports the manifest and, per chain named, the " +
			"cursor and the token registry.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()

			cfg, err := loadConfig(configPath)
			if err != nil {
				return err
			}

			st, err := cfg.OpenStore(ctx, log)
			if err != nil {
				return err
			}

			if err := exportObject(ctx, st, outDir, spx.ManifestKey); err != nil {
				return err
			}

			chains := make(map[uint64]bool, 4)

			for _, arg := range args {
				chainName, addressText, ok := strings.Cut(arg, ":")
				if !ok {
					return fmt.Errorf("%q is not <chain>:<address>", arg)
				}

				info, err := chain.ByName(chainName)
				if err != nil {
					return err
				}

				address, err := inspect.ParseAddress(addressText)
				if err != nil {
					return err
				}

				if !chains[info.ID] {
					chains[info.ID] = true

					if err := exportObject(ctx, st, outDir, spx.CursorKey(info.ID)); err != nil {
						return err
					}

					if err := exportPrefix(ctx, st, outDir, spx.TokensKey(info.ID)); err != nil {
						return err
					}

					if err := exportFeed(ctx, st, outDir, info); err != nil {
						return err
					}
				}

				head := spx.HeadKey(info.ID, address)
				if err := exportPrefix(ctx, st, outDir, head); err != nil {
					return err
				}

				view, err := inspect.Account(ctx, st, info, address, goldenEvents, true)
				if err != nil {
					return err
				}

				var encoded bytes.Buffer

				encoder := json.NewEncoder(&encoded)
				encoder.SetIndent("", "  ")

				if err := encoder.Encode(view); err != nil {
					return err
				}

				if err := writeGolden(outDir, head+".inspect.json", encoded.Bytes()); err != nil {
					return err
				}

				log.WithField("account", arg).Info("exported")
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "configuration file")
	cmd.Flags().StringVar(&outDir, "out", "testdata/golden", "directory to write to")

	return cmd
}

func writeGolden(outDir, key string, data []byte) error {
	path := filepath.Join(outDir, filepath.FromSlash(key))

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("write golden file: %w", err)
	}

	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write golden file: %w", err)
	}

	return nil
}

// exportObject copies one object to its key path below outDir. A head and
// its chunks share a path prefix, so every object file gets the suffix
// ".spx" unless it is one of the two JSON objects.
func exportObject(ctx context.Context, st store.Store, outDir, key string) error {
	data, _, err := st.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("export %s: %w", key, err)
	}

	name := key + ".spx"
	if key == spx.ManifestKey || strings.HasSuffix(key, "/cursor") {
		name = key + ".json"
	}

	return writeGolden(outDir, name, data)
}

// exportPrefix copies an object and everything below its key.
func exportPrefix(ctx context.Context, st store.Store, outDir, key string) error {
	err := exportObject(ctx, st, outDir, key)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}

	return st.List(ctx, key+"/", func(sub string) error {
		return exportObject(ctx, st, outDir, sub)
	})
}

// exportFeed copies a chain's activity feed with its sealed chunks and
// writes, next to the head, what `splits-indexer inspect <chain> feed` prints.
func exportFeed(ctx context.Context, st store.Store, outDir string, info chain.Info) error {
	key := spx.FeedKey(info.ID)
	if err := exportPrefix(ctx, st, outDir, key); err != nil {
		return err
	}

	view, err := inspect.Feed(ctx, st, info, goldenEvents)
	if err != nil {
		return err
	}

	var encoded bytes.Buffer

	encoder := json.NewEncoder(&encoded)
	encoder.SetIndent("", "  ")

	if err := encoder.Encode(view); err != nil {
		return err
	}

	return writeGolden(outDir, key+".inspect.json", encoded.Bytes())
}
