package rpc

import (
	"bufio"
	"context"
	"errors"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/abi"
)

// TestLiveEndpoints measures what real endpoints do, for the open points of
// indexer-v1.md 11: finality tags, block timestamps in logs, queries by
// event signature without an address, and the wording of range limits. It
// needs the network and is skipped unless SPX_RPC_ENV_FILE names a file with
// RPC_<CHAIN>=url[,url] lines:
//
//	SPX_RPC_ENV_FILE=<file> go test ./rpc -run TestLiveEndpoints -v
//
// SPX_RPC_CHAINS=RPC_BASE,RPC_XDAI restricts it to some entries. Endpoints
// appear in the output by entry name and position only.
func TestLiveEndpoints(t *testing.T) {
	envFile := os.Getenv("SPX_RPC_ENV_FILE")
	if envFile == "" {
		t.Skip("set SPX_RPC_ENV_FILE to measure real endpoints")
	}

	endpoints := readEndpointFile(t, envFile)

	keys := make([]string, 0, len(endpoints))
	for key := range endpoints {
		keys = append(keys, key)
	}

	sort.Strings(keys)

	only := os.Getenv("SPX_RPC_CHAINS")

	for _, key := range keys {
		if only != "" && !strings.Contains(","+only+",", ","+key+",") {
			continue
		}

		for position, endpoint := range endpoints[key] {
			t.Run(key+"/"+string(rune('0'+position)), func(t *testing.T) {
				measureEndpoint(t, endpoint)
			})
		}
	}
}

func readEndpointFile(t *testing.T, path string) map[string][]Endpoint {
	t.Helper()

	file, err := os.Open(path)
	require.NoError(t, err)

	defer func() { _ = file.Close() }()

	endpoints := make(map[string][]Endpoint, 16)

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

		for _, url := range strings.Split(value, ",") {
			if url = strings.TrimSpace(url); url != "" {
				endpoints[strings.TrimSpace(key)] = append(endpoints[strings.TrimSpace(key)], Endpoint(url))
			}
		}
	}

	require.NoError(t, scanner.Err())

	return endpoints
}

func measureEndpoint(t *testing.T, endpoint Endpoint) {
	t.Helper()

	logger := logrus.New()
	logger.SetLevel(logrus.ErrorLevel)

	// Gentle: three calls per second, and a failure is reported, not retried.
	client, err := NewClient(logger, &Config{
		Endpoints: []Endpoint{endpoint}, RequestsPerSecond: 3, MaxAttempts: 1, Timeout: 60 * time.Second,
	})
	require.NoError(t, err)

	defer func() { _ = client.Stop() }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	chainID, err := client.ChainID(ctx)
	if err != nil {
		t.Logf("eth_chainId: %v", err)

		return
	}

	latest, err := client.BlockByTag(ctx, TagLatest)
	require.NoError(t, err)
	t.Logf("chain id %d, latest block %d", chainID, latest.Number)

	head := latest.Number

	for _, tag := range []BlockTag{TagFinalized, TagSafe} {
		block, err := client.BlockByTag(ctx, tag)
		if err != nil {
			t.Logf("tag %-9s: NOT SUPPORTED: %v", tag, describe(err))

			continue
		}

		t.Logf("tag %-9s: block %d, %d blocks and %s behind latest",
			tag, block.Number, latest.Number-block.Number,
			(time.Duration(latest.Timestamp-block.Timestamp) * time.Second).String())

		if tag == TagFinalized {
			head = block.Number
		}
	}

	blocks, err := client.BlocksByNumber(ctx, []uint64{head - 2, head - 1, head})
	if err != nil {
		t.Logf("batch of 3 eth_getBlockByNumber: FAILED: %v", describe(err))
	} else {
		t.Logf("batch of 3 eth_getBlockByNumber: ok (%d blocks)", len(blocks))
	}

	topic := func(signature string) []byte { return abi.Keccak256([]byte(signature)) }
	walletOnly := [][][]byte{{
		topic("SplitUpdated((address[],uint256[],uint256,uint16))"),
		topic("SplitDistributed(address,address,uint256)"),
	}}
	generic := [][][]byte{{
		topic("OwnershipTransferred(address,address)"),
		topic("SetPaused(bool)"),
		topic("ExecCalls((address,uint256,bytes)[])"),
	}}

	query := func(label string, blocks uint64, topics [][][]byte, addresses [][]byte) {
		if blocks > head {
			return
		}

		started := time.Now()
		logs, err := client.Logs(ctx, &LogFilter{
			FromBlock: head - blocks + 1, ToBlock: head, Topics: topics, Addresses: addresses,
		})
		elapsed := time.Since(started).Round(time.Millisecond)

		if err != nil {
			kind := "other error"
			if errors.Is(err, ErrRangeTooLarge) {
				kind = "RANGE LIMIT"
			} else if errors.Is(err, ErrTooManyResults) {
				kind = "RESULT LIMIT"
			}

			t.Logf("getLogs %-28s %9d blocks: %s after %s: %v", label, blocks, kind, elapsed, describe(err))

			return
		}

		stamped := 0

		for i := range logs {
			if logs[i].HasTimestamp {
				stamped++
			}
		}

		t.Logf("getLogs %-28s %9d blocks: %6d logs in %s, %d with blockTimestamp",
			label, blocks, len(logs), elapsed, stamped)
	}

	for _, blocks := range []uint64{1_000, 10_000, 100_000} {
		query("by signature, wallet events", blocks, walletOnly, nil)
	}

	for _, blocks := range []uint64{1_000, 10_000} {
		query("by signature, generic events", blocks, generic, nil)
	}

	splitMain := []byte{
		0x2e, 0xd6, 0xc4, 0xb5, 0xda, 0x63, 0x78, 0xc7, 0x89, 0x7a,
		0xc6, 0x7b, 0xa9, 0xe4, 0x31, 0x02, 0xfe, 0xb6, 0x94, 0xee,
	}

	for _, blocks := range []uint64{10_000, 100_000, 2_000_000} {
		query("by address (SplitMain)", blocks, nil, [][]byte{splitMain})
	}
}

// describe shortens an error to the node's own words.
func describe(err error) string {
	var failure *Error
	if errors.As(err, &failure) {
		message := failure.Message
		if len(message) > 220 {
			message = message[:220] + "…"
		}

		return "code " + itoa(failure.Code) + ": " + message
	}

	return err.Error()
}

func itoa(value int) string {
	if value < 0 {
		return "-" + itoa(-value)
	}

	if value < 10 {
		return string(rune('0' + value))
	}

	return itoa(value/10) + string(rune('0'+value%10))
}
