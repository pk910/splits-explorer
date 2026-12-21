package copies_test

import (
	"context"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/copies"
	"github.com/pk910/splits-explorer/indexer/journal"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
	"github.com/pk910/splits-explorer/indexer/verify"
)

const (
	typeUser      = spxpb.AccountType_ACCOUNT_TYPE_USER
	typeSplit     = spxpb.AccountType_ACCOUNT_TYPE_SPLIT
	typeLiquid    = spxpb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT
	typeSwapper   = spxpb.AccountType_ACCOUNT_TYPE_SWAPPER
	typeVesting   = spxpb.AccountType_ACCOUNT_TYPE_VESTING
	typeWaterfall = spxpb.AccountType_ACCOUNT_TYPE_WATERFALL
	typeWallet    = spxpb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET

	roleRecipient  = spxpb.Role_ROLE_RECIPIENT
	roleController = spxpb.Role_ROLE_CONTROLLER
	roleHolder     = spxpb.Role_ROLE_HOLDER

	kindEarnings    = spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_EARNINGS
	kindWithdrawn   = spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_WITHDRAWN
	kindDistributed = spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_DISTRIBUTED
	kindBalance     = spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_BALANCE
)

// Addresses of the scenarios.
var (
	zero                      = make([]byte, 20)
	alice, bob, carol         = at(0xa1), at(0xb1), at(0xc1)
	split, split2, liquid     = at(0x51), at(0x52), at(0x15)
	swapper                   = at(0x61)
	oracle, oracle2           = at(0x0a), at(0x0b)
	vesting, waterfall        = at(0x71), at(0x72)
	wallet, splitMain         = at(0x73), at(0x99)
	token, token2, quoteToken = at(0xe1), at(0xe2), at(0xe3)
)

func at(n byte) []byte {
	out := make([]byte, 20)
	out[19] = n

	return out
}

// testDir returns a directory for a test's store. It is never under /tmp,
// which is RAM-backed on the build machine: if the system's temporary
// directory is there, the directory is made under the module's git-ignored
// .work/ instead.
func testDir(t *testing.T) string {
	t.Helper()

	tmp := filepath.Clean(os.TempDir())
	if tmp != "/tmp" && !strings.HasPrefix(tmp, "/tmp/") {
		return t.TempDir()
	}

	root, err := filepath.Abs(filepath.Join("..", ".work"))
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(root, 0o755))

	dir, err := os.MkdirTemp(root, "copies-test-")
	require.NoError(t, err)

	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	return dir
}

// world is a store and the contracts of its chain.
type world struct {
	t         *testing.T
	st        store.Store
	limits    account.Limits
	contracts map[string]struct{}
	// known holds every address that ever had its file loaded.
	known  map[string]struct{}
	number uint64
}

func newWorld(t *testing.T) *world {
	t.Helper()

	st, err := store.NewFS(testDir(t))
	require.NoError(t, err)

	return &world{
		t: t, st: st, limits: account.DefaultLimits(),
		contracts: make(map[string]struct{}, 8), known: make(map[string]struct{}, 16),
	}
}

// batch is the view of one batch: a copies.Files on the world's store.
type batch struct {
	w     *world
	files map[string]*account.File
}

var _ copies.Files = (*batch)(nil)

func (b *batch) Loaded() []*account.File {
	out := make([]*account.File, 0, len(b.files))
	for _, file := range b.files {
		out = append(out, file)
	}

	return out
}

func (b *batch) Account(ctx context.Context, address []byte) (*account.File, error) {
	if file, ok := b.files[string(address)]; ok {
		return file, nil
	}

	file, err := account.Load(ctx, b.w.st, b.w.limits, 100, address)
	if err != nil {
		return nil, err
	}

	b.files[string(address)] = file
	b.w.known[string(address)] = struct{}{}

	return file, nil
}

func (b *batch) Contracts() [][]byte {
	out := make([][]byte, 0, len(b.w.contracts))
	for address := range b.w.contracts {
		out = append(out, []byte(address))
	}

	return out
}

