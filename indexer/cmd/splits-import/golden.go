package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"golang.org/x/sync/errgroup"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/store"
	"github.com/pk910/splits-explorer/indexer/verify"
)

// goldenListFiles is the number of numbered files exported from the start
// of a list; the last file of the list is exported as well.
const goldenListFiles = 3

// newGoldenCommand exports files of a store as fixtures for other readers
// of the format.
func newGoldenCommand(log *logrus.Logger) *cobra.Command {
	var (
		configPath string
		chainName  string
		outDir     string
	)

	cmd := &cobra.Command{
		Use:   "golden",
		Short: "Export files of a store as golden files: each as stored, with its message as JSON",
		Long: "Chooses, on one chain of the store, a head of every contract type, of an oracle of " +
			"every kind and of a user, and the fewest addresses that between them have every " +
			"kind of numbered file, and writes them below --out together with the chain's feed, " +
			"the feed over all chains and the status. A file with key K is written as K.obj, " +
			"the way the folder store keeps it, with the JSON form of its message as K.json " +
			"and a README that lists every file. What was below --out before is removed.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()

			cfg, err := loadConfig(configPath)
			if err != nil {
				return err
			}

			info, err := chain.ByName(chainName)
			if err != nil {
				return err
			}

			st, err := cfg.OpenStore(ctx, log)
			if err != nil {
				return err
			}

			export := &golden{log: log, st: st, out: outDir, info: info}

			return export.run(ctx)
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "configuration file")
	cmd.Flags().StringVar(&chainName, "chain", "", "chain to take the files from, by its indexer name")
	cmd.Flags().StringVar(&outDir, "out", "testdata/golden", "directory to write to")

	_ = cmd.MarkFlagRequired("chain")

	return cmd
}

// golden is one export.
type golden struct {
	log  logrus.FieldLogger
	st   store.Store
	out  string
	info chain.Info

	// listed are the exported files with what each is, for the README.
	listed []goldenFile
	// done are the keys that were exported.
	done map[string]bool
	// absent names what the chain has none of.
	absent []string
}

type goldenFile struct {
	key  string
	what string
}

// stableJSON renders a message as JSON whose bytes depend on the message
// alone: protojson varies its white space, so its output is laid out again.
func stableJSON(message proto.Message) ([]byte, error) {
	encoded, err := protojson.Marshal(message)
	if err != nil {
		return nil, fmt.Errorf("encode as JSON: %w", err)
	}

	var out bytes.Buffer
	if err := json.Indent(&out, encoded, "", "  "); err != nil {
		return nil, fmt.Errorf("encode as JSON: %w", err)
	}

	out.WriteByte('\n')

	return out.Bytes(), nil
}

func (g *golden) write(name string, data []byte) error {
	path := filepath.Join(g.out, filepath.FromSlash(name))

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("write golden file: %w", err)
	}

	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write golden file: %w", err)
	}

	return nil
}

// export writes one file of the store as it is stored and, for a file with
// a message, the message as JSON. A key that was exported is not exported
// again.
func (g *golden) export(ctx context.Context, key string, kind files.Kind, message proto.Message, what string) error {
	if g.done[key] {
		return nil
	}

	data, _, err := g.st.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("export %s: %w", key, err)
	}

	if err := g.write(key+".obj", data); err != nil {
		return err
	}

	if message != nil {
		if err := files.Decode(kind, data, message); err != nil {
			return fmt.Errorf("export %s: %w", key, err)
		}

		rendered, err := stableJSON(message)
		if err != nil {
			return fmt.Errorf("export %s: %w", key, err)
		}

		if err := g.write(key+".json", rendered); err != nil {
			return err
		}
	}

	g.done[key] = true
	g.listed = append(g.listed, goldenFile{key: key, what: what})

	return nil
}

