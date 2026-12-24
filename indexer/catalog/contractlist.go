package catalog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// ContractPageSize is the number of contracts in a full page of a list of
// contracts.
const ContractPageSize = 1000

// SeriesAll is the series of a chain's contracts of every type.
const SeriesAll = "all"

// seriesOfType names the series of each type of contract that is listed. An
// oracle is no account of the protocol and is in no list.
var seriesOfType = map[splitspb.AccountType]string{
	splitspb.AccountType_ACCOUNT_TYPE_SPLIT:               "split",
	splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2:            "split-v2",
	splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1:          "split-v2o1",
	splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2:          "split-v2o2",
	splitspb.AccountType_ACCOUNT_TYPE_VESTING:             "vesting",
	splitspb.AccountType_ACCOUNT_TYPE_WATERFALL:           "waterfall",
	splitspb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT:        "liquid-split",
	splitspb.AccountType_ACCOUNT_TYPE_SWAPPER:             "swapper",
	splitspb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET: "pass-through-wallet",
}

// ContractSeries returns the names of the series of contract lists: all,
// then one per type of contract, in the order of the types.
func ContractSeries() []string {
	types := make([]int, 0, len(seriesOfType))
	for kind := range seriesOfType {
		types = append(types, int(kind))
	}

	sort.Ints(types)

	out := make([]string, 0, len(types)+1)
	out = append(out, SeriesAll)

	for _, kind := range types {
		out = append(out, seriesOfType[splitspb.AccountType(kind)])
	}

	return out
}

// BlockTimes returns the time of a block, Unix seconds.
type BlockTimes func(ctx context.Context, block uint64) (uint64, error)

// contractLists is what the lists of the chain's contracts reflect of the
// registry, as the store says.
type contractLists struct {
	// initial is the number of registry entries the lists were first made
	// from, listed the number they reflect.
	initial, listed int
	// known are the times of blocks that were read from the chain.
	known map[uint64]uint64
}

// listedContracts returns the contracts of the first entries of the
// registry in the order of the lists, and the numbers of registry entries
// that had to be read to have the first, the first two and so on. A contract is listed once, by
// the first entry that gives it a listed type. The contracts the lists
// were first made from stand in the order of their blocks, since a
// registry that was imported is in no such order; those the registry took
// in afterwards follow in the order it took them in, which is that of
// their blocks.
func (c *Catalog) listedContracts(initial, entries int) (contracts []*splitspb.Contract, after []int) {
	seen := make(map[string]struct{}, entries)
	contracts = make([]*splitspb.Contract, 0, entries)
	after = make([]int, 0, entries)

	for i, contract := range c.contractOrder[:entries] {
		if _, listed := seriesOfType[contract.GetType()]; !listed {
			continue
		}

		if _, ok := seen[string(contract.GetAddress())]; ok {
			continue
		}

		seen[string(contract.GetAddress())] = struct{}{}
		contracts = append(contracts, contract)
		after = append(after, i+1)
	}

	first := sort.SearchInts(after, initial+1)

	sort.SliceStable(contracts[:first], func(i, j int) bool {
		a, b := contracts[i], contracts[j]
		if a.GetCreatedBlock() != b.GetCreatedBlock() {
			return a.GetCreatedBlock() < b.GetCreatedBlock()
		}

		return bytes.Compare(a.GetAddress(), b.GetAddress()) < 0
	})

	return contracts, after
}

// SyncContractLists brings the public lists of the chain's contracts in
// line with the registry: for all contracts and for each type, an index
// and pages of ContractPageSize in the order the contracts were created. A
// page that is full is written once more, as never-changing; only the last
// page and the index of a series change afterwards. The first call for a
// chain writes every page; later ones the pages new contracts fall into. It
// costs nothing while the registry has what the lists reflect.
//
// times gives the pages the times of their oldest and newest block; nil
// leaves them out. It is asked for the blocks at the ends of the pages of
// all contracts; the times of other blocks are reckoned from those.
//
// The lists are no part of a batch: they are derived from the registry, so
// a write that is lost is made good by the next call.
func (c *Catalog) SyncContractLists(ctx context.Context, st store.Store, times BlockTimes) error {
	entries := len(c.contractOrder)

	if c.lists == nil {
		state, err := readListState(ctx, st, c.chain)
		if err != nil {
			return err
		}

		c.lists = state
	}

	if c.lists.listed == entries {
		return nil
	}

	initial := c.lists.initial
	if c.lists.listed == 0 {
		initial = entries
	}

	contracts, after := c.listedContracts(initial, entries)

	// before is the number of contracts the lists hold already.
	before := sort.SearchInts(after, c.lists.listed+1)

	series := make(map[string][]*splitspb.Contract, len(seriesOfType)+1)
	had := make(map[string]int, len(seriesOfType)+1)

	for i, contract := range contracts {
		for _, name := range []string{SeriesAll, seriesOfType[contract.GetType()]} {
			series[name] = append(series[name], contract)

			if i < before {
				had[name]++
			}
		}
	}

	clock := &pageClock{times: times, known: c.lists.known}

	// The times of the ends of the pages of all contracts are read; every
	// other time is reckoned from them.
	err := clock.read(ctx, pageEnds(series[SeriesAll], had[SeriesAll]))

	// What was read stays read, whatever becomes of this call.
	c.lists.known = clock.known

	if err != nil {
		return err
	}

	for _, name := range ContractSeries() {
		if err := c.writeSeries(ctx, st, name, series[name], had[name], clock); err != nil {
			return err
		}
	}

	state := &splitspb.ContractListState{Initial: uint64(initial), Listed: uint64(entries)}
	key := files.ContractListStateKey(c.chain)

	body, err := files.Encode(files.KindListState, key, state)
	if err != nil {
		return err
	}

	if _, err := st.Put(ctx, key, body, store.PutOptions{}); err != nil {
		return fmt.Errorf("catalog: write %s: %w", key, err)
	}

	c.lists.initial, c.lists.listed, c.lists.known = initial, entries, clock.known

	return nil
}

