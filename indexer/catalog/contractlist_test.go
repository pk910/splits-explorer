package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// contract returns a contract with an address that says nothing of n.
func contract(n uint32, kind splitspb.AccountType, block uint64) *splitspb.Contract {
	sum := sha256.Sum256(binary.BigEndian.AppendUint32(nil, n))

	return &splitspb.Contract{Address: sum[:20], Type: kind, CreatedBlock: block}
}

func readPage(t *testing.T, st store.Store, series string, n uint32) *splitspb.ContractPage {
	t.Helper()

	body, _, err := st.Get(context.Background(), files.ContractPageKey(listChain, series, n))
	require.NoError(t, err)

	var page splitspb.ContractPage
	require.NoError(t, files.Decode(files.KindContractPage, body, &page))

	return &page
}

func readIndex(t *testing.T, st store.Store, series string) *splitspb.ContractList {
	t.Helper()

	body, _, err := st.Get(context.Background(), files.ContractListKey(listChain, series))
	require.NoError(t, err)

	var list splitspb.ContractList
	require.NoError(t, files.Decode(files.KindContractList, body, &list))

	return &list
}

const (
	typeSplit   = splitspb.AccountType_ACCOUNT_TYPE_SPLIT
	typeVesting = splitspb.AccountType_ACCOUNT_TYPE_VESTING
	typeOracle  = splitspb.AccountType_ACCOUNT_TYPE_ORACLE
)

func TestContractLists(t *testing.T) {
	ctx := context.Background()

	backing, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	st := &writes{Store: backing}
	asked := 0
	times := func(_ context.Context, block uint64) (uint64, error) {
		asked++

		return 1_000_000 + 12*block, nil
	}

	// A registry as an import leaves it: in no order of blocks, with an
	// oracle and with an address that has two entries.
	known := New(listChain)
	known.AddContract(contract(1, typeSplit, 300))
	known.AddContract(contract(2, typeVesting, 100))
	known.AddContract(contract(3, typeOracle, 150))
	known.AddContract(contract(4, typeSplit, 200))
	known.AddContract(&splitspb.Contract{Address: contract(2, 0, 0).GetAddress(), Type: typeVesting, CreatedBlock: 101})

	require.NoError(t, known.SyncContractLists(ctx, st, times))

	all := readIndex(t, st, SeriesAll)
	assert.Equal(t, uint32(3), all.GetCount())
	assert.Equal(t, uint32(ContractPageSize), all.GetPageSize())
	assert.Equal(t, uint32(1), all.GetPages())

	page := readPage(t, st, SeriesAll, 0)
	require.Len(t, page.GetContracts(), 3)
	assert.Equal(t, []uint64{300, 200, 100}, blocks(page), "the newest first, by the block of the first entry of an address")
	assert.Equal(t, typeVesting, page.GetContracts()[2].GetType())
	assert.Equal(t, uint64(1_000_000+12*300), page.GetNewestTime())
	assert.Equal(t, uint64(1_000_000+12*100), page.GetOldestTime())
	assert.Equal(t, 2, asked)

	assert.Equal(t, uint32(2), readIndex(t, st, "split").GetCount())
	assert.Equal(t, uint32(1), readIndex(t, st, "vesting").GetCount())

	// The times of a type's page are reckoned from those read, not asked for.
	splits := readPage(t, st, "split", 0)
	assert.Equal(t, []uint64{300, 200}, blocks(splits))
	assert.Equal(t, uint64(1_000_000+12*200), splits.GetOldestTime())

	_, _, err = backing.Get(ctx, files.ContractListKey(listChain, "waterfall"))
	require.ErrorIs(t, err, store.ErrNotFound, "a type without contracts has no list")

	// Nothing new: nothing written, nothing asked.
	written := len(st.keys)
	require.NoError(t, known.SyncContractLists(ctx, st, times))
	assert.Len(t, st.keys, written)

	// One new contract: the last page and the index of all and of its type,
	// and the state.
	st.keys = nil
	known.AddContract(contract(5, typeVesting, 50))
	require.NoError(t, known.SyncContractLists(ctx, st, times))
	assert.ElementsMatch(t, []string{
		files.ContractPageKey(listChain, SeriesAll, 0), files.ContractListKey(listChain, SeriesAll),
		files.ContractPageKey(listChain, "vesting", 0), files.ContractListKey(listChain, "vesting"),
		files.ContractListStateKey(listChain),
	}, st.keys)

	// What the registry takes in later follows what is listed, whatever its
	// block: a page that was written keeps its order.
	assert.Equal(t, []uint64{50, 300, 200, 100}, blocks(readPage(t, st, SeriesAll, 0)))

	// A burst: thousands of contracts in one go close several pages.
	st.keys = nil

	for n := uint32(0); n < 2500; n++ {
		known.AddContract(contract(1000+n, typeSplit, 400+uint64(n)))
	}

	require.NoError(t, known.SyncContractLists(ctx, st, times))

	all = readIndex(t, st, SeriesAll)
	assert.Equal(t, uint32(2504), all.GetCount())
	assert.Equal(t, uint32(3), all.GetPages())
	assert.Len(t, readPage(t, st, SeriesAll, 0).GetContracts(), ContractPageSize)
	assert.Len(t, readPage(t, st, SeriesAll, 1).GetContracts(), ContractPageSize)
	assert.Len(t, readPage(t, st, SeriesAll, 2).GetContracts(), 504)
	assert.Equal(t, uint64(400+2499), readPage(t, st, SeriesAll, 2).GetContracts()[0].GetCreatedBlock())
	assert.NotContains(t, strings.Join(st.keys, " "), "vesting", "a type that got nothing is not written")

	// Another process finds the lists as they should be and writes nothing.
	again := New(listChain)
	for _, entry := range known.contractOrder {
		again.AddContract(entry)
	}

	st.keys = nil
	require.NoError(t, again.SyncContractLists(ctx, st, times))
	assert.Empty(t, st.keys)

	// And goes on from them in the same order.
	again.AddContract(contract(9000, typeSplit, 10))
	require.NoError(t, again.SyncContractLists(ctx, st, times))
	assert.Equal(t, uint64(10), readPage(t, st, SeriesAll, 2).GetContracts()[0].GetCreatedBlock())
	assert.Equal(t, uint64(50), readPage(t, st, SeriesAll, 0).GetContracts()[ContractPageSize-4].GetCreatedBlock())
}

