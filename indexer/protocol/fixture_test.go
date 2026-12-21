package protocol

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// A fixture is one scenario of real history: the raw logs of a few
// transactions as an RPC node returns them, and the rows the Splits Postgres
// dump (2026-12-15) holds as their result. The test runs the logs through
// Dispatch and compares what the handlers wrote with those rows.
//
// The logs of a fixture are the ones that mention the scenario's subject (a
// split, an account), not all logs of the transactions.
type fixture struct {
	Description string            `json:"description"`
	Chain       string            `json:"chain"`
	ChainID     uint64            `json:"chainId"`
	Features    []string          `json:"features"`
	Contracts   map[string]string `json:"contracts"`
	// Tracked are contracts followed before the first log, by kind name.
	Tracked map[string]string `json:"tracked"`
	Logs    []fixtureLog      `json:"logs"`
	// Calls are the answers of the contract reads the handlers make,
	// recorded at the block of the event (as the subgraph read them).
	Calls  []fixtureCall `json:"calls"`
	Expect fixtureExpect `json:"expect"`
}

type fixtureLog struct {
	Address          string   `json:"address"`
	Topics           []string `json:"topics"`
	Data             string   `json:"data"`
	BlockNumber      uint64   `json:"blockNumber"`
	Timestamp        uint64   `json:"timestamp"`
	TransactionHash  string   `json:"transactionHash"`
	TransactionIndex uint32   `json:"transactionIndex"`
	LogIndex         uint64   `json:"logIndex"`
}

// fixtureExpect holds dump rows. Null columns are null here too.
type fixtureExpect struct {
	// Events are all account_events rows of the fixture's logs.
	Events []eventRow `json:"events"`
	// Calls are the rows of table calls that belong to those events.
	Calls []callRow `json:"calls"`
	// Accounts, Splits and Recipients are the rows of the scenario's split;
	// Recipients is the complete list of its open split_recipients rows.
	Accounts   []accountRow   `json:"accounts"`
	Splits     []splitRow     `json:"splits"`
	Recipients []recipientRow `json:"recipients"`
	// Amounts are the rows of the contract_account_* tables and of
	// token_distributions that only the fixture's logs can have changed.
	Amounts         []amountRow         `json:"amounts"`
	WithdrawConfigs []withdrawConfigRow `json:"withdrawConfigs"`
	// LiquidSplits and Holders are the rows of the scenario's liquid split
	// (liquidsplit_test.go).
	LiquidSplits []liquidSplitRow `json:"liquidSplits"`
	Holders      []holderRow      `json:"holders"`
}

type eventRow struct {
	ID              string  `json:"id"`
	Type            string  `json:"type"`
	Account         string  `json:"account"`
	Block           uint64  `json:"block"`
	Timestamp       uint64  `json:"timestamp"`
	LogIndex        uint64  `json:"logIndex"`
	UpstreamAccount *string `json:"upstreamAccount"`
	UpstreamEventID *string `json:"upstreamEventId"`
	Transaction     *string `json:"transaction"`
	Data            *string `json:"data"`
}

type callRow struct {
	Event string `json:"event"`
	ID    string `json:"id"`
	To    string `json:"to"`
	Data  string `json:"data"`
	Value string `json:"value"`
}

type accountRow struct {
	ID             string `json:"id"`
	Type           string `json:"type"`
	CreatedBlock   uint64 `json:"createdBlock"`
	LatestBlock    uint64 `json:"latestBlock"`
	LatestActivity uint64 `json:"latestActivity"`
}

type splitRow struct {
	ID string `json:"id"`
	// Block is the lower bound of the row's block_range.
	Block                  uint64  `json:"block"`
	Parent                 *string `json:"parent"`
	Controller             string  `json:"controller"`
	DistributorFee         string  `json:"distributorFee"`
	NewPotentialController string  `json:"newPotentialController"`
	Paused                 bool    `json:"paused"`
	Direction              string  `json:"direction"`
	Creator                string  `json:"creator"`
	Salt                   *string `json:"salt"`
}

type recipientRow struct {
	Split     string `json:"split"`
	Account   string `json:"account"`
	Idx       uint32 `json:"idx"`
	Ownership string `json:"ownership"`
	Block     uint64 `json:"block"`
}

