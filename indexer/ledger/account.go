// Package ledger keeps the files of one address: the head with its slices
// of totals, members, relations and activity, the numbered files those
// lists continue in, and the details of events.
//
// An Account is loaded from its head. The numbered files are read only when
// a change needs them. Changes are made in memory; Files returns every file
// that has to be written for them, each one whole.
package ledger

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// Reader reads files of the store. found is false for a key that has no
// file.
type Reader interface {
	Read(ctx context.Context, key string) (file []byte, found bool, err error)
}

// How much of each list the head holds, and how the rest is cut into files.
const (
	// HeadTotals is the number of totals in the head, the most recently
	// changed ones. TotalsPerPage is the number of totals in a t/ file.
	HeadTotals    = 50
	TotalsPerPage = 500

	// HeadMembers is the number of members in the head, those with the
	// largest shares. A m/ file is closed when it holds MembersPerPage
	// entries or MembersPageBytes of encoded entries.
	HeadMembers      = 10
	MembersPerPage   = 250
	MembersPageBytes = 48 * files.KiB

	// HeadRelations is the number of relations in the head, the newest.
	// RelationsPerChunk is the number of relations in an r/ file.
	HeadRelations     = 25
	RelationsPerChunk = 500

	// When the head holds more than HeadLinesMax lines or HeadLinesBytes of
	// encoded lines, the oldest are moved to the open chunk so that
	// HeadLinesKept remain. A chunk is full at ChunkLines lines or
	// ChunkBytes.
	HeadLinesMax   = 64
	HeadLinesBytes = 8 * files.KiB
	HeadLinesKept  = 25
	ChunkLines     = 250
	ChunkBytes     = 32 * files.KiB
)

// ErrCorrupt is returned when the files of an address contradict each other.
var ErrCorrupt = errors.New("ledger: files of an address are inconsistent")

// Output is one file to write or remove.
type Output struct {
	Key  string
	Kind files.Kind
	// Body is the complete file.
	Body []byte
	// Sealed: the file is full and never written again.
	Sealed bool
	// Remove: the file no longer exists.
	Remove bool
}

// Account is the files of one address while they are worked on. It is used
// by one goroutine.
type Account struct {
	chain   uint64
	address []byte
	reader  Reader

	// exists: the address had a head when it was loaded. dirty: the head
	// has to be written.
	exists bool
	dirty  bool

	info     *splitspb.Account
	contract proto.Message
	table    tokenTable

	totals     totals
	members    members
	relations  relations
	activity   activity
	typeBefore splitspb.AccountType
}

// New returns the account of an address that has no files.
func New(chain uint64, address []byte, reader Reader) *Account {
	return &Account{
		chain:   chain,
		address: append([]byte(nil), address...),
		reader:  reader,
		totals:  totals{loaded: true, rows: map[string]*splitspb.Total{}},
		members: members{loaded: true},
	}
}

// Load reads the head of an address. An address without a head gives an
// empty account.
func Load(ctx context.Context, reader Reader, chain uint64, address []byte) (*Account, error) {
	account := New(chain, address, reader)

	file, found, err := reader.Read(ctx, files.HeadKey(chain, address))
	if err != nil {
		return nil, fmt.Errorf("ledger: read head of %x: %w", address, err)
	}

	if !found {
		return account, nil
	}

	var head splitspb.Head
	if err := files.Decode(files.KindHead, file, &head); err != nil {
		return nil, fmt.Errorf("ledger: head of %x: %w", address, err)
	}

	if err := account.adoptHead(&head); err != nil {
		return nil, fmt.Errorf("%w: head of %x", err, address)
	}

	account.exists = true

	return account, nil
}

func contractOf(head *splitspb.Head) proto.Message {
	switch settings := head.GetContract().(type) {
	case *splitspb.Head_Split:
		return settings.Split
	case *splitspb.Head_LiquidSplit:
		return settings.LiquidSplit
	case *splitspb.Head_Waterfall:
		return settings.Waterfall
	case *splitspb.Head_Vesting:
		return settings.Vesting
	case *splitspb.Head_Swapper:
		return settings.Swapper
	case *splitspb.Head_PassThroughWallet:
		return settings.PassThroughWallet
	case *splitspb.Head_Oracle:
		return settings.Oracle
	default:
		return nil
	}
}

func setContract(head *splitspb.Head, contract proto.Message) {
	switch settings := contract.(type) {
	case *splitspb.Split:
		head.Contract = &splitspb.Head_Split{Split: settings}
	case *splitspb.LiquidSplit:
		head.Contract = &splitspb.Head_LiquidSplit{LiquidSplit: settings}
	case *splitspb.Waterfall:
		head.Contract = &splitspb.Head_Waterfall{Waterfall: settings}
	case *splitspb.Vesting:
		head.Contract = &splitspb.Head_Vesting{Vesting: settings}
	case *splitspb.Swapper:
		head.Contract = &splitspb.Head_Swapper{Swapper: settings}
	case *splitspb.PassThroughWallet:
		head.Contract = &splitspb.Head_PassThroughWallet{PassThroughWallet: settings}
	case *splitspb.Oracle:
		head.Contract = &splitspb.Head_Oracle{Oracle: settings}
	}
}

