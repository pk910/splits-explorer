package protocol

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// The corpus: every transaction of Ethereum mainnet in
// 2025 and 2026 that created or updated a Splits v1 split, up to the Postgres
// dump of 2026-12-15 (215 transactions, 235 events). The file's description
// says what it holds. Nothing was sampled.
type corpusFixture struct {
	Description  string                  `json:"description"`
	Chain        string                  `json:"chain"`
	ChainID      uint64                  `json:"chainId"`
	Contracts    map[string]string       `json:"contracts"`
	Latest       map[string]corpusLatest `json:"latest"`
	Transactions []corpusTransaction     `json:"transactions"`
	// Lost are transactions whose call handlers the Splits indexer did
	// not run.
	Lost []corpusTransaction `json:"lost"`
}

// corpusLatest is what SplitMain answered for a split on 2026-12-21.
type corpusLatest struct {
	Hash       string `json:"hash"`
	Controller string `json:"controller"`
}

type corpusTransaction struct {
	Hash  string `json:"hash"`
	Block uint64 `json:"block"`
	Index uint32 `json:"index"`
	From  string `json:"from"`
	To    string `json:"to"`
	Input string `json:"input"`
	// Logs are the transaction's logs of the contracts in Contracts,
	// without their data.
	Logs   []fixtureLog  `json:"logs"`
	Events []corpusEvent `json:"events"`
}

type corpusEvent struct {
	LogIndex  uint64 `json:"logIndex"`
	Kind      string `json:"kind"`
	Split     string `json:"split"`
	Timestamp uint64 `json:"timestamp"`
	// Hash is getHash(split) at the transaction's block.
	Hash string `json:"hash"`
	// Recipients are the dump's rows at the block: idx, account, ownership.
	Recipients [][3]string `json:"recipients"`
	Partial    bool        `json:"partial"`
	Superseded bool        `json:"superseded"`
	// NoRows marks an event the dump has no rows for.
	NoRows bool `json:"noRows"`
	// Controller and DistributorFee are those of the dump's split row, if
	// the row has not changed after the block.
	Controller     *string `json:"controller"`
	DistributorFee *string `json:"distributorFee"`
	// LiquidSplit is the liquid split that controls an updated split.
	LiquidSplit *corpusLiquidSplit `json:"liquidSplit"`
	// SeedController is the controller of any other updated split.
	SeedController *string `json:"seedController"`
}

type corpusLiquidSplit struct {
	Address        string      `json:"address"`
	DistributorFee string      `json:"distributorFee"`
	Holders        [][2]string `json:"holders"`
}

func loadCorpus(t *testing.T) *corpusFixture {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("testdata", "ethereum", "corpus.json"))
	require.NoError(t, err)

	corpus := &corpusFixture{}
	require.NoError(t, json.Unmarshal(raw, corpus))

	return corpus
}

// corpusEnv prepares the files one transaction of the corpus starts from:
// the splits it updates, without recipients, and the liquid splits that
// control them, with the holders of that block.
func corpusEnv(t *testing.T, corpus *corpusFixture, tx *corpusTransaction) *mainnetEnv {
	t.Helper()

	m := newMainnetEnv(t)
	m.chain.sources = make(map[string]chain.Source, len(corpus.Contracts))

	for source, address := range corpus.Contracts {
		m.chain.sources[string(unhex(t, address))] = chain.Source(source)
	}

	ctx := context.Background()
	txn := m.testEnv.begin()
	log := testLog(testSplitMain, tx.Block-1, 0x70, 1)
	run := newLogRun(txn, &log)
	seeded := make(map[string]struct{}, 1)

	for i := range tx.Events {
		event := &tx.Events[i]

		if event.LiquidSplit != nil {
			if _, done := seeded[event.LiquidSplit.Address]; !done {
				seedCorpusLiquidSplit(t, run, event)
			}

			seeded[event.LiquidSplit.Address] = struct{}{}
		}

		// A split the transaction creates is not there before.
		_, done := seeded[event.Split]
		seeded[event.Split] = struct{}{}

		if done || event.Kind != "update" {
			continue
		}

		split := &splitspb.Split{
			PendingController: zeroAddress, Creator: zeroAddress,
			Direction: splitspb.Direction_DIRECTION_PULL,
		}

		switch {
		case event.LiquidSplit != nil:
			split.Controller = unhex(t, event.LiquidSplit.Address)
		case event.SeedController != nil:
			split.Controller = unhex(t, *event.SeedController)
		default:
			require.Fail(t, "update without a controller to start from", event.Split)
		}

		address := unhex(t, event.Split)
		require.NoError(t, run.createAccount(ctx, address, splitspb.AccountType_ACCOUNT_TYPE_SPLIT))
		require.NoError(t, run.saveSplit(ctx, address, split))
		require.NoError(t, run.markPayoutSplit(ctx, address, split.GetController()))
	}

	require.NoError(t, run.finish(ctx))
	m.commit(txn)

	m.transactions[string(unhex(t, tx.Hash))] = &chain.Transaction{
		From: unhex(t, tx.From), To: unhex(t, tx.To), Input: unhex(t, tx.Input),
	}

	receipt := make([]chain.Log, 0, len(tx.Logs))

	for _, raw := range tx.Logs {
		entry := chain.Log{Address: unhex(t, raw.Address), LogIndex: raw.LogIndex}
		for _, topic := range raw.Topics {
			entry.Topics = append(entry.Topics, unhex(t, topic))
		}

		receipt = append(receipt, entry)
	}

	m.receipts[string(unhex(t, tx.Hash))] = receipt

	return m
}

