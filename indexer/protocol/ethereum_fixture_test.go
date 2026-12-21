package protocol

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
)

// The fixtures of Ethereum mainnet's SplitMain live in testdata/ethereum.
// They are fixtures like those of fixture_test.go with what the handlers of
// ethereum.go read besides the logs: sender, target and input of every
// transaction and, where a rule of the ladder needs them, the transaction's
// logs of the fixed contracts (topics only). Calls holds the reads of
// SplitMain (getHash, getController) and of liquid splits, made at the
// block of the event.
//
// corpus.json in the same directory is not a fixture of this kind
// (ethereum_corpus_test.go).
type ethereumFixture struct {
	fixture

	Transactions map[string]fixtureTransaction `json:"transactions"`
	Receipts     map[string][]fixtureLog       `json:"receipts"`
}

type fixtureTransaction struct {
	From string `json:"from"`
	// To is null for a contract creation.
	To    *string `json:"to"`
	Input string  `json:"input"`
}

func ethereumFixtureFiles(t *testing.T) []string {
	t.Helper()

	all, err := filepath.Glob(filepath.Join("testdata", "ethereum", "mainnet_*.json"))
	require.NoError(t, err)
	require.NotEmpty(t, all)

	return all
}

func loadEthereumFixture(t *testing.T, file string) *ethereumFixture {
	t.Helper()

	raw, err := os.ReadFile(file)
	require.NoError(t, err)

	fx := &ethereumFixture{}
	require.NoError(t, json.Unmarshal(raw, fx), file)
	require.NotEmpty(t, fx.Logs, file)
	require.NotEmpty(t, fx.Expect.Events, file)

	return fx
}

// runEthereumFixture runs a fixture's logs, one batch per block, and
// compares the store with the fixture's rows.
func runEthereumFixture(t *testing.T, fx *ethereumFixture, policy account.EventPolicy) {
	t.Helper()

	env := fixtureEnv(t, &fx.fixture)
	env.policy = policy

	m := &mainnetEnv{
		testEnv:      env,
		transactions: make(map[string]*chain.Transaction, len(fx.Transactions)),
		receipts:     make(map[string][]chain.Log, len(fx.Receipts)),
	}

	for hash, raw := range fx.Transactions {
		transaction := &chain.Transaction{From: unhex(t, raw.From), Input: unhex(t, raw.Input)}
		if raw.To != nil {
			transaction.To = unhex(t, *raw.To)
		}

		m.transactions[string(unhex(t, hash))] = transaction
	}

	for hash, list := range fx.Receipts {
		logs := make([]chain.Log, 0, len(list))

		for _, raw := range list {
			log := chain.Log{Address: unhex(t, raw.Address), LogIndex: raw.LogIndex}
			for _, topic := range raw.Topics {
				log.Topics = append(log.Topics, unhex(t, topic))
			}

			logs = append(logs, log)
		}

		m.receipts[string(unhex(t, hash))] = logs
	}

	discoverer := NewDiscoverer(env.chain)
	handled := 0

	for _, logs := range fixtureBlocks(t, &fx.fixture) {
		txn := m.begin()
		txn.block = logs[0].Block

		// The discoverer names exactly the contracts the handlers start
		// to follow.
		before := len(env.tracked)
		discovered := 0
		createdAt := make(map[string]uint64, 1)

		for i := range logs {
			created, err := discoverer.Discover(&logs[i])
			require.NoError(t, err)

			for _, contract := range created {
				createdAt[string(contract.Address)] = logs[i].LogIndex
				discovered++
			}
		}

		for i := range logs {
			ok, err := Dispatch(t.Context(), txn, &logs[i])
			require.NoError(t, err)

			// A log kept for a contract created later in the block is
			// reported as not handled when it arrives.
			if ok || logs[i].LogIndex < createdAt[string(logs[i].Address)] {
				handled++
			}
		}

		// A CreateLiquidSplit the handler skips is discovered and not
		// followed.
		assert.LessOrEqual(t, len(env.tracked)-before, discovered, "discovered contracts")
		env.commit(txn.testTxn)
	}

	assert.Equal(t, len(fx.Logs), handled, "handled logs")

	// Every transaction was needed, and read once per batch at most.
	assert.LessOrEqual(t, m.inputReads, len(fx.Logs))

	checkEvents(t, env, &fx.fixture)
	checkState(t, env, &fx.fixture)
	checkLiquidSplits(t, env, &fx.fixture)

	for _, row := range fx.Expect.Accounts {
		if row.Type == typeUser.SubgraphName() {
			assert.Nil(t, env.registry[string(unhex(t, row.ID))], "registry entry of %s", row.ID)

			continue
		}

		contract := env.registry[string(unhex(t, row.ID))]
		require.NotNil(t, contract, "registry entry of %s", row.ID)
		assert.Equal(t, row.Type, contract.GetType().SubgraphName())
		assert.Equal(t, row.CreatedBlock, contract.GetCreatedBlock())
	}
}

func TestEthereumFixtures(t *testing.T) {
	policies := []struct {
		name   string
		policy account.EventPolicy
	}{
		{"default policy", account.DefaultEventPolicy()},
		// Everything the dump has, each event an entry of its own.
		{"store everything", account.EventPolicy{}},
	}

	for _, file := range ethereumFixtureFiles(t) {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		fx := loadEthereumFixture(t, file)

		for _, variant := range policies {
			t.Run(name+"/"+variant.name, func(t *testing.T) {
				runEthereumFixture(t, fx, variant.policy)
			})
		}
	}
}

// TestEthereumFixtureChains checks the fixtures' own description of their
// chain against the chain configuration the indexer runs with.
func TestEthereumFixtureChains(t *testing.T) {
	for _, file := range ethereumFixtureFiles(t) {
		fx := loadEthereumFixture(t, file)

		contracts, err := chain.LoadConfig(fx.Chain)
		require.NoError(t, err, file)
		assert.Equal(t, fx.ChainID, contracts.ChainID(), file)
		assert.True(t, contracts.Feature(chain.FeatureEthereum), file)
		assert.Contains(t, fx.Features, string(chain.FeatureEthereum), file)

		for source, address := range fx.Contracts {
			got, ok := contracts.Source(unhex(t, address))
			assert.True(t, ok, "%s: %s", file, source)
			assert.Equal(t, chain.Source(source), got, file)
		}

		// A fixture holds no URL and nothing but lowercase hex.
		raw, err := os.ReadFile(file)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), "http", file)
	}
}
