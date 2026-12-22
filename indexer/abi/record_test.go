package abi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The log fixtures in testdata/logs.json were recorded with
// TestRecordLogFixtures. It needs RPC endpoints and is skipped unless both
// variables are set:
//
//	SPX_RPC_ENV_FILE=<file with RPC_<CHAIN>=url[,url] lines> \
//	SPX_RECORD_FIXTURES=1 go test ./abi -run TestRecordLogFixtures -v
//
// The endpoint URLs carry keys: they are never printed and never written
// into the fixtures.

const logFixtures = "testdata/logs.json"

// fixtureLog is one recorded log with the ABI that decodes it.
type fixtureLog struct {
	Chain    string   `json:"chain"`
	ABI      string   `json:"abi"`
	Event    string   `json:"event"`
	Address  string   `json:"address"`
	Topics   []string `json:"topics"`
	Data     string   `json:"data"`
	Block    uint64   `json:"block"`
	TxHash   string   `json:"txHash"`
	LogIndex uint64   `json:"logIndex"`
}

// recordTarget describes where to look for sample logs.
type recordTarget struct {
	chain   string
	envKey  string
	abi     string
	address string // empty: any address (query by signature only)
	events  []string
	// The search walks backwards from block "to" in windows of "window"
	// blocks and stops at "from" or after maxQueries requests.
	from, to, window uint64
	maxQueries       int
}

// The blocks below are those of the newest event of each kind in the Splits
// dump of 2026-12-15 (column block_range of account_events and accounts).
const (
	mainnetResume = 26_637_819
	baseResume    = 70_888_919

	splitMain        = "0x2ed6c4B5dA6378c7897AC67Ba9e43102Feb694EE"
	splitsWarehouse  = "0x8fb66F38cF86A3d5e8768f8F1754A24A6c661Fb8"
	pullFactoryV2    = "0x80f1B766817D04870f115fEBbcCADF8DBF75E017"
	pullFactoryV2o1  = "0x5cbA88D55Cec83caD5A105Ad40C8c9aF20bE21d1"
	pullFactoryV2o2  = "0x6B9118074aB15142d7524E8c4ea8f62A3Bdb98f1"
	pushFactoryV2o2  = "0x8E8eB0cC6AE34A38B67D5Cf91ACa38f60bc3Ecf4"
	sigSplitCreated  = "SplitCreated(address,(address[],uint256[],uint256,uint16),address,address)"
	sigCreatedNonce  = "SplitCreated(address,(address[],uint256[],uint256,uint16),address,address,uint256)"
	sigCreatedSalt   = "SplitCreated(address,(address[],uint256[],uint256,uint16),address,address,bytes32)"
	sigSplitUpdated  = "SplitUpdated((address[],uint256[],uint256,uint16))"
	sigExecCalls     = "ExecCalls((address,uint256,bytes)[])"
	sigOwnerTransfer = "OwnershipTransferred(address,address)"
)

// at looks for events in the few blocks that end at a known block.
func at(chain, abiName, address string, block uint64, events ...string) recordTarget {
	return recordTarget{
		chain: chain, envKey: "RPC_" + strings.ToUpper(chain), abi: abiName, address: address,
		events: events, from: block - 4, to: block, window: 5, maxQueries: 1,
	}
}

// back walks backwards from a block in windows of 10,000 blocks.
func back(chain, abiName, address string, block uint64, queries int, events ...string) recordTarget {
	return recordTarget{
		chain: chain, envKey: "RPC_" + strings.ToUpper(chain), abi: abiName, address: address,
		events: events, from: block - uint64(queries)*10_000, to: block, window: 10_000, maxQueries: queries,
	}
}