// file returns the batch's file of an address.
func (b *batch) file(address []byte) *account.File {
	b.w.t.Helper()

	file, err := b.Account(context.Background(), address)
	require.NoError(b.w.t, err)

	return file
}

// account sets an address's account record, as a handler does with every
// log that touches the address.
func (b *batch) account(address []byte, typ spxpb.AccountType, activity uint64) {
	b.file(address).SetAccount(&spxpb.Account{
		Type: typ, CreatedBlock: 1, LatestBlock: activity, LatestActivity: activity,
	})

	if typ != typeUser {
		b.w.contracts[string(address)] = struct{}{}
	}
}

func (b *batch) users(addresses ...[]byte) {
	for _, address := range addresses {
		b.account(address, typeUser, 1)
	}
}

func recipients(since uint64, pairs ...any) []*spxpb.Recipient {
	out := make([]*spxpb.Recipient, 0, len(pairs)/2)

	for i := 0; i+1 < len(pairs); i += 2 {
		address, _ := pairs[i].([]byte)
		share, _ := pairs[i+1].(int)

		out = append(out, &spxpb.Recipient{
			Account: address, Idx: uint32(i / 2), Ownership: big.NewInt(int64(share)).Bytes(),
			SinceBlock: since,
		})
	}

	return out
}

// setSplit stores a split with its account record, as its handlers would
// leave it: the originals only.
func (b *batch) setSplit(address, controller []byte, block uint64, list []*spxpb.Recipient) {
	b.account(address, typeSplit, block)
	b.file(address).SetSplit(&spxpb.Split{
		Controller: controller, PendingController: zero, DistributorFee: []byte{7},
		Direction:    spxpb.DistributeDirection_DISTRIBUTE_DIRECTION_PULL,
		ChangedBlock: block, Recipients: list,
	})
}

func (b *batch) setLiquidSplit(address, payout []byte, block uint64, holders ...[]byte) {
	b.account(address, typeLiquid, block)

	record := &spxpb.LiquidSplit{Split: payout, DistributorFee: []byte{3}, ChangedBlock: block}
	for _, holder := range holders {
		record.Holders = append(record.Holders, &spxpb.Holder{
			Account: holder, Ownership: []byte{50}, SinceBlock: block,
		})
	}

	b.file(address).Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_LiquidSplit{LiquidSplit: record}})
}

func (b *batch) setSwapper(address, owner, beneficiary, oracleAddress []byte, block uint64) {
	b.account(address, typeSwapper, block)
	b.file(address).Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_Swapper{Swapper: &spxpb.Swapper{
		Owner: owner, Beneficiary: beneficiary, Oracle: oracleAddress, TokenToBeneficiary: token,
		ChangedBlock: block,
	}}})
}

func (b *batch) setOracle(address []byte, pairs ...[]byte) {
	record := &spxpb.UniV3Oracle{Base: &spxpb.OracleBase{
		Type: spxpb.OracleType_ORACLE_TYPE_UNISWAP_V3_TWAP,
	}}

	for i := 0; i+1 < len(pairs); i += 2 {
		record.PairDetails = append(record.PairDetails, &spxpb.UniV3PairDetail{
			Base: pairs[i], Quote: pairs[i+1],
		})
	}

	b.file(address).Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_Univ3Oracle{Univ3Oracle: record}})
}

// run builds one batch, finishes it and writes it to the store. It returns
// the addresses whose files the batch loaded and those it changed.
func (w *world) run(build func(b *batch)) (loaded, changed []string) {
	w.t.Helper()

	w.number++

	b := &batch{w: w, files: make(map[string]*account.File, 8)}
	build(b)

	require.NoError(w.t, copies.Finish(context.Background(), b))

	for address, file := range b.files {
		loaded = append(loaded, name([]byte(address)))

		if file.Dirty() {
			changed = append(changed, name([]byte(address)))
		}

		result, err := file.Commit(w.number)
		require.NoError(w.t, err)

		for _, m := range result.Mutations {
			require.NoError(w.t, journal.Apply(context.Background(), w.st, m, w.number))
		}
	}

	sort.Strings(loaded)
	sort.Strings(changed)

	w.checkCopies()

	return loaded, changed
}

