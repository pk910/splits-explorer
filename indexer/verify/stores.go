package verify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
)

// The parts of a chain that are compared, in the order of the result.
const (
	PartAccount   = "account"
	PartSettings  = "settings"
	PartTotals    = "totals"
	PartMembers   = "members"
	PartRelations = "relations"
	PartLines     = "lines"
	PartDetails   = "details"
	PartFeed      = "feed"
	PartContracts = "contracts"
	PartTokens    = "tokens"
)

var partOrder = []string{
	PartAccount, PartSettings, PartTotals, PartMembers, PartRelations, PartLines, PartDetails,
	PartFeed, PartContracts, PartTokens,
}

// StoresConfig configures a comparison of two stores.
type StoresConfig struct {
	// Chains are the chains to compare. Empty means the chains that the
	// status of both stores lists.
	Chains []string
	// Workers is the number of addresses read in parallel.
	Workers int
	// Samples is the number of differences shown per part.
	Samples int
}

// Part is the comparison of one part of a chain: the account parts of its
// addresses, their totals, the lines of their logs and so on. An entry is
// one row of the part: one total, one member, one line.
type Part struct {
	Name string `json:"name"`
	// Equal counts the entries both stores hold with the same content.
	Equal int64 `json:"equal"`
	// Changed counts the entries both stores hold with other content,
	// OnlyA and OnlyB those that one store lacks.
	Changed int64 `json:"changed"`
	OnlyA   int64 `json:"onlyA"`
	OnlyB   int64 `json:"onlyB"`
	// Samples shows some of the differences.
	Samples []string `json:"samples,omitempty"`
}

// Different returns the number of entries that are not equal.
func (p *Part) Different() int64 { return p.Changed + p.OnlyA + p.OnlyB }

// StoreChain is the comparison of one chain.
type StoreChain struct {
	Chain   string `json:"chain"`
	ChainID uint64 `json:"chainId"`
	// AddressesA and AddressesB are the numbers of addresses with a head.
	AddressesA int64 `json:"addressesA"`
	AddressesB int64 `json:"addressesB"`
	// CursorA and CursorB are the blocks the stores stand at.
	CursorA uint64 `json:"cursorA"`
	CursorB uint64 `json:"cursorB"`

	Parts []*Part `json:"parts"`
}

// CursorOK reports whether both stores stand at the same block. The number
// and time of the last batch are not compared: a store that was indexed has
// many batches, an imported one none.
func (c *StoreChain) CursorOK() bool { return c.CursorA == c.CursorB }

// OK reports whether the chain has the same content in both stores.
func (c *StoreChain) OK() bool {
	if !c.CursorOK() {
		return false
	}

	for _, part := range c.Parts {
		if part.Different() != 0 {
			return false
		}
	}

	return true
}

// StoresResult is the outcome of a comparison of two stores.
type StoresResult struct {
	Duration time.Duration `json:"duration"`
	Chains   []*StoreChain `json:"chains"`
}

// OK reports whether every chain is the same in both stores.
func (r *StoresResult) OK() bool {
	for _, c := range r.Chains {
		if !c.OK() {
			return false
		}
	}

	return len(r.Chains) > 0
}

// Comparer compares two stores: a chain indexed from its first block with
// the import of the dump, for one.
type Comparer interface {
	// Compare reads both stores and compares their content chain by chain
	// and address by address.
	Compare(ctx context.Context) (*StoresResult, error)
}

type comparer struct {
	log  logrus.FieldLogger
	cfg  StoresConfig
	a, b store.Store
}

var _ Comparer = (*comparer)(nil)

// NewComparer returns the comparison of the store under test a with the
// reference store b.
func NewComparer(log logrus.FieldLogger, cfg *StoresConfig, a, b store.Store) Comparer {
	out := &comparer{log: log.WithField("package", "verify"), cfg: *cfg, a: a, b: b}

	if out.cfg.Workers <= 0 {
		out.cfg.Workers = 64
	}

	if out.cfg.Samples <= 0 {
		out.cfg.Samples = 15
	}

	return out
}