// Targets without an address are queries by event signature alone, which
// not every provider accepts.
var recordTargets = []recordTarget{
	back("mainnet", "ethereum.SplitMain", splitMain, mainnetResume, 10,
		"CreateSplit(address)", "UpdateSplit(address)", "DistributeETH(address,uint256,address)",
		"DistributeERC20(address,address,uint256,address)", "Withdrawal(address,uint256,address[],uint256[])",
		"InitiateControlTransfer(address,address)", "CancelControlTransfer(address)",
		"ControlTransfer(address,address,address)"),
	back("mainnet", "SplitsWarehouse", splitsWarehouse, mainnetResume, 2,
		"Transfer(address,address,address,uint256,uint256)", "Withdraw(address,address,address,uint256,uint256)",
		"WithdrawConfigUpdated(address,(uint16,bool))", "Approval(address,address,uint256,uint256)",
		"OperatorSet(address,address,bool)", "NonceInvalidation(address,uint256)"),
	back("mainnet", "SplitFactoryV2.2", pullFactoryV2o2, mainnetResume, 3, sigCreatedNonce, sigCreatedSalt),
	back("mainnet", "SplitFactoryV2.2", pushFactoryV2o2, mainnetResume, 3, sigCreatedNonce, sigCreatedSalt),
	at("mainnet", "SplitFactoryV2.1", pullFactoryV2o1, 25_086_856, sigSplitCreated, sigCreatedSalt),
	at("mainnet", "SplitFactoryV2", pullFactoryV2, 26_349_878, sigSplitCreated),
	back("mainnet", "PullSplit", "", mainnetResume, 1,
		sigSplitUpdated, "SplitDistributed(address,address,uint256)", sigOwnerTransfer, "SetPaused(bool)"),
	at("mainnet", "PullSplit", "", 26_505_767, sigExecCalls),
	at("mainnet", "SwapperFactory", "0xa244bbe019cf1BA177EE5A532250be2663Fb55cA", 26_356_724,
		"CreateSwapper(address,(address,bool,address,address,address,uint32,((address,address),uint32)[]))"),
	at("mainnet", "PassThroughWalletFactory", "0xF5aCC1568706Fbf9A55a77DdBe8DF907Da95dD6B", 26_353_390,
		"CreatePassThroughWallet(address,(address,bool,address))"),
	at("mainnet", "WaterfallModuleFactory", "0x4Df01754eBd055498C8087b1e9a5c7a9ad19b0F6", 24_331_584,
		"CreateWaterfallModule(address,address,address,address[],uint256[])"),
	at("mainnet", "VestingModuleFactory", "0x0a2841630f198745a55c4dab3fe98f77271949e5", 25_107_104,
		"CreateVestingModule(address,address,uint256)"),
	at("mainnet", "LiquidSplitFactory", "0xdEcd8B99b7F763e16141450DAa5EA414B7994831", 26_351_286,
		"CreateLS1155Clone(address)"),
	at("mainnet", "UniV3OracleFactory", "0x498f316fEB85a250fdC64B859a130515491EC888", 22_444_432,
		"CreateUniV3Oracle(address,(address,bool,uint32,((address,address),(address,uint32))[]))"),
	at("mainnet", "ChainlinkOracleFactory", "0xD28182C2E11519ad081E7fa9da711274b7096098", 18_786_932,
		"CreateChainlinkOracle(address,(address,bool,((address,address),(bytes,bool))[]))"),
	at("mainnet", "Swapper", "", 26_617_923,
		"Flash(address,address,((address,address),uint128,bytes)[],address,uint256[],uint256)"),
	at("mainnet", "Swapper", "", 25_972_077, "SetPairScaledOfferFactors(((address,address),uint32)[])"),
	at("mainnet", "Swapper", "", 26_014_398, "SetBeneficiary(address)"),
	at("mainnet", "PassThroughWallet", "", 26_610_604, "PassThrough(address,address[],uint256[])"),
	at("mainnet", "VestingModule", "", 26_610_600, "ReleaseFromVestingStream(uint256,uint256)"),
	at("mainnet", "VestingModule", "", 26_253_703, "CreateVestingStream(uint256,address,uint256)"),
	at("mainnet", "WaterfallModule", "", 25_061_390, "WaterfallFunds(address[],uint256[],uint256)"),
	at("mainnet", "FullLiquidSplit", "", 26_351_286, "CreateLiquidSplit(address)"),
	at("base", "polygon.SplitMain", splitMain, 69_809_148,
		"CreateSplit(address,address[],uint32[],uint32,address)"),
	back("base", "polygon.SplitMain", splitMain, 67_077_399, 3,
		"UpdateSplit(address,address[],uint32[],uint32)", "DistributeETH(address,uint256,address)"),
	at("base", "SplitsWarehouse", splitsWarehouse, 35_877_029, "Approval(address,address,uint256,uint256)"),
	back("base", "PullSplit", "", baseResume, 1, sigSplitUpdated, "SplitDistributed(address,address,uint256)"),
}

// readEndpoints reads the URLs of RPC_<CHAIN>=... lines: endpoints separated
// by "," or ";", each with an optional weight as "N*" in front.
func readEndpoints(path string) (map[string][]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open endpoint file: %w", err)
	}

	defer func() { _ = file.Close() }()

	endpoints := make(map[string][]string, 16)

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}

		for _, endpoint := range strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ';' }) {
			if _, url, weighted := strings.Cut(endpoint, "*"); weighted {
				endpoint = url
			}

			if endpoint = strings.TrimSpace(endpoint); endpoint != "" {
				endpoints[strings.TrimSpace(key)] = append(endpoints[strings.TrimSpace(key)], endpoint)
			}
		}
	}

	return endpoints, scanner.Err()
}

// rpcLog is a log as eth_getLogs returns it.
type rpcLog struct {
	Address     string   `json:"address"`
	Topics      []string `json:"topics"`
	Data        string   `json:"data"`
	BlockNumber string   `json:"blockNumber"`
	TxHash      string   `json:"transactionHash"`
	LogIndex    string   `json:"logIndex"`
}