type amountRow struct {
	Table    string  `json:"table"`
	Account  string  `json:"account"`
	Contract *string `json:"contract"`
	Token    string  `json:"token"`
	Amount   string  `json:"amount"`
}

type withdrawConfigRow struct {
	Account   string `json:"account"`
	Incentive string `json:"incentive"`
	Paused    bool   `json:"paused"`
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()

	out, err := hex.DecodeString(strings.TrimPrefix(s, "0x"))
	require.NoError(t, err, "hex %q", s)

	return out
}

func optional(s string, ok bool) *string {
	if !ok {
		return nil
	}

	return &s
}

func kindByName(t *testing.T, name string) chain.Kind {
	t.Helper()

	for kind := chain.KindSplitWalletV2; kind <= chain.KindPassThroughWallet; kind++ {
		if kind.String() == name {
			return kind
		}
	}

	require.Failf(t, "unknown kind", "%q", name)

	return chain.KindUnknown
}

// fixtureEnv builds the test environment a fixture describes.
func fixtureEnv(t *testing.T, fx *fixture) *testEnv {
	t.Helper()

	env := newTestEnv(t)
	env.chain = &testChain{
		id:       fx.ChainID,
		sources:  make(map[string]chain.Source, len(fx.Contracts)),
		features: make(map[chain.Feature]bool, len(fx.Features)),
	}

	for source, address := range fx.Contracts {
		env.chain.sources[string(unhex(t, address))] = chain.Source(source)
	}

	for _, feature := range fx.Features {
		env.chain.features[chain.Feature(feature)] = true
	}

	for address, kind := range fx.Tracked {
		env.tracked[string(unhex(t, address))] = kindByName(t, kind)
	}

	for _, call := range fx.Calls {
		if !call.Reverted {
			key := callKey(call.Block, unhex(t, call.To), unhex(t, call.Data))
			env.calls[key] = unhex(t, call.Result)
		}
	}

	return env
}

// fixtureBlocks returns the fixture's logs grouped by block, in order.
func fixtureBlocks(t *testing.T, fx *fixture) [][]chain.Log {
	t.Helper()

	var blocks [][]chain.Log

	for _, raw := range fx.Logs {
		log := chain.Log{
			Address:   unhex(t, raw.Address),
			Data:      unhex(t, raw.Data),
			Block:     raw.BlockNumber,
			Timestamp: raw.Timestamp,
			TxHash:    unhex(t, raw.TransactionHash),
			TxIndex:   raw.TransactionIndex,
			LogIndex:  raw.LogIndex,
		}

		for _, topic := range raw.Topics {
			log.Topics = append(log.Topics, unhex(t, topic))
		}

		if n := len(blocks); n > 0 && blocks[n-1][0].Block == log.Block {
			blocks[n-1] = append(blocks[n-1], log)
		} else {
			blocks = append(blocks, []chain.Log{log})
		}
	}

	return blocks
}

// rowOf turns a stored event back into its dump row.
func rowOf(owner []byte, event *spxpb.Event, upstreamID string) eventRow {
	row := eventRow{
		ID:        event.ID(),
		Type:      event.GetType().SubgraphName(),
		Account:   hexAddress(owner),
		Block:     event.GetBlock(),
		Timestamp: event.GetTimestamp(),
		LogIndex:  event.GetLogIndex(),
	}

	if len(event.GetUpstreamAccount()) > 0 {
		row.UpstreamAccount = optional(hexAddress(event.GetUpstreamAccount()), true)
	}

	row.UpstreamEventID = optional(upstreamID, upstreamID != "")

	if hash, ok := event.Transaction(); ok {
		row.Transaction = optional(hexAddress(hash), true)
	}

	row.Data = optional(event.DataString())

	return row
}

