package verify

import (
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// ChainStats is what decoding one chain of a store tells besides its rows.
type ChainStats struct {
	// HasCursor is false for a chain without a cursor object.
	HasCursor bool `json:"hasCursor"`
	// CursorBlock and CursorBatch are the chain's position.
	CursorBlock uint64 `json:"cursorBlock"`
	CursorBatch uint64 `json:"cursorBatch"`
	// CursorBlockTime is the cursor's blockTime: the Unix time of its block
	// in an indexed store, the time of the dump's latest activity on the
	// chain in an imported one. It is reported, not compared.
	CursorBlockTime uint64 `json:"cursorBlockTime"`
	// Accounts is the number of account heads read.
	Accounts int64 `json:"accounts"`
	// Objects is the number of objects under the chain's account prefix;
	// Unreferenced counts those no head points to.
	Objects      int64 `json:"objects"`
	Unreferenced int64 `json:"unreferenced"`
	// Rows is the number of rows decoded.
	Rows int64 `json:"rows"`
	// EmbeddedCopies is the number of event copies stored inside other
	// events; BadCopies counts those that equal no stored event.
	EmbeddedCopies int64 `json:"embeddedCopies"`
	BadCopies      int64 `json:"badCopies"`
	// UnpairedLinks counts upstream/derived links that are present on one
	// side only.
	UnpairedLinks int64 `json:"unpairedLinks"`
	// CopyDifferences counts the copies of other accounts' data (account
	// types, recipient amounts, relation copies) that differ from their
	// original; CopySamples describes some of them.
	CopyDifferences int64    `json:"copyDifferences"`
	CopySamples     []string `json:"copySamples,omitempty"`
}

// Consistent reports whether the chain's objects agree with each other.
func (s *ChainStats) Consistent() bool {
	return s.BadCopies == 0 && s.UnpairedLinks == 0 && s.Unreferenced == 0 && s.CopyDifferences == 0
}

// copySamples is the number of differing copies described in a result.
const copySamples = 10

// hashRow hashes a row for a multiset comparison.
func hashRow(seed maphash.Seed, values []string) uint64 {
	var h maphash.Hash

	h.SetSeed(seed)

	for _, value := range values {
		_, _ = h.WriteString(value)
		_ = h.WriteByte(0x1f)
	}

	return h.Sum64()
}

type decodedRow struct {
	table  string
	values []string
}

// accountResult is what one account contributes to a chain.
type accountResult struct {
	rows    []decodedRow
	copies  []uint64
	links   map[uint64]int32
	objects int64
}

func decodeAccount(
	ctx context.Context,
	st store.Store,
	chainID uint64,
	address []byte,
	policy account.EventPolicy,
	seed maphash.Seed,
	check *Copies,
) (*accountResult, error) {
	snap, err := account.Read(ctx, st, chainID, address)
	if err != nil {
		return nil, err
	}

	check.Account(snap)

	out := &accountResult{links: make(map[uint64]int32, 4)}
	ids := make([]string, 0, 8)

	err = AccountRows(ctx, snap, policy,
		func(table string, values []string) {
			out.rows = append(out.rows, decodedRow{table: table, values: values})

			// Only the account's own entries have a place in its order,
			// not the children that exist inside another event.
			if table == TableEvents && values[2] == HexAddr(address) {
				ids = append(ids, values[0])
			}
		},
		func(values []string) { out.copies = append(out.copies, hashRow(seed, values)) },
		func(upstreamID, eventID string, side int) {
			out.links[hashRow(seed, []string{upstreamID, eventID})] += int32(side)
		})
	if err != nil {
		return nil, err
	}

	if len(ids) > 0 {
		out.rows = append(out.rows, decodedRow{table: TableEventOrder, values: []string{
			HexAddr(address), strconv.Itoa(len(ids)), strings.Join(ids, " "),
		}})
	}

	out.objects = 1 + int64(snap.EventChunks()) + int64(snap.RelationChunks())
	if snap.Directory.GetLargeState() > 0 {
		out.objects++
	}

	return out, nil
}

// registryRows emits the rows of a chain's two registries.
func registryRows(reg *registry.Registry, emit RowFunc) {
	reg.EachToken(func(token *spxpb.Token) {
		symbol, decimals := Null, Null

		if token.Symbol != nil {
			symbol = token.GetSymbol()
		}

		if token.Decimals != nil {
			decimals = strconv.FormatInt(int64(token.GetDecimals()), 10)
		}

		emit(TableTokens, []string{HexAddr(token.GetAddress()), symbol, decimals})
	})

	reg.EachContract(func(contract *spxpb.Contract) {
		kind := contract.GetType().SubgraphName()
		if kind == "" {
			kind = contract.GetOracle().SubgraphName()
		}

		emit(TableContracts, []string{
			HexAddr(contract.GetAddress()), kind, Utoa(contract.GetCreatedBlock()),
		})
	})
}

// ChainRows decodes every object of one chain of a store into rows and
// calls emit for each, from one goroutine at a time and in no particular
// order. It also checks what can be checked inside one store: that every
// embedded event copy equals a stored event, that upstream/derived links
// are seen from both sides, and that every object belongs to a head.
func ChainRows(
	ctx context.Context,
	st store.Store,
	chainID uint64,
	policy account.EventPolicy,
	workers int,
	emit RowFunc,
) (*ChainStats, error) {
	if workers <= 0 {
		workers = 64
	}

	stats := &ChainStats{}
	heads := make([][]byte, 0, 1<<12)

	err := st.List(ctx, spx.AccountPrefix(chainID), func(key string) error {
		stats.Objects++

		if address, ok := spx.ParseHeadKey(chainID, key); ok {
			heads = append(heads, address)
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("verify: list accounts: %w", err)
	}

	var (
		mu         sync.Mutex
		seed       = maphash.MakeSeed()
		events     = make(map[uint64]struct{}, 1<<12)
		copies     = make([]uint64, 0, 1<<12)
		links      = make(map[uint64]int32, 1<<10)
		referenced int64
		check      = NewCopies()
	)

	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(workers)

	for _, address := range heads {
		group.Go(func() error {
			decoded, err := decodeAccount(groupCtx, st, chainID, address, policy, seed, check)
			if err != nil {
				return err
			}

			mu.Lock()
			defer mu.Unlock()

			referenced += decoded.objects
			copies = append(copies, decoded.copies...)

			for hash, net := range decoded.links {
				if links[hash] += net; links[hash] == 0 {
					delete(links, hash)
				}
			}

			for _, row := range decoded.rows {
				if row.table == TableEvents {
					events[hashRow(seed, row.values)] = struct{}{}
				}

				stats.Rows++

				emit(row.table, row.values)
			}

			return nil
		})
	}

	if err := group.Wait(); err != nil {
		return nil, err
	}

	reg, err := registry.Load(ctx, st, chainID, 0)
	if err != nil {
		return nil, fmt.Errorf("verify: load registries: %w", err)
	}

	registryRows(reg, func(table string, values []string) {
		stats.Rows++

		emit(table, values)
	})

	stats.Accounts = int64(len(heads))
	stats.Unreferenced = stats.Objects - referenced
	stats.EmbeddedCopies = int64(len(copies))
	stats.CopyDifferences, stats.CopySamples = check.Differences(copySamples)

	for _, hash := range copies {
		if _, ok := events[hash]; !ok {
			stats.BadCopies++
		}
	}

	for _, net := range links {
		if net < 0 {
			net = -net
		}

		stats.UnpairedLinks += int64(net)
	}

	cursor, err := registry.ReadCursor(ctx, st, chainID)

	switch {
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		return nil, fmt.Errorf("verify: cursor: %w", err)
	default:
		stats.HasCursor = true
		stats.CursorBlock = cursor.Block
		stats.CursorBatch = cursor.Batch
		stats.CursorBlockTime = cursor.BlockTime
	}

	return stats, nil
}