func blocks(page *splitspb.ContractPage) []uint64 {
	out := make([]uint64, 0, len(page.GetContracts()))
	for _, entry := range page.GetContracts() {
		out = append(out, entry.GetCreatedBlock())
	}

	return out
}

// Without an endpoint to ask, the pages carry no times.
func TestContractListsWithoutTimes(t *testing.T) {
	ctx := context.Background()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	known := New(listChain)
	known.AddContract(contract(1, typeSplit, 300))

	require.NoError(t, known.SyncContractLists(ctx, st, nil))

	page := readPage(t, st, SeriesAll, 0)
	assert.Zero(t, page.GetNewestTime())
	assert.Zero(t, page.GetOldestTime())
	assert.Equal(t, []string{
		"all", "split", "split-v2", "split-v2o1", "split-v2o2", "vesting", "waterfall", "liquid-split",
		"swapper", "pass-through-wallet",
	}, ContractSeries())
}

// A full page stays well within the size a page aims at.
func TestContractPageSize(t *testing.T) {
	ctx := context.Background()

	st, err := store.NewFS(t.TempDir())
	require.NoError(t, err)

	known := New(listChain)

	for n := uint32(0); n < 3*ContractPageSize; n++ {
		known.AddContract(contract(n, typeSplit, 20_000_000+uint64(n)*37))
	}

	require.NoError(t, known.SyncContractLists(ctx, st, nil))

	body, _, err := st.Get(ctx, files.ContractPageKey(listChain, SeriesAll, 0))
	require.NoError(t, err)

	t.Logf("a full page of %d contracts is %d bytes", ContractPageSize, len(body))
	assert.Less(t, len(body), files.LimitOf(files.KindContractPage).Target)
}