// name is the last byte of a test address in hex.
func name(address []byte) string {
	const digits = "0123456789abcdef"

	last := address[len(address)-1]

	return string([]byte{digits[last>>4], digits[last&0x0f]})
}

// checkCopies runs the check of "verify" over every account of the store:
// no copy may differ from its original.
func (w *world) checkCopies() {
	w.t.Helper()

	check := verify.NewCopies()

	for address := range w.known {
		snap, err := account.Read(context.Background(), w.st, 100, []byte(address))
		if err != nil {
			continue
		}

		activity := make(copies.Activity, 2)

		require.NoError(w.t, snap.Events(context.Background(), func(event *spxpb.Event) error {
			activity.Note(event)

			return nil
		}))

		check.Account(snap, activity)
	}

	count, samples := check.Differences(10)
	require.Zero(w.t, count, "copies that differ from their original:\n%s", strings.Join(samples, "\n"))
}

func (w *world) snapshot(address []byte) *account.Snapshot {
	w.t.Helper()

	snap, err := account.Read(context.Background(), w.st, 100, address)
	require.NoError(w.t, err)

	return snap
}

// relation returns an address's relation to a contract, or nil.
func (w *world) relation(holder []byte, role spxpb.Role, contract []byte, idx uint32) *spxpb.Relation {
	w.t.Helper()

	for _, rel := range w.snapshot(holder).Relations {
		if rel.GetRole() == role && string(rel.GetContract()) == string(contract) && rel.GetIdx() == idx {
			return rel
		}
	}

	return nil
}

func TestFinishSplitRelationsAndTypes(t *testing.T) {
	w := newWorld(t)

	// Creation: every relation and every type copy is written.
	w.run(func(b *batch) {
		b.users(alice, bob, carol)
		b.setSplit(split2, zero, 10, recipients(10, alice, 1_000_000))
		b.setSplit(split, carol, 10, recipients(10, alice, 400_000, split2, 600_000))
	})

	rel := w.relation(alice, roleRecipient, split, 0)
	require.NotNil(t, rel)
	assert.Equal(t, uint64(10), rel.GetSinceBlock())
	assert.Equal(t, typeSplit, rel.GetContractType())
	assert.Equal(t, big.NewInt(400_000).Bytes(), rel.GetOwnership())
	assert.Equal(t, big.NewInt(1_000_000).Bytes(), rel.GetTotalOwnership())
	// No event was filed under the recipient yet.
	assert.Zero(t, rel.GetLatestActivity())
	assert.NotNil(t, w.relation(carol, roleController, split, 0))
	assert.NotNil(t, w.relation(split2, roleRecipient, split, 1))

	record := w.snapshot(split).State.Split()
	assert.Equal(t, typeUser, record.GetControllerType())
	assert.Equal(t, typeUser, record.GetRecipients()[0].GetAccountType())
	assert.Equal(t, typeSplit, record.GetRecipients()[1].GetAccountType())
	// The zero address has no account: no type, and no relation.
	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_UNSPECIFIED, record.GetPendingControllerType())

	// Activity of the split alone: no other account is read or written.
	loaded, changed := w.run(func(b *batch) { b.account(split, typeSplit, 20) })
	assert.Equal(t, []string{"51"}, loaded)
	assert.Equal(t, []string{"51"}, changed)

	// A change of the recipients and the settings: one recipient leaves,
	// one comes, one stays with its block; the controller goes.
	w.run(func(b *batch) {
		stored := b.file(split).State().Split()
		list := recipients(30, bob, 400_000)
		list = append(list, stored.GetRecipients()[1])

		b.account(split, typeSplit, 30)
		b.file(split).SetSplit(&spxpb.Split{
			Controller: zero, PendingController: zero, DistributorFee: []byte{7}, Paused: true,
			Direction:    spxpb.DistributeDirection_DISTRIBUTE_DIRECTION_PULL,
			ChangedBlock: 30, Recipients: list,
		})
	})

	assert.Nil(t, w.relation(alice, roleRecipient, split, 0))
	assert.Nil(t, w.relation(carol, roleController, split, 0))
	assert.Equal(t, uint64(30), w.relation(bob, roleRecipient, split, 0).GetSinceBlock())

	kept := w.relation(split2, roleRecipient, split, 1)
	assert.Equal(t, uint64(10), kept.GetSinceBlock())
	assert.True(t, kept.GetPaused())

	// The recipients of split2 change: that is nothing split, which names
	// it, carries a copy of.
	loaded, changed = w.run(func(b *batch) {
		b.setSplit(split2, zero, 40, recipients(40, alice, 500_000, bob, 500_000))
	})

	// (The zero address, its controller, is not read again: the split's
	// stored record knows its type.)
	assert.Equal(t, []string{"52", "a1", "b1"}, loaded)
	assert.Equal(t, []string{"52", "a1", "b1"}, changed)
}

