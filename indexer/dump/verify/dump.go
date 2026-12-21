package verify

import (
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/dump/pgdump"
	"github.com/pk910/splits-explorer/indexer/registry"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/spxpb"
	"github.com/pk910/splits-explorer/indexer/store"
	rows "github.com/pk910/splits-explorer/indexer/verify"
)

// Config configures a verification.
type Config struct {
	// Chains limits the check to the named chains. Empty means every chain
	// of the store's manifest.
	Chains []string
	// Events is the event policy the store was built with.
	Events account.EventPolicy
	// Workers is the number of accounts read in parallel.
	Workers int
	// Samples is the number of differing rows shown per table.
	Samples int
}

// TableResult is the comparison of one table of one chain.
type TableResult struct {
	Chain string `json:"chain"`
	Table string `json:"table"`
	// DumpRows is the number of rows the dump has.
	DumpRows int64 `json:"dumpRows"`
	// NotStored counts the dump rows the store does not hold by design, per
	// class.
	NotStored map[string]int64 `json:"notStored,omitempty"`
	// Expected is the number of dump rows the store must hold.
	Expected int64 `json:"expected"`
	// StoreRows is the number of rows decoded from the store.
	StoreRows int64 `json:"storeRows"`
	// Missing counts rows of the dump that the store lacks; Extra counts
	// rows of the store that the dump lacks. A row that differs in any
	// column counts once in each.
	Missing int64 `json:"missing"`
	Extra   int64 `json:"extra"`
	// MissingSamples and ExtraSamples show some of those rows.
	MissingSamples []string `json:"missingSamples,omitempty"`
	ExtraSamples   []string `json:"extraSamples,omitempty"`
}

// OK reports whether the table matches.
func (t *TableResult) OK() bool { return t.Missing == 0 && t.Extra == 0 }

// ChainResult is the comparison of one chain.
type ChainResult struct {
	Chain   string `json:"chain"`
	ChainID uint64 `json:"chainId"`
	// Accounts is the number of account heads read.
	Accounts int64 `json:"accounts"`
	// Objects is the number of objects under the chain's account prefix;
	// Unreferenced counts those no head points to.
	Objects      int64 `json:"objects"`
	Unreferenced int64 `json:"unreferenced"`
	// CursorBlock is the block in the store's cursor, DumpBlock the highest
	// block the dump mentions for the chain.
	CursorBlock uint64 `json:"cursorBlock"`
	DumpBlock   uint64 `json:"dumpBlock"`
	// EmbeddedCopies is the number of event copies stored inside other
	// events; BadCopies counts those that equal no stored event.
	EmbeddedCopies int64 `json:"embeddedCopies"`
	BadCopies      int64 `json:"badCopies"`
	// UnpairedLinks counts upstream/derived links that are present on one
	// side only: an event that carries a copy of its upstream event without
	// being among that event's children, or the reverse.
	UnpairedLinks int64 `json:"unpairedLinks"`
	// CopyDifferences counts the copies of other accounts' data (account
	// types, recipient amounts, relation copies) that differ from their
	// original; CopySamples describes some of them.
	CopyDifferences int64    `json:"copyDifferences"`
	CopySamples     []string `json:"copySamples,omitempty"`

	Tables []*TableResult `json:"tables"`
}

// OK reports whether the chain matches the dump.
func (c *ChainResult) OK() bool {
	if c.CursorBlock != c.DumpBlock || c.BadCopies != 0 || c.UnpairedLinks != 0 ||
		c.CopyDifferences != 0 ||
		c.Unreferenced != 0 {
		return false
	}

	for _, table := range c.Tables {
		if !table.OK() {
			return false
		}
	}

	return true
}

// DumpResult is the outcome of "verify dump".
type DumpResult struct {
	Duration time.Duration  `json:"duration"`
	DumpRows int64          `json:"dumpRows"`
	Chains   []*ChainResult `json:"chains"`
}

// OK reports whether every chain matches.
func (r *DumpResult) OK() bool {
	for _, c := range r.Chains {
		if !c.OK() {
			return false
		}
	}

	return len(r.Chains) > 0
}