func (c *comparer) Compare(ctx context.Context) (*StoresResult, error) {
	started := time.Now()

	chains, err := c.chains(ctx)
	if err != nil {
		return nil, err
	}

	result := &StoresResult{Chains: make([]*StoreChain, 0, len(chains))}

	for _, info := range chains {
		compared, err := c.compareChain(ctx, info)
		if err != nil {
			return nil, fmt.Errorf("verify: chain %s: %w", info.Name, err)
		}

		result.Chains = append(result.Chains, compared)
	}

	result.Duration = time.Since(started)

	return result, nil
}

// ReadStatus reads the status of a store: the chains it holds.
func ReadStatus(ctx context.Context, st store.Store) (*status.Status, error) {
	data, _, err := st.Get(ctx, files.StatusKey)
	if err != nil {
		return nil, fmt.Errorf("verify: read %s: %w", files.StatusKey, err)
	}

	return status.Decode(data)
}

// chains returns the chains to compare: the configured ones, or those both
// stores list.
func (c *comparer) chains(ctx context.Context) ([]chain.Info, error) {
	if len(c.cfg.Chains) > 0 {
		out := make([]chain.Info, 0, len(c.cfg.Chains))

		for _, name := range c.cfg.Chains {
			info, err := chain.ByName(name)
			if err != nil {
				return nil, err
			}

			out = append(out, info)
		}

		return out, nil
	}

	inA, err := ReadStatus(ctx, c.a)
	if err != nil {
		return nil, fmt.Errorf("store a: %w", err)
	}

	inB, err := ReadStatus(ctx, c.b)
	if err != nil {
		return nil, fmt.Errorf("store b: %w", err)
	}

	listed := make(map[uint64]bool, len(inB.Chains))
	for _, entry := range inB.Chains {
		listed[entry.ID] = true
	}

	out := make([]chain.Info, 0, len(inA.Chains))

	for _, entry := range inA.Chains {
		if listed[entry.ID] {
			out = append(out, chain.Info{ID: entry.ID, Name: entry.Name, Frozen: entry.Frozen})
		}
	}

	if len(out) == 0 {
		return nil, errors.New("verify: the stores have no chain in common")
	}

	return out, nil
}

// entries are the rows of one part of one address or chain, by a key that
// names the row: a token, a number in a list.
type entries map[string]string

// tally collects the comparison of a chain. It is used by many goroutines.
type tally struct {
	mu      sync.Mutex
	parts   map[string]*Part
	samples int
}

func newTally(samples int) *tally {
	t := &tally{parts: make(map[string]*Part, len(partOrder)), samples: samples}

	for _, name := range partOrder {
		t.parts[name] = &Part{Name: name}
	}

	return t
}

const sampleWidth = 400

func clipped(text string) string {
	if len(text) > sampleWidth {
		return text[:sampleWidth] + "…"
	}

	return text
}