// seedCorpusLiquidSplit stores the liquid split that controls the split of
// an event, with the holders of the event's block.
func seedCorpusLiquidSplit(t *testing.T, run *logRun, event *corpusEvent) {
	t.Helper()

	ctx := context.Background()
	liquid := unhex(t, event.LiquidSplit.Address)
	list := &holders{}

	for _, entry := range event.LiquidSplit.Holders {
		list.entries = append(list.entries, &holder{
			account: unhex(t, entry[0]), ownership: big10(entry[1]),
		})
	}

	require.NoError(t, run.createAccount(ctx, liquid, splitspb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT))

	account, err := run.account(ctx, liquid)
	require.NoError(t, err)
	require.NoError(t, run.setSettings(ctx, account, &splitspb.LiquidSplit{
		DistributorFee: amountBytes(big10(event.LiquidSplit.DistributorFee)),
		Split:          unhex(t, event.Split),
		FactoryCreated: true,
	}))
	require.NoError(t, run.saveHolders(ctx, liquid, list))
}

// corpusResult counts the events of the corpus by the rung that found
// their recipients.
type corpusResult struct {
	byRung     map[recoveryRung]int
	byRule     map[string]int
	unverified int
	// byCall counts the transactions by how SplitMain was called.
	byCall map[string]int
}

// runCorpus runs every CreateSplit and UpdateSplit event of transactions of
// the corpus through Dispatch, each transaction on its own store, and
// compares the splits' settings and members with the dump. atBlock chooses what getHash
// answers: the hash of the transaction's block (an indexer that follows the
// chain) or the one of 2026-12-21 (an indexer that replays history).
func runCorpus(
	t *testing.T,
	corpus *corpusFixture,
	transactions []corpusTransaction,
	atBlock bool,
) corpusResult {
	t.Helper()

	result := corpusResult{
		byRung: make(map[recoveryRung]int, 5), byRule: make(map[string]int, 4),
		byCall: make(map[string]int, 3),
	}

	for i := range transactions {
		tx := &transactions[i]
		m := corpusEnv(t, corpus, tx)
		txHash := unhex(t, tx.Hash)

		for j := range tx.Events {
			event := &tx.Events[j]
			latest := corpus.Latest[event.Split]
			hash := latest.Hash

			if atBlock {
				hash = event.Hash
			}

			m.mainnetCall("getHash(address)", unhex(t, event.Split), unhex(t, hash))
			m.mainnetCall("getController(address)", unhex(t, event.Split), unhex(t, latest.Controller))
		}

		txn := m.begin()
		logs := m.receipts[string(txHash)]
		handled := 0

		for j := range logs {
			log := logs[j]
			if source, _ := m.chain.Source(log.Address); source != chain.SourceSplitMain {
				continue
			}

			log.Block, log.TxHash, log.TxIndex = tx.Block, txHash, tx.Index

			// The other logs of SplitMain have no data here.
			isEvent := false

			for k := range tx.Events {
				if tx.Events[k].LogIndex == log.LogIndex {
					log.Timestamp = tx.Events[k].Timestamp
					isEvent = true
				}
			}

			if !isEvent {
				continue
			}

			ok, err := Dispatch(t.Context(), txn, &log)
			require.NoError(t, err, tx.Hash)
			require.True(t, ok, tx.Hash)

			handled++
		}

		require.Equal(t, len(tx.Events), handled, tx.Hash)

		stored, ok := txn.Tx(txHash).Get(scratchEthereum)
		require.True(t, ok, tx.Hash)

		state, ok := stored.(*ethereumTx)
		require.True(t, ok)
		require.Len(t, state.recoveries, len(tx.Events), tx.Hash)

		best := rungUnknown

		for j, recovery := range state.recoveries {
			event := &tx.Events[j]
			require.Equal(t, event.LogIndex, recovery.logIndex)

			result.byRung[recovery.rung]++

			if recovery.rule != "" {
				result.byRule[recovery.rule]++
			}

			if recovery.rung != rungUnknown && !recovery.verified {
				result.unverified++
			}

			if best == rungUnknown || (recovery.rung != rungUnknown && recovery.rung < best) {
				best = recovery.rung
			}

			checkCorpusEvent(t, txn, tx, event, recovery)
		}

		switch best {
		case rungDirect:
			result.byCall["direct"]++
		case rungEmbedded:
			result.byCall["embedded"]++
		default:
			result.byCall["contract-built"]++
		}
	}

	return result
}