func TestFinishTypeChange(t *testing.T) {
	tests := []struct {
		name string
		// perChunk is the number of relations in a sealed chunk.
		perChunk int
		sealed   bool
	}{
		{name: "relations in the head", perChunk: 2000},
		{name: "relations in sealed chunks", perChunk: 2, sealed: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			w := newWorld(t)
			w.limits.RelationsPerChunk = test.perChunk

			// Five splits pay to an address that is a user so far, each in
			// its own batch.
			contracts := [][]byte{at(1), at(2), at(3), at(4), at(5)}

			w.run(func(b *batch) { b.users(alice, bob) })

			for i, contract := range contracts {
				w.run(func(b *batch) {
					b.setSplit(contract, zero, uint64(10+i), recipients(uint64(10+i), alice, 1, bob, 1))
				})
			}

			assert.Equal(t, test.sealed, w.snapshot(alice).RelationChunks() > 0)

			// The address becomes a split of three recipients.
			loaded, _ := w.run(func(b *batch) {
				b.users(carol)
				b.setSplit(alice, zero, 50, recipients(50, bob, 1, carol, 1, at(0xd1), 1))
			})

			for _, contract := range contracts {
				recipient := w.snapshot(contract).State.Split().GetRecipients()[0]
				assert.Equal(t, typeSplit, recipient.GetAccountType(), "split %s", name(contract))
			}

			// Every contract that names it was read, and nothing else.
			// (The zero address is the controller of all of them.)
			assert.Equal(t,
				[]string{"00", "01", "02", "03", "04", "05", "a1", "b1", "c1", "d1"}, loaded)
		})
	}
}

// emit files an event under an address that derives from a contract.
func (b *batch) emit(address, upstream []byte, timestamp uint64) {
	b.w.t.Helper()

	event := &spxpb.Event{
		Type:  spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_DISTRIBUTION,
		Block: timestamp, Timestamp: timestamp, UpstreamAccount: upstream,
	}

	require.NoError(b.w.t, b.file(address).Emit(event))
}

