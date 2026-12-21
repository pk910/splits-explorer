package protocol

import (
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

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

// checkLiquidSplits compares the liquid splits of a fixture with the store:
// the record with its holders, and the HOLDER relations on every address the
// handlers touched, with the importer's since_block (the lower bound of the
// holder row's block_range).
func checkLiquidSplits(t *testing.T, env *testEnv, fx *fixture) {
	t.Helper()

	for _, row := range fx.Expect.LiquidSplits {
		liquid := env.snapshot(unhex(t, row.ID)).State.LiquidSplit()
		require.NotNil(t, liquid, "liquid split %s", row.ID)

		assert.Equal(t, row, liquidSplitRow{
			ID: row.ID, Block: row.Block,
			Parent:           optional(liquid.GetParent().SubgraphName(), liquid.GetParent() != 0),
			DistributorFee:   amountOf(liquid.GetDistributorFee()).String(),
			Split:            hexAddress(liquid.GetSplit()),
			FactoryGenerated: liquid.GetFactoryGenerated(),
		})

		want := make([]holderRow, 0, len(fx.Expect.Holders))

		for _, holder := range fx.Expect.Holders {
			if holder.LiquidSplit == row.ID {
				want = append(want, holder)
			}
		}

		sort.Slice(want, func(i, j int) bool { return want[i].Account < want[j].Account })

		// The record lists the holders in address order, like the importer.
		inRecord := make([]holderRow, 0, len(liquid.GetHolders()))
		sinceOf := make(map[string]uint64, len(want))

		for _, holder := range want {
			sinceOf[holder.Account] = holder.Block
		}

		for _, holder := range liquid.GetHolders() {
			holderAccount := hexAddress(holder.GetAccount())

			inRecord = append(inRecord, holderRow{
				LiquidSplit: row.ID, Account: holderAccount,
				Ownership: amountOf(holder.GetOwnership()).String(), Block: sinceOf[holderAccount],
			})
		}

		assert.Equal(t, want, inRecord, "holders of %s", row.ID)
		assert.Equal(t, want, holderRelations(env, row.ID), "holder relations of %s", row.ID)
	}
}

// holderRelations collects the HOLDER relations that point at a liquid
// split from every address a test touched, as holder rows in address order.
func holderRelations(env *testEnv, liquidSplit string) []holderRow {
	env.t.Helper()

	out := make([]holderRow, 0, 4)

	for address := range env.touched {
		for _, rel := range env.relations([]byte(address)) {
			if rel.Role == spxpb.Role_ROLE_HOLDER && rel.Contract == liquidSplit {
				out = append(out, holderRow{
					LiquidSplit: liquidSplit, Account: hexAddress([]byte(address)),
					Ownership: rel.Ownership, Block: rel.Since,
				})
			}
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Account < out[j].Account })

	return out
}

// word is a 32-byte ABI word holding a number.
func word(n int64) []byte {
	out := make([]byte, 32)
	big10(strconv.FormatInt(n, 10)).FillBytes(out)

	return out
}

// addressWord is a 32-byte ABI word holding an address.
func addressWord(address []byte) []byte {
	return append(make([]byte, 12), address...)
}

// selector returns the calldata of a function of an embedded ABI.
func selector(t *testing.T, abiName, signature string, inputs ...any) []byte {
	t.Helper()

	declared, err := abi.Embedded(abiName)
	require.NoError(t, err)

	function, ok := declared.Function(signature)
	require.True(t, ok, signature)

	calldata, err := function.EncodeInput(inputs...)
	require.NoError(t, err)

	return calldata
}

// answerTerms lets a contract answer distributorFee() and payoutSplit().
func (e *testEnv) answerTerms(contract []byte, fee int64, payoutSplit []byte) {
	e.t.Helper()

	e.calls[callKey(0, contract, selector(e.t, abiFullLiquidSplit, "distributorFee()"))] = word(fee)
	e.calls[callKey(0, contract, selector(e.t, abiFullLiquidSplit, "payoutSplit()"))] =
		addressWord(payoutSplit)
}

// answerShare lets a liquid split answer scaledPercentBalanceOf(holder).
func (e *testEnv) answerShare(contract, holder []byte, share int64) {
	e.t.Helper()

	key := callKey(0, contract,
		selector(e.t, abiFullLiquidSplit, "scaledPercentBalanceOf(address)", holder))
	e.calls[key] = word(share)
}

// answerSupercharge lets Chaos answer superchargeBalances(holder).
func (e *testEnv) answerSupercharge(contract, holder []byte, balance int64) {
	e.t.Helper()

	key := callKey(0, contract, selector(e.t, abiChaosSplit, "superchargeBalances(address)", holder))
	e.calls[key] = word(balance)
}

// holders returns the holders of a stored liquid split as "address=share".
func (e *testEnv) holders(liquidSplit []byte) []string {
	e.t.Helper()

	record := e.snapshot(liquidSplit).State.LiquidSplit()
	require.NotNil(e.t, record)

	out := make([]string, 0, len(record.GetHolders()))

	for _, holder := range record.GetHolders() {
		out = append(out, hexAddress(holder.GetAccount())[40:]+"="+
			amountOf(holder.GetOwnership()).String())
	}

	return out
}

// holderSince returns the HOLDER relations of a liquid split as
// "address=share@since".
func (e *testEnv) holderSince(liquidSplit []byte) []string {
	e.t.Helper()

	rows := holderRelations(e, hexAddress(liquidSplit))
	out := make([]string, 0, len(rows))

	for _, row := range rows {
		out = append(out, row.Account[40:]+"="+row.Ownership+"@"+strconv.FormatUint(row.Block, 10))
	}

	return out
}

var (
	testFactory = addr("0xdecd8b99b7f763e16141450daa5ea414b7994831")
	testChaos   = addr("0x8427e46826a520b1264b55f31fcb5ddfdc31e349")
)

func single(liquidSplit []byte, block uint64, tx byte, logIndex uint64, from, to []byte, amount int64) step {
	return step{
		log: testLog(liquidSplit, block, tx, logIndex), apply: handleTransferSingle1155,
		args: args("operator", a(0xee), "from", from, "to", to,
			"id", big10("0"), "amount", big10(strconv.FormatInt(amount, 10))),
	}
}

func transfer721(liquidSplit []byte, block uint64, tx byte, from, to []byte) step {
	return step{
		log: testLog(liquidSplit, block, tx, 0), apply: handleTransfer721,
		args: args("from", from, "to", to, "id", big10("7")),
	}
}

// factoryClone creates a liquid split through the factory, as the chain
// does: the clone event, then SplitMain's CreateSplit with the clone as the
// controller.
// The creation is in block 100.
func factoryClone(env *testEnv, liquidSplit, payoutSplit []byte) {
	const block = 100

	env.t.Helper()

	env.answerTerms(liquidSplit, 20_000, payoutSplit)
	env.run(
		step{
			log: testLog(testFactory, block, 1, 0), apply: handleCreateLiquidSplitClone,
			args: args("ls", liquidSplit),
		},
		step{
			log: testLog(testSplitMain, block, 1, 1), apply: handleCreateSplit,
			args: args("split", payoutSplit, "accounts", addresses(a(0xc1), a(0xc2)),
				"percentAllocations", numbers(500_000, 500_000),
				"distributorFee", big10("0"), "controller", liquidSplit),
		},
	)
}

func TestLiquidSplitFactoryClone(t *testing.T) {
	env := newTestEnv(t)
	liquidSplit, payoutSplit := a(0x10), a(0x11)

	factoryClone(env, liquidSplit, payoutSplit)

	snap := env.snapshot(liquidSplit)
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT, snap.State.Account().GetType())
	assert.Equal(t, uint64(100), snap.State.Account().GetCreatedBlock())

	record := snap.State.LiquidSplit()
	require.NotNil(t, record)
	assert.True(t, record.GetFactoryGenerated())
	assert.Equal(t, "20000", amountOf(record.GetDistributorFee()).String())
	assert.Equal(t, payoutSplit, record.GetSplit())
	assert.Empty(t, record.GetHolders())

	// The clone is followed and in the registry.
	assert.Equal(t, chain.KindLiquidSplit, env.tracked[string(liquidSplit)])
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT,
		env.registry[string(liquidSplit)].GetType())
	assert.Equal(t, uint64(100), env.registry[string(liquidSplit)].GetCreatedBlock())

	// The liquid split existed when its payout split was created.
	assert.Equal(t, spxpb.ParentEntityType_PARENT_ENTITY_TYPE_LIQUID_SPLIT,
		env.snapshot(payoutSplit).State.Split().GetParent())

	created := env.event(liquidSplit, "clse-"+txHex(1)+"-0")
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_CREATE_LIQUID_SPLIT, created.GetType())
	assert.Equal(t, "<none>", dataOf(created))
}