// Verifier checks a store.
type Verifier interface {
	// Dump decodes the store into rows and compares them with the COPY text
	// of the dump read from input.
	Dump(ctx context.Context, input io.Reader) (*DumpResult, error)
}

type verifier struct {
	log  logrus.FieldLogger
	cfg  Config
	st   store.Store
	seed maphash.Seed
}

var _ Verifier = (*verifier)(nil)

// New returns a verifier for a store.
func New(log logrus.FieldLogger, cfg *Config, st store.Store) Verifier {
	out := &verifier{
		log:  log.WithField("package", "verify"),
		cfg:  *cfg,
		st:   st,
		seed: maphash.MakeSeed(),
	}

	if out.cfg.Workers <= 0 {
		out.cfg.Workers = 64
	}

	if out.cfg.Samples <= 0 {
		out.cfg.Samples = 5
	}

	return out
}

func (v *verifier) hash(values []string) uint64 {
	var h maphash.Hash

	h.SetSeed(v.seed)

	for _, value := range values {
		_, _ = h.WriteString(value)
		_ = h.WriteByte(0x1f)
	}

	return h.Sum64()
}

func rowText(values []string) string {
	shown := make([]string, len(values))

	for i, value := range values {
		switch {
		case value == null:
			shown[i] = `\N`
		case len(value) > 160:
			shown[i] = value[:160] + "…"
		default:
			shown[i] = value
		}
	}

	return strings.Join(shown, " | ")
}

// chainState is what is known about one chain while it is verified.
type chainState struct {
	info   chain.Info
	result *ChainResult
	// rows holds, per table, how often each row (by hash) is in the store
	// and not yet matched by a dump row.
	rows   map[string]map[uint64]int32
	tables map[string]*TableResult
	// copies are the hashes of the event rows that embedded copies claim to
	// be copies of.
	copies []uint64
	// links nets the upstream/derived links seen from both sides.
	links map[uint64]int32
	// parents holds, per parent table, the ids of the open rows the dump
	// has.
	parents map[string]map[string]struct{}
	// pending are child rows the store lacks. Whether that is a difference
	// or the dump's own gap is known once the whole dump is read, because
	// child tables can come before their parent table.
	pending []pendingRow
}

type pendingRow struct {
	table  string
	parent parentRef
	values []string
}

func (c *chainState) table(name string) *TableResult {
	t := c.tables[name]
	if t == nil {
		t = &TableResult{Chain: c.info.Name, Table: name}
		c.tables[name] = t
	}

	return t
}

func (c *chainState) addStoreRow(table string, hash uint64) {
	rows := c.rows[table]
	if rows == nil {
		rows = make(map[uint64]int32, 1024)
		c.rows[table] = rows
	}

	rows[hash]++
	c.table(table).StoreRows++
}

func (v *verifier) Dump(ctx context.Context, input io.Reader) (*DumpResult, error) {
	started := time.Now()

	chains, err := v.chains(ctx)
	if err != nil {
		return nil, err
	}

	states := make(map[string]*chainState, len(chains))

	for _, info := range chains {
		state := &chainState{
			info:    info,
			result:  &ChainResult{Chain: info.Name, ChainID: info.ID},
			rows:    make(map[string]map[uint64]int32, 40),
			tables:  make(map[string]*TableResult, 40),
			links:   make(map[uint64]int32, 1024),
			parents: make(map[string]map[string]struct{}, 12),
		}
		states[info.Name] = state

		v.log.WithField("chain", info.Name).Info("reading the store")

		if err := v.readStore(ctx, state, nil); err != nil {
			return nil, fmt.Errorf("verify: chain %s: %w", info.Name, err)
		}

		v.checkCopies(state)
	}

	v.log.Info("reading the dump")

	total, err := v.readDump(ctx, input, states)
	if err != nil {
		return nil, err
	}

	result := &DumpResult{DumpRows: total}

	for _, info := range chains {
		state := states[info.Name]

		if err := v.finish(ctx, state); err != nil {
			return nil, fmt.Errorf("verify: chain %s: %w", info.Name, err)
		}

		result.Chains = append(result.Chains, state.result)
	}

	result.Duration = time.Since(started)

	return result, nil
}

