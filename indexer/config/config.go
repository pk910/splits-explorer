// Package config holds the configuration that every splits binary shares:
// where the store is and how objects are laid out in it. Each binary embeds
// Shared in its own configuration and adds what only it needs.
package config

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/store"
)

// Shared is the part of the configuration file that the indexer and the dump
// tooling have in common. A store written with one set of these values must
// be read and extended with the same set.
type Shared struct {
	Store store.Config `yaml:"store"`

	// Format holds the object size thresholds (decision D8).
	Format account.Limits `yaml:"format"`
	// Events says which event types are stored and how (decision D14). Left
	// out, the planned policy applies.
	Events *account.EventPolicyConfig `yaml:"events"`

	// WritesPerSecond bounds the write rate against an s3 store. It is the
	// same setting as store.writesPerSecond and wins over it when both are
	// given.
	WritesPerSecond float64 `yaml:"writesPerSecond"`
}

// Load reads a configuration file into out. Keys that out does not know are
// an error: a setting that silently does nothing is worse than a refusal.
func Load(path string, out any) error {
	if path == "" {
		return errors.New("no configuration file given (--config)")
	}

	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("read configuration: %w", err)
	}

	defer func() { _ = file.Close() }()

	decoder := yaml.NewDecoder(file)
	decoder.KnownFields(true)

	if err := decoder.Decode(out); err != nil {
		return fmt.Errorf("parse configuration %s: %w", path, err)
	}

	return nil
}

// Normalize applies the settings that have two spellings.
func (s *Shared) Normalize() {
	if s.WritesPerSecond != 0 {
		s.Store.WritesPerSecond = s.WritesPerSecond
	}
}

// OpenStore opens the configured store.
func (s *Shared) OpenStore(ctx context.Context, log logrus.FieldLogger) (store.Store, error) {
	return store.Open(ctx, log, &s.Store)
}
