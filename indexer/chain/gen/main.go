// Command gen writes the per-chain configuration files of package chain
// from the Splits subgraph's config/<network>.json and checks them against
// the deployment files of 0xSplits/protocol. A chain the subgraph has no
// configuration for is written from its deployments file alone. Run it
// with "go generate ./chain".
//
// It fails if the two sources disagree about an address. Differences in
// start blocks and contracts that only one side knows are written to
// README.md in the output directory.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/pk910/splits-explorer/indexer/chain"
)

// entry maps the keys of a subgraph configuration onto a data source.
type entry struct {
	source     chain.Source
	addressKey string
	blockKey   string
	// section is the mustache section of subgraph.template.yaml the data
	// source stands in; empty means always.
	section string
	// deployment is the contract's key in a deployments file.
	deployment string
}

// entries follows subgraph.template.yaml, section dataSources, in its order.
var entries = []entry{
	{chain.SourceSplitMain, "splitMainAddress", "splitStartBlock", "", "SplitMain"},
	{chain.SourceVestingModuleFactory, "vestingFactoryAddress", "vestingStartBlock", "", "VestingModuleFactory"},
	{chain.SourceWaterfallModuleFactory, "waterfallFactoryAddress", "waterfallStartBlock", "",
		"WaterfallModuleFactory"},
	{chain.SourceLiquidSplitFactory, "liquidSplitFactoryAddress", "liquidSplitStartBlock", "",
		"LiquidSplitFactory"},
	{chain.SourceRecoup, "recoupAddress", "recoupStartBlock", "", "RecoupFactory"},
	{chain.SourceUniV3OracleFactory, "uniV3OracleFactoryAddress", "uniV3OracleStartBlock", "swapper",
		"UniV3OracleFactory"},
	{chain.SourceChainlinkOracleFactory, "chainlinkOracleFactoryAddress", "chainlinkOracleStartBlock", "swapper",
		"ChainlinkOracleFactory"},
	{chain.SourceSwapperFactory, "swapperFactoryAddress", "swapperStartBlock", "swapper", "SwapperFactory"},
	{chain.SourcePassThroughWalletFactory, "passThroughWalletFactoryAddress", "passThroughWalletStartBlock",
		"swapper", "PassThroughWalletFactory"},
	{chain.SourceDiversifierFactory, "diversifierFactoryAddress", "diversifierStartBlock", "swapper",
		"DiversifierFactory"},
	{chain.SourceSplitsWarehouse, "splitsWarehouseAddress", "splitsWarehouseStartBlock", "splits-v2",
		"SplitsWarehouse"},
	{chain.SourcePullSplitFactory, "pullSplitFactoryAddress", "pullSplitFactoryStartBlock", "splits-v2",
		"PullSplitFactory"},
	{chain.SourcePushSplitFactory, "pushSplitFactoryAddress", "pushSplitFactoryStartBlock", "splits-v2",
		"PushSplitFactory"},
	{chain.SourcePullSplitFactoryV2o1, "pullSplitV2o1FactoryAddress", "pullSplitV2o1FactoryStartBlock",
		"splits-v2-1", "PullSplitFactoryV2.1"},
	{chain.SourcePushSplitFactoryV2o1, "pushSplitV2o1FactoryAddress", "pushSplitV2o1FactoryStartBlock",
		"splits-v2-1", "PushSplitFactoryV2.1"},
	{chain.SourcePullSplitFactoryV2o2, "pullSplitV2o2FactoryAddress", "pullSplitV2o2FactoryStartBlock",
		"splits-v2-2", "PullSplitFactoryV2.2"},
	{chain.SourcePushSplitFactoryV2o2, "pushSplitV2o2FactoryAddress", "pushSplitV2o2FactoryStartBlock",
		"splits-v2-2", "PushSplitFactoryV2.2"},
}

// The Chaos liquid split stands in the manifest template itself, inside the
// "ethereum" section, not in a configuration file. No deployments file
// lists it.
const (
	chaosAddress    = "0x8427e46826a520b1264b55f31fcb5ddfdc31e349"
	chaosStartBlock = 14891074
)