func TestFinishLatestActivity(t *testing.T) {
	tests := []struct {
		name     string
		perChunk int
		sealed   bool
	}{
		{name: "relations in the head", perChunk: 2000},
		{name: "relations in sealed chunks", perChunk: 2, sealed: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			w := newWorld(t)
			w.limits.RelationsPerChunk = test.perChunk

			w.run(func(b *batch) {
				b.users(alice, bob)
				b.setSplit(split, bob, 10, recipients(10, alice, 1, alice, 2))
			})

			// An event of the split filed under the recipient: its
			// relations to the split carry the time, and only its own
			// file is written.
			loaded, changed := w.run(func(b *batch) {
				b.emit(alice, split, 70)
				b.emit(alice, split, 77)
				b.emit(alice, split2, 99)
			})

			assert.Equal(t, []string{"51", "52", "a1"}, loaded)
			assert.Equal(t, []string{"a1"}, changed)
			assert.Equal(t, uint64(77), w.relation(alice, roleRecipient, split, 0).GetLatestActivity())
			assert.Equal(t, uint64(77), w.relation(alice, roleRecipient, split, 1).GetLatestActivity())
			assert.Zero(t, w.relation(bob, roleController, split, 0).GetLatestActivity())

			// More splits pay to the recipient, so that its older
			// relations leave its head.
			for i, contract := range [][]byte{at(1), at(2), at(3)} {
				w.run(func(b *batch) {
					b.setSplit(contract, zero, uint64(20+i), recipients(uint64(20+i), alice, 1))
				})
			}

			assert.Equal(t, test.sealed, w.snapshot(alice).RelationChunks() > 0)

			// A change of the split's settings rewrites the relations;
			// the time of the recipient's own activity stays.
			w.run(func(b *batch) {
				stored := b.file(split).State().Split()

				b.account(split, typeSplit, 90)
				b.file(split).SetSplit(&spxpb.Split{
					Controller: bob, PendingController: zero, DistributorFee: []byte{7}, Paused: true,
					Direction:    spxpb.DistributeDirection_DISTRIBUTE_DIRECTION_PULL,
					ChangedBlock: 90, Recipients: stored.GetRecipients(),
				})
			})

			for idx := range uint32(2) {
				rel := w.relation(alice, roleRecipient, split, idx)
				require.NotNil(t, rel)
				assert.True(t, rel.GetPaused())
				assert.Equal(t, uint64(77), rel.GetLatestActivity())
			}

			// A change and an event in one batch: the event's time.
			w.run(func(b *batch) {
				stored := b.file(split).State().Split()

				b.file(split).SetSplit(&spxpb.Split{
					Controller: bob, PendingController: zero, DistributorFee: []byte{7},
					Direction:    spxpb.DistributeDirection_DISTRIBUTE_DIRECTION_PULL,
					ChangedBlock: 95, Recipients: stored.GetRecipients(),
				})
				b.emit(alice, split, 95)
			})

			rel := w.relation(alice, roleRecipient, split, 0)
			assert.False(t, rel.GetPaused())
			assert.Equal(t, uint64(95), rel.GetLatestActivity())

			// The recipient moves to other indexes without an event: the
			// new relations take the time from the ones they replace.
			w.run(func(b *batch) {
				list := recipients(96, bob, 1, bob, 2, alice, 3, alice, 4)
				b.setSplit(split, bob, 96, list)
			})

			assert.Nil(t, w.relation(alice, roleRecipient, split, 0))
			assert.Equal(t, uint64(95), w.relation(alice, roleRecipient, split, 2).GetLatestActivity())
			assert.Equal(t, uint64(95), w.relation(alice, roleRecipient, split, 3).GetLatestActivity())
			assert.Zero(t, w.relation(bob, roleRecipient, split, 0).GetLatestActivity())
		})
	}
}

func TestFinishZeroAddress(t *testing.T) {
	w := newWorld(t)

	w.run(func(b *batch) {
		b.users(alice)
		b.setSplit(split, zero, 10, recipients(10, alice, 1))
	})

	assert.Equal(t, spxpb.AccountType_ACCOUNT_TYPE_UNSPECIFIED,
		w.snapshot(split).State.Split().GetControllerType())

	// The zero address gets its account record. It is named as "no
	// controller" and has no relation to the split.
	w.run(func(b *batch) { b.users(zero) })

	record := w.snapshot(split).State.Split()
	assert.Equal(t, typeUser, record.GetControllerType())
	assert.Equal(t, typeUser, record.GetPendingControllerType())
	assert.Equal(t, uint64(10), record.GetChangedBlock())
	assert.Empty(t, w.snapshot(zero).Relations)
}