func TestLiquidSplitFactoryTransfers(t *testing.T) {
	zero := zeroAddress
	alice, bob := a(0xa1), a(0xb0)

	tests := []struct {
		name  string
		steps func(liquidSplit []byte) []step
		// holders are the stored holders, relations their relations with
		// since_block.
		holders   []string
		relations []string
	}{
		{
			name: "mints: 1e6 / 1000 of ownership per token",
			steps: func(ls []byte) []step {
				return []step{single(ls, 101, 2, 0, zero, alice, 10), single(ls, 101, 2, 1, zero, bob, 990)}
			},
			holders:   []string{"a1=10000", "b0=990000"},
			relations: []string{"a1=10000@101", "b0=990000@101"},
		},
		{
			name: "a transfer moves ownership; both relations get the block",
			steps: func(ls []byte) []step {
				return []step{
					single(ls, 101, 2, 0, zero, alice, 10), single(ls, 101, 2, 1, zero, bob, 990),
					single(ls, 105, 3, 0, bob, alice, 90),
				}
			},
			holders:   []string{"a1=100000", "b0=900000"},
			relations: []string{"a1=100000@105", "b0=900000@105"},
		},
		{
			name: "a holder left with nothing is removed",
			steps: func(ls []byte) []step {
				return []step{
					single(ls, 101, 2, 0, zero, alice, 10), single(ls, 101, 2, 1, zero, bob, 990),
					single(ls, 105, 3, 0, alice, bob, 10),
				}
			},
			holders:   []string{"b0=1000000"},
			relations: []string{"b0=1000000@105"},
		},
		{
			name: "a burn removes ownership and adds none",
			steps: func(ls []byte) []step {
				return []step{
					single(ls, 101, 2, 0, zero, alice, 10), single(ls, 101, 2, 1, zero, bob, 990),
					single(ls, 105, 3, 0, bob, zero, 90),
				}
			},
			holders:   []string{"a1=10000", "b0=900000"},
			relations: []string{"a1=10000@101", "b0=900000@105"},
		},
		{
			name: "a transfer to oneself and a transfer of nothing change nothing",
			steps: func(ls []byte) []step {
				return []step{
					single(ls, 101, 2, 0, zero, alice, 10), single(ls, 101, 2, 1, zero, bob, 990),
					single(ls, 105, 3, 0, bob, bob, 90), single(ls, 106, 4, 0, alice, alice, 10),
					single(ls, 107, 5, 0, alice, bob, 0),
				}
			},
			holders:   []string{"a1=10000", "b0=990000"},
			relations: []string{"a1=10000@101", "b0=990000@101"},
		},
		{
			name: "a batch counts the amounts of all ids together",
			steps: func(ls []byte) []step {
				return []step{{
					log: testLog(ls, 101, 2, 0), apply: handleTransferBatch1155,
					args: args("operator", a(0xee), "from", zero, "to", alice,
						"ids", numbers(0, 1, 2), "amounts", numbers(100, 200, 3)),
				}}
			},
			holders:   []string{"a1=303000"},
			relations: []string{"a1=303000@101"},
		},
		{
			name: "less than a thousandth of a token rounds down to nothing",
			steps: func(ls []byte) []step {
				return []step{single(ls, 101, 2, 0, zero, alice, 1)}
			},
			holders:   []string{"a1=1000"},
			relations: []string{"a1=1000@101"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := newTestEnv(t)
			liquidSplit := a(0x10)

			factoryClone(env, liquidSplit, a(0x11))

			for _, s := range test.steps(liquidSplit) {
				env.run(s)
			}

			assert.Equal(t, test.holders, env.holders(liquidSplit))
			assert.Equal(t, test.relations, env.holderSince(liquidSplit))
		})
	}
}