// head reads the head of an address; nil if it has none.
func (g *golden) head(ctx context.Context, address []byte) (*splitspb.Head, error) {
	data, _, err := g.st.Get(ctx, files.HeadKey(g.info.ID, address))
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil //nolint:nilnil // an address without files
	}

	if err != nil {
		return nil, fmt.Errorf("read the head of %x: %w", address, err)
	}

	head := &splitspb.Head{}
	if err := files.Decode(files.KindHead, data, head); err != nil {
		return nil, fmt.Errorf("head of %x: %w", address, err)
	}

	return head, nil
}

func (g *golden) exportHead(ctx context.Context, address []byte, what string) error {
	return g.export(ctx, files.HeadKey(g.info.ID, address), files.KindHead, &splitspb.Head{}, what)
}

func (g *golden) run(ctx context.Context) error {
	g.done = make(map[string]bool, 64)

	cursor, err := verify.ReadCursor(ctx, g.st, g.info.ID)
	if err != nil {
		return err
	}

	for _, name := range []string{"v1", "README.md"} {
		if err := os.RemoveAll(filepath.Join(g.out, name)); err != nil {
			return fmt.Errorf("remove the earlier golden files: %w", err)
		}
	}

	contracts, err := verify.Contracts(ctx, g.st, g.info.ID, cursor.Catalog.ContractChunks)
	if err != nil {
		return err
	}

	if err := g.exportTypes(ctx, contracts); err != nil {
		return err
	}

	if err := g.exportLists(ctx); err != nil {
		return err
	}

	if err := g.exportFeeds(ctx); err != nil {
		return err
	}

	if err := g.export(ctx, files.StatusKey, 0, nil, "the status of all chains (JSON as stored)"); err != nil {
		return err
	}

	return g.write("README.md", g.readme(cursor.Block))
}

// The account types a head is exported of, in the order of the README.
var goldenTypes = []splitspb.AccountType{
	splitspb.AccountType_ACCOUNT_TYPE_SPLIT, splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
	splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1, splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2,
	splitspb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT, splitspb.AccountType_ACCOUNT_TYPE_WATERFALL,
	splitspb.AccountType_ACCOUNT_TYPE_VESTING, splitspb.AccountType_ACCOUNT_TYPE_SWAPPER,
	splitspb.AccountType_ACCOUNT_TYPE_PASS_THROUGH_WALLET,
}

func typeName(kind splitspb.AccountType) string {
	return strings.ToLower(strings.TrimPrefix(kind.String(), "ACCOUNT_TYPE_"))
}

func kindName(kind splitspb.OracleKind) string {
	return strings.ToLower(strings.TrimPrefix(kind.String(), "ORACLE_KIND_"))
}

// exportTypes exports the head of the oldest contract of every type that
// has settings, of an oracle of every kind, and of a user that is a member
// of the first split.
func (g *golden) exportTypes(ctx context.Context, contracts []*splitspb.Contract) error {
	var user []byte

	for _, kind := range goldenTypes {
		found := false

		for _, contract := range contracts {
			if contract.GetType() != kind {
				continue
			}

			head, err := g.head(ctx, contract.GetAddress())
			if err != nil {
				return err
			}

			if head.GetContract() == nil {
				continue
			}

			if err := g.exportHead(ctx, contract.GetAddress(), "head of a contract of type "+typeName(kind)); err != nil {
				return err
			}

			for _, member := range head.GetMembers().GetRows() {
				if user == nil && member.GetType() == splitspb.AccountType_ACCOUNT_TYPE_USER {
					user = member.GetAddress()
				}
			}

			found = true

			break
		}

		if !found {
			g.absent = append(g.absent, "a contract of type "+typeName(kind))
		}
	}

	if user != nil {
		if err := g.exportHead(ctx, user, "head of a user, a member of the first split"); err != nil {
			return err
		}
	} else {
		g.absent = append(g.absent, "a user among the members of the exported splits")
	}

	return g.exportOracles(ctx, contracts)
}