func TestFinishRecipientAmountsAndLiquidSplit(t *testing.T) {
	type order struct {
		name string
		// build creates the split and its liquid split, in one batch or two.
		build func(w *world)
	}

	createSplit := func(b *batch) { b.setSplit(split, liquid, 10, recipients(10, alice, 1)) }
	createLiquid := func(b *batch) { b.setLiquidSplit(liquid, split, 10, bob) }

	orders := []order{
		{name: "split first", build: func(w *world) {
			w.run(func(b *batch) { b.users(alice, bob); createSplit(b) })
			w.run(createLiquid)
		}},
		{name: "liquid split first", build: func(w *world) {
			w.run(func(b *batch) { b.users(alice, bob); createLiquid(b) })
			w.run(createSplit)
		}},
		{name: "one batch", build: func(w *world) {
			w.run(func(b *batch) { b.users(alice, bob); createLiquid(b); createSplit(b) })
		}},
	}

	for _, test := range orders {
		t.Run(test.name, func(t *testing.T) {
			w := newWorld(t)
			test.build(w)

			assert.Equal(t, liquid, w.snapshot(split).State.Split().GetLiquidSplit())

			holder := w.relation(bob, roleHolder, liquid, 0)
			require.NotNil(t, holder)
			assert.Equal(t, split, holder.GetSplit())

			// A distribution: the split's total, the recipient's earnings
			// from the split, and an amount whose contract is no split.
			w.run(func(b *batch) {
				b.account(splitMain, typeUser, 1)
				b.file(split).AddAmount(kindDistributed, nil, token, big.NewInt(100))
				b.file(alice).AddAmount(kindEarnings, split, token, big.NewInt(90))
				b.file(alice).AddAmount(kindWithdrawn, splitMain, token, big.NewInt(5))
			})

			for _, holder := range [][]byte{split, liquid} {
				amount := w.snapshot(holder).State.RecipientAmount(alice, token)
				require.NotNil(t, amount, "in %s", name(holder))
				assert.Equal(t, []byte{90}, amount.GetEarned())
				assert.Empty(t, amount.GetWithdrawn())
			}

			assert.Empty(t, w.snapshot(splitMain).State.RecipientAmounts())

			distributed := w.snapshot(liquid).State.LiquidSplit().GetSplitDistributions()
			require.Len(t, distributed, 1)
			assert.Equal(t, []byte{100}, distributed[0].GetAmount())

			// A change of the amounts, one of them below zero.
			w.run(func(b *batch) {
				b.file(split).AddAmount(kindDistributed, nil, token2, big.NewInt(7))
				b.file(alice).AddAmount(kindWithdrawn, split, token, big.NewInt(-4))
			})

			amount := w.snapshot(liquid).State.RecipientAmount(alice, token)
			assert.Equal(t, []byte{4}, amount.GetWithdrawn())
			assert.True(t, amount.GetWithdrawnNegative())
			assert.Len(t, w.snapshot(liquid).State.LiquidSplit().GetSplitDistributions(), 2)

			// The copies are not settings: the liquid split's own block and
			// its holder's stay.
			record := w.snapshot(liquid).State.LiquidSplit()
			assert.Equal(t, uint64(10), record.GetChangedBlock())
			assert.Equal(t, uint64(10), record.GetHolders()[0].GetSinceBlock())
			assert.Equal(t, uint64(10), w.snapshot(liquid).State.Account().GetLatestBlock())
		})
	}
}

