package protocol

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// A fixture is one scenario of real history: the raw logs of a few
// transactions as an RPC node returns them, and the rows the Splits Postgres
// dump (2026-12-15) holds as their result. The test runs the logs through
// Dispatch and compares the files the handlers wrote with what those rows
// say: the lines of the rows' events, the accounts, settings and members,
// the sums of the amounts and the roles.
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
	Amounts []amountRow `json:"amounts"`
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

// fixtureCall is a recorded contract read of a fixture.
type fixtureCall struct {
	Block    uint64 `json:"block"`
	To       string `json:"to"`
	Data     string `json:"data"`
	Result   string `json:"result"`
	Reverted bool   `json:"reverted"`
}

// liquidSplitRow is a row of the dump's table liquid_splits.
type liquidSplitRow struct {
	ID string `json:"id"`
	// Block is the lower bound of the row's block_range.
	Block            uint64  `json:"block"`
	Parent           *string `json:"parent"`
	DistributorFee   string  `json:"distributorFee"`
	Split            string  `json:"split"`
	FactoryGenerated bool    `json:"factoryGenerated"`
}

// holderRow is a row of the dump's table holders.
type holderRow struct {
	LiquidSplit string `json:"liquidSplit"`
	Account     string `json:"account"`
	Ownership   string `json:"ownership"`
	// Block is the lower bound of the row's block_range.
	Block uint64 `json:"block"`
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

// The names the subgraph gives the values of its enums, as the rows carry
// them.
var (
	accountTypeNames = map[splitspb.AccountType]string{
		splitspb.AccountType_ACCOUNT_TYPE_USER:                "user",
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT:               "split",
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2:            "splitV2",
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1:          "splitV2o1",
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2:          "splitV2o2",
		splitspb.AccountType_ACCOUNT_TYPE_VESTING:             "vesting",
		splitspb.AccountType_ACCOUNT_TYPE_WATERFALL:           "waterfall",
		splitspb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT:        "liquidSplit",
		splitspb.AccountType_ACCOUNT_TYPE_SWAPPER:             "swapper",
		splitspb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET: "passThroughWallet",
	}
	parentNames = map[splitspb.ParentKind]string{
		splitspb.ParentKind_PARENT_KIND_LIQUID_SPLIT: "liquidSplit",
		splitspb.ParentKind_PARENT_KIND_RECOUP:       "recoup",
		splitspb.ParentKind_PARENT_KIND_DIVERSIFIER:  "diversifier",
	}
	directionNames = map[splitspb.Direction]string{
		splitspb.Direction_DIRECTION_PUSH: "push",
		splitspb.Direction_DIRECTION_PULL: "pull",
	}
)

// parentOf returns the parent kind of a stored contract as a row has it:
// null for none.
func parentOf(account *ledger.Account) *string {
	name, ok := parentNames[account.Info().GetParent()]

	return optional(name, ok)
}

// expectedEvents turns event rows into the events they describe, linked by
// the ids of their upstream events. Children are in the order of their ids.
func expectedEvents(t *testing.T, rows []eventRow) map[string]*activity.Event {
	t.Helper()

	events := make(map[string]*activity.Event, len(rows))
	ids := make([]string, 0, len(rows))

	for _, row := range rows {
		event := &activity.Event{
			Type:      activity.Type(row.Type),
			Account:   unhex(t, row.Account),
			Block:     row.Block,
			Timestamp: row.Timestamp,
			LogIndex:  uint32(row.LogIndex),
		}

		if row.Transaction != nil {
			event.TxHash = unhex(t, *row.Transaction)
		}

		if row.UpstreamAccount != nil {
			event.UpstreamAccount = unhex(t, *row.UpstreamAccount)
		}

		if row.Data != nil {
			require.NoError(t, json.Unmarshal([]byte(*row.Data), &event.Data), "data of %s", row.ID)
		}

		require.NotContains(t, events, row.ID)

		events[row.ID] = event
		ids = append(ids, row.ID)
	}

	sort.Strings(ids)

	byID := make(map[string]eventRow, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}

	for _, id := range ids {
		upstream := byID[id].UpstreamEventID
		if upstream == nil {
			continue
		}

		if parent, ok := events[*upstream]; ok {
			events[id].Upstream = parent
			parent.Children = append(parent.Children, events[id])
		}
	}

	return events
}

// checkLines compares the logs the handlers stored with the lines of the
// expected events: per address, in order, each line with its detail. No
// address a batch asked for may hold another line.
func checkLines(t *testing.T, env *testEnv, events map[string]*activity.Event) {
	t.Helper()

	ids := make([]string, 0, len(events))
	for id := range events {
		ids = append(ids, id)
	}

	sort.Strings(ids)

	byAccount := make(map[string][]*activity.Event, len(events))
	addresses := make(map[string]struct{}, len(env.touched))

	for address := range env.touched {
		addresses[address] = struct{}{}
	}

	for _, id := range ids {
		event := events[id]
		if _, listed := activity.KindOf(event.Type); listed &&
			activity.Shown(env.accountType(event.Account), event.Type) {
			byAccount[string(event.Account)] = append(byAccount[string(event.Account)], event)
			addresses[string(event.Account)] = struct{}{}
		}
	}

	for address := range addresses {
		name := hexAddress([]byte(address))

		if !env.exists([]byte(address)) {
			require.Empty(t, byAccount[address], "%s has no files", name)

			continue
		}

		account, stored := env.lines([]byte(address))
		resolver := storedResolver{env: env, account: account}
		want := make([]writtenLine, 0, len(byAccount[address]))

		for _, event := range byAccount[address] {
			line, detail, err := activity.Line(event, resolver)
			require.NoError(t, err)

			line.Detail = detail != nil
			want = append(want, writtenLine{line: line, detail: detail})
		}

		sort.SliceStable(want, func(i, j int) bool { return activity.Less(want[i].line, want[j].line) })

		require.Len(t, stored, len(want), "lines of %s", name)

		for i, line := range stored {
			assert.Equal(t, uint64(i), line.GetSeq(), "number of line %d of %s", i, name)
			assert.True(t, proto.Equal(untyped(want[i].line), untyped(line)),
				"line %d of %s:\nwant %v\n got %v", i, name, want[i].line, line)

			if want[i].detail == nil {
				continue
			}

			detail, err := account.Detail(t.Context(), line.GetSeq())
			require.NoError(t, err, "detail %d of %s", i, name)
			assert.True(t, proto.Equal(untypedDetail(want[i].detail), untypedDetail(detail)),
				"detail %d of %s:\nwant %v\n got %v", i, name, want[i].detail, detail)
		}
	}
}

// completeEvents gives the expected events what their rows do not hold:
// the calls of a wallet's event, which are rows of their own, and the token
// of a waterfall's payout, which is the waterfall's.
func completeEvents(t *testing.T, env *testEnv, fx *fixture, events map[string]*activity.Event) {
	t.Helper()

	calls := append([]callRow(nil), fx.Expect.Calls...)

	// The id of a call ends with its position among the calls of its event.
	position := func(call callRow) int {
		n, err := strconv.Atoi(call.ID[strings.LastIndex(call.ID, "-")+1:])
		require.NoError(t, err, "call id %s", call.ID)

		return n
	}

	sort.SliceStable(calls, func(i, j int) bool { return position(calls[i]) < position(calls[j]) })

	for _, call := range calls {
		event, ok := events[call.Event]
		require.True(t, ok, "event %s of a call", call.Event)

		event.Calls = append(event.Calls, activity.Call{
			To: unhex(t, call.To), Data: unhex(t, call.Data), Value: amountBytes(big10(call.Value)),
		})
	}

	for _, event := range events {
		if event.Type != activity.WaterfallFunds {
			continue
		}

		module := env.account(event.Account)
		require.NotNil(t, module.Waterfall(), "waterfall %s", hexAddress(event.Account))

		event.Token = module.TokenAddress(module.Waterfall().GetToken())
	}
}

func checkEvents(t *testing.T, env *testEnv, fx *fixture) {
	t.Helper()

	events := expectedEvents(t, fx.Expect.Events)
	completeEvents(t, env, fx, events)
	checkLines(t, env, events)
}

// roleText describes a role for comparisons: who holds it, which role, the
// position, and the share with the total it is a part of.
func roleText(holder string, role splitspb.Role, idx uint32, share, total string) string {
	return strings.Join([]string{
		holder, role.String(), strconv.FormatUint(uint64(idx), 10), share, total,
	}, " ")
}

// rolesIn collects the roles the addresses the handlers touched hold in a
// contract now. Each relation has to name the contract's type and parent
// kind, and to have begun no later than latest, if that is set.
func rolesIn(t *testing.T, env *testEnv, contract []byte, latest map[string]uint64) []string {
	t.Helper()

	about := env.account(contract)
	out := []string{}

	for address := range env.touched {
		for _, rel := range env.storedRelations([]byte(address)) {
			if rel.GetEnded() || !bytes.Equal(rel.GetContract(), contract) {
				continue
			}

			text := roleText(hexAddress([]byte(address)), rel.GetRole(), rel.GetIndex(),
				amountOf(rel.GetShare()).String(), amountOf(rel.GetShareTotal()).String())
			out = append(out, text)

			assert.Equal(t, about.Type(), rel.GetContractType(), "contract type on %s", text)
			assert.Equal(t, about.Info().GetParent(), rel.GetParent(), "parent kind on %s", text)

			if block, ok := latest[text]; ok {
				assert.LessOrEqual(t, rel.GetSinceBlock(), block, "since block of %s", text)
			}
		}
	}

	sort.Strings(out)

	return out
}

func checkSplits(t *testing.T, env *testEnv, fx *fixture) {
	t.Helper()

	for _, row := range fx.Expect.Splits {
		address := unhex(t, row.ID)
		account := env.account(address)

		split := account.Split()
		require.NotNil(t, split, "split %s", row.ID)

		// The salt of a split is not kept.
		assert.Equal(t, row, splitRow{
			ID: row.ID, Block: row.Block, Salt: row.Salt,
			Parent:                 parentOf(account),
			Controller:             hexAddress(split.GetController()),
			DistributorFee:         amountOf(split.GetDistributorFee()).String(),
			NewPotentialController: hexAddress(split.GetPendingController()),
			Paused:                 split.GetPaused(),
			Direction:              directionNames[split.GetDirection()],
			Creator:                hexAddress(split.GetCreator()),
		})
		assert.False(t, split.GetRecipientsUnknown())

		want := make([]recipientRow, 0, len(fx.Expect.Recipients))
		total := new(big.Int)

		for _, recipient := range fx.Expect.Recipients {
			if recipient.Split == row.ID {
				want = append(want, recipient)
				total.Add(total, big10(recipient.Ownership))
			}
		}

		sort.Slice(want, func(i, j int) bool { return want[i].Idx < want[j].Idx })

		roles := []string{}
		latest := make(map[string]uint64, len(want))

		if !isZeroAddress(unhex(t, row.Controller)) {
			roles = append(roles, roleText(row.Controller, splitspb.Role_ROLE_CONTROLLER, 0, "0", "0"))
		}

		if !isZeroAddress(unhex(t, row.NewPotentialController)) {
			roles = append(roles, roleText(row.NewPotentialController,
				splitspb.Role_ROLE_PENDING_CONTROLLER, 0, "0", "0"))
		}

		got := make([]recipientRow, 0, len(want))

		for _, entry := range env.members(address) {
			if entry.Former {
				continue
			}

			got = append(got, recipientRow{
				Split: row.ID, Account: entry.Address, Idx: entry.Index, Ownership: entry.Share,
			})
		}

		sort.Slice(got, func(i, j int) bool { return got[i].Idx < got[j].Idx })

		// A recipient's row begins anew when its share changes; its role
		// began no later.
		for i, recipient := range want {
			text := roleText(recipient.Account, splitspb.Role_ROLE_RECIPIENT, recipient.Idx,
				recipient.Ownership, total.String())
			roles = append(roles, text)
			latest[text] = recipient.Block
			want[i].Block = 0
		}

		assert.Equal(t, want, got, "members of %s", row.ID)
		assert.Equal(t, uint32(len(want)), account.MemberCount(), "member count of %s", row.ID)
		assert.Equal(t, total.String(), amountOf(split.GetTotalAllocation()).String(),
			"total allocation of %s", row.ID)

		sort.Strings(roles)
		assert.Equal(t, roles, rolesIn(t, env, address, latest), "roles in %s", row.ID)
	}
}

// partialSums names the sums of which a fixture holds only a part of the
// rows: the fixture's rows are those of its scenario's contract, and the
// address has rows of the same kind with another contract that the same
// logs changed. Such a sum is at least what the rows add up to.
var partialSums = map[string]string{
	// sepolia_recoup_zero_payout holds the rows of the waterfall. The split
	// under it is paid by the waterfall and pays out of SplitMain when it
	// is distributed in the same block, which is withdrawn too.
	"0xdb8e81d9c1047f007d1ab9f0dd6ed5a190cd3199 withdrawn": "also withdrawn from SplitMain",
	// matic_diversifier_pass_through_owner_swaps holds the rows of the
	// wallet. The same logs distribute the split behind it, which pays
	// this recipient too.
	"0xa7deb1a03f920e4c64084ed46b7c0222d6bc3a52 earned": "also earned from the split",
}

// amountKey names a sum: of an address in a token.
type amountKey struct {
	account, token string
}

// checkAmounts compares the totals of the files with the amount rows. A
// total is the sum of an address over all contracts, so the rows of an
// address and token are added up: what it earned, what it withdrew, its
// balance inside SplitMain and inside the warehouse, what it distributed.
// What an address earned from a split is also in the split's member list,
// and in that of the liquid split the split pays out for. Deposits are not
// kept.
func checkAmounts(t *testing.T, env *testEnv, fx *fixture) {
	t.Helper()

	want := make(map[amountKey]map[string]*big.Int, len(fx.Expect.Amounts))

	for _, row := range fx.Expect.Amounts {
		// Rows the subgraph files under a recipient entity's id,
		// "{split}-{recipient}-{idx}", instead of an account are a bug of
		// the mapping; they are not stored (see handleSplitDistributed).
		if strings.Contains(row.Account, "-") {
			continue
		}

		field := ""

		switch row.Table {
		case "contract_account_earnings":
			field = "earned"
		case "contract_account_withdrawals":
			field = "withdrawn"
		case "token_distributions":
			field = "distributed"
		case "contract_account_balances":
			require.NotNil(t, row.Contract)

			source, _ := env.chain.Source(unhex(t, *row.Contract))
			field = "splitMain"

			if source == chain.SourceSplitsWarehouse {
				field = "warehouse"
			}
		case "contract_account_deposits":
			continue
		default:
			require.Failf(t, "unknown table", "%s", row.Table)
		}

		key := amountKey{row.Account, row.Token}
		if want[key] == nil {
			want[key] = make(map[string]*big.Int, 5)
		}

		if want[key][field] == nil {
			want[key][field] = new(big.Int)
		}

		want[key][field].Add(want[key][field], big10(row.Amount))

		if field != "earned" {
			continue
		}

		payer := env.account(unhex(t, *row.Contract))
		if !isSplitType(payer.Type()) {
			continue
		}

		lists := [][]byte{payer.Address()}
		if liquid := payer.Split().GetLiquidSplit(); len(liquid) > 0 {
			lists = append(lists, liquid)
		}

		for _, list := range lists {
			assert.Equal(t, row.Amount, env.earnedFrom(list, unhex(t, row.Account), unhex(t, row.Token)),
				"what %s earned from %s in token %s, in the list of %s",
				row.Account, *row.Contract, row.Token, hexAddress(list))
		}
	}

	for key, fields := range want {
		stored := env.total(unhex(t, key.account), unhex(t, key.token))
		require.NotNil(t, stored, "total of %s in token %s", key.account, key.token)

		got := map[string]string{
			"earned": stored.Earned, "withdrawn": stored.Withdrawn, "splitMain": stored.SplitMain,
			"warehouse": stored.Warehouse, "distributed": stored.Distributed,
		}

		for field, amount := range fields {
			if _, partial := partialSums[key.account+" "+field]; partial {
				assert.GreaterOrEqual(t, big10(got[field]).Cmp(amount), 0, "%s of %s in token %s",
					field, key.account, key.token)

				continue
			}

			assert.Equal(t, amount.String(), got[field], "%s of %s in token %s",
				field, key.account, key.token)
		}
	}
}

func checkState(t *testing.T, env *testEnv, fx *fixture) {
	t.Helper()

	for _, row := range fx.Expect.Accounts {
		info := env.account(unhex(t, row.ID)).Info()
		require.NotNil(t, info, "account %s", row.ID)
		assert.Equal(t, row.Type, accountTypeNames[info.GetType()], "type of %s", row.ID)
		assert.Equal(t, row.CreatedBlock, info.GetCreatedBlock(), "created block of %s", row.ID)
	}

	checkSplits(t, env, fx)
	checkAmounts(t, env, fx)
	checkLiquidSplits(t, env, fx)
}

// checkLiquidSplits compares the liquid splits of a fixture with the files:
// the settings, the holders as members, the roles of the holders, and what
// the liquid split carries of the split behind it.
func checkLiquidSplits(t *testing.T, env *testEnv, fx *fixture) {
	t.Helper()

	for _, row := range fx.Expect.LiquidSplits {
		address := unhex(t, row.ID)
		account := env.account(address)

		liquid := account.LiquidSplit()
		require.NotNil(t, liquid, "liquid split %s", row.ID)

		assert.Equal(t, row, liquidSplitRow{
			ID: row.ID, Block: row.Block,
			Parent:           parentOf(account),
			DistributorFee:   amountOf(liquid.GetDistributorFee()).String(),
			Split:            hexAddress(liquid.GetSplit()),
			FactoryGenerated: liquid.GetFactoryCreated(),
		})

		want := make([]holderRow, 0, len(fx.Expect.Holders))
		total := new(big.Int)

		for _, holder := range fx.Expect.Holders {
			if holder.LiquidSplit == row.ID {
				want = append(want, holder)
				total.Add(total, big10(holder.Ownership))
			}
		}

		sort.Slice(want, func(i, j int) bool { return want[i].Account < want[j].Account })

		got := make([]holderRow, 0, len(want))

		for _, entry := range env.members(address) {
			if !entry.Former {
				got = append(got, holderRow{LiquidSplit: row.ID, Account: entry.Address, Ownership: entry.Share})
			}
		}

		sort.Slice(got, func(i, j int) bool { return got[i].Account < got[j].Account })

		roles := make([]string, 0, len(want))
		latest := make(map[string]uint64, len(want))

		for i, holder := range want {
			text := roleText(holder.Account, splitspb.Role_ROLE_HOLDER, 0, holder.Ownership, total.String())
			roles = append(roles, text)
			latest[text] = holder.Block
			want[i].Block = 0
		}

		assert.Equal(t, want, got, "holders of %s", row.ID)

		sort.Strings(roles)
		assert.Equal(t, roles, rolesIn(t, env, address, latest), "roles in %s", row.ID)

		// The split behind it names the liquid split, and the liquid split
		// carries what the split distributed.
		behind := env.account(liquid.GetSplit())
		if behind.Split() == nil {
			continue
		}

		assert.Equal(t, row.ID, hexAddress(behind.Split().GetLiquidSplit()), "liquid split of %s", row.Split)

		totals, err := behind.Totals(t.Context())
		require.NoError(t, err)

		for _, entry := range totals {
			token := behind.TokenAddress(entry.GetToken())

			carried := env.total(address, token)
			if len(entry.GetDistributed()) == 0 && carried == nil {
				continue
			}

			require.NotNil(t, carried, "total of %s in token %s", row.ID, hexAddress(token))
			assert.Equal(t, amountOf(entry.GetDistributed()).String(), carried.Distributed,
				"distributed by the split behind %s, token %s", row.ID, hexAddress(token))
		}
	}
}

// dispatchFixture runs a fixture's logs, one batch per block.
func dispatchFixture(t *testing.T, fx *fixture) *testEnv {
	t.Helper()

	env := fixtureEnv(t, fx)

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

	return env
}

// runFixture runs a fixture's logs and compares the files with the
// fixture's rows.
func runFixture(t *testing.T, fx *fixture) *testEnv {
	t.Helper()

	env := dispatchFixture(t, fx)

	checkEvents(t, env, fx)
	checkState(t, env, fx)

	// The catalog holds the scenario's contracts: every account that is
	// not a user, with its type and the block the account was created in.
	for _, row := range fx.Expect.Accounts {
		if row.Type == accountTypeNames[typeUser] {
			continue
		}

		contract := env.catalog[string(unhex(t, row.ID))]
		require.NotNil(t, contract, "catalog entry of %s", row.ID)
		assert.Equal(t, row.Type, accountTypeNames[contract.GetType()])
		assert.Equal(t, row.CreatedBlock, contract.GetCreatedBlock())
	}

	return env
}

// ordinaryKinds are the lines of a contract at work: funds come in, are
// distributed, swapped, released or withdrawn. Nothing about the contract's
// settings or members changes with them.
var ordinaryKinds = map[splitspb.EventKind]struct{}{
	splitspb.EventKind_EVENT_KIND_DISTRIBUTION:                       {},
	splitspb.EventKind_EVENT_KIND_DISTRIBUTION_RECEIVED:              {},
	splitspb.EventKind_EVENT_KIND_DISTRIBUTION_FEE_RECEIVED:          {},
	splitspb.EventKind_EVENT_KIND_WITHDRAWAL:                         {},
	splitspb.EventKind_EVENT_KIND_VESTING_FUNDS_RELEASED:             {},
	splitspb.EventKind_EVENT_KIND_VESTED_FUNDS_RECEIVED:              {},
	splitspb.EventKind_EVENT_KIND_WATERFALL_FUNDS:                    {},
	splitspb.EventKind_EVENT_KIND_WATERFALL_FUNDS_RECEIVED:           {},
	splitspb.EventKind_EVENT_KIND_NON_WATERFALL_FUNDS_RECOVERED:      {},
	splitspb.EventKind_EVENT_KIND_NON_WATERFALL_FUNDS_RECEIVED:       {},
	splitspb.EventKind_EVENT_KIND_SWAP_FUNDS:                         {},
	splitspb.EventKind_EVENT_KIND_SWAPPED_FUNDS_RECEIVED:             {},
	splitspb.EventKind_EVENT_KIND_PASS_THROUGH_FUNDS:                 {},
	splitspb.EventKind_EVENT_KIND_PASS_THROUGH_FUNDS_RECEIVED:        {},
	splitspb.EventKind_EVENT_KIND_DIVERSIFIER_FUNDS_SWAPPED:          {},
	splitspb.EventKind_EVENT_KIND_DIVERSIFIER_SWAPPED_FUNDS_RECEIVED: {},
	splitspb.EventKind_EVENT_KIND_WAREHOUSE_WITHDRAWAL:               {},
}

// ownerOf returns the address a file of an account belongs to: the 40 hex
// digits behind "/a/" in its key.
func ownerOf(key string) string {
	at := strings.Index(key, "/a/")
	if at < 0 || len(key) < at+43 {
		return ""
	}

	return "0x" + key[at+3:at+43]
}

// checkOrdinaryBatches looks at every batch of a run that wrote ordinary
// lines only. An event writes only to files of the addresses it involves:
// a distribution to the split's files and to the heads of its recipients
// and of the distributor. So finishing such a batch must not change an
// account the handlers did not change themselves, and no file of another
// address may be written. It returns the number of such batches.
func checkOrdinaryBatches(t *testing.T, name string, env *testEnv, seen map[splitspb.EventKind]int) int {
	t.Helper()

	batches := 0

	for _, batch := range env.writes {
		ordinary := len(batch.kinds) > 0

		for kind := range batch.kinds {
			if _, ok := ordinaryKinds[kind]; !ok {
				ordinary = false
			}
		}

		if !ordinary {
			continue
		}

		batches++

		for kind := range batch.kinds {
			seen[kind]++
		}

		assert.Equal(t, batch.byHandlers, batch.afterFinish, "%s: accounts written by a batch", name)

		for _, key := range batch.keys {
			assert.Contains(t, batch.byHandlers, ownerOf(key), "%s: file %s", name, key)
		}
	}

	return batches
}

func TestOrdinaryEventsWriteNoOtherAccount(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "*.json"))
	require.NoError(t, err)

	seen := make(map[splitspb.EventKind]int, len(ordinaryKinds))
	batches := 0

	for _, file := range files {
		raw, err := os.ReadFile(file)
		require.NoError(t, err)

		fx := &fixture{}
		require.NoError(t, json.Unmarshal(raw, fx), file)

		batches += checkOrdinaryBatches(t, file, runFixture(t, fx), seen)
	}

	// The fixtures hold distributions, withdrawals and payouts.
	assert.GreaterOrEqual(t, batches, 15, "batches of ordinary events")
	assert.GreaterOrEqual(t, len(seen), 6, "kinds of ordinary events")
}