// features are the switches of a subgraph configuration that become
// features, in the order they are written. "polygon" is the absence of
// "ethereum" and is not one.
var features = []chain.Feature{
	chain.FeatureEthereum, chain.FeatureSwapper,
	chain.FeatureSplitsV2, chain.FeatureSplitsV2o1, chain.FeatureSplitsV2o2,
}

// nativeTokens is not in either source. The values are those of the
// upstream Explorer client (client/src/constants/chains.ts on branch main,
// f3c7ad3, CHAIN_INFO[...].nativeCurrency).
var nativeTokens = map[string]chain.NativeToken{
	"mainnet":      {Symbol: "ETH", Decimals: 18},
	"sepolia":      {Symbol: "ETH", Decimals: 18},
	"matic":        {Symbol: "MATIC", Decimals: 18},
	"optimism":     {Symbol: "ETH", Decimals: 18},
	"arbitrum-one": {Symbol: "ETH", Decimals: 18},
	"xdai":         {Symbol: "xDai", Decimals: 18},
	"bsc":          {Symbol: "BNB", Decimals: 18},
	"zora":         {Symbol: "ETH", Decimals: 18},
	"base":         {Symbol: "ETH", Decimals: 18},
	"base-sepolia": {Symbol: "ETH", Decimals: 18},
	"hoodi":        {Symbol: "ETH", Decimals: 18},
}

// fromDeployments are the chains the subgraph has no configuration for.
// Their contracts are those of the chain's deployments file, each from its
// deploy block.
var fromDeployments = []string{"hoodi"}

// finality is not in either source. Measured on 2026-12-21 against the
// owner's endpoints: every one of these chains answers
// eth_getBlockByNumber("finalized").
var finality = map[string]chain.Finality{
	"mainnet":      {Mode: chain.FinalityFinalized},
	"sepolia":      {Mode: chain.FinalityFinalized},
	"matic":        {Mode: chain.FinalityFinalized},
	"optimism":     {Mode: chain.FinalityFinalized},
	"arbitrum-one": {Mode: chain.FinalityFinalized},
	"xdai":         {Mode: chain.FinalityFinalized},
	"bsc":          {Mode: chain.FinalityFinalized},
	"zora":         {Mode: chain.FinalityFinalized},
	"base":         {Mode: chain.FinalityFinalized},
	"base-sepolia": {Mode: chain.FinalityFinalized},
	"hoodi":        {Mode: chain.FinalityFinalized},
}

type deployment struct {
	ChainID   uint64 `json:"chainId"`
	Name      string `json:"name"`
	Contracts map[string]struct {
		Address     string `json:"address"`
		DeployBlock uint64 `json:"deployBlock"`
	} `json:"contracts"`
}

// generated is one chain's result.
type generated struct {
	// file names the source in the report, origin in the file's header.
	file   string
	origin string
	config *chain.Config
	notes  []string
}

func main() {
	subgraph := flag.String("subgraph", "../../splits-subgraph-multichain", "checkout of splits-subgraph-multichain")
	protocol := flag.String("protocol", "../../protocol", "checkout of 0xSplits/protocol")
	out := flag.String("out", "configs", "output directory")

	flag.Parse()

	if err := run(*subgraph, *protocol, *out); err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}