// storedEvents reads the events of every address the handlers touched.
// rows maps event ids to dump rows, including the embedded-only events that
// live inside their upstream event; top holds the entries of the accounts.
func storedEvents(t *testing.T, env *testEnv) (rows map[string]eventRow, top map[string]*spxpb.Event) {
	t.Helper()

	rows = make(map[string]eventRow, 64)
	top = make(map[string]*spxpb.Event, 64)

	for address := range env.touched {
		owner := []byte(address)

		for _, event := range env.events(owner) {
			id := event.ID()

			require.NotContains(t, top, id, "event stored twice")
			require.Empty(t, event.GetAccount(), "entry %s carries an account", id)

			top[id] = event
			rows[id] = rowOf(owner, event, event.UpstreamID())

			for _, child := range event.GetChildren() {
				require.Len(t, child.GetAccount(), 20, "child of %s has no account", id)

				if env.policy.EmbeddedOnly(child.GetType()) {
					require.NotContains(t, rows, child.ID())
					rows[child.ID()] = rowOf(child.GetAccount(), child, id)
				}
			}
		}
	}

	return rows, top
}

// checkEmbedding checks the copies events carry: a derived event holds a
// copy of its upstream event, an upstream event a copy of everything derived
// from it, ordered by id.
func checkEmbedding(
	t *testing.T,
	env *testEnv,
	rows map[string]eventRow,
	top map[string]*spxpb.Event,
) {
	t.Helper()

	derived := make(map[string][]string, len(rows))

	for id, row := range rows {
		if row.UpstreamEventID != nil {
			derived[*row.UpstreamEventID] = append(derived[*row.UpstreamEventID], id)
		}
	}

	bare := func(event *spxpb.Event, owner string) *spxpb.Event {
		clone, ok := proto.Clone(event).(*spxpb.Event)
		require.True(t, ok)

		clone.UpstreamEvent, clone.Children, clone.UpstreamRawId = nil, nil, ""
		clone.Account = unhex(t, owner)

		return clone
	}

	for id, event := range top {
		want := append([]string{}, derived[id]...)
		sort.Strings(want)

		got := make([]string, 0, len(event.GetChildren()))

		for _, child := range event.GetChildren() {
			got = append(got, child.ID())

			assert.Nil(t, child.GetUpstreamEvent())
			assert.Empty(t, child.GetChildren())

			if stored, ok := top[child.ID()]; ok {
				assert.True(t, proto.Equal(bare(stored, rows[child.ID()].Account), child),
					"child copy of %s in %s differs from the entry", child.ID(), id)
			} else {
				assert.True(t, env.policy.EmbeddedOnly(child.GetType()))
			}
		}

		assert.Equal(t, want, got, "children of %s", id)

		if upstream := event.GetUpstreamEvent(); upstream != nil {
			stored, ok := top[upstream.ID()]
			require.True(t, ok, "upstream of %s is not stored", id)

			// The copy of an upstream event keeps the id of its own
			// upstream event (the two events of RecoverNonWaterfallFunds
			// name each other).
			want := bare(stored, rows[upstream.ID()].Account)
			want.UpstreamRawId = stored.UpstreamID()

			assert.True(t, proto.Equal(want, upstream),
				"upstream copy in %s differs from the entry", id)
		}
	}
}

func checkEvents(t *testing.T, env *testEnv, fx *fixture) {
	t.Helper()

	rows, top := storedEvents(t, env)
	checkEmbedding(t, env, rows, top)

	want := make(map[string]eventRow, len(fx.Expect.Events))

	for _, row := range fx.Expect.Events {
		if env.policy.Dropped(spxpb.AccountEventTypeFromName(row.Type)) {
			continue
		}

		if row.UpstreamEventID != nil {
			// The reference to a dropped upstream event stays, as text.
			require.NotEmpty(t, *row.UpstreamEventID)
		}

		want[row.ID] = row
	}

	ids := func(m map[string]eventRow) []string {
		out := make([]string, 0, len(m))
		for id := range m {
			out = append(out, id)
		}

		sort.Strings(out)

		return out
	}

	require.Equal(t, ids(want), ids(rows), "event ids")

	for id, row := range want {
		assert.Equal(t, row, rows[id], "event %s", id)
	}

	calls := make([]callRow, 0, len(fx.Expect.Calls))

	for id, event := range top {
		for _, call := range event.GetCalls() {
			calls = append(calls, callRow{
				Event: id,
				ID: jointID(hexAddress(event.GetTxHash()), hexAddress(call.GetTo()),
					strconv.FormatUint(uint64(call.GetIdx()), 10)),
				To:    hexAddress(call.GetTo()),
				Data:  "0x" + hex.EncodeToString(call.GetData()),
				Value: amountOf(call.GetValue()).String(),
			})
		}
	}

	sort.Slice(calls, func(i, j int) bool { return calls[i].ID < calls[j].ID })
	assert.Equal(t, append([]callRow{}, fx.Expect.Calls...), calls, "calls")
}