func TestLiquidSplitTransferEvents(t *testing.T) {
	env := newTestEnv(t)
	liquidSplit, alice, bob := a(0x10), a(0xa1), a(0xb0)

	factoryClone(env, liquidSplit, a(0x11))
	env.run(single(liquidSplit, 101, 2, 3, zeroAddress, alice, 1000))
	env.run(single(liquidSplit, 102, 3, 0, alice, bob, 250))
	env.run(single(liquidSplit, 103, 4, 0, bob, zeroAddress, 250))

	mint := "tne-" + txHex(2) + "-3"
	move := "tne-" + txHex(3) + "-0"
	burn := "tne-" + txHex(4) + "-0"

	assert.Equal(t, []string{"clse-" + txHex(1) + "-0", mint, move, burn}, env.eventIDs(liquidSplit))
	assert.Equal(t, []string{"add-" + mint, "rem-" + move}, env.eventIDs(alice))
	assert.Equal(t, []string{"add-" + move, "rem-" + burn}, env.eventIDs(bob))
	assert.False(t, env.exists(zeroAddress), "the zero address gets no event")

	event := env.event(liquidSplit, mint)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_NFT_TRANSFER, event.GetType())
	assert.JSONEq(t, `{"transferType":"mint","amount":"1000"}`, dataOf(event))
	assert.Equal(t, `{"transferType":"mint","amount":"1000"}`, dataOf(event))
	require.Len(t, event.GetChildren(), 1)
	assert.Equal(t, alice, event.GetChildren()[0].GetAccount())

	event = env.event(liquidSplit, move)
	assert.Equal(t, `{"transferType":"transfer","amount":"250"}`, dataOf(event))
	require.Len(t, event.GetChildren(), 2)
	assert.Equal(t, "add-"+move, event.GetChildren()[0].ID())
	assert.Equal(t, "rem-"+move, event.GetChildren()[1].ID())

	// The original's test for a burn never matches: a burn is a "transfer".
	event = env.event(liquidSplit, burn)
	assert.Equal(t, `{"transferType":"transfer","amount":"250"}`, dataOf(event))
	require.Len(t, event.GetChildren(), 1)

	added := env.event(bob, "add-"+move)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_NFT_ADDED, added.GetType())
	assert.Equal(t, liquidSplit, added.GetUpstreamAccount())
	assert.Equal(t, move, added.UpstreamID())
	assert.Equal(t, "<none>", dataOf(added))
	require.NotNil(t, added.GetUpstreamEvent())
	assert.Equal(t, liquidSplit, added.GetUpstreamEvent().GetAccount())

	removed := env.event(alice, "rem-"+move)
	assert.Equal(t, spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_NFT_REMOVED, removed.GetType())
	assert.Equal(t, liquidSplit, removed.GetUpstreamAccount())

	// New holders become user accounts; the liquid split's account is not
	// touched by transfers.
	assert.Equal(t, typeUser, env.snapshot(bob).State.Account().GetType())
	assert.Equal(t, uint64(102), env.snapshot(bob).State.Account().GetCreatedBlock())
	assert.Equal(t, uint64(100), env.snapshot(liquidSplit).State.Account().GetLatestBlock())
}