func run(subgraph, protocol, out string) error {
	files, err := filepath.Glob(filepath.Join(subgraph, "config", "*.json"))
	if err != nil || len(files) == 0 {
		return fmt.Errorf("no configuration files under %s/config", subgraph)
	}

	sort.Strings(files)

	results := make([]*generated, 0, len(files))

	for _, file := range files {
		result, err := generate(file, protocol)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(file), err)
		}

		results = append(results, result)
	}

	for _, network := range fromDeployments {
		result, err := generateFromDeployment(network, protocol)
		if err != nil {
			return fmt.Errorf("%s: %w", network, err)
		}

		results = append(results, result)
	}

	sort.Slice(results, func(i, j int) bool { return results[i].config.ID < results[j].config.ID })

	if err := os.MkdirAll(out, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", out, err)
	}

	header := fmt.Sprintf("subgraph %s, protocol %s", revision(subgraph), revision(protocol))

	for _, result := range results {
		path := filepath.Join(out, result.config.Name+".yaml")
		if err := os.WriteFile(path, []byte(render(result, header)), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
	}

	path := filepath.Join(out, "README.md")
	if err := os.WriteFile(path, []byte(report(results, header)), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	return nil
}

// revision returns the short commit of a checkout, or "unknown".
func revision(directory string) string {
	output, err := exec.Command("git", "-C", directory, "rev-parse", "--short=7", "HEAD").Output()
	if err != nil {
		return "unknown"
	}

	return strings.TrimSpace(string(output))
}

func generate(file, protocol string) (*generated, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}

	var values map[string]any
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}

	network, _ := values["network"].(string)

	info, err := chain.ByName(network)
	if err != nil {
		return nil, err
	}

	token, ok := nativeTokens[network]
	if !ok {
		return nil, fmt.Errorf("no native token known for %s", network)
	}

	final, ok := finality[network]
	if !ok {
		return nil, fmt.Errorf("no finality rule known for %s", network)
	}

	deployed, err := readDeployment(protocol, info.ID)
	if err != nil {
		return nil, err
	}

	result := &generated{
		file: filepath.Base(file), origin: "config/" + filepath.Base(file),
		config: &chain.Config{
			Name: network, ID: info.ID, NativeToken: token, Finality: final,
			Features:  make([]chain.Feature, 0, len(features)),
			Contracts: make([]chain.FixedContract, 0, len(entries)+1),
		},
	}

	on := func(flag string) bool {
		value, _ := values[flag].(bool)

		return value
	}

	if on("ethereum") == on("polygon") {
		return nil, errors.New("exactly one of the switches ethereum and polygon must be on")
	}

	for _, feature := range features {
		if on(string(feature)) {
			result.config.Features = append(result.config.Features, feature)
		}
	}

	used := make(map[string]bool, len(entries))
	known := make(map[string]bool, 2*len(entries)+8)

	for _, name := range []string{"network", "ethereum", "polygon", "swapper", "splits-v2", "splits-v2-1", "splits-v2-2"} {
		known[name] = true
	}

	for _, item := range entries {
		known[item.addressKey], known[item.blockKey] = true, true

		_, hasAddress := values[item.addressKey]
		enabled := item.section == "" || on(item.section)

		switch {
		case !enabled && hasAddress:
			result.notes = append(result.notes, fmt.Sprintf(
				"%s: the subgraph configuration has an address, but its section `%s` is off; left out.",
				item.source, item.section))

			continue
		case !enabled:
			continue
		case !hasAddress:
			return nil, fmt.Errorf("section %q is on but %s is missing", item.section, item.addressKey)
		}

		contract, err := readContract(values, &item)
		if err != nil {
			return nil, err
		}

		result.config.Contracts = append(result.config.Contracts, *contract)
		used[item.deployment] = true

		reference, ok := deployed.Contracts[item.deployment]

		switch {
		case !ok:
			result.notes = append(result.notes, fmt.Sprintf(
				"%s (%s, start block %d): not in deployments/%d.json.",
				item.source, contract.Address, contract.StartBlock, info.ID))
		case !strings.EqualFold(reference.Address, contract.Address):
			return nil, fmt.Errorf("%s: subgraph has %s, deployments/%d.json has %s",
				item.source, contract.Address, info.ID, strings.ToLower(reference.Address))
		case reference.DeployBlock > contract.StartBlock:
			result.notes = append(result.notes, fmt.Sprintf(
				"%s: start block %d is %d before the deploy block %d of deployments/%d.json (harmless).",
				item.source, contract.StartBlock, reference.DeployBlock-contract.StartBlock,
				reference.DeployBlock, info.ID))
		case reference.DeployBlock < contract.StartBlock:
			result.notes = append(result.notes, fmt.Sprintf(
				"%s: start block %d is %d after the deploy block %d of deployments/%d.json; "+
					"the subgraph did not see events in between.",
				item.source, contract.StartBlock, contract.StartBlock-reference.DeployBlock,
				reference.DeployBlock, info.ID))
		}
	}

	if on("ethereum") {
		result.config.Contracts = append(result.config.Contracts, chain.FixedContract{
			Source: chain.SourceChaos, Address: chaosAddress, StartBlock: chaosStartBlock,
		})
	}

	for key := range values {
		if !known[key] {
			return nil, fmt.Errorf("unknown key %q", key)
		}
	}

	if unused := unusedContracts(deployed, used); len(unused) > 0 {
		result.notes = append(result.notes, fmt.Sprintf(
			"In deployments/%d.json but not a data source of the subgraph: %s.",
			info.ID, strings.Join(unused, ", ")))
	}

	if err := result.config.Validate(); err != nil {
		return nil, err
	}

	return result, nil
}