// chains returns the chains to verify: those of the manifest, or the
// configured subset of them.
func (v *verifier) chains(ctx context.Context) ([]chain.Info, error) {
	manifest, err := registry.ReadManifest(ctx, v.st)
	if err != nil {
		return nil, fmt.Errorf("verify: read manifest: %w", err)
	}

	if len(manifest.Chains) == 0 {
		return nil, errors.New("verify: the store has no manifest or lists no chain")
	}

	filter := len(v.cfg.Chains) > 0
	found := make(map[string]bool, len(v.cfg.Chains))

	for _, name := range v.cfg.Chains {
		found[name] = false
	}

	out := make([]chain.Info, 0, len(manifest.Chains))

	for _, entry := range manifest.Chains {
		if _, ok := found[entry.Name]; filter && !ok {
			continue
		}

		if filter {
			found[entry.Name] = true
		}

		out = append(out, chain.Info{Name: entry.Name, ID: entry.ID, Frozen: entry.Frozen})
	}

	for name, ok := range found {
		if !ok {
			return nil, fmt.Errorf("verify: chain %q is not in the store's manifest", name)
		}
	}

	return out, nil
}

// readStore decodes every object of a chain into rows. With explain nil the
// rows are counted into state; otherwise explain is called for each row and
// nothing is counted.
func (v *verifier) readStore(ctx context.Context, state *chainState, explain rowFunc) error {
	chainID := state.info.ID

	var (
		mu         sync.Mutex
		heads      = make([][]byte, 0, 1<<16)
		objects    int64
		referenced int64
	)

	err := v.st.List(ctx, spx.AccountPrefix(chainID), func(key string) error {
		objects++

		if address, ok := spx.ParseHeadKey(chainID, key); ok {
			heads = append(heads, address)
		}

		return nil
	})
	if err != nil {
		return err
	}

	sink := func(table string, values []string) {
		if explain != nil {
			explain(table, values)

			return
		}

		state.addStoreRow(table, v.hash(values))
	}

	check := rows.NewCopies()

	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(v.cfg.Workers)

	for _, address := range heads {
		group.Go(func() error {
			snap, err := account.Read(groupCtx, v.st, chainID, address)
			if err != nil {
				return err
			}

			check.Account(snap)

			type row struct {
				table  string
				values []string
			}

			var (
				rows   []row
				copies []uint64
				links  = make(map[uint64]int32, 4)
			)

			err = accountRows(groupCtx, snap, v.cfg.Events,
				func(table string, values []string) {
					rows = append(rows, row{table: table, values: values})
				},
				func(values []string) { copies = append(copies, v.hash(values)) },
				func(upstreamID, eventID string, side int) {
					links[v.hash([]string{upstreamID, eventID})] += int32(side)
				})
			if err != nil {
				return err
			}

			used := int64(1) + int64(snap.EventChunks()) + int64(snap.RelationChunks())
			if snap.Directory.GetLargeState() > 0 {
				used++
			}

			mu.Lock()
			defer mu.Unlock()

			referenced += used

			for _, r := range rows {
				sink(r.table, r.values)
			}

			if explain != nil {
				return nil
			}

			state.copies = append(state.copies, copies...)

			for hash, net := range links {
				if state.links[hash] += net; state.links[hash] == 0 {
					delete(state.links, hash)
				}
			}

			return nil
		})
	}

	if err := group.Wait(); err != nil {
		return err
	}

	reg, err := registry.Load(ctx, v.st, chainID, 0)
	if err != nil {
		return err
	}

	reg.EachToken(func(token *spxpb.Token) {
		symbol, decimals := null, null

		if token.Symbol != nil {
			symbol = token.GetSymbol()
		}

		if token.Decimals != nil {
			decimals = strconv.FormatInt(int64(token.GetDecimals()), 10)
		}

		sink("tokens", []string{hexAddr(token.GetAddress()), symbol, decimals})
	})

	reg.EachContract(func(contract *spxpb.Contract) {
		kind := contract.GetType().SubgraphName()
		if kind == "" {
			kind = contract.GetOracle().SubgraphName()
		}

		sink(TableContracts, []string{
			hexAddr(contract.GetAddress()), kind, utoa(contract.GetCreatedBlock()),
		})
	})

	if explain != nil {
		return nil
	}

	cursor, err := registry.ReadCursor(ctx, v.st, chainID)
	if err != nil {
		return fmt.Errorf("cursor: %w", err)
	}

	state.result.CursorBlock = cursor.Block
	state.result.Accounts = int64(len(heads))
	state.result.Objects = objects
	state.result.Unreferenced = objects - referenced
	state.result.CopyDifferences, state.result.CopySamples = check.Differences(v.cfg.Samples * 2)

	return nil
}

