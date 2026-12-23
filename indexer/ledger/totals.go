package ledger

import (
	"bytes"
	"context"
	"sort"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// totals are the sums of the address per token. The head holds the most
// recently changed; when there are more than fit, t/ files hold all of
// them, ordered by token address.
type totals struct {
	count, pages uint32
	// rows by token address: all of them once loaded, the head's before.
	rows   map[string]*splitspb.Total
	loaded bool
	dirty  bool
	// stored are the t/ files as they were read.
	stored map[uint32][]byte
}

func (a *Account) loadTotals(ctx context.Context) error {
	if a.totals.loaded {
		return nil
	}

	a.totals.stored = make(map[uint32][]byte, a.totals.pages)

	for n := uint32(0); n < a.totals.pages; n++ {
		var page splitspb.TotalsPage

		file, err := a.read(ctx, files.KindTotalsPage, files.TotalsPageKey(a.chain, a.address, n), &page)
		if err != nil {
			return err
		}

		a.totals.stored[n] = file
		mapping := a.table.adopt(page.GetTokens())

		for _, total := range page.GetRows() {
			if err := translate(mapping, &total.Token); err != nil {
				return err
			}

			a.totals.rows[string(a.table.address(total.GetToken()))] = total
		}
	}

	a.totals.loaded = true

	return nil
}

// Total returns the sums of the address in a token, or nil. The message
// must not be changed.
func (a *Account) Total(ctx context.Context, token []byte) (*splitspb.Total, error) {
	if row := a.totals.rows[string(token)]; row != nil {
		return row, nil
	}

	if err := a.loadTotals(ctx); err != nil {
		return nil, err
	}

	return a.totals.rows[string(token)], nil
}

// Totals returns every total of the address, ordered by token address. The
// messages must not be changed.
func (a *Account) Totals(ctx context.Context) ([]*splitspb.Total, error) {
	if err := a.loadTotals(ctx); err != nil {
		return nil, err
	}

	return a.totalsByToken(), nil
}

// UpdateTotal changes the sums of the address in a token. change gets the
// stored total, or an empty one; block is the block of the change. A change
// that alters nothing is not one.
func (a *Account) UpdateTotal(
	ctx context.Context,
	token []byte,
	block uint64,
	change func(total *splitspb.Total),
) error {
	if err := a.loadTotals(ctx); err != nil {
		return err
	}

	position := a.table.position(token)
	row := a.totals.rows[string(token)]
	created := row == nil

	if created {
		row = &splitspb.Total{Token: position}
	}

	before := clone(row)

	change(row)

	row.Token = position
	row.ChangedBlock = before.GetChangedBlock()
	row.Hinted = before.GetHinted()

	if !created && proto.Equal(before, row) {
		return nil
	}

	// An event has involved the token: it is no longer listed on a
	// visitor's word alone.
	row.Hinted = false

	row.ChangedBlock = max(row.GetChangedBlock(), block)
	a.totals.rows[string(token)] = row
	a.totals.count = uint32(len(a.totals.rows))
	a.totals.dirty = true
	a.dirty = true

	return nil
}

// HintedTotalsMax is the number of tokens an address may have listed on
// visitors' reports alone.
const HintedTotalsMax = 50

// HintToken lists a token for the address that no event of the address has
// involved: a visitor reported that the address holds it, and a balance was
// read at block. The total has no sums and says that it was hinted. It
// reports false, and changes nothing, if the token is listed already or
// the address has as many hinted tokens as it may.
func (a *Account) HintToken(ctx context.Context, token []byte, block uint64) (bool, error) {
	if err := a.loadTotals(ctx); err != nil {
		return false, err
	}

	if a.totals.rows[string(token)] != nil {
		return false, nil
	}

	hinted := 0

	for _, row := range a.totals.rows {
		if row.GetHinted() {
			hinted++
		}
	}

	if hinted >= HintedTotalsMax {
		return false, nil
	}

	a.totals.rows[string(token)] = &splitspb.Total{
		Token: a.table.position(token), ChangedBlock: block, Hinted: true,
	}
	a.totals.count = uint32(len(a.totals.rows))
	a.totals.dirty = true
	a.dirty = true

	return true, nil
}

// DropHintedTotals takes back the listing of tokens that were listed for
// the address on a visitor's report alone: every hinted total whose token
// drop names. Totals an event has touched stay whatever drop says. It
// returns the tokens taken back.
func (a *Account) DropHintedTotals(ctx context.Context, drop func(token []byte) bool) ([][]byte, error) {
	if err := a.loadTotals(ctx); err != nil {
		return nil, err
	}

	var dropped [][]byte

	for address, row := range a.totals.rows {
		if row.GetHinted() && drop([]byte(address)) {
			dropped = append(dropped, []byte(address))
		}
	}

	if len(dropped) == 0 {
		return nil, nil
	}

	sort.Slice(dropped, func(i, j int) bool { return bytes.Compare(dropped[i], dropped[j]) < 0 })

	for _, address := range dropped {
		delete(a.totals.rows, string(address))
	}

	a.totals.count = uint32(len(a.totals.rows))
	a.totals.dirty = true
	a.dirty = true

	return dropped, nil
}

func (a *Account) totalsByToken() []*splitspb.Total {
	rows := make([]*splitspb.Total, 0, len(a.totals.rows))
	for _, row := range a.totals.rows {
		rows = append(rows, row)
	}

	sort.Slice(rows, func(i, j int) bool {
		return bytes.Compare(a.table.address(rows[i].GetToken()), a.table.address(rows[j].GetToken())) < 0
	})

	return rows
}

// headTotals returns the rows of the head: the most recently changed first,
// ties by token address.
func (a *Account) headTotals() []*splitspb.Total {
	rows := a.totalsByToken()

	sort.SliceStable(rows, func(i, j int) bool {
		return rows[i].GetChangedBlock() > rows[j].GetChangedBlock()
	})

	if len(rows) > HeadTotals {
		rows = rows[:HeadTotals]
	}

	return rows
}

// totalsFiles returns the t/ files that changed.
func (a *Account) totalsFiles(ctx context.Context, source TokenSource) ([]Output, error) {
	if !a.totals.dirty {
		return nil, nil
	}

	var (
		out   []Output
		rows  = a.totalsByToken()
		pages uint32
	)

	if len(rows) > HeadTotals {
		pages = uint32((len(rows) + TotalsPerPage - 1) / TotalsPerPage)
	}

	for n := uint32(0); n < pages; n++ {
		table := newFileTable(&a.table)
		page := &splitspb.TotalsPage{}

		for _, row := range rows[n*TotalsPerPage : min(int(n+1)*TotalsPerPage, len(rows))] {
			copied := clone(row)
			table.ref(&copied.Token)
			page.Rows = append(page.Rows, copied)
		}

		tokens, err := table.tokens(ctx, source)
		if err != nil {
			return nil, err
		}

		page.Tokens = tokens
		key := files.TotalsPageKey(a.chain, a.address, n)

		body, err := files.Encode(files.KindTotalsPage, key, page)
		if err != nil {
			return nil, err
		}

		if !bytes.Equal(body, a.totals.stored[n]) {
			out = append(out, Output{Key: key, Kind: files.KindTotalsPage, Body: body})
		}
	}

	// Pages that the totals no longer fill.
	for n := pages; n < a.totals.pages; n++ {
		out = append(out, Output{
			Key: files.TotalsPageKey(a.chain, a.address, n), Kind: files.KindTotalsPage, Remove: true,
		})
	}

	a.totals.pages = pages

	return out, nil
}