func readListState(ctx context.Context, st store.Store, chain uint64) (*contractLists, error) {
	key := files.ContractListStateKey(chain)

	body, _, err := st.Get(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return &contractLists{}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("catalog: read %s: %w", key, err)
	}

	var state splitspb.ContractListState
	if err := files.Decode(files.KindListState, body, &state); err != nil {
		return nil, fmt.Errorf("catalog: %s: %w", key, err)
	}

	return &contractLists{initial: int(state.GetInitial()), listed: int(state.GetListed())}, nil
}

// pageEnds returns the blocks of the oldest and the newest contract of
// every page of a series that has to be written: those from the page the
// first new contract falls into.
func pageEnds(contracts []*splitspb.Contract, had int) []uint64 {
	out := make([]uint64, 0, 8)

	for start := had / ContractPageSize * ContractPageSize; start < len(contracts); start += ContractPageSize {
		end := min(start+ContractPageSize, len(contracts))
		out = append(out, contracts[start].GetCreatedBlock(), contracts[end-1].GetCreatedBlock())
	}

	return out
}

// writeSeries writes the pages of a series that new contracts fall into,
// then its index. had is the number of contracts the series held before.
func (c *Catalog) writeSeries(
	ctx context.Context,
	st store.Store,
	name string,
	contracts []*splitspb.Contract,
	had int,
	clock *pageClock,
) error {
	if len(contracts) == had {
		return nil
	}

	for start := had / ContractPageSize * ContractPageSize; start < len(contracts); start += ContractPageSize {
		end := min(start+ContractPageSize, len(contracts))
		page := &splitspb.ContractPage{
			Contracts:  make([]*splitspb.ContractPage_Entry, 0, end-start),
			OldestTime: clock.at(contracts[start].GetCreatedBlock()),
			NewestTime: clock.at(contracts[end-1].GetCreatedBlock()),
		}

		for i := end - 1; i >= start; i-- {
			page.Contracts = append(page.Contracts, &splitspb.ContractPage_Entry{
				Address: contracts[i].GetAddress(), Type: contracts[i].GetType(),
				CreatedBlock: contracts[i].GetCreatedBlock(),
			})
		}

		key := files.ContractPageKey(c.chain, name, uint32(start/ContractPageSize))

		body, err := files.Encode(files.KindContractPage, key, page)
		if err != nil {
			return err
		}

		// A full page is never written again.
		opts := store.PutOptions{Public: true, CacheControl: store.CacheFile}
		if end-start == ContractPageSize {
			opts.CacheControl = store.CacheSealed
		}

		if _, err := st.Put(ctx, key, body, opts); err != nil {
			return fmt.Errorf("catalog: write %s: %w", key, err)
		}
	}

	key := files.ContractListKey(c.chain, name)

	body, err := files.Encode(files.KindContractList, key, &splitspb.ContractList{
		Count: uint32(len(contracts)), PageSize: ContractPageSize,
		Pages: uint32((len(contracts) + ContractPageSize - 1) / ContractPageSize),
	})
	if err != nil {
		return err
	}

	if _, err := st.Put(ctx, key, body, store.PutOptions{Public: true, CacheControl: store.CacheFile}); err != nil {
		return fmt.Errorf("catalog: write %s: %w", key, err)
	}

	return nil
}

// pageClock tells the times of blocks for the pages of contract lists: read
// from the chain for some blocks, reckoned between those for the rest.
type pageClock struct {
	times BlockTimes
	known map[uint64]uint64
	// blocks are the blocks of known, in order.
	blocks []uint64
}

// read asks the chain for the times of blocks it has not been asked about.
func (p *pageClock) read(ctx context.Context, blocks []uint64) error {
	if p.known == nil {
		p.known = make(map[uint64]uint64, len(blocks))
	}

	if p.times != nil {
		for _, block := range blocks {
			if _, ok := p.known[block]; ok {
				continue
			}

			at, err := p.times(ctx, block)
			if err != nil {
				return fmt.Errorf("catalog: time of block %d: %w", block, err)
			}

			p.known[block] = at
		}
	}

	p.blocks = make([]uint64, 0, len(p.known))
	for block := range p.known {
		p.blocks = append(p.blocks, block)
	}

	sort.Slice(p.blocks, func(i, j int) bool { return p.blocks[i] < p.blocks[j] })

	return nil
}

// at returns the time of a block: the one read for it, or the one that
// lies between the times read for the blocks around it in proportion to
// its place between them. Zero if no time was read.
func (p *pageClock) at(block uint64) uint64 {
	if at, ok := p.known[block]; ok {
		return at
	}

	if len(p.blocks) == 0 {
		return 0
	}

	next := sort.Search(len(p.blocks), func(i int) bool { return p.blocks[i] > block })

	switch next {
	case 0:
		return p.known[p.blocks[0]]
	case len(p.blocks):
		return p.known[p.blocks[next-1]]
	}

	low, high := p.blocks[next-1], p.blocks[next]
	from, to := p.known[low], p.known[high]

	if to <= from {
		return from
	}

	return from + (to-from)*(block-low)/(high-low)
}
