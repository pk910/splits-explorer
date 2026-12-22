package chain

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/rpc"
	"github.com/pk910/splits-explorer/indexer/rpc/rpctest"
)

// addr builds a test address from a number.
func addr(n int) []byte {
	out := make([]byte, 20)
	out[0] = 0xa0
	out[16], out[17], out[18], out[19] = byte(n>>24), byte(n>>16), byte(n>>8), byte(n)

	return out
}

func topicOf(signature string) []byte { return abi.Keccak256([]byte(signature)) }

func hex0x(data []byte) string { return "0x" + hex.EncodeToString(data) }

func pad32(data []byte) []byte {
	out := make([]byte, 32)
	copy(out[32-len(data):], data)

	return out
}

// fakeLog is a log on the fake chain.
type fakeLog struct {
	block   uint64
	index   uint64
	address []byte
	topics  [][]byte
	data    []byte
}

// seenQuery is an eth_getLogs query the fake node received.
type seenQuery struct {
	from, to  uint64
	addresses int
	topics    int
	refused   bool
}

func (q seenQuery) width() uint64 { return q.to - q.from + 1 }

// fakeChain is a JSON-RPC node with a fixed set of logs and the limits of a
// real provider.
type fakeChain struct {
	t *testing.T

	mu   sync.Mutex
	logs []fakeLog
	head uint64
	// finalized is the block the tag "finalized" points at; zero means the
	// node does not know the tag.
	finalized uint64
	// maxRange refuses queries over more blocks; zero is no limit.
	maxRange uint64
	// maxResults refuses queries that match more logs; zero is no limit.
	// suggest adds a block range that would work to the refusal.
	maxResults int
	suggest    bool
	// withTimestamps adds blockTimestamp to logs, as newer nodes do.
	withTimestamps bool
	// needAddress refuses queries without an address.
	needAddress bool
	// removed marks every log as removed.
	removed bool
	// failFrom, if not zero, fails every log query that starts at or after
	// this block.
	failFrom uint64

	queries    []seenQuery
	blockCalls []uint64
}

func timestampOf(block uint64) uint64 { return 1_700_000_000 + 2*block }

func txHashOf(block, index uint64) []byte {
	return abi.Keccak256([]byte(fmt.Sprintf("tx-%d-%d", block, index/2)))
}

// emit adds a log. Log indexes are given by the caller so that tests can
// add logs in any order.
func (c *fakeChain) emit(block, index uint64, address []byte, data []byte, topics ...[]byte) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.logs = append(c.logs, fakeLog{block: block, index: index, address: address, topics: topics, data: data})
	sort.Slice(c.logs, func(i, j int) bool {
		if c.logs[i].block != c.logs[j].block {
			return c.logs[i].block < c.logs[j].block
		}

		return c.logs[i].index < c.logs[j].index
	})
}

func (c *fakeChain) seen() []seenQuery {
	c.mu.Lock()
	defer c.mu.Unlock()

	return append([]seenQuery(nil), c.queries...)
}

func (c *fakeChain) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.queries, c.blockCalls = nil, nil
}

func (c *fakeChain) blocksAsked() []uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()

	return append([]uint64(nil), c.blockCalls...)
}

type wireFilter struct {
	FromBlock string     `json:"fromBlock"`
	ToBlock   string     `json:"toBlock"`
	Address   []string   `json:"address"`
	Topics    [][]string `json:"topics"`
}

func quantity(t *testing.T, text string) uint64 {
	t.Helper()

	value, err := strconv.ParseUint(strings.TrimPrefix(text, "0x"), 16, 64)
	require.NoError(t, err)

	return value
}

