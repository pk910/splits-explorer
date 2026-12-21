package chain

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/rpc"
)

// The tests in this file talk to real endpoints. They are skipped unless
// SPX_RPC_ENV_FILE names a file with RPC_<CHAIN>=url[,url] lines:
//
//	SPX_RPC_ENV_FILE=<file> go test ./chain -run Live -v
//
// Endpoint URLs carry keys; nothing here prints them.

func liveClient(t *testing.T, key string) rpc.Client {
	t.Helper()

	endpoints := liveEndpoints(t, key)

	logger := logrus.New()
	logger.SetLevel(logrus.ErrorLevel)

	// Gentle: two calls a second.
	client, err := rpc.NewClient(logger, &rpc.Config{Endpoints: endpoints, RequestsPerSecond: 2})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Stop() })

	return client
}

// liveEndpoints returns the endpoints of one entry of the endpoint file, or
// skips the test if there is no file or no such entry.
func liveEndpoints(t *testing.T, key string) []rpc.Endpoint {
	t.Helper()

	path := os.Getenv("SPX_RPC_ENV_FILE")
	if path == "" {
		t.Skip("set SPX_RPC_ENV_FILE to run against real endpoints")
	}

	file, err := os.Open(path)
	require.NoError(t, err)

	defer func() { _ = file.Close() }()

	endpoints := make([]rpc.Endpoint, 0, 4)

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		name, value, ok := strings.Cut(strings.TrimSpace(scanner.Text()), "=")
		if !ok || strings.TrimSpace(name) != key {
			continue
		}

		for _, url := range strings.Split(value, ",") {
			if url = strings.TrimSpace(url); url != "" {
				endpoints = append(endpoints, rpc.Endpoint(url))
			}
		}
	}

	require.NoError(t, scanner.Err())

	if len(endpoints) == 0 {
		t.Skipf("no endpoint configured for %s", key)
	}

	return endpoints
}

// splitCreatedDiscoverer follows the wallets the v2 factories create: the
// split's address is the first indexed argument of every SplitCreated
// event.
type splitCreatedDiscoverer struct {
	contracts Contracts
}

func (d splitCreatedDiscoverer) Discover(log *Log) ([]NewContract, error) {
	source, ok := d.contracts.Source(log.Address)
	if !ok || !strings.Contains(string(source), "SplitFactory") || len(log.Topics) != 2 {
		return nil, nil
	}

	return []NewContract{{Address: log.Topics[1][12:], Kind: KindSplitWalletV2}}, nil
}