func TestLiquidSplitTransferErrors(t *testing.T) {
	t.Run("a transfer of a liquid split that does not exist", func(t *testing.T) {
		env := newTestEnv(t)

		err := applyStep(env.begin(), single(a(0x10), 101, 2, 0, zeroAddress, a(0xa1), 10))
		require.ErrorIs(t, err, ErrNoLiquidSplit)

		err = applyStep(env.begin(), transfer721(a(0x10), 101, 2, zeroAddress, a(0xa1)))
		require.ErrorIs(t, err, ErrNoLiquidSplit)
	})

	t.Run("a transfer of more than the sender has", func(t *testing.T) {
		env := newTestEnv(t)
		liquidSplit := a(0x10)

		factoryClone(env, liquidSplit, a(0x11))
		env.run(single(liquidSplit, 101, 2, 0, zeroAddress, a(0xa1), 10))

		err := applyStep(env.begin(), single(liquidSplit, 102, 3, 0, a(0xa1), a(0xb0), 11))
		require.ErrorContains(t, err, "negative ownership")
	})

	t.Run("the factory's clone does not answer", func(t *testing.T) {
		env := newTestEnv(t)

		err := applyStep(env.begin(), step{
			log: testLog(testFactory, 100, 1, 0), apply: handleCreateLiquidSplitClone,
			args: args("ls", a(0x10)),
		})
		require.ErrorIs(t, err, chain.ErrReverted)
	})

	t.Run("a contract of another type cannot become a liquid split", func(t *testing.T) {
		env := newTestEnv(t)
		split := a(0x11)

		env.run(payoutSplitStep(split, zeroAddress))
		env.answerTerms(split, 0, a(0x12))

		err := applyStep(env.begin(), step{
			log: testLog(testFactory, 101, 2, 0), apply: handleCreateLiquidSplitClone,
			args: args("ls", split),
		})
		require.ErrorIs(t, err, ErrContractToContract)
	})
}

// payoutSplitStep is a CreateSplit of SplitMain with two recipients, in
// block 100.
func payoutSplitStep(split, controller []byte) step {
	const block = 100

	return step{
		log: testLog(testSplitMain, block, 1, 0), apply: handleCreateSplit,
		args: args("split", split, "accounts", addresses(a(0xc1), a(0xc2)),
			"percentAllocations", numbers(500_000, 500_000),
			"distributorFee", big10("0"), "controller", controller),
	}
}

// announce is a CreateLiquidSplit of a contract.
func announce(liquidSplit, payoutSplit []byte, block uint64, tx byte, logIndex uint64) step {
	return step{
		log: testLog(liquidSplit, block, tx, logIndex), apply: handleCreateLiquidSplit,
		args: args("payoutSplit", payoutSplit),
	}
}

func TestCreateLiquidSplitOfAnyContract(t *testing.T) {
	liquidSplit, payoutSplit := a(0x10), a(0x11)

	t.Run("the payout split exists: it is marked and the liquid split created", func(t *testing.T) {
		env := newTestEnv(t)
		env.answerTerms(liquidSplit, 10, payoutSplit)

		// CreateSplit comes first, in an earlier block here to see the
		// split's row move.
		env.run(payoutSplitStep(payoutSplit, liquidSplit))

		split := env.snapshot(payoutSplit).State.Split()
		assert.Equal(t, spxpb.ParentEntityType_PARENT_ENTITY_TYPE_UNSPECIFIED, split.GetParent())
		assert.Equal(t, []relation{{
			Role: spxpb.Role_ROLE_CONTROLLER, Contract: hexAddress(payoutSplit), Since: 100, Ownership: "0",
		}}, env.relations(liquidSplit))

		env.run(announce(liquidSplit, payoutSplit, 104, 2, 5))

		split = env.snapshot(payoutSplit).State.Split()
		assert.Equal(t, spxpb.ParentEntityType_PARENT_ENTITY_TYPE_LIQUID_SPLIT, split.GetParent())
		assert.Len(t, split.GetRecipients(), 2)

		// The split's row changed: its relation carries the new block.
		assert.Equal(t, []relation{{
			Role: spxpb.Role_ROLE_CONTROLLER, Contract: hexAddress(payoutSplit), Since: 104, Ownership: "0",
		}}, env.relations(liquidSplit))

		snap := env.snapshot(liquidSplit)
		// The account was a user (the split's controller) and keeps its
		// created block.
		assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT, snap.State.Account().GetType())
		assert.Equal(t, uint64(100), snap.State.Account().GetCreatedBlock())
		assert.Equal(t, uint64(104), snap.State.Account().GetLatestBlock())
		assert.Equal(t, uint64(100), env.registry[string(liquidSplit)].GetCreatedBlock())
		assert.Equal(t, chain.KindLiquidSplit, env.tracked[string(liquidSplit)])

		record := snap.State.LiquidSplit()
		require.NotNil(t, record)
		assert.False(t, record.GetFactoryGenerated())
		assert.Equal(t, "10", amountOf(record.GetDistributorFee()).String())
		assert.Equal(t, payoutSplit, record.GetSplit())

		assert.Equal(t, []string{"clse-" + txHex(2) + "-5"}, env.eventIDs(liquidSplit))
	})

	t.Run("no such split: nothing happens", func(t *testing.T) {
		env := newTestEnv(t)
		env.answerTerms(liquidSplit, 10, payoutSplit)
		env.run(announce(liquidSplit, payoutSplit, 104, 2, 5))

		assert.False(t, env.exists(liquidSplit))
		assert.False(t, env.exists(payoutSplit))
		assert.Empty(t, env.tracked)
		assert.Empty(t, env.registry)
	})

	t.Run("the contract does not answer the reads: nothing happens", func(t *testing.T) {
		env := newTestEnv(t)
		env.run(payoutSplitStep(payoutSplit, zeroAddress))
		env.run(announce(liquidSplit, payoutSplit, 104, 2, 5))

		assert.False(t, env.exists(liquidSplit))
		assert.Equal(t, spxpb.ParentEntityType_PARENT_ENTITY_TYPE_UNSPECIFIED,
			env.snapshot(payoutSplit).State.Split().GetParent())
		assert.Empty(t, env.tracked)

		// One of the two answers is not enough.
		env.calls[callKey(0, liquidSplit, selector(t, abiFullLiquidSplit, "distributorFee()"))] = word(1)
		env.run(announce(liquidSplit, payoutSplit, 105, 3, 0))
		assert.False(t, env.exists(liquidSplit))
	})

	t.Run("a split the subgraph creates in a call handler of the transaction", func(t *testing.T) {
		env := newTestEnv(t)
		env.answerTerms(liquidSplit, 10, payoutSplit)

		txn := env.begin()
		create := payoutSplitStep(payoutSplit, liquidSplit)
		require.NoError(t, applyStep(txn, create))

		// What the port of handleCreateSplitCall does on Ethereum mainnet.
		newLogRun(txn, &create.log).noteSplitCreatedByCall(payoutSplit)
		newLogRun(txn, &create.log).noteSplitCreatedByCall(a(0x77))

		// Same transaction: the subgraph did not see the split yet.
		require.NoError(t, applyStep(txn, announce(liquidSplit, payoutSplit, 100, 1, 1)))
		env.commit(txn)

		assert.Nil(t, env.snapshot(liquidSplit).State.LiquidSplit())
		assert.Equal(t, typeUser, env.snapshot(liquidSplit).State.Account().GetType())
		assert.Empty(t, env.tracked)

		// A later transaction: it did.
		env.run(announce(liquidSplit, payoutSplit, 100, 2, 2))
		assert.NotNil(t, env.snapshot(liquidSplit).State.LiquidSplit())
	})

	t.Run("announced twice: the holders stay", func(t *testing.T) {
		env := newTestEnv(t)
		env.answerTerms(liquidSplit, 10, payoutSplit)
		env.answerShare(liquidSplit, a(0xa1), 1_000_000)

		env.run(payoutSplitStep(payoutSplit, liquidSplit))
		env.run(announce(liquidSplit, payoutSplit, 100, 1, 1))
		env.run(single(liquidSplit, 101, 2, 0, zeroAddress, a(0xa1), 5))

		env.answerTerms(liquidSplit, 30, a(0x12))
		env.run(announce(liquidSplit, payoutSplit, 102, 3, 0))

		record := env.snapshot(liquidSplit).State.LiquidSplit()
		assert.Equal(t, "30", amountOf(record.GetDistributorFee()).String())
		assert.Equal(t, a(0x12), record.GetSplit())
		assert.Equal(t, []string{"a1=1000000"}, env.holders(liquidSplit))
		assert.Equal(t, []string{"a1=1000000@101"}, env.holderSince(liquidSplit))
	})
}