// unusedContracts lists the contracts of a deployments file that became no
// data source, sorted.
func unusedContracts(deployed *deployment, used map[string]bool) []string {
	unused := make([]string, 0, len(deployed.Contracts))

	for name := range deployed.Contracts {
		if !used[name] {
			unused = append(unused, name)
		}
	}

	sort.Strings(unused)

	return unused
}

// generateFromDeployment builds the configuration of a chain the subgraph
// does not know. A data source is there if the deployments file has its
// contract; a feature is on if all of its data sources are there.
func generateFromDeployment(network, protocol string) (*generated, error) {
	info, err := chain.ByName(network)
	if err != nil {
		return nil, err
	}

	token, ok := nativeTokens[network]
	if !ok {
		return nil, fmt.Errorf("no native token known for %s", network)
	}

	final, ok := finality[network]
	if !ok {
		return nil, fmt.Errorf("no finality rule known for %s", network)
	}

	deployed, err := readDeployment(protocol, info.ID)
	if err != nil {
		return nil, err
	}

	file := fmt.Sprintf("deployments/%d.json", info.ID)

	result := &generated{
		file: file, origin: file,
		config: &chain.Config{
			Name: network, ID: info.ID, NativeToken: token, Finality: final,
			Features:  make([]chain.Feature, 0, len(features)),
			Contracts: make([]chain.FixedContract, 0, len(entries)),
		},
	}

	used := make(map[string]bool, len(entries))
	present := make(map[string]bool, len(features))
	absent := make(map[string]bool, len(features))
	missing := make([]string, 0, len(entries))

	for _, item := range entries {
		reference, ok := deployed.Contracts[item.deployment]
		if !ok {
			absent[item.section] = true

			missing = append(missing, string(item.source))

			continue
		}

		address := strings.ToLower(reference.Address)
		if len(address) != 42 || !strings.HasPrefix(address, "0x") {
			return nil, fmt.Errorf("%s of %s is not an address", item.deployment, file)
		}

		result.config.Contracts = append(result.config.Contracts, chain.FixedContract{
			Source: item.source, Address: address, StartBlock: reference.DeployBlock,
		})
		used[item.deployment] = true
		present[item.section] = true
	}

	for _, feature := range features {
		section := string(feature)

		switch {
		case !present[section]:
		case absent[section]:
			return nil, fmt.Errorf("%s has only a part of the contracts of %s", file, section)
		default:
			result.config.Features = append(result.config.Features, feature)
		}
	}

	result.notes = append(result.notes,
		"The subgraph has no configuration for this chain: every contract starts at its deploy block.")

	if len(missing) > 0 {
		result.notes = append(result.notes, fmt.Sprintf("Not in %s: %s.", file, strings.Join(missing, ", ")))
	}

	if unused := unusedContracts(deployed, used); len(unused) > 0 {
		result.notes = append(result.notes, fmt.Sprintf(
			"In %s but not a data source: %s.", file, strings.Join(unused, ", ")))
	}

	if err := result.config.Validate(); err != nil {
		return nil, err
	}

	return result, nil
}