func checkState(t *testing.T, env *testEnv, fx *fixture) {
	t.Helper()

	for _, row := range fx.Expect.Accounts {
		got := env.snapshot(unhex(t, row.ID)).State.Account()
		require.NotNil(t, got, "account %s", row.ID)
		assert.Equal(t, row, accountRow{
			ID: row.ID, Type: got.GetType().SubgraphName(), CreatedBlock: got.GetCreatedBlock(),
			LatestBlock: got.GetLatestBlock(), LatestActivity: got.GetLatestActivity(),
		})
	}

	// wantRelations collects the reverse lookups the rows imply, per split.
	wantRelations := make(map[string][]string, 8)
	relationText := func(holder string, role spxpb.Role, since uint64, idx uint32, share string) string {
		return strings.Join([]string{
			holder, role.String(), strconv.FormatUint(since, 10),
			strconv.FormatUint(uint64(idx), 10), share,
		}, " ")
	}

	for _, row := range fx.Expect.Splits {
		split := env.snapshot(unhex(t, row.ID)).State.Split()
		require.NotNil(t, split, "split %s", row.ID)

		got := splitRow{
			ID: row.ID, Block: row.Block,
			Parent:                 optional(split.GetParent().SubgraphName(), split.GetParent() != 0),
			Controller:             hexAddress(split.GetController()),
			DistributorFee:         amountOf(split.GetDistributorFee()).String(),
			NewPotentialController: hexAddress(split.GetPendingController()),
			Paused:                 split.GetPaused(),
			Direction:              split.GetDirection().SubgraphName(),
			Creator:                hexAddress(split.GetCreator()),
			Salt:                   optional(hexAddress(split.GetSalt()), split.Salt != nil),
		}
		assert.Equal(t, row, got)
		assert.Empty(t, split.GetTotalAllocation())

		wantRelations[row.ID] = []string{}

		if !isZeroAddress(unhex(t, row.Controller)) {
			wantRelations[row.ID] = append(wantRelations[row.ID], relationText(
				row.Controller, spxpb.Role_ROLE_CONTROLLER, row.Block, 0, "0"))
		}

		if !isZeroAddress(unhex(t, row.NewPotentialController)) {
			wantRelations[row.ID] = append(wantRelations[row.ID], relationText(
				row.NewPotentialController, spxpb.Role_ROLE_PENDING_CONTROLLER, row.Block, 0, "0"))
		}

		recipients := make([]recipientRow, 0, len(split.GetRecipients()))

		for _, recipient := range split.GetRecipients() {
			recipients = append(recipients, recipientRow{
				Split: row.ID, Account: hexAddress(recipient.GetAccount()), Idx: recipient.GetIdx(),
				Ownership: amountOf(recipient.GetOwnership()).String(),
			})
		}

		want := make([]recipientRow, 0, len(fx.Expect.Recipients))

		for _, recipient := range fx.Expect.Recipients {
			if recipient.Split != row.ID {
				continue
			}

			wantRelations[row.ID] = append(wantRelations[row.ID], relationText(recipient.Account,
				spxpb.Role_ROLE_RECIPIENT, recipient.Block, recipient.Idx, recipient.Ownership))

			recipient.Block = 0
			want = append(want, recipient)
		}

		assert.Equal(t, want, recipients, "recipients of %s", row.ID)
	}

	// Every relation that points at one of the splits, on any address.
	gotRelations := make(map[string][]string, len(wantRelations))
	for split := range wantRelations {
		gotRelations[split] = []string{}
	}

	for address := range env.touched {
		for _, rel := range env.relations([]byte(address)) {
			if _, ok := wantRelations[rel.Contract]; ok {
				gotRelations[rel.Contract] = append(gotRelations[rel.Contract], relationText(
					hexAddress([]byte(address)), rel.Role, rel.Since, rel.Idx, rel.Ownership))
			}
		}
	}

	for split, want := range wantRelations {
		sort.Strings(want)
		sort.Strings(gotRelations[split])
		assert.Equal(t, want, gotRelations[split], "relations of %s", split)
	}

	kinds := map[string]spxpb.TokenAmountKind{
		"contract_account_balances":    kindBalance,
		"contract_account_earnings":    kindEarnings,
		"contract_account_withdrawals": kindWithdrawn,
		"contract_account_deposits":    kindDeposited,
		"token_distributions":          kindDistributed,
	}

	for _, row := range fx.Expect.Amounts {
		// Rows the subgraph files under a recipient entity's id,
		// "{split}-{recipient}-{idx}", instead of an account are a bug of
		// the mapping; they are not stored (see handleSplitDistributed).
		if strings.Contains(row.Account, "-") {
			continue
		}

		var contract []byte
		if row.Contract != nil {
			contract = unhex(t, *row.Contract)
		}

		got := "<no record>"

		value, ok := env.snapshot(unhex(t, row.Account)).State.Amount(
			kinds[row.Table], contract, unhex(t, row.Token))
		if ok {
			got = value.String()
		}

		assert.Equal(t, row.Amount, got, "%s of %s in %v, token %s",
			row.Table, row.Account, row.Contract, row.Token)
	}

	for _, row := range fx.Expect.WithdrawConfigs {
		got := env.snapshot(unhex(t, row.Account)).State.WithdrawConfig()
		require.NotNil(t, got, "withdraw config of %s", row.Account)
		assert.Equal(t, row, withdrawConfigRow{
			Account: row.Account, Incentive: amountOf(got.GetIncentive()).String(),
			Paused: got.GetPaused(),
		})
	}
}