// otherLiquidSplit creates a liquid split that is not a clone of the
// factory.
func otherLiquidSplit(env *testEnv, liquidSplit, payoutSplit []byte) {
	env.t.Helper()

	env.answerTerms(liquidSplit, 0, payoutSplit)
	env.run(payoutSplitStep(payoutSplit, liquidSplit), announce(liquidSplit, payoutSplit, 100, 1, 1))
}

func TestLiquidSplitOwnershipFromContract(t *testing.T) {
	liquidSplit := a(0x10)
	alice, bob, carol := a(0xa1), a(0xb0), a(0xc0)

	t.Run("a mint refreshes every holder, a transfer its two sides", func(t *testing.T) {
		env := newTestEnv(t)
		otherLiquidSplit(env, liquidSplit, a(0x11))

		// The amount of the event plays no part: the contract is asked.
		env.answerShare(liquidSplit, alice, 1_000_000)
		env.run(single(liquidSplit, 101, 2, 0, zeroAddress, alice, 3))
		assert.Equal(t, []string{"a1=1000000@101"}, env.holderSince(liquidSplit))

		// A second mint dilutes alice.
		env.answerShare(liquidSplit, alice, 750_000)
		env.answerShare(liquidSplit, bob, 250_000)
		env.run(single(liquidSplit, 102, 3, 0, zeroAddress, bob, 1))
		assert.Equal(t, []string{"a1=750000@102", "b0=250000@102"}, env.holderSince(liquidSplit))

		// A transfer asks for its two sides only: carol's new answer for
		// alice is not read.
		env.answerShare(liquidSplit, alice, 1)
		env.answerShare(liquidSplit, bob, 125_000)
		env.answerShare(liquidSplit, carol, 125_000)
		env.run(single(liquidSplit, 103, 4, 0, bob, carol, 1))
		assert.Equal(t, []string{"a1=750000@102", "b0=125000@103", "c0=125000@103"},
			env.holderSince(liquidSplit))

		// A burn refreshes everybody. The burning side is removed at zero;
		// another holder whose share is zero stays, with zero.
		env.answerShare(liquidSplit, alice, 1_000_000)
		env.answerShare(liquidSplit, bob, 0)
		env.answerShare(liquidSplit, carol, 0)
		env.run(single(liquidSplit, 104, 5, 0, carol, zeroAddress, 1))
		assert.Equal(t, []string{"a1=1000000", "b0=0"}, env.holders(liquidSplit))
		assert.Equal(t, []string{"a1=1000000@104", "b0=0@104"}, env.holderSince(liquidSplit))

		assert.Equal(t, `{"transferType":"transfer","amount":"1"}`,
			dataOf(env.event(liquidSplit, "tne-"+txHex(5)+"-0")))
	})

	t.Run("an unchanged share keeps its block", func(t *testing.T) {
		env := newTestEnv(t)
		otherLiquidSplit(env, liquidSplit, a(0x11))

		env.answerShare(liquidSplit, alice, 500_000)
		env.answerShare(liquidSplit, bob, 500_000)
		env.run(single(liquidSplit, 101, 2, 0, zeroAddress, alice, 1))
		env.run(single(liquidSplit, 102, 3, 0, zeroAddress, bob, 1))
		assert.Equal(t, []string{"a1=500000@101", "b0=500000@102"}, env.holderSince(liquidSplit))
	})

	t.Run("ERC-721 transfers count one token", func(t *testing.T) {
		env := newTestEnv(t)
		otherLiquidSplit(env, liquidSplit, a(0x11))

		env.answerShare(liquidSplit, alice, 1_000_000)
		env.run(transfer721(liquidSplit, 101, 2, zeroAddress, alice))

		env.answerShare(liquidSplit, alice, 0)
		env.answerShare(liquidSplit, bob, 1_000_000)
		env.run(transfer721(liquidSplit, 102, 3, alice, bob))

		assert.Equal(t, []string{"b0=1000000@102"}, env.holderSince(liquidSplit))
		assert.Equal(t, `{"transferType":"mint","amount":"1"}`,
			dataOf(env.event(liquidSplit, "tne-"+txHex(2)+"-0")))
		assert.Equal(t, []string{"add-tne-" + txHex(2) + "-0", "rem-tne-" + txHex(3) + "-0"},
			env.eventIDs(alice))
	})

	t.Run("a batch of a liquid split that is no clone asks the contract too", func(t *testing.T) {
		env := newTestEnv(t)
		otherLiquidSplit(env, liquidSplit, a(0x11))

		env.answerShare(liquidSplit, alice, 400_000)
		env.run(step{
			log: testLog(liquidSplit, 101, 2, 0), apply: handleTransferBatch1155,
			args: args("operator", a(0xee), "from", zeroAddress, "to", alice,
				"ids", numbers(0, 1), "amounts", numbers(2, 3)),
		})

		assert.Equal(t, []string{"a1=400000@101"}, env.holderSince(liquidSplit))
		assert.Equal(t, `{"transferType":"mint","amount":"5"}`,
			dataOf(env.event(liquidSplit, "tne-"+txHex(2)+"-0")))
	})

	t.Run("a read that fails is an error", func(t *testing.T) {
		env := newTestEnv(t)
		otherLiquidSplit(env, liquidSplit, a(0x11))

		err := applyStep(env.begin(), single(liquidSplit, 101, 2, 0, zeroAddress, alice, 1))
		require.ErrorIs(t, err, chain.ErrReverted)
		assert.ErrorContains(t, err, "scaledPercentBalanceOf")

		// An answer that is no number is one as well.
		key := callKey(0, liquidSplit,
			selector(t, abiFullLiquidSplit, "scaledPercentBalanceOf(address)", alice))
		env.calls[key] = []byte{1, 2, 3}

		err = applyStep(env.begin(), single(liquidSplit, 101, 2, 0, zeroAddress, alice, 1))
		require.Error(t, err)
	})
}

