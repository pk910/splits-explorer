package protocol

import (
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

const (
	typeLiquidSplit = splitspb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT
	parentLiquid    = splitspb.ParentKind_PARENT_KIND_LIQUID_SPLIT
	roleHolder      = splitspb.Role_ROLE_HOLDER
)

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

// holders returns the holders of a stored liquid split, its current
// members, as "address=share" in the order of the addresses. A holder has
// no position in a list.
func (e *testEnv) holders(liquidSplit []byte) []string {
	e.t.Helper()

	require.NotNil(e.t, e.account(liquidSplit).LiquidSplit())

	out := make([]string, 0, 4)

	for _, entry := range e.members(liquidSplit) {
		if entry.Former {
			continue
		}

		require.Zero(e.t, entry.Index)

		out = append(out, entry.Address[40:]+"="+entry.Share)
	}

	sort.Strings(out)

	return out
}

// holderSince returns the roles of the holders of a liquid split, from the
// relations of every address a batch asked for, as "address=share@since":
// the share as it is now and the block in which the role began. Each
// relation has to name the sum of all holders' shares as its total.
func (e *testEnv) holderSince(liquidSplit []byte) []string {
	e.t.Helper()

	sum := big10("0")

	for _, entry := range e.members(liquidSplit) {
		if !entry.Former {
			sum.Add(sum, big10(entry.Share))
		}
	}

	out := make([]string, 0, 4)

	for address := range e.touched {
		for _, rel := range e.storedRelations([]byte(address)) {
			if rel.GetEnded() || rel.GetRole() != roleHolder ||
				hexAddress(rel.GetContract()) != hexAddress(liquidSplit) {
				continue
			}

			require.Equal(e.t, sum.String(), amountOf(rel.GetShareTotal()).String(),
				"share total of %s", hexAddress([]byte(address)))
			require.Equal(e.t, typeLiquidSplit, rel.GetContractType())

			out = append(out, hexAddress([]byte(address))[40:]+"="+amountOf(rel.GetShare()).String()+
				"@"+strconv.FormatUint(rel.GetSinceBlock(), 10))
		}
	}

	sort.Strings(out)

	return out
}

// endedHolders returns the addresses whose role as a holder of a liquid
// split has ended, with the number of such roles if it is more than one.
func (e *testEnv) endedHolders(liquidSplit []byte) []string {
	e.t.Helper()

	out := make([]string, 0, 2)

	for address := range e.touched {
		ended := 0

		for _, rel := range e.storedRelations([]byte(address)) {
			if rel.GetEnded() && rel.GetRole() == roleHolder &&
				hexAddress(rel.GetContract()) == hexAddress(liquidSplit) {
				ended++
			}
		}

		switch {
		case ended == 1:
			out = append(out, hexAddress([]byte(address))[40:])
		case ended > 1:
			out = append(out, hexAddress([]byte(address))[40:]+"x"+strconv.Itoa(ended))
		}
	}

	sort.Strings(out)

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

	account := env.account(liquidSplit)
	assert.Equal(t, typeLiquidSplit, account.Type())
	assert.Equal(t, uint64(100), account.Info().GetCreatedBlock())

	settings := account.LiquidSplit()
	require.NotNil(t, settings)
	assert.True(t, settings.GetFactoryCreated())
	assert.Equal(t, "20000", amountOf(settings.GetDistributorFee()).String())
	assert.Equal(t, payoutSplit, settings.GetSplit())
	assert.Empty(t, env.holders(liquidSplit))

	// The clone is followed and in the catalog.
	assert.Equal(t, chain.KindLiquidSplit, env.tracked[string(liquidSplit)])
	assert.Equal(t, typeLiquidSplit, env.catalog[string(liquidSplit)].GetType())
	assert.Equal(t, uint64(100), env.catalog[string(liquidSplit)].GetCreatedBlock())

	// The liquid split existed when the split behind it was created: the
	// split is a part of it and names it.
	behind := env.account(payoutSplit)
	assert.Equal(t, parentLiquid, behind.Info().GetParent())
	assert.Equal(t, liquidSplit, behind.Split().GetLiquidSplit())

	// The liquid split controls the split; the relation says what the
	// split is a part of.
	controls := env.storedRelations(liquidSplit)
	require.Len(t, controls, 1)
	assert.Equal(t, roleControl, controls[0].GetRole())
	assert.Equal(t, parentLiquid, controls[0].GetParent())

	created := env.event(liquidSplit, "clse-"+txHex(1)+"-0")
	assert.Equal(t, activity.CreateLiquidSplit, created.Type)
	assert.Empty(t, created.Data)
	assert.Equal(t, []string{"0 LIQUID_SPLIT_CREATED"}, env.lineKinds(liquidSplit))
}

func TestLiquidSplitFactoryTransfers(t *testing.T) {
	zero := zeroAddress
	alice, bob := a(0xa1), a(0xb0)

	tests := []struct {
		name  string
		steps func(liquidSplit []byte) []step
		// holders are the stored holders, relations their roles with the
		// block in which each began, ended the holders whose role ended.
		holders   []string
		relations []string
		ended     []string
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
			name: "a transfer moves ownership; both relations get the shares and keep their block",
			steps: func(ls []byte) []step {
				return []step{
					single(ls, 101, 2, 0, zero, alice, 10), single(ls, 101, 2, 1, zero, bob, 990),
					single(ls, 105, 3, 0, bob, alice, 90),
				}
			},
			holders:   []string{"a1=100000", "b0=900000"},
			relations: []string{"a1=100000@101", "b0=900000@101"},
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
			relations: []string{"b0=1000000@101"},
			ended:     []string{"a1"},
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
			relations: []string{"a1=10000@101", "b0=900000@101"},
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

			if test.ended == nil {
				test.ended = []string{}
			}

			assert.Equal(t, test.holders, env.holders(liquidSplit))
			assert.Equal(t, test.relations, env.holderSince(liquidSplit))
			assert.Equal(t, test.ended, env.endedHolders(liquidSplit))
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
	assert.Equal(t, activity.NFTTransfer, event.Type)
	assert.Equal(t, "amount=1000 transferType=mint", dataOf(event))
	assert.Equal(t, []string{"add-" + mint}, env.childIDs(mint))
	require.Len(t, event.Children, 1)
	assert.Equal(t, alice, event.Children[0].Account)

	line := env.storedLine(event.Event)
	assert.Equal(t, splitspb.Variant_VARIANT_MINT, line.GetVariant())
	assert.Equal(t, "1000", amountOf(line.GetShare()).String())
	assert.Empty(t, line.GetOldValue(), "a mint has no sender")
	assert.Equal(t, alice, line.GetNewValue())

	event = env.event(liquidSplit, move)
	assert.Equal(t, "amount=250 transferType=transfer", dataOf(event))
	assert.Equal(t, []string{"add-" + move, "rem-" + move}, env.childIDs(move))

	line = env.storedLine(event.Event)
	assert.Equal(t, splitspb.Variant_VARIANT_TRANSFER, line.GetVariant())
	assert.Equal(t, alice, line.GetOldValue())
	assert.Equal(t, bob, line.GetNewValue())

	// The original's test for a burn never matches: a burn is a "transfer".
	event = env.event(liquidSplit, burn)
	assert.Equal(t, "amount=250 transferType=transfer", dataOf(event))
	assert.Equal(t, []string{"rem-" + burn}, env.childIDs(burn))
	assert.Empty(t, env.storedLine(event.Event).GetNewValue(), "a burn has no receiver")

	added := env.event(bob, "add-"+move)
	assert.Equal(t, activity.NFTAdded, added.Type)
	assert.Equal(t, liquidSplit, added.UpstreamAccount)
	assert.Equal(t, move, added.upstreamID)
	assert.Empty(t, added.Data)
	require.NotNil(t, added.Upstream)
	assert.Equal(t, liquidSplit, added.Upstream.Account)

	// The receiver's line names the liquid split, the amount and the
	// sender; the sender's line the receiver.
	bobs := env.storedLine(added.Event)
	assert.Equal(t, liquidSplit, bobs.GetContract())
	assert.Equal(t, typeLiquidSplit, bobs.GetContractType())
	assert.Equal(t, "250", amountOf(bobs.GetShare()).String())
	assert.Equal(t, alice, bobs.GetParty())
	assert.Equal(t, typeUser, bobs.GetPartyType())

	removed := env.event(alice, "rem-"+move)
	assert.Equal(t, activity.NFTRemoved, removed.Type)
	assert.Equal(t, liquidSplit, removed.UpstreamAccount)
	assert.Equal(t, bob, env.storedLine(removed.Event).GetParty())

	// A mint has no sender to name, a burn no receiver.
	assert.Empty(t, env.storedLine(env.event(alice, "add-"+mint).Event).GetParty())
	assert.Empty(t, env.storedLine(env.event(bob, "rem-"+burn).Event).GetParty())

	// New holders become user accounts; the liquid split's account part is
	// not touched by transfers.
	assert.Equal(t, typeUser, env.typeOf(bob))
	assert.Equal(t, uint64(102), env.account(bob).Info().GetCreatedBlock())
	assert.Equal(t, uint64(100), env.account(liquidSplit).Info().GetCreatedBlock())

	// Bob held, and holds no more: the role stays in his list, ended.
	bobsRoles := env.storedRelations(bob)
	require.Len(t, bobsRoles, 1)
	assert.True(t, bobsRoles[0].GetEnded())
	assert.Equal(t, uint64(102), bobsRoles[0].GetSinceBlock())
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

		assert.Zero(t, env.account(payoutSplit).Info().GetParent())
		assert.Empty(t, env.account(payoutSplit).Split().GetLiquidSplit())
		assert.Equal(t, []relation{{
			Role: roleControl, Contract: hexAddress(payoutSplit), Since: 100, Share: "0",
		}}, env.relations(liquidSplit))

		env.run(announce(liquidSplit, payoutSplit, 104, 2, 5))

		behind := env.account(payoutSplit)
		assert.Equal(t, parentLiquid, behind.Info().GetParent())
		assert.Equal(t, liquidSplit, behind.Split().GetLiquidSplit())
		assert.Equal(t, uint32(2), behind.MemberCount())

		// The liquid split's role in the split began with the split; the
		// relation now says what the split is a part of.
		assert.Equal(t, []relation{{
			Role: roleControl, Contract: hexAddress(payoutSplit), Since: 100, Share: "0",
		}}, env.relations(liquidSplit))
		assert.Equal(t, parentLiquid, env.storedRelations(liquidSplit)[0].GetParent())

		for _, recipient := range [][]byte{a(0xc1), a(0xc2)} {
			roles := env.storedRelations(recipient)
			require.Len(t, roles, 1)
			assert.Equal(t, parentLiquid, roles[0].GetParent())
			assert.Equal(t, uint64(100), roles[0].GetSinceBlock())
		}

		account := env.account(liquidSplit)
		// The account was a user (the split's controller) and keeps its
		// created block.
		assert.Equal(t, typeLiquidSplit, account.Type())
		assert.Equal(t, uint64(100), account.Info().GetCreatedBlock())
		assert.Equal(t, uint64(100), env.catalog[string(liquidSplit)].GetCreatedBlock())
		assert.Equal(t, chain.KindLiquidSplit, env.tracked[string(liquidSplit)])

		settings := account.LiquidSplit()
		require.NotNil(t, settings)
		assert.False(t, settings.GetFactoryCreated())
		assert.Equal(t, "10", amountOf(settings.GetDistributorFee()).String())
		assert.Equal(t, payoutSplit, settings.GetSplit())

		assert.Equal(t, []string{"clse-" + txHex(2) + "-5"}, env.eventIDs(liquidSplit))
	})

	t.Run("no such split: nothing happens", func(t *testing.T) {
		env := newTestEnv(t)
		env.answerTerms(liquidSplit, 10, payoutSplit)
		env.run(announce(liquidSplit, payoutSplit, 104, 2, 5))

		assert.False(t, env.exists(liquidSplit))
		assert.False(t, env.exists(payoutSplit))
		assert.Empty(t, env.tracked)
		assert.Empty(t, env.catalog)
	})

	t.Run("the contract does not answer the reads: nothing happens", func(t *testing.T) {
		env := newTestEnv(t)
		env.run(payoutSplitStep(payoutSplit, zeroAddress))
		env.run(announce(liquidSplit, payoutSplit, 104, 2, 5))

		assert.False(t, env.exists(liquidSplit))
		assert.Zero(t, env.account(payoutSplit).Info().GetParent())
		assert.Empty(t, env.account(payoutSplit).Split().GetLiquidSplit())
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

		assert.Nil(t, env.account(liquidSplit).LiquidSplit())
		assert.Equal(t, typeUser, env.typeOf(liquidSplit))
		assert.Empty(t, env.account(payoutSplit).Split().GetLiquidSplit())
		assert.Empty(t, env.tracked)

		// A later transaction: it did.
		env.run(announce(liquidSplit, payoutSplit, 100, 2, 2))
		assert.NotNil(t, env.account(liquidSplit).LiquidSplit())
		assert.Equal(t, liquidSplit, env.account(payoutSplit).Split().GetLiquidSplit())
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

		settings := env.account(liquidSplit).LiquidSplit()
		assert.Equal(t, "30", amountOf(settings.GetDistributorFee()).String())
		assert.Equal(t, a(0x12), settings.GetSplit())
		assert.Equal(t, []string{"a1=1000000"}, env.holders(liquidSplit))
		assert.Equal(t, []string{"a1=1000000@101"}, env.holderSince(liquidSplit))

		// The split it named before no longer names it.
		assert.Empty(t, env.account(payoutSplit).Split().GetLiquidSplit())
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
		assert.Equal(t, []string{"a1=750000@101", "b0=250000@102"}, env.holderSince(liquidSplit))

		// A transfer asks for its two sides only: carol's new answer for
		// alice is not read.
		env.answerShare(liquidSplit, alice, 1)
		env.answerShare(liquidSplit, bob, 125_000)
		env.answerShare(liquidSplit, carol, 125_000)
		env.run(single(liquidSplit, 103, 4, 0, bob, carol, 1))
		assert.Equal(t, []string{"a1=750000@101", "b0=125000@102", "c0=125000@103"},
			env.holderSince(liquidSplit))

		// A burn refreshes everybody. The burning side is removed at zero;
		// another holder whose share is zero stays, with zero.
		env.answerShare(liquidSplit, alice, 1_000_000)
		env.answerShare(liquidSplit, bob, 0)
		env.answerShare(liquidSplit, carol, 0)
		env.run(single(liquidSplit, 104, 5, 0, carol, zeroAddress, 1))
		assert.Equal(t, []string{"a1=1000000", "b0=0"}, env.holders(liquidSplit))
		assert.Equal(t, []string{"a1=1000000@101", "b0=0@102"}, env.holderSince(liquidSplit))
		assert.Equal(t, []string{"c0"}, env.endedHolders(liquidSplit))

		assert.Equal(t, "amount=1 transferType=transfer",
			dataOf(env.event(liquidSplit, "tne-"+txHex(5)+"-0")))
	})

	t.Run("each role keeps the block it began in", func(t *testing.T) {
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
		assert.Equal(t, []string{"a1"}, env.endedHolders(liquidSplit))
		assert.Equal(t, "amount=1 transferType=mint",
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
		assert.Equal(t, "amount=5 transferType=mint",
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

	settings := env.account(testChaos).LiquidSplit()
	require.NotNil(t, settings)
	assert.False(t, settings.GetFactoryCreated())
	assert.Equal(t, a(0x11), settings.GetSplit())
	assert.Equal(t, []string{"a1=19000@100"}, env.holderSince(testChaos))

	// Chaos is a fixed contract: in the catalog, not followed.
	assert.Empty(t, env.tracked)
	assert.Equal(t, typeLiquidSplit, env.catalog[string(testChaos)].GetType())

	create, mint := "clse-"+txHex(2)+"-7", "tne-"+txHex(2)+"-7"
	assert.Equal(t, []string{create, mint}, env.eventIDs(testChaos))
	assert.Equal(t, "amount=1 transferType=mint", dataOf(env.event(testChaos, mint)))
	assert.Equal(t, []string{"add-" + mint}, env.eventIDs(alice))

	// A transfer: both sides get balance * 1e6 / 1000. The second transfer
	// does not create the liquid split again.
	env.answerSupercharge(testChaos, alice, 18)
	env.answerSupercharge(testChaos, bob, 1)
	env.run(chaosTransfer(101, 3, 0, alice, bob, "0"))
	assert.Equal(t, []string{"a1=18000@100", "b0=1000@101"}, env.holderSince(testChaos))
	assert.Len(t, env.eventIDs(testChaos), 3)

	// A holder without a balance is removed.
	env.answerSupercharge(testChaos, alice, 0)
	env.answerSupercharge(testChaos, bob, 19)
	env.run(chaosTransfer(102, 4, 0, alice, bob, "5"))
	assert.Equal(t, []string{"b0=19000@101"}, env.holderSince(testChaos))
	assert.Equal(t, []string{"a1"}, env.endedHolders(testChaos))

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
		assert.NotNil(t, env.account(liquidSplit).LiquidSplit())
		assert.Equal(t, liquidSplit, env.account(payoutSplit).Split().GetLiquidSplit())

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
		// Handled second, stored first: the log of an address is in the
		// order of the chain's logs.
		assert.Equal(t, []string{"3 NFT_TRANSFER", "4 LIQUID_SPLIT_CREATED"}, env.lineKinds(liquidSplit))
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
		assert.Nil(t, env.account(liquidSplit).LiquidSplit())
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
	assert.Equal(t, []string{"2 LIQUID_SPLIT_CREATED", "2 NFT_TRANSFER"}, env.lineKinds(testChaos))
	assert.Equal(t, []string{"0 LIQUID_SPLIT_CREATED", "1 NFT_TRANSFER"}, env.lineKinds(liquidSplit))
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

// distributeETHStep is a DistributeETH of SplitMain for a split, by an
// unknown sender.
func distributeETHStep(split []byte, block uint64, tx byte, amount string) step {
	return step{
		log: testLog(testSplitMain, block, tx, 3), apply: handleDistributeETH,
		args: args("split", split, "amount", big10(amount), "distributorAddress", zeroAddress),
	}
}

// A liquid split carries two things of the split behind it: what the split
// distributed, in its own totals, and what each address earned from the
// split, in its own member list. The split names the liquid split.
func TestLiquidSplitCarriesTheSplitBehindIt(t *testing.T) {
	liquidSplit, payoutSplit := a(0x10), a(0x11)
	first, second := a(0xc1), a(0xc2)

	t.Run("a liquid split that exists before its split", func(t *testing.T) {
		env := newTestEnv(t)
		factoryClone(env, liquidSplit, payoutSplit)

		assert.Equal(t, liquidSplit, env.account(payoutSplit).Split().GetLiquidSplit())
		assert.Nil(t, env.total(liquidSplit, zeroAddress))

		env.run(distributeETHStep(payoutSplit, 101, 2, "1000"))

		assert.Equal(t, "0 1000 1 0 1000", env.sums(payoutSplit, zeroAddress))
		assert.Equal(t, &total{
			Earned: "0", Withdrawn: "0", SplitMain: "0", Warehouse: "0", Distributed: "1000", Changed: 101,
		}, env.total(liquidSplit, zeroAddress))

		for _, list := range [][]byte{payoutSplit, liquidSplit} {
			assert.Equal(t, "500", env.earnedFrom(list, first, zeroAddress))
			assert.Equal(t, "500", env.earnedFrom(list, second, zeroAddress))
		}

		// The recipients of the split hold nothing of the liquid split:
		// its list has them as former members, and gives them no role.
		for _, entry := range env.members(liquidSplit) {
			assert.True(t, entry.Former)
			assert.Equal(t, "0", entry.Share)
		}

		assert.Empty(t, env.holders(liquidSplit))
		assert.Empty(t, env.holderSince(liquidSplit))

		// The distribution stands in the log of the liquid split.
		assert.Equal(t, []string{"0 LIQUID_SPLIT_CREATED", "3 DISTRIBUTION"}, env.lineKinds(liquidSplit))
		assert.Equal(t, []string{"1 SPLIT_SET"}, env.lineKinds(payoutSplit))

		// A holder that earns from the split has what it earned on its
		// entry as a holder.
		env.run(single(liquidSplit, 102, 3, 0, zeroAddress, first, 1000))
		env.run(distributeETHStep(payoutSplit, 103, 4, "200"))

		assert.Equal(t, []member{
			{
				Address: hexAddress(first), Type: typeUser, Share: "1000000",
				Earned: map[string]string{hexAddress(zeroAddress): "600"},
			},
			{
				Address: hexAddress(second), Type: typeUser, Share: "0", Former: true,
				Earned: map[string]string{hexAddress(zeroAddress): "600"},
			},
		}, env.members(liquidSplit))
		assert.Equal(t, "0 0 0 0 1200", env.sums(liquidSplit, zeroAddress))
	})

	t.Run("a liquid split announced after its split has distributed", func(t *testing.T) {
		env := newTestEnv(t)
		env.answerTerms(liquidSplit, 0, payoutSplit)

		env.run(payoutSplitStep(payoutSplit, liquidSplit))
		env.run(distributeETHStep(payoutSplit, 101, 2, "1000"))

		// Nothing is carried yet: the address is the split's controller,
		// a user.
		assert.Equal(t, typeUser, env.typeOf(liquidSplit))
		assert.Nil(t, env.total(liquidSplit, zeroAddress))
		assert.Empty(t, env.members(liquidSplit))
		assert.Equal(t, []string{"0 SPLIT_SET", "3 DISTRIBUTION"}, env.lineKinds(payoutSplit))

		env.run(announce(liquidSplit, payoutSplit, 104, 3, 5))

		// The announcement brings the two together: the liquid split takes
		// over what the split has distributed and what was earned from it.
		assert.Equal(t, liquidSplit, env.account(payoutSplit).Split().GetLiquidSplit())
		assert.Equal(t, &total{
			Earned: "0", Withdrawn: "0", SplitMain: "0", Warehouse: "0", Distributed: "1000", Changed: 104,
		}, env.total(liquidSplit, zeroAddress))
		assert.Equal(t, "500", env.earnedFrom(liquidSplit, first, zeroAddress))
		assert.Equal(t, "500", env.earnedFrom(liquidSplit, second, zeroAddress))

		// From then on both are kept in step, change by change.
		env.run(distributeETHStep(payoutSplit, 105, 4, "200"))

		assert.Equal(t, "0 1200 1 0 1200", env.sums(payoutSplit, zeroAddress))
		assert.Equal(t, "0 0 0 0 1200", env.sums(liquidSplit, zeroAddress))
		assert.Equal(t, uint64(105), env.total(liquidSplit, zeroAddress).Changed)

		for _, list := range [][]byte{payoutSplit, liquidSplit} {
			assert.Equal(t, "600", env.earnedFrom(list, first, zeroAddress))
		}

		// The later distribution stands in the log of the liquid split.
		assert.Equal(t, []string{"5 LIQUID_SPLIT_CREATED", "3 DISTRIBUTION"}, env.lineKinds(liquidSplit))
		assert.Equal(t, []string{"0 SPLIT_SET", "3 DISTRIBUTION"}, env.lineKinds(payoutSplit))
	})

	t.Run("an ordinary distribution writes no file of another address", func(t *testing.T) {
		env := newTestEnv(t)
		factoryClone(env, liquidSplit, payoutSplit)
		env.run(distributeETHStep(payoutSplit, 101, 2, "1000"))

		last := env.writes[len(env.writes)-1]
		assert.Equal(t, last.byHandlers, last.afterFinish)
		assert.ElementsMatch(t, []string{
			hexAddress(payoutSplit), hexAddress(liquidSplit), hexAddress(first), hexAddress(second),
			hexAddress(testSplitMain),
		}, last.afterFinish)
	})
}

// Every transfer gives three lines: one in the log of the liquid split and
// one each for the receiver and the sender.
func TestLiquidSplitTransferLines(t *testing.T) {
	env := newTestEnv(t)
	liquidSplit, alice, bob := a(0x10), a(0xa1), a(0xb0)

	factoryClone(env, liquidSplit, a(0x11))
	env.run(single(liquidSplit, 101, 2, 0, zeroAddress, alice, 1000))
	env.run(single(liquidSplit, 102, 3, 0, alice, bob, 1))

	assert.Equal(t, []string{"add-tne-" + txHex(3) + "-0"}, env.eventIDs(bob))
	assert.Equal(t, []string{"add-tne-" + txHex(2) + "-0", "rem-tne-" + txHex(3) + "-0"},
		env.eventIDs(alice))
	assert.Len(t, env.childIDs("tne-"+txHex(3)+"-0"), 2)
	assert.Equal(t, []string{"0 NFT_ADDED"}, env.lineKinds(bob))
	assert.Equal(t, []string{"0 NFT_ADDED", "0 NFT_REMOVED"}, env.lineKinds(alice))
	assert.Equal(t, []string{"0 LIQUID_SPLIT_CREATED", "0 NFT_TRANSFER", "0 NFT_TRANSFER"},
		env.lineKinds(liquidSplit))
}
