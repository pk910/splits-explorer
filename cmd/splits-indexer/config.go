package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"

	"github.com/pk910/splits-explorer/account"
	"github.com/pk910/splits-explorer/importer"
	"github.com/pk910/splits-explorer/store"
)

// Config is the configuration file of splits-indexer (indexer-v1.md step 8).
// Secrets are not part of it: the store section names files or environment
// variables that hold them.
type Config struct {
	Store store.Config `yaml:"store"`

	// CacheDir and CacheMaxBytes configure the local cache of heads that the
	// indexer keeps in front of the store.
	CacheDir      string `yaml:"cacheDir"`
	CacheMaxBytes int64  `yaml:"cacheMaxBytes"`

	// Format holds the object size thresholds (decision D8).
	Format account.Limits `yaml:"format"`
	// Events says which event types are stored and how (decision D14). Left
	// out, the planned policy applies.
	Events *importer.EventPolicyConfig `yaml:"events"`

	Import importer.Config `yaml:"import"`

	// WritesPerSecond bounds the write rate against an s3 store across all
	// chains. It is the same setting as store.writesPerSecond and wins over
	// it when both are given.
	WritesPerSecond float64 `yaml:"writesPerSecond"`
}

func loadConfig(path string) (*Config, error) {
	if path == "" {
		return nil, errors.New("no configuration file given (--config)")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read configuration: %w", err)
	}

	cfg := &Config{}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse configuration %s: %w", path, err)
	}

	if cfg.WritesPerSecond != 0 {
		cfg.Store.WritesPerSecond = cfg.WritesPerSecond
	}

	return cfg, nil
}

func (c *Config) openStore(ctx context.Context, log logrus.FieldLogger) (store.Store, error) {
	return store.Open(ctx, log, &c.Store)
}