// compare counts the entries of one part of one subject (an address, or the
// chain) in both stores.
func (t *tally) compare(part, subject string, a, b entries) {
	var (
		equal, changed, onlyA, onlyB int64
		samples                      []string
	)

	note := func(format string, args ...any) {
		if len(samples) < t.samples {
			samples = append(samples, fmt.Sprintf(format, args...))
		}
	}

	name := func(key string) string {
		if key == "" {
			return subject
		}

		return subject + " " + key
	}

	keys := make([]string, 0, len(a)+len(b))
	for key := range a {
		keys = append(keys, key)
	}

	for key := range b {
		if _, ok := a[key]; !ok {
			keys = append(keys, key)
		}
	}

	sort.Strings(keys)

	for _, key := range keys {
		inA, hasA := a[key]
		inB, hasB := b[key]

		switch {
		case hasA && hasB && inA == inB:
			equal++
		case hasA && hasB:
			changed++

			note("changed:   %s\n      a: %s\n      b: %s", name(key), clipped(inA), clipped(inB))
		case hasA:
			onlyA++

			note("only in a: %s: %s", name(key), clipped(inA))
		default:
			onlyB++

			note("only in b: %s: %s", name(key), clipped(inB))
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	sum := t.parts[part]
	sum.Equal += equal
	sum.Changed += changed
	sum.OnlyA += onlyA
	sum.OnlyB += onlyB

	for _, sample := range samples {
		if len(sum.Samples) < t.samples {
			sum.Samples = append(sum.Samples, sample)
		}
	}
}

func number(n uint64) string { return strconv.FormatUint(n, 10) }

// content is everything the files of one address say, part by part.
type content map[string]entries

// addressContent reads every file of an address. An address without a head
// has no content.
func addressContent(ctx context.Context, st store.Store, chainID uint64, address []byte) (content, error) {
	account, err := ledger.Load(ctx, Reader(st), chainID, address)
	if err != nil {
		return nil, err
	}

	out := make(content, 7)
	if !account.Exists() {
		return out, nil
	}

	token := account.TokenAddress

	if info := account.Info(); info != nil {
		out[PartAccount] = entries{"": Text(info, token)}
	}

	if settings := account.Contract(); settings != nil {
		out[PartSettings] = entries{"": Text(settings, token)}
	}

	totals, err := account.Totals(ctx)
	if err != nil {
		return nil, err
	}

	out[PartTotals] = make(entries, len(totals))
	for _, total := range totals {
		out[PartTotals]["token "+HexAddr(token(total.GetToken()))] = Text(total, token)
	}

	members, err := account.Members(ctx)
	if err != nil {
		return nil, err
	}

	// A member is named by its place in the list: the order of the list is
	// a part of its content.
	out[PartMembers] = make(entries, len(members))
	for n, member := range members {
		out[PartMembers]["member "+number(uint64(n))] = Text(member, token)
	}

	relations, err := account.Relations(ctx)
	if err != nil {
		return nil, err
	}

	out[PartRelations] = make(entries, len(relations))
	for n, relation := range relations {
		out[PartRelations]["relation "+number(uint64(n))] = Text(relation, token)
	}

	lines, err := account.Lines(ctx)
	if err != nil {
		return nil, err
	}

	out[PartLines] = make(entries, len(lines))
	out[PartDetails] = make(entries, 8)

	for _, line := range lines {
		out[PartLines]["line "+number(line.GetSeq())] = Text(unplaced(line), token)

		if !ledger.HasDetail(line) {
			continue
		}

		detail, err := account.Detail(ctx, line)
		if err != nil {
			return nil, err
		}

		out[PartDetails]["detail "+number(line.GetSeq())] = Text(detail, token)
	}

	return out, nil
}

// unplaced returns a line as it reads when its detail is a file of its own.
// Where a detail is stored is not what two stores have to agree on: the
// details themselves are compared.
func unplaced(line *splitspb.Line) *splitspb.Line {
	if line.GetDetailAt() == nil {
		return line
	}

	copied, _ := proto.Clone(line).(*splitspb.Line)
	copied.DetailAt = nil
	copied.Detail = true

	return copied
}

// listAddresses returns the addresses of a chain that have a head, in
// ascending order.
func listAddresses(ctx context.Context, st store.Store, chainID uint64) ([][]byte, error) {
	var out [][]byte

	err := Addresses(ctx, st, chainID, "", func(address []byte) error {
		out = append(out, address)

		return nil
	})

	return out, err
}

// union merges two ascending lists of addresses.
func union(a, b [][]byte) [][]byte {
	out := make([][]byte, 0, max(len(a), len(b)))

	for len(a) > 0 || len(b) > 0 {
		switch {
		case len(b) == 0 || (len(a) > 0 && bytes.Compare(a[0], b[0]) < 0):
			out, a = append(out, a[0]), a[1:]
		case len(a) == 0 || bytes.Compare(a[0], b[0]) > 0:
			out, b = append(out, b[0]), b[1:]
		default:
			out, a, b = append(out, a[0]), a[1:], b[1:]
		}
	}

	return out
}

func (c *comparer) compareChain(ctx context.Context, info chain.Info) (*StoreChain, error) {
	log := c.log.WithField("chain", info.Name)
	result := &StoreChain{Chain: info.Name, ChainID: info.ID}

	cursorA, err := ReadCursor(ctx, c.a, info.ID)
	if err != nil {
		return nil, fmt.Errorf("store a: %w", err)
	}

	cursorB, err := ReadCursor(ctx, c.b, info.ID)
	if err != nil {
		return nil, fmt.Errorf("store b: %w", err)
	}

	result.CursorA, result.CursorB = cursorA.Block, cursorB.Block

	inA, err := listAddresses(ctx, c.a, info.ID)
	if err != nil {
		return nil, fmt.Errorf("store a: %w", err)
	}

	inB, err := listAddresses(ctx, c.b, info.ID)
	if err != nil {
		return nil, fmt.Errorf("store b: %w", err)
	}

	result.AddressesA, result.AddressesB = int64(len(inA)), int64(len(inB))
	all := union(inA, inB)

	log.WithFields(logrus.Fields{"a": len(inA), "b": len(inB)}).Info("comparing addresses")

	sums := newTally(c.cfg.Samples)

	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(c.cfg.Workers)

	for _, address := range all {
		group.Go(func() error {
			contentA, err := addressContent(groupCtx, c.a, info.ID, address)
			if err != nil {
				return fmt.Errorf("store a: %w", err)
			}

			contentB, err := addressContent(groupCtx, c.b, info.ID, address)
			if err != nil {
				return fmt.Errorf("store b: %w", err)
			}

			for _, part := range partOrder {
				if len(contentA[part]) > 0 || len(contentB[part]) > 0 {
					sums.compare(part, HexAddr(address), contentA[part], contentB[part])
				}
			}

			return nil
		})
	}

	if err := group.Wait(); err != nil {
		return nil, err
	}

	shared := func(part string, read func(st store.Store, cursor *status.Cursor) (entries, error)) error {
		fromA, err := read(c.a, cursorA)
		if err != nil {
			return fmt.Errorf("store a: %w", err)
		}

		fromB, err := read(c.b, cursorB)
		if err != nil {
			return fmt.Errorf("store b: %w", err)
		}

		sums.compare(part, part, fromA, fromB)

		return nil
	}

	err = shared(PartFeed, func(st store.Store, _ *status.Cursor) (entries, error) {
		return feedContent(ctx, st, info.ID)
	})
	if err != nil {
		return nil, err
	}

	err = shared(PartContracts, func(st store.Store, cursor *status.Cursor) (entries, error) {
		return contractsContent(ctx, st, info.ID, cursor.Catalog.ContractChunks)
	})
	if err != nil {
		return nil, err
	}

	err = shared(PartTokens, func(st store.Store, cursor *status.Cursor) (entries, error) {
		return tokensContent(ctx, st, info.ID, cursor.Catalog.TokenChunks)
	})
	if err != nil {
		return nil, err
	}

	for _, name := range partOrder {
		result.Parts = append(result.Parts, sums.parts[name])
	}

	return result, nil
}

// readFile reads and decodes one file that must exist.
func readFile(ctx context.Context, st store.Store, kind files.Kind, key string, message proto.Message) error {
	file, found, err := Reader(st).Read(ctx, key)
	if err != nil {
		return fmt.Errorf("verify: read %s: %w", key, err)
	}

	if !found {
		return fmt.Errorf("verify: %s is missing", key)
	}

	if err := files.Decode(kind, file, message); err != nil {
		return fmt.Errorf("verify: %s: %w", key, err)
	}

	return nil
}

func tableOf(tokens []*splitspb.Token) func(uint32) []byte {
	return func(position uint32) []byte {
		if int(position) >= len(tokens) {
			return nil
		}

		return tokens[position].GetAddress()
	}
}

// feedContent returns the lines of a chain's feed, numbered from the
// oldest. A chain without a feed has none.
func feedContent(ctx context.Context, st store.Store, chainID uint64) (entries, error) {
	file, found, err := Reader(st).Read(ctx, files.FeedKey(chainID))
	if err != nil {
		return nil, fmt.Errorf("verify: read the feed of chain %d: %w", chainID, err)
	}

	out := make(entries, 256)
	if !found {
		return out, nil
	}

	var feed splitspb.Feed
	if err := files.Decode(files.KindFeed, file, &feed); err != nil {
		return nil, fmt.Errorf("verify: feed of chain %d: %w", chainID, err)
	}

	var next uint64

	add := func(lines []*splitspb.FeedLine, tokens []*splitspb.Token) {
		// A file lists the newest line first.
		for i := len(lines) - 1; i >= 0; i-- {
			line := lines[i]
			if line.GetLine().GetDetailAt() != nil {
				line, _ = proto.Clone(line).(*splitspb.FeedLine)
				line.Line = unplaced(line.GetLine())
			}

			out["line "+number(next)] = Text(line, tableOf(tokens))
			next++
		}
	}

	for n := uint32(0); n < feed.GetChunks(); n++ {
		var chunk splitspb.FeedChunk
		if err := readFile(ctx, st, files.KindFeedChunk, files.FeedChunkKey(chainID, n), &chunk); err != nil {
			return nil, err
		}

		add(chunk.GetLines(), chunk.GetTokens())
	}

	add(feed.GetLines(), feed.GetTokens())

	return out, nil
}

// Contracts returns the followed contracts of a chain as its catalog lists
// them; chunks is the number of files the chain's cursor names.
func Contracts(ctx context.Context, st store.Store, chainID uint64, chunks uint32) ([]*splitspb.Contract, error) {
	var out []*splitspb.Contract

	for n := uint32(0); n < chunks; n++ {
		var chunk splitspb.ContractsChunk
		if err := readFile(ctx, st, files.KindContracts, files.ContractsKey(chainID, n), &chunk); err != nil {
			return nil, err
		}

		out = append(out, chunk.GetContracts()...)
	}

	return out, nil
}

// Tokens returns what the catalog of a chain knows about tokens.
func Tokens(ctx context.Context, st store.Store, chainID uint64, chunks uint32) ([]*splitspb.Token, error) {
	var out []*splitspb.Token

	for n := uint32(0); n < chunks; n++ {
		var chunk splitspb.TokensChunk
		if err := readFile(ctx, st, files.KindTokens, files.TokensKey(chainID, n), &chunk); err != nil {
			return nil, err
		}

		out = append(out, chunk.GetTokens()...)
	}

	return out, nil
}

// contractsContent returns the followed contracts of a chain by address. A
// later entry for an address replaces an earlier one.
func contractsContent(ctx context.Context, st store.Store, chainID uint64, chunks uint32) (entries, error) {
	contracts, err := Contracts(ctx, st, chainID, chunks)
	if err != nil {
		return nil, err
	}

	out := make(entries, len(contracts))
	for _, contract := range contracts {
		out[HexAddr(contract.GetAddress())] = Text(contract, nil)
	}

	return out, nil
}

// tokensContent returns what a chain's catalog knows about tokens, by
// address.
func tokensContent(ctx context.Context, st store.Store, chainID uint64, chunks uint32) (entries, error) {
	tokens, err := Tokens(ctx, st, chainID, chunks)
	if err != nil {
		return nil, err
	}

	out := make(entries, len(tokens))
	for _, token := range tokens {
		out[HexAddr(token.GetAddress())] = Text(token, nil)
	}

	return out, nil
}