func chaosTransfer(block uint64, tx byte, logIndex uint64, from, to []byte, tokenID string) step {
	return step{
		log: testLog(testChaos, block, tx, logIndex), apply: handleTransferChaos721,
		args: args("from", from, "to", to, "tokenId", big10(tokenID)),
	}
}

func TestChaosTransfers(t *testing.T) {
	alice, bob := a(0xa1), a(0xb0)

	env := newTestEnv(t)
	env.chain.sources[string(testChaos)] = chain.SourceChaos
	env.answerTerms(testChaos, 0, a(0x11))

	// A token beyond the first 1000 is not part of the liquid split: the
	// transfer does nothing, not even create it.
	env.run(chaosTransfer(99, 1, 0, zeroAddress, alice, "1000"))
	assert.False(t, env.exists(testChaos))
	assert.False(t, env.exists(alice))

	// The first transfer of a token that counts creates the liquid split.
	env.answerSupercharge(testChaos, alice, 19)
	env.run(chaosTransfer(100, 2, 7, zeroAddress, alice, "999"))

	record := env.snapshot(testChaos).State.LiquidSplit()
	require.NotNil(t, record)
	assert.False(t, record.GetFactoryGenerated())
	assert.Equal(t, a(0x11), record.GetSplit())
	assert.Equal(t, []string{"a1=19000@100"}, env.holderSince(testChaos))

	// Chaos is a fixed contract: in the registry, not followed.
	assert.Empty(t, env.tracked)
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT, env.registry[string(testChaos)].GetType())

	create, mint := "clse-"+txHex(2)+"-7", "tne-"+txHex(2)+"-7"
	assert.Equal(t, []string{create, mint}, env.eventIDs(testChaos))
	assert.Equal(t, `{"transferType":"mint","amount":"1"}`, dataOf(env.event(testChaos, mint)))
	assert.Equal(t, []string{"add-" + mint}, env.eventIDs(alice))

	// A transfer: both sides get balance * 1e6 / 1000. The second transfer
	// does not create the liquid split again.
	env.answerSupercharge(testChaos, alice, 18)
	env.answerSupercharge(testChaos, bob, 1)
	env.run(chaosTransfer(101, 3, 0, alice, bob, "0"))
	assert.Equal(t, []string{"a1=18000@101", "b0=1000@101"}, env.holderSince(testChaos))
	assert.Len(t, env.eventIDs(testChaos), 3)

	// A holder without a balance is removed.
	env.answerSupercharge(testChaos, alice, 0)
	env.answerSupercharge(testChaos, bob, 19)
	env.run(chaosTransfer(102, 4, 0, alice, bob, "5"))
	assert.Equal(t, []string{"b0=19000@102"}, env.holderSince(testChaos))

	// A read that fails is an error.
	err := applyStep(env.begin(), chaosTransfer(103, 5, 0, bob, a(0xc0), "5"))
	require.ErrorIs(t, err, chain.ErrReverted)
}