// checkCopies checks that every event copy stored inside another event is a
// copy of an event the store holds, and that the links are seen from both
// sides.
func (v *verifier) checkCopies(state *chainState) {
	events := state.rows[tableEvents]

	state.result.EmbeddedCopies = int64(len(state.copies))

	for _, hash := range state.copies {
		if events[hash] == 0 {
			state.result.BadCopies++
		}
	}

	state.copies = nil

	for _, net := range state.links {
		if net < 0 {
			net = -net
		}

		state.result.UnpairedLinks += int64(net)
	}

	state.links = nil
}

// readDump streams the dump and matches each row it expects in the store
// against the rows read from the store.
func (v *verifier) readDump(ctx context.Context, input io.Reader, states map[string]*chainState) (int64, error) {
	reader := pgdump.NewReader(input)

	var total int64

	for {
		if total%65536 == 0 {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
		}

		table, line, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return total, nil
		}

		if err != nil {
			return 0, fmt.Errorf("verify: read dump: %w", err)
		}

		total++

		chainIdx, ok := table.Index("_gs_chain")
		if !ok {
			return 0, fmt.Errorf("verify: table %s has no _gs_chain column", table.Name)
		}

		chainName, _ := pgdump.RawField(line, chainIdx)

		state := states[string(chainName)]
		if state == nil {
			continue
		}

		row, err := pgdump.Decode(table, line)
		if err != nil {
			return 0, fmt.Errorf("verify: table %s line %d: %w", table.Name, reader.Line, err)
		}

		if err := v.dumpRow(state, row); err != nil {
			return 0, fmt.Errorf("verify: table %s line %d: %w", table.Name, reader.Line, err)
		}
	}
}

func notStored(result *TableResult, class string) {
	notStoredAdd(result, class)
}

func notStoredAdd(result *TableResult, class string) {
	if result.NotStored == nil {
		result.NotStored = make(map[string]int64, 2)
	}

	result.NotStored[class]++
}

// blockRange returns the bounds of a graph-node block range and whether the
// range is still open.
func blockRange(text string) (lower, upper uint64, open bool, err error) {
	inner := strings.TrimSuffix(strings.TrimPrefix(text, "["), ")")

	low, high, ok := strings.Cut(inner, ",")
	if !ok || len(inner)+2 != len(text) {
		return 0, 0, false, fmt.Errorf("unexpected block_range %q", text)
	}

	if lower, err = strconv.ParseUint(low, 10, 64); err != nil {
		return 0, 0, false, fmt.Errorf("unexpected block_range %q", text)
	}

	if high == "" {
		return lower, 0, true, nil
	}

	if upper, err = strconv.ParseUint(high, 10, 64); err != nil {
		return 0, 0, false, fmt.Errorf("unexpected block_range %q", text)
	}

	return lower, upper, false, nil
}