func TestFixtures(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "*.json"))
	require.NoError(t, err)
	require.NotEmpty(t, files)

	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")

		raw, err := os.ReadFile(file)
		require.NoError(t, err)

		fx := &fixture{}
		require.NoError(t, json.Unmarshal(raw, fx), name)
		require.NotEmpty(t, fx.Logs, name)
		require.NotEmpty(t, fx.Expect.Events, name)

		t.Run(name, func(t *testing.T) {
			runFixture(t, fx)
		})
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
		assert.Empty(t, txn.accounts)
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

		// SplitCreated (log 41) ran first: SplitUpdated (39) found the
		// split and its recipients unchanged (it added nobody),
		// OwnershipTransferred (40) found the split; a split's log does not
		// list ownership transfers. The wallet's log is in
		// the order of the chain's logs all the same.
		assert.Equal(t, []string{
			"39 SPLIT_SET", "39 DISTRIBUTOR_FEE_UPDATED", //nolint:dupword // kinds, not prose
			"40 CONTROL_TRANSFER", "41 SPLIT_SET",
		}, env.lineKinds(creation[0].Address))

		_, lines := env.lines(creation[0].Address)
		assert.Zero(t, lines[0].GetCount())
		assert.False(t, lines[0].GetDetail())
		assert.Equal(t, uint32(2), lines[3].GetCount())
		assert.True(t, lines[3].GetDetail())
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

		assert.Equal(t, []string{"41 SPLIT_SET"}, env.lineKinds(creation[0].Address))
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