func TestChaosDoesNotAnswer(t *testing.T) {
	env := newTestEnv(t)

	err := applyStep(env.begin(), chaosTransfer(100, 2, 7, zeroAddress, a(0xa1), "1"))
	require.ErrorIs(t, err, chain.ErrReverted)
}

// rawLog builds the log of an event of an embedded ABI: indexed arguments
// are addresses or numbers.
func rawLog(
	t *testing.T,
	emitter []byte,
	block uint64,
	tx byte,
	logIndex uint64,
	abiName, signature string,
	indexed [][]byte,
	data []byte,
) chain.Log {
	t.Helper()

	declared, err := abi.Embedded(abiName)
	require.NoError(t, err)

	event, ok := declared.Event(signature)
	require.True(t, ok, signature)

	log := testLog(emitter, block, tx, logIndex)
	log.Topics = append([][]byte{event.Topic}, indexed...)
	log.Data = data

	return log
}

const (
	sigCreateLiquidSplit = "CreateLiquidSplit(address)"
	sigTransferSingle    = "TransferSingle(address,address,address,uint256,uint256)"
)

func TestDispatchLiquidSplitOfAnyContract(t *testing.T) {
	liquidSplit, payoutSplit, alice := a(0x10), a(0x11), a(0xa1)

	setup := func(t *testing.T) (*testEnv, chain.Log, chain.Log) {
		t.Helper()

		env := newTestEnv(t)
		env.answerTerms(liquidSplit, 0, payoutSplit)
		env.answerShare(liquidSplit, alice, 1_000_000)
		env.run(payoutSplitStep(payoutSplit, liquidSplit))

		announced := rawLog(t, liquidSplit, 101, 2, 4, abiFullLiquidSplit, sigCreateLiquidSplit,
			[][]byte{addressWord(payoutSplit)}, nil)
		mint := rawLog(t, liquidSplit, 101, 2, 3, abiFullLiquidSplit, sigTransferSingle,
			[][]byte{addressWord(a(0xee)), addressWord(zeroAddress), addressWord(alice)},
			append(word(0), word(4)...))

		return env, announced, mint
	}

	t.Run("the event is routed by its signature and creates its emitter", func(t *testing.T) {
		env, announced, _ := setup(t)

		created, err := NewDiscoverer(env.chain).Discover(&announced)
		require.NoError(t, err)
		assert.Equal(t, []chain.NewContract{{Address: liquidSplit, Kind: chain.KindLiquidSplit}}, created)

		txn := env.begin()
		handled, err := Dispatch(t.Context(), txn, &announced)
		require.NoError(t, err)
		assert.True(t, handled)
		env.commit(txn)

		assert.Equal(t, chain.KindLiquidSplit, env.tracked[string(liquidSplit)])
		assert.NotNil(t, env.snapshot(liquidSplit).State.LiquidSplit())

		// A followed contract announcing itself again is handled as well.
		again := announced
		again.Block, again.LogIndex = 102, 0

		handled, err = Dispatch(t.Context(), env.begin(), &again)
		require.NoError(t, err)
		assert.True(t, handled)
	})

	t.Run("a log of the liquid split before its announcement is handled after it", func(t *testing.T) {
		env, announced, mint := setup(t)
		txn := env.begin()

		handled, err := Dispatch(t.Context(), txn, &mint)
		require.NoError(t, err)
		assert.False(t, handled, "kept until the contract is known")

		handled, err = Dispatch(t.Context(), txn, &announced)
		require.NoError(t, err)
		assert.True(t, handled)
		env.commit(txn)

		assert.Equal(t, []string{"a1=1000000@101"}, env.holderSince(liquidSplit))
		// Handled second, stored first: an account's events are in the
		// order of the logs.
		assert.Equal(t, []string{"tne-" + txHex(2) + "-3", "clse-" + txHex(2) + "-4"},
			env.eventIDs(liquidSplit))
	})

	t.Run("a log with the topic that is not the event is left alone", func(t *testing.T) {
		env, announced, _ := setup(t)

		// The same name with the argument not indexed.
		other := announced
		other.Topics = announced.Topics[:1]
		other.Data = addressWord(payoutSplit)

		created, err := NewDiscoverer(env.chain).Discover(&other)
		require.NoError(t, err)
		assert.Empty(t, created)

		handled, err := Dispatch(t.Context(), env.begin(), &other)
		require.NoError(t, err)
		assert.False(t, handled)
	})

	t.Run("an emitter the handler turns down is not followed", func(t *testing.T) {
		env, announced, mint := setup(t)

		stranger := announced
		stranger.Topics = [][]byte{announced.Topics[0], addressWord(a(0x99))}

		txn := env.begin()
		handled, err := Dispatch(t.Context(), txn, &stranger)
		require.NoError(t, err)
		assert.True(t, handled, "the handler ran and found no split")

		later := mint
		later.LogIndex = 9

		handled, err = Dispatch(t.Context(), txn, &later)
		require.NoError(t, err)
		assert.False(t, handled)
		env.commit(txn)

		assert.Empty(t, env.tracked)
		assert.False(t, env.exists(liquidSplit) &&
			env.snapshot(liquidSplit).State.LiquidSplit() != nil)
	})
}