// exportOracles exports the head of an oracle of every kind. Oracles of a
// factory are followed contracts; an unknown one is found through a swapper
// that names it.
func (g *golden) exportOracles(ctx context.Context, contracts []*splitspb.Contract) error {
	exported := make(map[splitspb.OracleKind]bool, 3)

	take := func(address []byte) error {
		head, err := g.head(ctx, address)
		if err != nil {
			return err
		}

		kind := head.GetOracle().GetKind()
		if kind == splitspb.OracleKind_ORACLE_KIND_UNSPECIFIED || exported[kind] {
			return nil
		}

		exported[kind] = true

		return g.exportHead(ctx, address, "head of an oracle of kind "+kindName(kind))
	}

	for _, contract := range contracts {
		if contract.GetOracle() != splitspb.OracleKind_ORACLE_KIND_UNSPECIFIED {
			if err := take(contract.GetAddress()); err != nil {
				return err
			}
		}
	}

	for _, contract := range contracts {
		if exported[splitspb.OracleKind_ORACLE_KIND_UNKNOWN] {
			break
		}

		if contract.GetType() != splitspb.AccountType_ACCOUNT_TYPE_SWAPPER {
			continue
		}

		head, err := g.head(ctx, contract.GetAddress())
		if err != nil {
			return err
		}

		if oracle := head.GetSwapper().GetOracle(); len(oracle) > 0 {
			if err := take(oracle); err != nil {
				return err
			}
		}
	}

	for _, kind := range []splitspb.OracleKind{
		splitspb.OracleKind_ORACLE_KIND_UNISWAP_V3_TWAP, splitspb.OracleKind_ORACLE_KIND_CHAINLINK,
		splitspb.OracleKind_ORACLE_KIND_UNKNOWN,
	} {
		if !exported[kind] {
			g.absent = append(g.absent, "an oracle of kind "+kindName(kind))
		}
	}

	return nil
}

// The lists of an address that continue in numbered files.
const (
	listActivity = 1 << iota
	listDetails
	listMembers
	listRelations
	listTotals

	listAll = listActivity | listDetails | listMembers | listRelations | listTotals
)

var listNames = []struct {
	bit  int
	name string
}{
	{listActivity, "activity chunks (e/, ei)"}, {listDetails, "details (d/)"},
	{listMembers, "members pages (m/)"}, {listRelations, "relations chunks (r/)"},
	{listTotals, "totals pages (t/)"},
}

// candidate is an address with the lists it has numbered files of.
type candidate struct {
	address []byte
	lists   int
	// files is the number of its numbered files apart from details: the
	// fewer, the smaller the fixture.
	files uint32
}

func listsOf(head *splitspb.Head) (lists int, count uint32) {
	if head.GetActivity().GetChunks() > 0 {
		lists |= listActivity
	}

	for _, line := range head.GetActivity().GetLines() {
		if line.GetDetail() {
			lists |= listDetails
		}
	}

	if head.GetMembers().GetPages() > 0 {
		lists |= listMembers
	}

	if head.GetRelations().GetChunks() > 0 {
		lists |= listRelations
	}

	if head.GetTotals().GetPages() > 0 {
		lists |= listTotals
	}

	count = head.GetActivity().GetChunks() + head.GetMembers().GetPages() +
		head.GetRelations().GetChunks() + head.GetTotals().GetPages()

	return lists, count
}

// better reports whether a is the better choice of two candidates that add
// the same lists: the one with fewer files, then the lower address.
func better(a, b *candidate) bool {
	if a.files != b.files {
		return a.files < b.files
	}

	return bytes.Compare(a.address, b.address) < 0
}