func readDeployment(protocol string, chainID uint64) (*deployment, error) {
	path := filepath.Join(protocol, "deployments", strconv.FormatUint(chainID, 10)+".json")

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	deployed := new(deployment)
	if err := json.Unmarshal(raw, deployed); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}

	if deployed.ChainID != chainID {
		return nil, fmt.Errorf("%s is for chain %d", path, deployed.ChainID)
	}

	return deployed, nil
}

// readContract reads an address ("'0x…'", with the quotes of the manifest
// template) and a start block (a number in a string).
func readContract(values map[string]any, item *entry) (*chain.FixedContract, error) {
	address, _ := values[item.addressKey].(string)
	address = strings.ToLower(strings.Trim(address, "'\""))

	if len(address) != 42 || !strings.HasPrefix(address, "0x") {
		return nil, fmt.Errorf("%s is not an address", item.addressKey)
	}

	var block uint64

	switch typed := values[item.blockKey].(type) {
	case string:
		parsed, err := strconv.ParseUint(typed, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%s is not a block number", item.blockKey)
		}

		block = parsed
	case float64:
		block = uint64(typed)
	default:
		return nil, fmt.Errorf("%s is missing", item.blockKey)
	}

	return &chain.FixedContract{Source: item.source, Address: address, StartBlock: block}, nil
}

func render(result *generated, header string) string {
	var text strings.Builder

	cfg := result.config

	fmt.Fprintf(&text, "# Code generated by chain/gen from %s. DO NOT EDIT.\n", result.origin)
	fmt.Fprintf(&text, "# Sources: %s.\n", header)
	fmt.Fprintf(&text, "name: %s\n", cfg.Name)
	fmt.Fprintf(&text, "chainId: %d\n", cfg.ID)
	fmt.Fprintf(&text, "nativeToken:\n  symbol: %s\n  decimals: %d\n", cfg.NativeToken.Symbol, cfg.NativeToken.Decimals)
	fmt.Fprintf(&text, "finality:\n  mode: %s\n", cfg.Finality.Mode)

	if cfg.Finality.Confirmations != 0 {
		fmt.Fprintf(&text, "  confirmations: %d\n", cfg.Finality.Confirmations)
	}

	text.WriteString("features:\n")

	for _, feature := range cfg.Features {
		fmt.Fprintf(&text, "  - %s\n", feature)
	}

	text.WriteString("contracts:\n")

	for _, contract := range cfg.Contracts {
		fmt.Fprintf(&text, "  - source: %s\n    address: \"%s\"\n    startBlock: %d\n",
			contract.Source, contract.Address, contract.StartBlock)
	}

	return text.String()
}

func report(results []*generated, header string) string {
	var text strings.Builder

	text.WriteString("# Chain configurations\n\n")
	text.WriteString("Code generated by chain/gen (`go generate ./chain`). DO NOT EDIT.\n\n")
	fmt.Fprintf(&text, "Sources: %s.\n\n", header)
	text.WriteString("One file per chain that is indexed. Addresses, start blocks and features come\n" +
		"from the Splits subgraph's `config/<network>.json`; the Chaos liquid split comes\n" +
		"from its manifest template. Every address was compared with\n" +
		"`deployments/<chainId>.json` of 0xSplits/protocol: the generator fails on a\n" +
		"different address. What else differs is listed below.\n\n" +
		"A chain the subgraph has no configuration for is written from its deployments\n" +
		"file alone.\n\n" +
		"Native tokens are those of the upstream Explorer client; the finality mode was\n" +
		"measured (see chain/gen/main.go).\n")

	for _, result := range results {
		fmt.Fprintf(&text, "\n## %s (chain id %d, %s)\n\n", result.config.Name, result.config.ID, result.file)

		if len(result.notes) == 0 {
			text.WriteString("No differences.\n")

			continue
		}

		for _, note := range result.notes {
			fmt.Fprintf(&text, "- %s\n", note)
		}
	}

	return text.String()
}