func (v *verifier) dumpRow(state *chainState, row *pgdump.Row) error {
	table := row.Table()
	result := state.table(table.Name)
	result.DumpRows++

	var lower uint64

	_, ranged := table.Index("block_range")
	if ranged {
		low, high, open, err := blockRange(row.Text("block_range"))
		if err != nil {
			return err
		}

		lower = low
		state.result.DumpBlock = max(state.result.DumpBlock, low, high)

		if !open {
			notStored(result, ClassClosedRange)
		}

		ranged = !open
	} else if _, ok := table.Index("block"); ok {
		block, err := strconv.ParseUint(row.Text("block"), 10, 64)
		if err != nil {
			return fmt.Errorf("unexpected block %q", row.Text("block"))
		}

		state.result.DumpBlock = max(state.result.DumpBlock, block)
	}

	names, known := columns[table.Name]
	if !known {
		notStored(result, ClassTableNotImported)

		return nil
	}

	if ranged {
		return nil
	}

	if table.Name == tableEvents {
		typ := spxpb.AccountEventTypeFromName(row.Text("event_type"))
		if typ != spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_UNSPECIFIED && v.cfg.Events.Dropped(typ) {
			notStored(result, ClassEventDropped)

			return nil
		}
	}

	if strings.HasPrefix(table.Name, "contract_account_") && recipientID(row.Text("account")) {
		notStored(result, ClassRecipientID)

		return nil
	}

	values := make([]string, 0, len(names)+1)

	for _, name := range names {
		value, isNull := row.Get(name)
		if isNull {
			value = null
		}

		values = append(values, value)
	}

	if table.Name == tableEvents {
		values = append(values, utoa(lower))
	}

	if err := row.Err(); err != nil {
		return err
	}

	if isParentTable(table.Name) {
		ids := state.parents[table.Name]
		if ids == nil {
			ids = make(map[string]struct{}, 1024)
			state.parents[table.Name] = ids
		}

		ids[row.Text("id")] = struct{}{}
	}

	var parent *parentRef

	if ref, ok := parentOf[table.Name]; ok {
		parent = &parentRef{table: ref.table, id: row.Text(ref.column)}
	}

	v.expect(state, table.Name, values, parent)
	v.derived(state, row, lower, parent)

	return nil
}

// expect matches one row the store must hold. parent is set for child rows.
func (v *verifier) expect(state *chainState, table string, values []string, parent *parentRef) {
	result := state.table(table)
	result.Expected++

	hash := v.hash(values)

	if rows := state.rows[table]; rows[hash] > 0 {
		if rows[hash]--; rows[hash] == 0 {
			delete(rows, hash)
		}

		return
	}

	if parent != nil {
		state.pending = append(state.pending, pendingRow{table: table, parent: *parent, values: values})

		return
	}

	v.missing(result, values)
}

func (v *verifier) missing(result *TableResult, values []string) {
	result.Missing++

	if len(result.MissingSamples) < v.cfg.Samples {
		result.MissingSamples = append(result.MissingSamples, rowText(values))
	}
}

// resolvePending decides about the child rows the store lacks: if the dump
// has their parent row, they are missing; if not, the dump orphaned them and
// they could not be stored.
func (v *verifier) resolvePending(state *chainState) {
	for _, row := range state.pending {
		result := state.table(row.table)

		if _, ok := state.parents[row.parent.table][row.parent.id]; ok {
			v.missing(result, row.values)

			continue
		}

		result.Expected--

		notStoredAdd(result, ClassOrphan)
	}

	state.pending = nil
}

// recipientID reports whether text has the form "{split}-{recipient}-{idx}":
// three parts, of which the first two are addresses.
func recipientID(text string) bool {
	parts := strings.Split(text, "-")

	return len(parts) == 3 && len(parts[0]) == 42 && len(parts[1]) == 42 &&
		strings.HasPrefix(parts[0], "0x") && strings.HasPrefix(parts[1], "0x")
}

func isZeroAddr(text string) bool {
	return text == "0x0000000000000000000000000000000000000000"
}