func (c *fakeChain) handle(method string, params []json.RawMessage) (any, *rpctest.Error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	switch method {
	case "eth_chainId":
		return "0x2105", nil
	case "eth_getLogs":
		var filter wireFilter
		require.NoError(c.t, json.Unmarshal(params[0], &filter))

		return c.getLogs(&filter)
	case "eth_getBlockByNumber":
		var reference string
		require.NoError(c.t, json.Unmarshal(params[0], &reference))

		var number uint64

		switch reference {
		case "latest":
			number = c.head
		case "finalized":
			if c.finalized == 0 {
				return nil, &rpctest.Error{Code: -32602, Message: "invalid block tag finalized"}
			}

			number = c.finalized
		default:
			number = quantity(c.t, reference)
			c.blockCalls = append(c.blockCalls, number)
		}

		return map[string]any{
			"number":     rpctest.Quantity(number),
			"hash":       hex0x(abi.Keccak256([]byte(fmt.Sprintf("block-%d", number)))),
			"parentHash": hex0x(abi.Keccak256([]byte(fmt.Sprintf("block-%d", number-1)))),
			"timestamp":  rpctest.Quantity(timestampOf(number)),
		}, nil
	case "eth_call":
		var message map[string]string
		require.NoError(c.t, json.Unmarshal(params[0], &message))

		switch message["to"] {
		case hex0x(addr(1)):
			return hex0x(pad32([]byte{18})), nil
		case hex0x(addr(2)):
			return nil, &rpctest.Error{Code: 3, Message: "execution reverted"}
		default:
			return "0x", nil
		}
	default:
		return nil, &rpctest.Error{Code: -32601, Message: "the method " + method + " does not exist"}
	}
}

func (c *fakeChain) getLogs(filter *wireFilter) (any, *rpctest.Error) {
	from, to := quantity(c.t, filter.FromBlock), quantity(c.t, filter.ToBlock)

	topicCount := 0
	if len(filter.Topics) > 0 {
		topicCount = len(filter.Topics[0])
	}

	query := seenQuery{from: from, to: to, addresses: len(filter.Address), topics: topicCount}

	refuse := func(code int, message string) (any, *rpctest.Error) {
		query.refused = true
		c.queries = append(c.queries, query)

		return nil, &rpctest.Error{Code: code, Message: message}
	}

	if c.failFrom != 0 && from >= c.failFrom {
		return refuse(-32000, "the node is broken")
	}

	if c.needAddress && len(filter.Address) == 0 {
		return refuse(-32701, "Please specify an address in your request")
	}

	if c.maxRange != 0 && to-from+1 > c.maxRange {
		return refuse(-32602, fmt.Sprintf("range %d exceeds limit of %d", to-from, c.maxRange))
	}

	addresses := make(map[string]bool, len(filter.Address))
	for _, address := range filter.Address {
		addresses[address] = true
	}

	matched := make([]map[string]any, 0, 16)

	var lastFit uint64

	for i := range c.logs {
		log := &c.logs[i]

		if log.block < from || log.block > to {
			continue
		}

		if len(addresses) > 0 && !addresses[hex0x(log.address)] {
			continue
		}

		if topicCount > 0 {
			found := false

			for _, alternative := range filter.Topics[0] {
				found = found || (len(log.topics) > 0 && alternative == hex0x(log.topics[0]))
			}

			if !found {
				continue
			}
		}

		if c.maxResults == 0 || len(matched) < c.maxResults {
			lastFit = log.block
		}

		topics := make([]string, 0, len(log.topics))
		for _, topic := range log.topics {
			topics = append(topics, hex0x(topic))
		}

		entry := map[string]any{
			"address":          hex0x(log.address),
			"topics":           topics,
			"data":             hex0x(log.data),
			"blockNumber":      rpctest.Quantity(log.block),
			"blockHash":        hex0x(abi.Keccak256([]byte(fmt.Sprintf("block-%d", log.block)))),
			"transactionHash":  hex0x(txHashOf(log.block, log.index)),
			"transactionIndex": rpctest.Quantity(log.index / 2),
			"logIndex":         rpctest.Quantity(log.index),
			"removed":          c.removed,
		}

		if c.withTimestamps {
			entry["blockTimestamp"] = rpctest.Quantity(timestampOf(log.block))
		}

		matched = append(matched, entry)
	}

	if c.maxResults != 0 && len(matched) > c.maxResults {
		message := fmt.Sprintf("query returned more than %d results", c.maxResults)
		if c.suggest {
			// The last block that still fits whole, as Infura proposes it.
			message += fmt.Sprintf(". Try with this block range [0x%x, 0x%x].", from, max(lastFit, from+1)-1)
		}

		return refuse(-32005, message)
	}

	c.queries = append(c.queries, query)

	return matched, nil
}