func TestFinishLiquidSplitNamesAnotherSplit(t *testing.T) {
	w := newWorld(t)

	w.run(func(b *batch) {
		b.users(alice, bob)
		b.setSplit(split, liquid, 10, recipients(10, alice, 1))
		b.setSplit(split2, liquid, 10, recipients(10, bob, 1))
		b.setLiquidSplit(liquid, split, 10, bob)
		b.file(alice).AddAmount(kindEarnings, split, token, big.NewInt(9))
		b.file(bob).AddAmount(kindEarnings, split2, token, big.NewInt(8))
		b.file(split2).AddAmount(kindDistributed, nil, token2, big.NewInt(8))
	})

	require.NotNil(t, w.snapshot(liquid).State.RecipientAmount(alice, token))

	w.run(func(b *batch) { b.setLiquidSplit(liquid, split2, 20, bob) })

	assert.Empty(t, w.snapshot(split).State.Split().GetLiquidSplit())
	assert.Equal(t, liquid, w.snapshot(split2).State.Split().GetLiquidSplit())

	state := w.snapshot(liquid).State
	assert.Nil(t, state.RecipientAmount(alice, token))
	assert.NotNil(t, state.RecipientAmount(bob, token))
	require.Len(t, state.LiquidSplit().GetSplitDistributions(), 1)
	assert.Equal(t, token2, state.LiquidSplit().GetSplitDistributions()[0].GetToken())
	assert.Equal(t, split2, w.relation(bob, roleHolder, liquid, 0).GetSplit())
}

func TestFinishSwapperOracle(t *testing.T) {
	w := newWorld(t)

	// Creation: the swapper takes its oracle's type. The oracle's address
	// gets no relation.
	w.run(func(b *batch) {
		b.users(alice, bob)
		b.setOracle(oracle, token, quoteToken)
		b.setSwapper(swapper, alice, bob, oracle, 10)
	})

	record := w.snapshot(swapper).State.Swapper()
	assert.Equal(t, spxpb.OracleType_ORACLE_TYPE_UNISWAP_V3_TWAP, record.GetOracleType())
	assert.Equal(t, typeUser, record.GetOwnerType())
	assert.Empty(t, w.snapshot(oracle).Relations)

	// The oracle learns a pair: no swapper is read or written.
	loaded, changed := w.run(func(b *batch) {
		b.setOracle(oracle, token, quoteToken, quoteToken, token)
	})

	assert.Equal(t, []string{"0a"}, loaded)
	assert.Equal(t, []string{"0a"}, changed)

	// The swapper is used: neither its oracle nor the addresses it names
	// are read.
	loaded, _ = w.run(func(b *batch) {
		stored := b.file(swapper).State().Swapper()

		b.file(swapper).Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_Swapper{Swapper: &spxpb.Swapper{
			Owner: stored.GetOwner(), Beneficiary: stored.GetBeneficiary(), Oracle: stored.GetOracle(),
			TokenToBeneficiary: token, ChangedBlock: 10, OwnerType: typeUser, BeneficiaryType: typeUser,
			OracleType:   stored.GetOracleType(),
			SwapBalances: []*spxpb.SwapBalance{{InputToken: token, OutputToken: token2}},
		}}})
	})

	assert.Equal(t, []string{"61"}, loaded)
	assert.Equal(t, typeUser, w.snapshot(swapper).State.Swapper().GetBeneficiaryType())

	// The swapper moves to an address nobody has described as an oracle.
	w.run(func(b *batch) { b.setSwapper(swapper, alice, bob, oracle2, 20) })
	assert.Equal(t, spxpb.OracleType_ORACLE_TYPE_UNSPECIFIED,
		w.snapshot(swapper).State.Swapper().GetOracleType())
}