// TestLiveFetchTwoPasses fetches a range of Ethereum mainnet in which a v2
// split is created and configured in one transaction (block 26,637,107, one
// of the recorded fixtures of package abi) with nothing followed at the
// start.
func TestLiveFetchTwoPasses(t *testing.T) {
	client := liveClient(t, "RPC_MAINNET")

	cfg, err := LoadConfig("mainnet")
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	require.NoError(t, CheckChainID(ctx, client, cfg))

	logger := logrus.New()
	logger.SetLevel(logrus.ErrorLevel)

	fetcher, err := NewLogFetcher(logger, client, cfg, splitCreatedDiscoverer{contracts: cfg}, &FetcherConfig{})
	require.NoError(t, err)

	logs, err := fetcher.Fetch(ctx, 26_637_050, 26_637_150, emptyTracked{})
	require.NoError(t, err)
	require.NotEmpty(t, logs)

	wallet, err := hexAddress("af18bf080e38a78b1f1bcab36e29be447e5499c6")
	require.NoError(t, err)

	splitUpdated := abi.Keccak256([]byte("SplitUpdated((address[],uint256[],uint256,uint16))"))
	splitCreated := abi.Keccak256(
		[]byte("SplitCreated(address,(address[],uint256[],uint256,uint16),address,address,uint256)"))

	var updatedAt, createdAt, bySource, byWallet int

	updatedAt, createdAt = -1, -1

	for i := range logs {
		if i > 0 {
			previous := &logs[i-1]
			ordered := previous.Block < logs[i].Block ||
				(previous.Block == logs[i].Block && previous.LogIndex < logs[i].LogIndex)
			require.True(t, ordered, "log %d is out of order", i)
		}

		require.NotZero(t, logs[i].Timestamp)

		if _, fixed := cfg.Source(logs[i].Address); fixed {
			bySource++
		} else {
			byWallet++
		}

		if logs[i].Block != 26_637_107 {
			continue
		}

		switch {
		case bytes.Equal(logs[i].Address, wallet) && bytes.Equal(logs[i].Topics[0], splitUpdated):
			updatedAt = i
		case bytes.Equal(logs[i].Topics[0], splitCreated):
			createdAt = i
		}
	}

	t.Logf("%d logs: %d of fixed contracts, %d of wallets created in the range", len(logs), bySource, byWallet)

	require.NotEqual(t, -1, createdAt, "SplitCreated not fetched")
	require.NotEqual(t, -1, updatedAt, "SplitUpdated of the new wallet not fetched")
	assert.Equal(t, uint64(262), logs[createdAt].LogIndex)
	assert.Equal(t, uint64(260), logs[updatedAt].LogIndex)

	// The wallet's own event comes BEFORE the factory's SplitCreated in the
	// block: the split initialises itself first.
	assert.Less(t, updatedAt, createdAt)
	t.Logf("block 26637107: SplitUpdated of the new wallet at log %d, SplitCreated at log %d, timestamp %d",
		logs[updatedAt].LogIndex, logs[createdAt].LogIndex, logs[createdAt].Timestamp)

	head, err := NewHeadReader(client, cfg.Finality)
	require.NoError(t, err)

	finalized, err := head.FinalizedBlock(ctx)
	require.NoError(t, err)
	assert.Greater(t, finalized, uint64(26_637_150))

	// decimals() of USDC, and a call to an address without code.
	caller := NewCaller(client)

	usdc, err := hexAddress("a0b86991c6218b36c1d19d4a2e9eb0ce3606eb48")
	require.NoError(t, err)

	decimals, err := caller.Call(ctx, usdc, []byte{0x31, 0x3c, 0xe5, 0x67})
	require.NoError(t, err)
	assert.Equal(t, pad32([]byte{6}), decimals)

	_, err = caller.Call(ctx, wallet[:19:19], nil)
	require.Error(t, err)

	nobody, err := hexAddress("00000000000000000000000000000000000000ff")
	require.NoError(t, err)

	_, err = caller.Call(ctx, nobody, []byte{0x31, 0x3c, 0xe5, 0x67})
	require.ErrorIs(t, err, ErrReverted)
}

// TestLiveAddressGroups measures whether an endpoint takes 500 addresses in
// one eth_getLogs query, and how long it needs.
func TestLiveAddressGroups(t *testing.T) {
	for _, key := range []string{"RPC_MAINNET", "RPC_BASE", "RPC_XDAI"} {
		t.Run(key, func(t *testing.T) {
			client := liveClient(t, key)

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()

			latest, err := client.BlockByTag(ctx, rpc.TagFinalized)
			require.NoError(t, err)

			for _, count := range []int{500, 2000} {
				addresses := make([][]byte, 0, count)
				for i := 1; i <= count; i++ {
					addresses = append(addresses, addr(i))
				}

				started := time.Now()
				logs, err := client.Logs(ctx, &rpc.LogFilter{
					FromBlock: latest.Number - 4_999, ToBlock: latest.Number, Addresses: addresses,
				})
				elapsed := time.Since(started).Round(time.Millisecond)

				if err != nil {
					t.Logf("%d addresses, 5000 blocks: REFUSED after %s: %v", count, elapsed, err)

					continue
				}

				t.Logf("%d addresses, 5000 blocks: %d logs in %s", count, len(logs), elapsed)
			}
		})
	}
}

type emptyTracked struct{}

func (emptyTracked) Kind([]byte) (Kind, bool) { return KindUnknown, false }

func (emptyTracked) Addresses(Kind) [][]byte { return nil }

func hexAddress(digits string) ([]byte, error) {
	address, err := parseAddress("0x" + digits)
	if err != nil {
		return nil, err
	}

	return address[:], nil
}
