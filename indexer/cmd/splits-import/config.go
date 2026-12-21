package main

import (
	"github.com/pk910/splits-explorer/indexer/config"
	"github.com/pk910/splits-explorer/indexer/dump/importer"
)

// Config is the configuration file of splits-import: the shared store and
// format settings, plus those of the import itself.
type Config struct {
	// Shared is where the store is and how objects are laid out. It must be
	// the same as in the configuration of splits-indexer.
	config.Shared `yaml:",inline"`

	Import importer.Config `yaml:"import"`
}

func loadConfig(path string) (*Config, error) {
	cfg := &Config{}
	if err := config.Load(path, cfg); err != nil {
		return nil, err
	}

	cfg.Normalize()

	return cfg, nil
}