// exportLists finds the fewest addresses that between them have every kind
// of numbered file and exports their heads and files.
func (g *golden) exportLists(ctx context.Context) error {
	var addresses [][]byte

	err := verify.Addresses(ctx, g.st, g.info.ID, "", func(address []byte) error {
		addresses = append(addresses, address)

		return nil
	})
	if err != nil {
		return err
	}

	// The best candidate for every combination of lists.
	var (
		mu   sync.Mutex
		best = make(map[int]*candidate, listAll)
	)

	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(32)

	for _, address := range addresses {
		group.Go(func() error {
			head, err := g.head(groupCtx, address)
			if err != nil {
				return err
			}

			lists, count := listsOf(head)
			if lists == 0 {
				return nil
			}

			found := &candidate{address: address, lists: lists, files: count}

			mu.Lock()
			defer mu.Unlock()

			if held := best[lists]; held == nil || better(found, held) {
				best[lists] = found
			}

			return nil
		})
	}

	if err := group.Wait(); err != nil {
		return err
	}

	missing := listAll

	for missing != 0 {
		var chosen *candidate

		gain := 0

		for _, found := range best {
			adds := popCount(found.lists & missing)
			if adds > gain || (adds == gain && adds > 0 && better(found, chosen)) {
				chosen, gain = found, adds
			}
		}

		if chosen == nil {
			break
		}

		missing &^= chosen.lists

		if err := g.exportAddress(ctx, chosen.address); err != nil {
			return err
		}
	}

	for _, list := range listNames {
		if missing&list.bit != 0 {
			g.absent = append(g.absent, "an address with "+list.name)
		}
	}

	return nil
}

func popCount(bits int) int {
	count := 0
	for ; bits != 0; bits &= bits - 1 {
		count++
	}

	return count
}

// chosenNumbers returns which of the files 0 to count-1 of a list are
// exported: the first ones and the last.
func chosenNumbers(count uint32) []uint32 {
	out := make([]uint32, 0, goldenListFiles+1)

	for n := uint32(0); n < count && n < goldenListFiles; n++ {
		out = append(out, n)
	}

	if count > goldenListFiles {
		out = append(out, count-1)
	}

	return out
}

// exportAddress exports the head of an address and the numbered files of
// its lists.
func (g *golden) exportAddress(ctx context.Context, address []byte) error {
	head, err := g.head(ctx, address)
	if err != nil {
		return err
	}

	chainID := g.info.ID
	kind := typeName(head.GetAccount().GetType())

	if err := g.exportHead(ctx, address, "head of an address with numbered files (type "+kind+")"); err != nil {
		return err
	}

	chunks := head.GetActivity().GetChunks()

	for _, n := range chosenNumbers(chunks) {
		what := fmt.Sprintf("activity chunk %d of %d of that address", n, chunks)
		if err := g.export(ctx, files.ActivityChunkKey(chainID, address, n), files.KindActivityChunk,
			&splitspb.ActivityChunk{}, what); err != nil {
			return err
		}
	}

	if chunks > 0 {
		if err := g.export(ctx, files.ActivityIndexKey(chainID, address), files.KindActivityIndex,
			&splitspb.ActivityIndex{}, "index of the activity chunks of that address"); err != nil {
			return err
		}
	}

	if err := g.exportDetails(ctx, address); err != nil {
		return err
	}

	pages := head.GetMembers().GetPages()

	for _, n := range chosenNumbers(pages) {
		what := fmt.Sprintf("members page %d of %d of that address", n, pages)
		if err := g.export(ctx, files.MembersPageKey(chainID, address, n), files.KindMembersPage,
			&splitspb.MembersPage{}, what); err != nil {
			return err
		}
	}

	chunks = head.GetRelations().GetChunks()

	for _, n := range chosenNumbers(chunks) {
		what := fmt.Sprintf("relations chunk %d of %d of that address", n, chunks)
		if err := g.export(ctx, files.RelationsChunkKey(chainID, address, n), files.KindRelationsChunk,
			&splitspb.RelationsChunk{}, what); err != nil {
			return err
		}
	}

	pages = head.GetTotals().GetPages()

	for _, n := range chosenNumbers(pages) {
		what := fmt.Sprintf("totals page %d of %d of that address", n, pages)
		if err := g.export(ctx, files.TotalsPageKey(chainID, address, n), files.KindTotalsPage,
			&splitspb.TotalsPage{}, what); err != nil {
			return err
		}
	}

	return nil
}