// checkCorpusEvent compares the split an event left in the batch with the
// dump's rows.
func checkCorpusEvent(
	t *testing.T,
	txn *mainnetTxn,
	tx *corpusTransaction,
	event *corpusEvent,
	recovery splitRecovery,
) {
	t.Helper()

	what := tx.Hash + " log " + strconv.FormatUint(event.LogIndex, 10)

	account, err := txn.Account(context.Background(), unhex(t, event.Split))
	require.NoError(t, err)

	split := account.Split()
	require.NotNil(t, split, what)

	if event.Superseded || event.NoRows {
		return
	}

	all, err := account.Members(context.Background())
	require.NoError(t, err)

	members := make([]*splitspb.Member, 0, len(all))

	for _, entry := range all {
		if !entry.GetFormer() {
			members = append(members, entry)
		}
	}

	sort.Slice(members, func(i, j int) bool { return members[i].GetIndex() < members[j].GetIndex() })

	assert.Equal(t, recovery.rung == rungUnknown, split.GetRecipientsUnknown(), what)

	if recovery.rung == rungUnknown {
		assert.Empty(t, members, what)

		return
	}

	got := make([][3]string, 0, len(members))
	for _, entry := range members {
		got = append(got, [3]string{
			strconv.FormatUint(uint64(entry.GetIndex()), 10),
			hexAddress(entry.GetAddress()), amountOf(entry.GetShare()).String(),
		})
	}

	if event.Partial {
		assert.Subset(t, got, event.Recipients, what)
	} else {
		assert.Equal(t, event.Recipients, got, what)
	}

	if event.DistributorFee != nil {
		assert.Equal(t, *event.DistributorFee, amountOf(split.GetDistributorFee()).String(), what)
	}

	if event.Controller != nil {
		assert.Equal(t, *event.Controller, hexAddress(split.GetController()), what)
	}
}

func TestEthereumCorpus(t *testing.T) {
	corpus := loadCorpus(t)

	contracts, err := chain.LoadConfig(corpus.Chain)
	require.NoError(t, err)
	assert.Equal(t, corpus.ChainID, contracts.ChainID())

	for source, address := range corpus.Contracts {
		got, ok := contracts.Source(unhex(t, address))
		assert.True(t, ok, source)
		assert.Equal(t, chain.Source(source), got)
	}

	events := 0
	for i := range corpus.Transactions {
		events += len(corpus.Transactions[i].Events)
	}

	require.Len(t, corpus.Transactions, 215)
	require.Equal(t, 235, events)

	// What each rung recovers. The transactions fall into three groups: 107
	// direct, 20 embedded, 88 built by a contract.
	byCall := map[string]int{"direct": 107, "embedded": 20, "contract-built": 88}
	byRung := map[recoveryRung]int{rungDirect: 107, rungEmbedded: 20, rungFactory: 49, rungArrays: 59}
	byRule := map[string]int{
		ruleLiquidSplitPlaceholder: 16, ruleLiquidSplitHolders: 12, ruleRecoup: 1, ruleDiversifier: 20,
	}

	// An indexer that follows the chain reads the hash of a block close to
	// the event's: every candidate is confirmed, nothing stays unknown.
	t.Run("with the hash of the event's block", func(t *testing.T) {
		result := runCorpus(t, corpus, corpus.Transactions, true)

		assert.Equal(t, byRung, result.byRung)
		assert.Equal(t, byRule, result.byRule)
		assert.Equal(t, byCall, result.byCall)
		assert.Zero(t, result.unverified)
	})

	// An indexer that replays these two years reads today's hash. The
	// splits that were changed again since have another one: their
	// calls of rungs 1 and 2 are accepted on their form.
	t.Run("with the hash of 2026-12-21", func(t *testing.T) {
		result := runCorpus(t, corpus, corpus.Transactions, false)

		assert.Equal(t, byRung, result.byRung)
		assert.Equal(t, byRule, result.byRule)
		assert.Equal(t, byCall, result.byCall)
		assert.Equal(t, 11, result.unverified)
	})

	// One transaction of October 2026 whose call handlers the Splits
	// indexer did not run (the dump has its events and none of its ten
	// splits): a contract's constructor has the factory create ten liquid
	// splits and distributes one of them.
	t.Run("a transaction the Splits indexer lost", func(t *testing.T) {
		require.Len(t, corpus.Lost, 1)

		for _, atBlock := range []bool{true, false} {
			result := runCorpus(t, corpus, corpus.Lost, atBlock)

			// Ten splits with the placeholder recipients, and the update
			// of the tenth to its liquid split's holders. The tenth has
			// the hash of the update: its creation is accepted because
			// the liquid split names it as its payout split.
			assert.Equal(t, map[recoveryRung]int{rungFactory: 11}, result.byRung)
			assert.Equal(t, map[string]int{
				ruleLiquidSplitPlaceholder: 10, ruleLiquidSplitHolders: 1,
			}, result.byRule)
			assert.Equal(t, 1, result.unverified)
		}
	})
}