// runFixture runs a fixture's logs, one batch per block, and compares the
// store with the fixture's rows.
func runFixture(t *testing.T, fx *fixture, policy account.EventPolicy) *testEnv {
	t.Helper()

	env := fixtureEnv(t, fx)
	env.policy = policy

	discoverer := NewDiscoverer(env.chain)
	handled := 0

	for _, logs := range fixtureBlocks(t, fx) {
		txn := env.begin()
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
				_, known := env.tracked[string(contract.Address)]
				require.False(t, known)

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

		assert.Equal(t, discovered, len(env.tracked)-before, "discovered contracts")
		env.commit(txn)
	}

	assert.Equal(t, len(fx.Logs), handled, "handled logs")

	checkEvents(t, env, fx)
	checkState(t, env, fx)
	checkLiquidSplits(t, env, fx)

	// The contract registry holds the scenario's split as the importer
	// would file it: every account that is not a user, with its type and
	// the block the account was created in.
	for _, row := range fx.Expect.Accounts {
		if row.Type == typeUser.SubgraphName() {
			continue
		}

		contract := env.registry[string(unhex(t, row.ID))]
		require.NotNil(t, contract, "registry entry of %s", row.ID)
		assert.Equal(t, row.Type, contract.GetType().SubgraphName())
		assert.Equal(t, row.CreatedBlock, contract.GetCreatedBlock())
	}

	return env
}