// exportDetails exports the first and the last details of an address. The
// details are numbered like the events they belong to, with gaps.
func (g *golden) exportDetails(ctx context.Context, address []byte) error {
	prefix := strings.TrimSuffix(files.DetailKey(g.info.ID, address, 0), "0")

	var numbers []uint64

	err := g.st.List(ctx, prefix, func(key string) error {
		if seq, err := strconv.ParseUint(strings.TrimPrefix(key, prefix), 10, 64); err == nil {
			numbers = append(numbers, seq)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("list the details of %x: %w", address, err)
	}

	sort.Slice(numbers, func(i, j int) bool { return numbers[i] < numbers[j] })

	for _, position := range chosenNumbers(uint32(len(numbers))) {
		seq := numbers[position]
		what := fmt.Sprintf("detail of event %d of that address (%d details)", seq, len(numbers))

		if err := g.export(ctx, files.DetailKey(g.info.ID, address, seq), files.KindDetail,
			&splitspb.Detail{}, what); err != nil {
			return err
		}
	}

	return nil
}

// exportFeeds exports the feed of the chain with chunks of it, and the feed
// over all chains.
func (g *golden) exportFeeds(ctx context.Context) error {
	feed := &splitspb.Feed{}

	err := g.export(ctx, files.FeedKey(g.info.ID), files.KindFeed, feed, "feed of chain "+g.info.Name)
	if err != nil {
		return err
	}

	if feed.GetChunks() == 0 {
		g.absent = append(g.absent, "a chunk of the chain's feed")
	}

	for _, n := range chosenNumbers(feed.GetChunks()) {
		what := fmt.Sprintf("chunk %d of %d of that feed", n, feed.GetChunks())
		if err := g.export(ctx, files.FeedChunkKey(g.info.ID, n), files.KindFeedChunk,
			&splitspb.FeedChunk{}, what); err != nil {
			return err
		}
	}

	return g.export(ctx, files.GlobalFeedKey, files.KindFeed, &splitspb.Feed{}, "feed over all chains")
}

// readme lists the exported files.
func (g *golden) readme(block uint64) []byte {
	var out bytes.Buffer

	fmt.Fprintf(&out, "# Golden files\n\n")
	fmt.Fprintf(&out, "Files of a store in the format of `docs/format.md`, taken from chain %s (%d) at block %d\n",
		g.info.Name, g.info.ID, block)
	fmt.Fprintf(&out, "with `splits-import golden --chain %s`. A file with key `K` is `K.obj`, exactly as it is\n",
		g.info.Name)
	fmt.Fprintf(&out, "stored, so this directory can be read as a folder store. `K.json` is the message of the\n")
	fmt.Fprintf(&out, "file in the JSON form of Protocol Buffers: field names in lower camel case, bytes in\n")
	fmt.Fprintf(&out, "base64, 64-bit numbers as strings, fields with their default value left out.\n\n")
	fmt.Fprintf(&out, "Of a list with many numbered files the first %d and the last are here; the head still\n",
		goldenListFiles)
	fmt.Fprintf(&out, "names all of them.\n\n")
	fmt.Fprintf(&out, "| File | What it is |\n|---|---|\n")

	for _, file := range g.listed {
		fmt.Fprintf(&out, "| `%s` | %s |\n", file.key, file.what)
	}

	if len(g.absent) > 0 {
		fmt.Fprintf(&out, "\nThe chain has none of these:\n\n")

		for _, what := range g.absent {
			fmt.Fprintf(&out, "- %s\n", what)
		}
	}

	return out.Bytes()
}