// fakeTracked is the followed contracts a test starts with.
type fakeTracked map[string]Kind

func (f fakeTracked) Kind(address []byte) (Kind, bool) {
	kind, ok := f[string(address)]

	return kind, ok
}

func (f fakeTracked) Addresses(kind Kind) [][]byte {
	out := make([][]byte, 0, len(f))

	for address, candidate := range f {
		if candidate == kind {
			out = append(out, []byte(address))
		}
	}

	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i], out[j]) < 0 })

	return out
}

// createdTopic marks the fake factory event "Created(address indexed, uint8
// kind)": the discoverer below follows the address in topic 1 as the kind
// in the data.
var createdTopic = topicOf("Created(address,uint8)")

type fakeDiscoverer struct {
	fail bool
	seen []uint64 // log indexes, in the order they were shown
}

func (d *fakeDiscoverer) Discover(log *Log) ([]NewContract, error) {
	d.seen = append(d.seen, log.Block*1000+log.LogIndex)

	if d.fail {
		return nil, fmt.Errorf("cannot decode log %d", log.LogIndex)
	}

	if len(log.Topics) != 2 || !bytes.Equal(log.Topics[0], createdTopic) {
		return nil, nil
	}

	return []NewContract{{Address: log.Topics[1][12:], Kind: Kind(log.Data[31])}}, nil
}

// created emits the fake factory event.
func (c *fakeChain) created(block, index uint64, factory, contract []byte, kind Kind) {
	c.emit(block, index, factory, pad32([]byte{byte(kind)}), createdTopic, pad32(contract))
}

// testContracts is a small chain configuration: three fixed contracts.
func testContracts(t *testing.T) *Config {
	t.Helper()

	cfg := &Config{
		Name: "base", ID: 8453,
		NativeToken: NativeToken{Symbol: "ETH", Decimals: 18},
		Finality:    Finality{Mode: FinalityFinalized},
		Features:    []Feature{FeatureSplitsV2},
		Contracts: []FixedContract{
			{Source: SourceSplitMain, Address: hex0x(addr(1001)), StartBlock: 100},
			{Source: SourcePullSplitFactory, Address: hex0x(addr(1002)), StartBlock: 200},
			{Source: SourceSwapperFactory, Address: hex0x(addr(1003)), StartBlock: 300},
		},
	}
	require.NoError(t, cfg.Validate())

	return cfg
}

type fixture struct {
	chain      *fakeChain
	server     *rpctest.Server
	client     rpc.Client
	discoverer *fakeDiscoverer
	contracts  *Config
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	node := &fakeChain{t: t, head: 100_000, finalized: 99_990}
	server := rpctest.NewServer(t, node.handle)

	logger := logrus.New()
	logger.SetLevel(logrus.PanicLevel)

	client, err := rpc.NewClient(logger, &rpc.Config{
		Endpoints:         []rpc.Endpoint{rpc.Endpoint(server.URL())},
		RequestsPerSecond: -1,
		MaxAttempts:       2,
	})
	require.NoError(t, err)
	require.NoError(t, client.Start(context.Background()))
	t.Cleanup(func() { require.NoError(t, client.Stop()) })

	return &fixture{
		chain: node, server: server, client: client,
		discoverer: new(fakeDiscoverer), contracts: testContracts(t),
	}
}

func (f *fixture) fetcher(t *testing.T, cfg FetcherConfig) LogFetcher {
	t.Helper()

	logger := logrus.New()
	logger.SetLevel(logrus.PanicLevel)

	created, err := NewLogFetcher(logger, f.client, f.contracts, f.discoverer, &cfg)
	require.NoError(t, err)

	return created
}

// positions lists logs as block*1000+logIndex, for short assertions.
func positions(logs []Log) []uint64 {
	out := make([]uint64, 0, len(logs))
	for i := range logs {
		out = append(out, logs[i].Block*1000+logs[i].LogIndex)
	}

	return out
}