// adoptHead takes the parts of a head that was read, with every token
// position translated into the account's table.
func (a *Account) adoptHead(head *splitspb.Head) error {
	mapping := a.table.adopt(head.GetTokens())

	var failure error

	visit := translating(mapping, &failure)

	a.info = head.GetAccount()
	a.typeBefore = a.info.GetType()
	a.contract = contractOf(head)
	contractRefs(a.contract, visit)

	a.totals = totals{
		count: head.GetTotals().GetCount(),
		pages: head.GetTotals().GetPages(),
		rows:  make(map[string]*splitspb.Total, len(head.GetTotals().GetRows())),
	}

	for _, total := range head.GetTotals().GetRows() {
		visit(&total.Token)

		if failure == nil {
			a.totals.rows[string(a.table.address(total.GetToken()))] = total
		}
	}

	a.totals.loaded = a.totals.pages == 0

	a.members = members{
		count:   head.GetMembers().GetCount(),
		pages:   head.GetMembers().GetPages(),
		entries: head.GetMembers().GetEntries(),
		total:   head.GetMembers().GetTotalShare(),
	}

	a.members.rows = head.GetMembers().GetRows()
	a.members.loaded = a.members.pages == 0

	for _, member := range a.members.rows {
		memberRefs(member, visit)
	}

	a.relations = relations{
		count:  head.GetRelations().GetCount(),
		chunks: head.GetRelations().GetChunks(),
		head:   reversed(head.GetRelations().GetRows()),
	}

	a.activity = activity{
		next:   head.GetActivity().GetNext(),
		chunks: head.GetActivity().GetChunks(),
		lines:  reversed(head.GetActivity().GetLines()),
	}

	for _, line := range a.activity.lines {
		lineRefs(line, visit)
		a.activity.bytes += lineSize(line)
	}

	return failure
}

// reversed returns the rows in the opposite order. Files list the newest
// first; in memory the oldest stands first so that new rows are appended.
func reversed[T any](rows []T) []T {
	out := make([]T, len(rows))
	for i, row := range rows {
		out[len(rows)-1-i] = row
	}

	return out
}

// Chain returns the chain id.
func (a *Account) Chain() uint64 { return a.chain }

// Address returns the address.
func (a *Account) Address() []byte { return a.address }

// Exists reports whether the address had a head when it was loaded.
func (a *Account) Exists() bool { return a.exists }

// Dirty reports whether anything changed since the account was loaded.
func (a *Account) Dirty() bool { return a.dirty }

// Info returns the account part of the head, nil for an address that is
// only known through its roles or its log.
func (a *Account) Info() *splitspb.Account { return a.info }

// Type returns the account type; unspecified without an account part.
func (a *Account) Type() splitspb.AccountType { return a.info.GetType() }

// TypeBefore returns the account type the address had when it was loaded.
func (a *Account) TypeBefore() splitspb.AccountType { return a.typeBefore }

// SetInfo sets the account part of the head.
func (a *Account) SetInfo(info *splitspb.Account) {
	if proto.Equal(a.info, info) {
		return
	}

	a.info = info
	a.dirty = true
}

// Contract returns the settings of the contract: one of the settings
// messages of splitspb, or nil. Token fields hold positions of this
// account's table (Token, TokenAddress). The message must not be changed;
// SetContract replaces it.
func (a *Account) Contract() proto.Message { return a.contract }

// SetContract replaces the settings of the contract. Token fields must
// hold positions obtained from Token.
func (a *Account) SetContract(contract proto.Message) {
	if a.contract != nil && contract != nil && proto.Equal(a.contract, contract) {
		return
	}

	a.contract = contract
	a.dirty = true
}

// Split returns the settings of a split, or nil.
func (a *Account) Split() *splitspb.Split {
	settings, _ := a.contract.(*splitspb.Split)

	return settings
}

// LiquidSplit returns the settings of a liquid split, or nil.
func (a *Account) LiquidSplit() *splitspb.LiquidSplit {
	settings, _ := a.contract.(*splitspb.LiquidSplit)

	return settings
}

// Waterfall returns the settings of a waterfall, or nil.
func (a *Account) Waterfall() *splitspb.Waterfall {
	settings, _ := a.contract.(*splitspb.Waterfall)

	return settings
}

// Vesting returns the settings of a vesting module, or nil.
func (a *Account) Vesting() *splitspb.Vesting {
	settings, _ := a.contract.(*splitspb.Vesting)

	return settings
}

// Swapper returns the settings of a swapper, or nil.
func (a *Account) Swapper() *splitspb.Swapper {
	settings, _ := a.contract.(*splitspb.Swapper)

	return settings
}

// PassThroughWallet returns the settings of a pass-through wallet, or nil.
func (a *Account) PassThroughWallet() *splitspb.PassThroughWallet {
	settings, _ := a.contract.(*splitspb.PassThroughWallet)

	return settings
}

// Oracle returns the settings of an oracle, or nil.
func (a *Account) Oracle() *splitspb.Oracle {
	settings, _ := a.contract.(*splitspb.Oracle)

	return settings
}

// Token returns the position of a token in the account's table, adding it
// if it is new. Every token field of a message given to the account holds
// such a position.
func (a *Account) Token(address []byte) uint32 { return a.table.position(address) }

// TokenAddress returns the token at a position of the account's table.
func (a *Account) TokenAddress(position uint32) []byte { return a.table.address(position) }

// read reads and decodes one of the numbered files of the address and
// returns the file as it is stored.
func (a *Account) read(ctx context.Context, kind files.Kind, key string, message proto.Message) ([]byte, error) {
	file, found, err := a.reader.Read(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("ledger: read %s: %w", key, err)
	}

	if !found {
		return nil, fmt.Errorf("%w: %s is missing", ErrCorrupt, key)
	}

	if err := files.Decode(kind, file, message); err != nil {
		return nil, fmt.Errorf("ledger: %s: %w", key, err)
	}

	return file, nil
}