// getLogs posts one eth_getLogs request. Its errors never contain the
// endpoint URL.
func getLogs(ctx context.Context, endpoint string, filter map[string]any) ([]rpcLog, error) {
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "eth_getLogs", "params": []any{filter},
	})
	if err != nil {
		return nil, err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("build request: invalid endpoint")
	}

	request.Header.Set("Content-Type", "application/json")

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		var urlError *url.Error
		if errors.As(err, &urlError) {
			return nil, fmt.Errorf("post: %w", urlError.Err)
		}

		return nil, errors.New("post failed")
	}

	defer func() { _ = response.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(response.Body, 256<<20))
	if err != nil {
		return nil, fmt.Errorf("read answer: %w", err)
	}

	var answer struct {
		Result []rpcLog `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}

	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, fmt.Errorf("status %d: answer is not JSON-RPC", response.StatusCode)
	}

	if answer.Error != nil {
		return nil, fmt.Errorf("rpc error %d: %s", answer.Error.Code, answer.Error.Message)
	}

	return answer.Result, nil
}

func TestRecordLogFixtures(t *testing.T) {
	envFile := os.Getenv("SPX_RPC_ENV_FILE")
	if envFile == "" || os.Getenv("SPX_RECORD_FIXTURES") == "" {
		t.Skip("set SPX_RPC_ENV_FILE and SPX_RECORD_FIXTURES=1 to record log fixtures")
	}

	endpoints, err := readEndpoints(envFile)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	fixtures := make([]fixtureLog, 0, 64)

	for _, target := range recordTargets {
		urls := endpoints[target.envKey]
		require.NotEmpty(t, urls, "no endpoint for %s", target.envKey)

		found := recordTarget1(ctx, t, urls[0], &target)
		fixtures = append(fixtures, found...)
	}

	encoded, err := json.MarshalIndent(fixtures, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(logFixtures, append(encoded, '\n'), 0o644))
	t.Logf("wrote %d logs to %s", len(fixtures), logFixtures)
}

// recordTarget1 collects up to two logs per wanted event of one target.
func recordTarget1(ctx context.Context, t *testing.T, endpoint string, target *recordTarget) []fixtureLog {
	t.Helper()

	const perEvent = 2

	parsed, err := Embedded(target.abi)
	require.NoError(t, err)

	wanted := make(map[string]*Event, len(target.events))
	topics := make([]string, 0, len(target.events))
	counts := make(map[string]int, len(target.events))

	for _, signature := range target.events {
		event, ok := parsed.Event(signature)
		require.True(t, ok, "%s has no event %s", target.abi, signature)

		topic := "0x" + hex.EncodeToString(event.Topic)
		wanted[topic] = event
		topics = append(topics, topic)
	}

	found := make([]fixtureLog, 0, perEvent*len(target.events))
	high := target.to
	window := target.window

	for query := 0; query < target.maxQueries && high >= target.from; query++ {
		low := target.from
		if high-target.from >= window {
			low = high - window + 1
		}

		filter := map[string]any{
			"fromBlock": "0x" + strconv.FormatUint(low, 16),
			"toBlock":   "0x" + strconv.FormatUint(high, 16),
			"topics":    []any{topics},
		}
		if target.address != "" {
			filter["address"] = target.address
		}

		started := time.Now()
		logs, err := getLogs(ctx, endpoint, filter)

		time.Sleep(400 * time.Millisecond)

		if err != nil {
			t.Logf("%s %s: blocks %d..%d (%d): %v", target.chain, target.abi, low, high, high-low+1, err)

			window /= 2
			if window == 0 {
				break
			}

			continue
		}

		t.Logf("%s %s: blocks %d..%d (%d): %d logs in %s",
			target.chain, target.abi, low, high, high-low+1, len(logs), time.Since(started).Round(time.Millisecond))

		// Newest first, so that the samples are recent ones.
		for i := len(logs) - 1; i >= 0; i-- {
			log := &logs[i]
			if len(log.Topics) == 0 || counts[log.Topics[0]] >= perEvent {
				continue
			}

			event, ok := wanted[log.Topics[0]]
			if !ok {
				continue
			}

			block, err := strconv.ParseUint(strings.TrimPrefix(log.BlockNumber, "0x"), 16, 64)
			require.NoError(t, err)

			index, err := strconv.ParseUint(strings.TrimPrefix(log.LogIndex, "0x"), 16, 64)
			require.NoError(t, err)

			counts[log.Topics[0]]++

			found = append(found, fixtureLog{
				Chain: target.chain, ABI: target.abi, Event: event.Signature,
				Address: log.Address, Topics: log.Topics, Data: log.Data,
				Block: block, TxHash: log.TxHash, LogIndex: index,
			})
		}

		complete := true

		for _, topic := range topics {
			complete = complete && counts[topic] >= perEvent
		}

		if complete || low == target.from {
			break
		}

		high = low - 1
	}

	for topic, event := range wanted {
		if counts[topic] == 0 {
			t.Logf("%s %s: no sample of %s", target.chain, target.abi, event.Signature)
		}
	}

	return found
}