func TestFinishModules(t *testing.T) {
	w := newWorld(t)

	// A vesting module, a waterfall and a pass-through wallet, and a batch
	// that changes many things at once.
	w.run(func(b *batch) {
		b.users(alice, bob, carol)

		b.account(vesting, typeVesting, 10)
		b.file(vesting).Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_Vesting{
			Vesting: &spxpb.Vesting{Beneficiary: alice, Period: []byte{1}, ChangedBlock: 10},
		}})

		b.account(waterfall, typeWaterfall, 10)
		b.file(waterfall).Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_Waterfall{
			Waterfall: &spxpb.Waterfall{
				Token: token, NonWaterfallRecipient: zero, ChangedBlock: 10,
				Tranches: []*spxpb.Tranche{
					{Idx: 0, Recipient: alice, Size: []byte{5}, SinceBlock: 10},
					{Idx: 1, Recipient: alice, SinceBlock: 10},
				},
			},
		}})

		b.account(wallet, typeWallet, 10)
		b.file(wallet).Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_PassThroughWallet{
			PassThroughWallet: &spxpb.PassThroughWallet{
				Owner: bob, PassThroughAccount: zero, ChangedBlock: 10,
			},
		}})

		b.setSplit(split, carol, 10, recipients(10, vesting, 1, waterfall, 1))
		b.setLiquidSplit(liquid, split, 10, alice, bob)
		b.file(vesting).AddAmount(kindEarnings, split, token, big.NewInt(3))
	})

	assert.Len(t, w.snapshot(alice).Relations, 4)
	// The zero address holds the role of a pass-through account like any
	// other address.
	assert.NotNil(t, w.relation(zero, spxpb.Role_ROLE_PASS_THROUGH, wallet, 0))
	assert.Equal(t, uint64(10),
		w.relation(alice, spxpb.Role_ROLE_TRANCHE_RECIPIENT, waterfall, 1).GetSinceBlock())

	record := w.snapshot(split).State.Split()
	assert.Equal(t, typeVesting, record.GetRecipients()[0].GetAccountType())
	assert.Equal(t, typeWaterfall, record.GetRecipients()[1].GetAccountType())
	assert.NotNil(t, w.snapshot(liquid).State.RecipientAmount(vesting, token))

	// The wallet passes on to the split from now on.
	w.run(func(b *batch) {
		b.account(wallet, typeWallet, 20)
		b.file(wallet).Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_PassThroughWallet{
			PassThroughWallet: &spxpb.PassThroughWallet{
				Owner: bob, PassThroughAccount: split, Paused: true, ChangedBlock: 20,
			},
		}})
	})

	assert.Nil(t, w.relation(zero, spxpb.Role_ROLE_PASS_THROUGH, wallet, 0))

	passThrough := w.relation(split, spxpb.Role_ROLE_PASS_THROUGH, wallet, 0)
	require.NotNil(t, passThrough)
	assert.Equal(t, uint64(20), passThrough.GetSinceBlock())
	assert.True(t, passThrough.GetPaused())
	assert.Equal(t, typeSplit, w.snapshot(wallet).State.PassThroughWallet().GetPassThroughAccountType())
}

func TestFinishWritesNothingWithoutAChange(t *testing.T) {
	w := newWorld(t)

	w.run(func(b *batch) {
		b.users(alice, bob)
		b.setSplit(split, bob, 10, recipients(10, alice, 1))
	})

	tests := []struct {
		name            string
		build           func(b *batch)
		loaded, changed []string
	}{
		{
			name:   "files that were only read",
			build:  func(b *batch) { b.file(split); b.file(alice) },
			loaded: []string{"51", "a1"},
		},
		{
			name: "records set to what they are",
			build: func(b *batch) {
				file := b.file(split)
				file.SetSplit(file.State().Split())
				file.SetAccount(file.State().Account())
			},
			loaded: []string{"51"}, changed: []string{"51"},
		},
		{
			name: "an amount nobody carries a copy of",
			build: func(b *batch) {
				b.file(alice).AddAmount(kindBalance, splitMain, token, big.NewInt(1))
			},
			loaded: []string{"a1"}, changed: []string{"a1"},
		},
		{
			name: "an amount of a split that names many: the named are not read",
			build: func(b *batch) {
				b.file(split).AddAmount(kindBalance, splitMain, token, big.NewInt(1))
			},
			loaded: []string{"51"}, changed: []string{"51"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			loaded, changed := w.run(test.build)

			assert.Equal(t, test.loaded, loaded)
			assert.Equal(t, test.changed, changed)
		})
	}
}