func TestDispatchLiquidSplitFactoryAndChaos(t *testing.T) {
	env := newTestEnv(t)
	env.chain.sources[string(testFactory)] = chain.SourceLiquidSplitFactory
	env.chain.sources[string(testChaos)] = chain.SourceChaos

	liquidSplit, alice := a(0x10), a(0xa1)
	env.answerTerms(liquidSplit, 0, a(0x11))
	env.answerTerms(testChaos, 0, a(0x12))
	env.answerSupercharge(testChaos, alice, 2)

	clone := rawLog(t, testFactory, 100, 1, 0, abiLiquidSplitFactory, "CreateLS1155Clone(address)",
		[][]byte{addressWord(liquidSplit)}, nil)

	created, err := NewDiscoverer(env.chain).Discover(&clone)
	require.NoError(t, err)
	assert.Equal(t, []chain.NewContract{{Address: liquidSplit, Kind: chain.KindLiquidSplit}}, created)

	batchData := strings.Join([]string{
		"0000000000000000000000000000000000000000000000000000000000000040", // ids
		"0000000000000000000000000000000000000000000000000000000000000080", // amounts
		"0000000000000000000000000000000000000000000000000000000000000001",
		"0000000000000000000000000000000000000000000000000000000000000000",
		"0000000000000000000000000000000000000000000000000000000000000001",
		"00000000000000000000000000000000000000000000000000000000000003e8",
	}, "")

	logs := []chain.Log{
		clone,
		rawLog(t, liquidSplit, 100, 1, 1, abiFullLiquidSplit,
			"TransferBatch(address,address,address,uint256[],uint256[])",
			[][]byte{addressWord(a(0xee)), addressWord(zeroAddress), addressWord(alice)},
			unhex(t, batchData)),
		rawLog(t, testChaos, 100, 2, 2, abiChaosSplit, "Transfer(address,address,uint256)",
			[][]byte{addressWord(zeroAddress), addressWord(alice), word(3)}, nil),
		// A token that is not part of the Chaos liquid split: handled, to
		// no effect.
		rawLog(t, testChaos, 100, 2, 3, abiChaosSplit, "Transfer(address,address,uint256)",
			[][]byte{addressWord(zeroAddress), addressWord(alice), word(1000)}, nil),
	}

	txn := env.begin()

	for i := range logs {
		handled, err := Dispatch(t.Context(), txn, &logs[i])
		require.NoError(t, err)
		assert.True(t, handled, "log %d", i)
	}

	env.commit(txn)

	assert.Equal(t, []string{"a1=1000000@100"}, env.holderSince(liquidSplit))
	assert.Equal(t, []string{"a1=2000@100"}, env.holderSince(testChaos))
	assert.Equal(t, []string{"clse-" + txHex(2) + "-2", "tne-" + txHex(2) + "-2"}, env.eventIDs(testChaos))
	assert.Equal(t, map[string]chain.Kind{string(liquidSplit): chain.KindLiquidSplit}, env.tracked)

	// An ERC-721 Transfer of a followed liquid split goes to the template's
	// handler; this one is a clone, whose share the handler asks for too.
	env.answerShare(liquidSplit, alice, 1_000_000)

	moved := rawLog(t, liquidSplit, 101, 3, 0, abiFullLiquidSplit, "Transfer(address,address,uint256)",
		[][]byte{addressWord(zeroAddress), addressWord(alice), word(1)}, nil)

	txn = env.begin()
	handled, err := Dispatch(t.Context(), txn, &moved)
	require.NoError(t, err)
	assert.True(t, handled)
	env.commit(txn)

	assert.Equal(t, []string{"a1=1000000@100"}, env.holderSince(liquidSplit))
}

// TestLiquidSplitEventPolicy checks that the liquid split events follow the
// event policy: a dropped type is neither stored nor embedded.
func TestLiquidSplitEventPolicy(t *testing.T) {
	env := newTestEnv(t)
	env.policy = account.EventPolicy{
		Drop: []spxpb.AccountEventType{spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_NFT_ADDED},
	}

	liquidSplit, alice, bob := a(0x10), a(0xa1), a(0xb0)

	factoryClone(env, liquidSplit, a(0x11))
	env.run(single(liquidSplit, 101, 2, 0, zeroAddress, alice, 1000))
	env.run(single(liquidSplit, 102, 3, 0, alice, bob, 1))

	assert.Empty(t, env.eventIDs(bob))
	assert.Equal(t, []string{"rem-tne-" + txHex(3) + "-0"}, env.eventIDs(alice))
	assert.Len(t, env.event(liquidSplit, "tne-"+txHex(3)+"-0").GetChildren(), 1)
}