// ordinaryEvents are the events of a contract at work: funds come in, are
// distributed, swapped, released or withdrawn. Nothing about the contract's
// configuration changes with them.
var ordinaryEvents = map[spxpb.AccountEventType]struct{}{
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTION:                            {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_DISTRIBUTION:                    {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTE_DISTRIBUTION:                 {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WITHDRAWAL:                              {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_TOKEN_WITHDRAWAL:                        {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RELEASE_VESTING_FUNDS:                   {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_VESTED_FUNDS:                    {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WATERFALL_FUNDS:                         {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_WATERFALL_FUNDS:                 {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECOVER_NON_WATERFALL_FUNDS:             {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_NON_WATERFALL_FUNDS:             {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_SWAP_FUNDS:                              {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_SWAPPED_FUNDS:                   {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_PASS_THROUGH_FUNDS:                      {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_PASS_THROUGH_FUNDS:              {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_OWNER_SWAP_DIVERSIFIER_FUNDS:            {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_OWNER_SWAPPED_DIVERSIFIER_FUNDS: {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_TRANSFER:                      {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_SENT_TRANSFER:                 {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_RECEIVED_TRANSFER:             {},
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WAREHOUSE_WITHDRAW:                      {},
}

// TestOrdinaryEventsWriteNoOtherAccount replays the fixtures and looks at
// every batch that holds ordinary events only. A copy in another address's
// object is updated only by an event that writes to that object anyway, so
// bringing the copies up to date must not change an account that the
// handlers of such a batch did not change themselves.
func TestOrdinaryEventsWriteNoOtherAccount(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "*.json"))
	require.NoError(t, err)

	envs := make(map[string]*testEnv, len(files))

	for _, file := range files {
		raw, err := os.ReadFile(file)
		require.NoError(t, err)

		fx := &fixture{}
		require.NoError(t, json.Unmarshal(raw, fx), file)

		envs[file] = runFixture(t, fx, account.DefaultEventPolicy())
	}

	for _, file := range areaFixtureFiles(t) {
		envs[file] = runAreaFixture(t, loadAreaFixture(t, file), account.DefaultEventPolicy())
	}

	seen := make(map[spxpb.AccountEventType]int, len(ordinaryEvents))
	batches := 0

	for file, env := range envs {
		for _, batch := range env.writes {
			ordinary := len(batch.events) > 0

			for typ := range batch.events {
				if _, ok := ordinaryEvents[typ]; !ok {
					ordinary = false
				}
			}

			if !ordinary {
				continue
			}

			batches++

			for typ := range batch.events {
				seen[typ]++
			}

			assert.Equal(t, batch.byHandlers, batch.byCopies, "%s: accounts written by a batch", file)
		}
	}

	// The fixtures hold distributions, withdrawals, swaps and payouts.
	assert.GreaterOrEqual(t, batches, 20, "batches of ordinary events")
	assert.GreaterOrEqual(t, len(seen), 8, "kinds of ordinary events")
}

func TestFixtures(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "*.json"))
	require.NoError(t, err)
	require.NotEmpty(t, files)

	policies := []struct {
		name   string
		policy account.EventPolicy
	}{
		{"default policy", account.DefaultEventPolicy()},
		// Everything the dump has, each event an entry of its own.
		{"store everything", account.EventPolicy{}},
	}

	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")

		raw, err := os.ReadFile(file)
		require.NoError(t, err)

		fx := &fixture{}
		require.NoError(t, json.Unmarshal(raw, fx), name)
		require.NotEmpty(t, fx.Logs, name)
		require.NotEmpty(t, fx.Expect.Events, name)

		for _, variant := range policies {
			t.Run(name+"/"+variant.name, func(t *testing.T) {
				runFixture(t, fx, variant.policy)
			})
		}
	}
}

// TestFixtureChains checks the fixtures' own description of their chain
// against the chain configuration the indexer runs with.
func TestFixtureChains(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "*.json"))
	require.NoError(t, err)

	for _, file := range files {
		raw, err := os.ReadFile(file)
		require.NoError(t, err)

		fx := &fixture{}
		require.NoError(t, json.Unmarshal(raw, fx))

		contracts, err := chain.LoadConfig(fx.Chain)
		require.NoError(t, err, file)
		assert.Equal(t, fx.ChainID, contracts.ChainID(), file)

		for source, address := range fx.Contracts {
			got, ok := contracts.Source(unhex(t, address))
			assert.True(t, ok, "%s: %s", file, source)
			assert.Equal(t, chain.Source(source), got, file)
		}

		for _, feature := range []chain.Feature{
			chain.FeatureEthereum, chain.FeatureSplitsV2, chain.FeatureSplitsV2o1,
			chain.FeatureSplitsV2o2,
		} {
			want := false

			for _, listed := range fx.Features {
				want = want || chain.Feature(listed) == feature
			}

			assert.Equal(t, want, contracts.Feature(feature), "%s: %s", file, feature)
		}
	}
}

// TestDispatchUnhandled checks the logs Dispatch leaves alone.
func TestDispatchUnhandled(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "xdai_v2o2_pull_create_distribute.json"))
	require.NoError(t, err)

	fx := &fixture{}
	require.NoError(t, json.Unmarshal(raw, fx))

	blocks := fixtureBlocks(t, fx)
	creation := blocks[0]
	require.Len(t, creation, 3, "SplitUpdated, OwnershipTransferred, SplitCreated")

	t.Run("wallet logs before the wallet is followed", func(t *testing.T) {
		env := fixtureEnv(t, fx)
		txn := env.begin()

		handled, err := Dispatch(t.Context(), txn, &creation[0])
		require.NoError(t, err)
		assert.False(t, handled)
		assert.Empty(t, txn.files)
	})

	t.Run("unknown topic of a known contract", func(t *testing.T) {
		env := fixtureEnv(t, fx)
		log := creation[2]
		log.Topics = [][]byte{make([]byte, 32)}

		handled, err := Dispatch(t.Context(), env.begin(), &log)
		require.NoError(t, err)
		assert.False(t, handled)

		log.Topics = nil
		handled, err = Dispatch(t.Context(), env.begin(), &log)
		require.NoError(t, err)
		assert.False(t, handled)

		created, err := NewDiscoverer(env.chain).Discover(&log)
		require.NoError(t, err)
		assert.Empty(t, created)
	})

	t.Run("SplitMain events on a chain with the ethereum feature", func(t *testing.T) {
		v1, err := os.ReadFile(filepath.Join("testdata", "xdai_v1_create_distribute.json"))
		require.NoError(t, err)

		mainnetLike := &fixture{}
		require.NoError(t, json.Unmarshal(v1, mainnetLike))

		env := fixtureEnv(t, mainnetLike)
		env.chain.features[chain.FeatureEthereum] = true

		logs := fixtureBlocks(t, mainnetLike)[0]
		handled, err := Dispatch(t.Context(), env.begin(), &logs[0])
		require.NoError(t, err)
		assert.False(t, handled)
	})

	t.Run("wallet logs before the creating log are handled after it", func(t *testing.T) {
		env := fixtureEnv(t, fx)
		txn := env.begin()

		results := make([]bool, 0, len(creation))

		for i := range creation {
			handled, err := Dispatch(t.Context(), txn, &creation[i])
			require.NoError(t, err)

			results = append(results, handled)
		}

		assert.Equal(t, []bool{false, false, true}, results)
		env.commit(txn)

		wallet := creation[0].Address
		tx := hexAddress(creation[0].TxHash)

		// SplitCreated (log 41) ran first: SplitUpdated (39) found the
		// split and its recipients unchanged (no children below),
		// OwnershipTransferred (40) found the split. The account keeps its
		// events in the order of the logs all the same.
		assert.Equal(t, []string{
			"dfe-" + tx + "-39", "sse-" + tx + "-39",
			"ct-" + tx + "-40", "ote-" + tx + "-40", "sse-" + tx + "-41",
		}, env.eventIDs(wallet))
		assert.Empty(t, env.event(wallet, "sse-"+tx+"-39").GetChildren())
		assert.Len(t, env.event(wallet, "sse-"+tx+"-41").GetChildren(), 2)
	})

	t.Run("kept logs do not outlive their block or leak to other contracts", func(t *testing.T) {
		env := fixtureEnv(t, fx)
		txn := env.begin()

		// The wallet's early logs, moved to the block before: the creation
		// does not pick them up.
		early := []chain.Log{creation[0], creation[1]}
		for i := range early {
			early[i].Block--

			handled, err := Dispatch(t.Context(), txn, &early[i])
			require.NoError(t, err)
			assert.False(t, handled)
		}

		// A log of another unknown address in the creation block.
		other := creation[1]
		other.Address = a(0x99)

		handled, err := Dispatch(t.Context(), txn, &other)
		require.NoError(t, err)
		assert.False(t, handled)

		handled, err = Dispatch(t.Context(), txn, &creation[2])
		require.NoError(t, err)
		assert.True(t, handled)
		env.commit(txn)

		tx := hexAddress(creation[2].TxHash)
		assert.Equal(t, []string{"sse-" + tx + "-41"}, env.eventIDs(creation[0].Address))
		assert.False(t, env.exists(a(0x99)))
	})

	t.Run("a log that does not decode is an error", func(t *testing.T) {
		env := fixtureEnv(t, fx)
		log := creation[2]
		log.Data = log.Data[:40]

		_, err := Dispatch(t.Context(), env.begin(), &log)
		require.Error(t, err)

		_, err = NewDiscoverer(env.chain).Discover(&log)
		require.Error(t, err)
	})
}