// derived expects the rows of the pseudo-tables that follow from a dump row:
// the contract registry entry of a contract account and the reverse lookups
// that the dump answered with secondary indexes.
func (v *verifier) derived(state *chainState, row *pgdump.Row, lower uint64, parent *parentRef) {
	relationSince := func(
		address string, role spxpb.Role, contract string, idx uint64, ownership string, since uint64,
	) {
		v.expect(state, TableRelations,
			relationValues(address, role, contract, idx, ownership, since), parent)
	}

	relation := func(address string, role spxpb.Role, contract string, idx uint64, ownership string) {
		relationSince(address, role, contract, idx, ownership, lower)
	}

	// Zero-address controllers, owners and non-waterfall recipients mean
	// "none" and have no relation.
	optional := func(address string, role spxpb.Role, contract string) {
		if !isZeroAddr(address) {
			relation(address, role, contract, 0, "0")
		}
	}

	id := row.Text("id")

	switch row.Table().Name {
	case "accounts":
		if row.Text("type") != "user" {
			v.expect(state, TableContracts,
				[]string{id, row.Text("type"), row.Text("created_block")}, nil)
		}
	case "uniswap_v3twap_oracles", "chainlink_oracles":
		// Oracles are followed, so they are in the contract registry too.
		created, isNull := row.Get("created_block")
		if isNull {
			created = "0"
		}

		v.expect(state, TableContracts, []string{id, row.Text("type"), created}, nil)
	case "splits":
		optional(row.Text("controller"), spxpb.Role_ROLE_CONTROLLER, id)
		optional(row.Text("new_potential_controller"), spxpb.Role_ROLE_PENDING_CONTROLLER, id)
	case "split_recipients":
		idx, _ := strconv.ParseUint(row.Text("idx"), 10, 64)
		relation(row.Text("account"), spxpb.Role_ROLE_RECIPIENT, row.Text("split"), idx,
			row.Text("ownership"))
	case "waterfall_modules":
		// The relations of a waterfall carry no block: a payout moves the
		// rows of the module and of its tranches, and it changes nothing
		// about who the recipients are.
		if recipient := row.Text("non_waterfall_recipient"); !isZeroAddr(recipient) {
			relationSince(recipient, spxpb.Role_ROLE_NON_WATERFALL_RECIPIENT, id, 0, "0", 0)
		}
	case "waterfall_tranches":
		position := id[strings.LastIndexByte(id, '-')+1:]
		idx, _ := strconv.ParseUint(position, 10, 64)
		relationSince(row.Text("recipient"), spxpb.Role_ROLE_TRANCHE_RECIPIENT, row.Text("account"),
			idx, "0", 0)
	case "vesting_modules":
		relation(row.Text("beneficiary"), spxpb.Role_ROLE_BENEFICIARY, id, 0, "0")
	case "holders":
		relation(row.Text("account"), spxpb.Role_ROLE_HOLDER, row.Text("liquid_split"), 0,
			row.Text("ownership"))
	case "swappers":
		optional(row.Text("owner"), spxpb.Role_ROLE_OWNER, id)
		relation(row.Text("beneficiary"), spxpb.Role_ROLE_BENEFICIARY, id, 0, "0")
	case "pass_through_wallets":
		optional(row.Text("owner"), spxpb.Role_ROLE_OWNER, id)
		relation(row.Text("pass_through_account"), spxpb.Role_ROLE_PASS_THROUGH, id, 0, "0")
	}
}

// finish turns what is left unmatched into the chain's result.
func (v *verifier) finish(ctx context.Context, state *chainState) error {
	v.resolvePending(state)

	leftover := make(map[string]map[uint64]int32, 4)

	for table, rows := range state.rows {
		for hash, count := range rows {
			state.table(table).Extra += int64(count)

			if leftover[table] == nil {
				leftover[table] = make(map[uint64]int32, 8)
			}

			leftover[table][hash] = count
		}
	}

	// Rows that only the store has are known by hash only. Read the chain
	// again to show some of them.
	if len(leftover) > 0 {
		err := v.readStore(ctx, state, func(table string, values []string) {
			result := state.table(table)

			if leftover[table][v.hash(values)] > 0 && len(result.ExtraSamples) < v.cfg.Samples {
				result.ExtraSamples = append(result.ExtraSamples, rowText(values))
			}
		})
		if err != nil {
			return err
		}
	}

	names := make([]string, 0, len(state.tables))
	for name := range state.tables {
		names = append(names, name)
	}

	sort.Strings(names)

	for _, name := range names {
		state.result.Tables = append(state.result.Tables, state.tables[name])
	}

	state.rows = nil

	return nil
}
