package ledger

import (
	"bytes"
	"context"
	"math/big"
	"sort"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// members are the recipients of a split or the holders of a liquid split,
// and the addresses that once were and earned from the contract. The head
// holds those with the largest shares; when it cannot hold everything, m/
// files hold all of them.
type members struct {
	count, pages, entries uint32
	// total is the sum of the shares of the current members.
	total []byte
	// rows: all entries once loaded, the head's before.
	rows   []*splitspb.Member
	loaded bool
	dirty  bool
	// stored are the m/ files as they were read.
	stored map[uint32][]byte
}

func (a *Account) loadMembers(ctx context.Context) error {
	if a.members.loaded {
		return nil
	}

	a.members.rows = a.members.rows[:0]
	a.members.stored = make(map[uint32][]byte, a.members.pages)

	for n := uint32(0); n < a.members.pages; n++ {
		var page splitspb.MembersPage

		file, err := a.read(ctx, files.KindMembersPage, files.MembersPageKey(a.chain, a.address, n), &page)
		if err != nil {
			return err
		}

		a.members.stored[n] = file

		var failure error

		visit := translating(a.table.adopt(page.GetTokens()), &failure)

		for _, member := range page.GetRows() {
			memberRefs(member, visit)
			a.members.rows = append(a.members.rows, member)
		}

		if failure != nil {
			return failure
		}
	}

	a.members.loaded = true

	return nil
}

// Members returns every entry: the current members and the former ones
// that earned from the contract. The messages must not be changed.
func (a *Account) Members(ctx context.Context) ([]*splitspb.Member, error) {
	if err := a.loadMembers(ctx); err != nil {
		return nil, err
	}

	return a.members.rows, nil
}

// TotalShare returns the sum of the shares of the current members.
func (a *Account) TotalShare() []byte { return a.members.total }

// MemberCount returns the number of current members.
func (a *Account) MemberCount() uint32 { return a.members.count }

func (a *Account) membersChanged() {
	a.members.count = 0
	total := new(big.Int)

	for _, member := range a.members.rows {
		if !member.GetFormer() {
			a.members.count++
			total.Add(total, new(big.Int).SetBytes(member.GetShare()))
		}
	}

	a.members.total = total.Bytes()

	a.members.entries = uint32(len(a.members.rows))
	a.members.dirty = true
	a.dirty = true
}

// SetMembers replaces the current members. Each entry needs its address,
// type, share and index; what an address earned stays with it, and a member
// that is left out stays as a former member if it earned anything.
func (a *Account) SetMembers(ctx context.Context, current []*splitspb.Member) error {
	if err := a.loadMembers(ctx); err != nil {
		return err
	}

	earned := make(map[string][]*splitspb.TokenAmount, len(a.members.rows))
	for _, member := range a.members.rows {
		if len(member.GetEarned()) > 0 {
			earned[string(member.GetAddress())] = member.GetEarned()
		}
	}

	rows := make([]*splitspb.Member, 0, len(current))

	for _, member := range current {
		entry := &splitspb.Member{
			Address: member.GetAddress(), Type: member.GetType(),
			Share: member.GetShare(), Index: member.GetIndex(),
		}

		// An address that is listed twice has its earnings on the first
		// entry.
		entry.Earned = earned[string(member.GetAddress())]
		delete(earned, string(member.GetAddress()))

		rows = append(rows, entry)
	}

	for _, member := range a.members.rows {
		if kept, ok := earned[string(member.GetAddress())]; ok {
			rows = append(rows, &splitspb.Member{
				Address: member.GetAddress(), Type: member.GetType(), Earned: kept, Former: true,
			})

			delete(earned, string(member.GetAddress()))
		}
	}

	a.sortMembers(rows)

	if membersEqual(a.members.rows, rows) {
		return nil
	}

	a.members.rows = rows
	a.membersChanged()

	return nil
}

func membersEqual(a, b []*splitspb.Member) bool {
	if len(a) != len(b) {
		return false
	}

	for i := range a {
		if !proto.Equal(a[i], b[i]) {
			return false
		}
	}

	return true
}

// member returns the entry that carries the earnings of an address: the
// first one in the order of the list.
func (a *Account) member(address []byte) *splitspb.Member {
	for _, member := range a.members.rows {
		if bytes.Equal(member.GetAddress(), address) {
			return member
		}
	}

	return nil
}

// UpdateEarned changes what an address earned from the contract in a token.
// An address that is not a member gets an entry as a former member. change
// gets the stored amount, or an empty one.
func (a *Account) UpdateEarned(
	ctx context.Context,
	address, token []byte,
	addressType splitspb.AccountType,
	change func(amount *splitspb.TokenAmount),
) error {
	if err := a.loadMembers(ctx); err != nil {
		return err
	}

	position := a.table.position(token)
	entry := a.member(address)

	if entry == nil {
		entry = &splitspb.Member{Address: append([]byte(nil), address...), Type: addressType, Former: true}
		a.members.rows = append(a.members.rows, entry)
	}

	var amount *splitspb.TokenAmount

	for _, candidate := range entry.GetEarned() {
		if candidate.GetToken() == position {
			amount = candidate
		}
	}

	if amount == nil {
		amount = &splitspb.TokenAmount{Token: position}
		entry.Earned = append(entry.Earned, amount)
	}

	change(amount)

	amount.Token = position

	a.sortMembers(a.members.rows)
	a.membersChanged()

	return nil
}

// AddEarned adds to what an address earned from the contract in a token.
func (a *Account) AddEarned(
	ctx context.Context,
	address, token []byte,
	addressType splitspb.AccountType,
	delta *big.Int,
) error {
	return a.UpdateEarned(ctx, address, token, addressType, func(amount *splitspb.TokenAmount) {
		amount.Amount, amount.Negative = Add(amount.GetAmount(), amount.GetNegative(), delta)
	})
}

// SetMemberType sets the account type shown for an address in the list.
func (a *Account) SetMemberType(ctx context.Context, address []byte, addressType splitspb.AccountType) error {
	if err := a.loadMembers(ctx); err != nil {
		return err
	}

	changed := false

	for _, member := range a.members.rows {
		if bytes.Equal(member.GetAddress(), address) && member.GetType() != addressType {
			member.Type = addressType
			changed = true
		}
	}

	if changed {
		a.membersChanged()
	}

	return nil
}

// sortMembers orders entries: current members before former ones, the
// largest share first, then by address and position. Earned amounts are
// ordered by token address.
func (a *Account) sortMembers(rows []*splitspb.Member) {
	for _, member := range rows {
		earned := member.GetEarned()

		sort.SliceStable(earned, func(i, j int) bool {
			return bytes.Compare(a.table.address(earned[i].GetToken()), a.table.address(earned[j].GetToken())) < 0
		})
	}

	sort.SliceStable(rows, func(i, j int) bool {
		x, y := rows[i], rows[j]

		if x.GetFormer() != y.GetFormer() {
			return y.GetFormer()
		}

		if c := compareAmounts(x.GetShare(), y.GetShare()); c != 0 {
			return c > 0
		}

		if c := bytes.Compare(x.GetAddress(), y.GetAddress()); c != 0 {
			return c < 0
		}

		return x.GetIndex() < y.GetIndex()
	})
}

// headMembers returns the rows of the head and whether they leave anything
// out: entries beyond the first, or an earned amount in a token that is not
// among the head's totals.
func (a *Account) headMembers(shown map[uint32]bool) (rows []*splitspb.Member, partial bool) {
	partial = len(a.members.rows) > HeadMembers

	for _, member := range a.members.rows[:min(len(a.members.rows), HeadMembers)] {
		copied := clone(member)
		copied.Earned = copied.Earned[:0]

		for _, amount := range member.GetEarned() {
			if shown[amount.GetToken()] {
				copied.Earned = append(copied.Earned, clone(amount))
			} else {
				partial = true
			}
		}

		rows = append(rows, copied)
	}

	return rows, partial
}

// tokenEntryBytes is what an entry of a token table weighs, about: the
// address, a short symbol, the decimals and the framing.
const tokenEntryBytes = 36

// memberSize is the encoded size of an entry without its token positions,
// which differ from file to file.
func memberSize(member *splitspb.Member) int {
	size := proto.Size(member)

	for _, amount := range member.GetEarned() {
		size -= tokenFieldSize(amount.GetToken())
	}

	return size
}

// membersFiles returns the m/ files that changed or are no longer needed.
// partial says whether the head leaves anything out.
func (a *Account) membersFiles(ctx context.Context, source TokenSource, partial bool) ([]Output, error) {
	var (
		out   []Output
		pages uint32
		rows  = a.members.rows
	)

	for start := 0; partial && start < len(rows); pages++ {
		table := newFileTable(&a.table)
		page := &splitspb.MembersPage{}
		size := 0

		for start < len(rows) && len(page.Rows) < MembersPerPage {
			// A row costs its own bytes and an entry in the page's token
			// table for every token the page does not name yet.
			entry := memberSize(rows[start])

			for _, amount := range rows[start].GetEarned() {
				if _, named := table.positions[amount.GetToken()]; !named {
					entry += tokenEntryBytes
				}
			}

			if len(page.Rows) > 0 && size+entry > MembersPageBytes {
				break
			}

			copied := clone(rows[start])
			memberRefs(copied, table.ref)

			page.Rows = append(page.Rows, copied)
			size += entry
			start++
		}

		tokens, err := table.tokens(ctx, source)
		if err != nil {
			return nil, err
		}

		page.Tokens = tokens
		key := files.MembersPageKey(a.chain, a.address, pages)

		body, err := files.Encode(files.KindMembersPage, key, page)
		if err != nil {
			return nil, err
		}

		if !bytes.Equal(body, a.members.stored[pages]) {
			out = append(out, Output{Key: key, Kind: files.KindMembersPage, Body: body})
		}
	}

	for n := pages; n < a.members.pages; n++ {
		out = append(out, Output{
			Key: files.MembersPageKey(a.chain, a.address, n), Kind: files.KindMembersPage, Remove: true,
		})
	}

	a.members.pages = pages

	return out, nil
}
