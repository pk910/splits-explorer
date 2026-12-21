package chain

import (
	"bytes"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// The per-chain configurations in configs/ are generated from the Splits
// subgraph's config/<network>.json and checked against the deployment files
// of 0xSplits/protocol. Both repositories are expected next to this one
// (indexer-v1.md 0.2); pass other places with -subgraph and -protocol.
//
//go:generate go run ./gen -subgraph ../../splits-subgraph-multichain -protocol ../../protocol -out configs

// FinalityMode says how the newest block that can no longer be reorganised
// is found.
type FinalityMode string

// Finality modes.
const (
	// FinalityFinalized asks the node for the block tagged "finalized".
	FinalityFinalized FinalityMode = "finalized"
	// FinalityConfirmations takes the latest block minus a fixed depth, for
	// chains whose nodes do not know the tag.
	FinalityConfirmations FinalityMode = "confirmations"
)

// Finality is the finality rule of a chain.
type Finality struct {
	Mode FinalityMode `yaml:"mode"`
	// Confirmations is the depth below the latest block; used only with
	// FinalityConfirmations.
	Confirmations uint64 `yaml:"confirmations,omitempty"`
}

// NativeToken describes the currency of a chain.
type NativeToken struct {
	Symbol   string `yaml:"symbol"`
	Decimals uint8  `yaml:"decimals"`
}

// FixedContract is a contract with a fixed address: a data source of the
// subgraph.
type FixedContract struct {
	Source Source `yaml:"source"`
	// Address is the contract's address: 0x and 40 lower-case hex digits.
	Address string `yaml:"address"`
	// StartBlock is the block the subgraph starts to follow the contract
	// at.
	StartBlock uint64 `yaml:"startBlock"`
}

// Config is the configuration of one chain. It implements Contracts.
type Config struct {
	// Name is the chain's name in the Splits indexer.
	Name string `yaml:"name"`
	// ID is the EIP-155 chain id.
	ID          uint64          `yaml:"chainId"`
	NativeToken NativeToken     `yaml:"nativeToken"`
	Finality    Finality        `yaml:"finality"`
	Features    []Feature       `yaml:"features"`
	Contracts   []FixedContract `yaml:"contracts"`

	once      sync.Once
	byAddress map[[20]byte]Source
	bySource  map[Source]fixedEntry
	features  map[Feature]bool
}

type fixedEntry struct {
	address    [20]byte
	startBlock uint64
}

var _ Contracts = (*Config)(nil)

// knownSources and knownFeatures are the values a configuration may use.
var (
	knownSources = map[Source]bool{
		SourceSplitMain: true, SourceVestingModuleFactory: true, SourceWaterfallModuleFactory: true,
		SourceChaos: true, SourceLiquidSplitFactory: true, SourceRecoup: true,
		SourceUniV3OracleFactory: true, SourceChainlinkOracleFactory: true, SourceSwapperFactory: true,
		SourcePassThroughWalletFactory: true, SourceDiversifierFactory: true, SourceSplitsWarehouse: true,
		SourcePullSplitFactory: true, SourcePushSplitFactory: true,
		SourcePullSplitFactoryV2o1: true, SourcePushSplitFactoryV2o1: true,
		SourcePullSplitFactoryV2o2: true, SourcePushSplitFactoryV2o2: true,
	}
	knownFeatures = map[Feature]bool{
		FeatureEthereum: true, FeatureSwapper: true,
		FeatureSplitsV2: true, FeatureSplitsV2o1: true, FeatureSplitsV2o2: true,
	}
)

// ParseConfig reads and checks a chain configuration.
func ParseConfig(document []byte) (*Config, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(document))
	decoder.KnownFields(true)

	cfg := new(Config)
	if err := decoder.Decode(cfg); err != nil {
		return nil, fmt.Errorf("chain: parse configuration: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// Validate checks the configuration.
func (c *Config) Validate() error {
	if c.Name == "" || c.ID == 0 {
		return errors.New("chain: configuration without name or chain id")
	}

	if c.NativeToken.Symbol == "" {
		return fmt.Errorf("chain %s: no native token", c.Name)
	}

	switch c.Finality.Mode {
	case FinalityFinalized:
		if c.Finality.Confirmations != 0 {
			return fmt.Errorf("chain %s: confirmations set with finality mode %q", c.Name, c.Finality.Mode)
		}
	case FinalityConfirmations:
		if c.Finality.Confirmations == 0 {
			return fmt.Errorf("chain %s: finality mode %q needs a depth", c.Name, c.Finality.Mode)
		}
	default:
		return fmt.Errorf("chain %s: unknown finality mode %q", c.Name, c.Finality.Mode)
	}

	seenFeatures := make(map[Feature]bool, len(c.Features))

	for _, feature := range c.Features {
		if !knownFeatures[feature] || seenFeatures[feature] {
			return fmt.Errorf("chain %s: unknown or repeated feature %q", c.Name, feature)
		}

		seenFeatures[feature] = true
	}

	if len(c.Contracts) == 0 {
		return fmt.Errorf("chain %s: no contracts", c.Name)
	}

	seenSources := make(map[Source]bool, len(c.Contracts))
	seenAddresses := make(map[[20]byte]bool, len(c.Contracts))

	for _, contract := range c.Contracts {
		if !knownSources[contract.Source] || seenSources[contract.Source] {
			return fmt.Errorf("chain %s: unknown or repeated contract %q", c.Name, contract.Source)
		}

		address, err := parseAddress(contract.Address)
		if err != nil {
			return fmt.Errorf("chain %s: contract %s: %w", c.Name, contract.Source, err)
		}

		if seenAddresses[address] {
			return fmt.Errorf("chain %s: address of %s is used twice", c.Name, contract.Source)
		}

		seenSources[contract.Source] = true
		seenAddresses[address] = true
	}

	return nil
}

func parseAddress(text string) ([20]byte, error) {
	var address [20]byte

	digits, ok := strings.CutPrefix(text, "0x")
	if !ok || len(digits) != 40 || strings.ToLower(digits) != digits {
		return address, fmt.Errorf("address %q is not 0x and 40 lower-case hex digits", text)
	}

	if _, err := hex.Decode(address[:], []byte(digits)); err != nil {
		return address, fmt.Errorf("address %q is not hexadecimal", text)
	}

	return address, nil
}

// index builds the lookup tables on first use. Entries that Validate would
// refuse are left out.
func (c *Config) index() {
	c.once.Do(func() {
		c.byAddress = make(map[[20]byte]Source, len(c.Contracts))
		c.bySource = make(map[Source]fixedEntry, len(c.Contracts))
		c.features = make(map[Feature]bool, len(c.Features))

		for _, contract := range c.Contracts {
			address, err := parseAddress(contract.Address)
			if err != nil {
				continue
			}

			c.byAddress[address] = contract.Source
			c.bySource[contract.Source] = fixedEntry{address: address, startBlock: contract.StartBlock}
		}

		for _, feature := range c.Features {
			c.features[feature] = true
		}
	})
}

// ChainID returns the EIP-155 chain id.
func (c *Config) ChainID() uint64 { return c.ID }

// Source tells which fixed contract an address is.
func (c *Config) Source(address []byte) (Source, bool) {
	if len(address) != 20 {
		return "", false
	}

	c.index()

	source, ok := c.byAddress[[20]byte(address)]

	return source, ok
}

// Address returns the address of a fixed contract and its start block.
func (c *Config) Address(source Source) (address []byte, startBlock uint64, ok bool) {
	c.index()

	entry, ok := c.bySource[source]
	if !ok {
		return nil, 0, false
	}

	return bytes.Clone(entry.address[:]), entry.startBlock, true
}

// Feature reports whether a feature is on for the chain.
func (c *Config) Feature(feature Feature) bool {
	c.index()

	return c.features[feature]
}

// Sources lists the fixed contracts of the chain in configuration order.
func (c *Config) Sources() []Source {
	sources := make([]Source, 0, len(c.Contracts))
	for _, contract := range c.Contracts {
		sources = append(sources, contract.Source)
	}

	return sources
}

// FirstBlock returns the lowest start block of the chain's contracts: the
// block an index from scratch begins at.
func (c *Config) FirstBlock() uint64 {
	first := uint64(0)

	for i, contract := range c.Contracts {
		if i == 0 || contract.StartBlock < first {
			first = contract.StartBlock
		}
	}

	return first
}

//go:embed configs/*.yaml
var configFiles embed.FS

var (
	configsOnce sync.Once
	configs     map[string]*Config
	errConfigs  error
)

func loadConfigs() {
	entries, err := configFiles.ReadDir("configs")
	if err != nil {
		errConfigs = fmt.Errorf("chain: list embedded configurations: %w", err)

		return
	}

	configs = make(map[string]*Config, len(entries))

	for _, entry := range entries {
		document, err := configFiles.ReadFile("configs/" + entry.Name())
		if err != nil {
			errConfigs = fmt.Errorf("chain: read %s: %w", entry.Name(), err)

			return
		}

		cfg, err := ParseConfig(document)
		if err != nil {
			errConfigs = fmt.Errorf("%s: %w", entry.Name(), err)

			return
		}

		info, err := ByName(cfg.Name)
		if err != nil || info.ID != cfg.ID || entry.Name() != cfg.Name+".yaml" {
			errConfigs = fmt.Errorf("chain: %s does not match the chain table", entry.Name())

			return
		}

		configs[cfg.Name] = cfg
	}
}

// LoadConfig returns the embedded configuration of a chain by its indexer
// name. Frozen chains have none. The result is shared: do not change it.
func LoadConfig(name string) (*Config, error) {
	configsOnce.Do(loadConfigs)

	if errConfigs != nil {
		return nil, errConfigs
	}

	cfg, ok := configs[name]
	if !ok {
		return nil, fmt.Errorf("chain: no configuration for chain %q", name)
	}

	return cfg, nil
}

// ConfigNames lists the chains that have an embedded configuration, sorted.
func ConfigNames() ([]string, error) {
	configsOnce.Do(loadConfigs)

	if errConfigs != nil {
		return nil, errConfigs
	}

	names := make([]string, 0, len(configs))
	for name := range configs {
		names = append(names, name)
	}

	sort.Strings(names)

	return names, nil
}
