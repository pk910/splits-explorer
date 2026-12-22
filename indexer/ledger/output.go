package ledger

import (
	"context"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// Files returns every file that has to be written or removed for the
// changes made since the account was loaded, each one whole; nothing if
// nothing changed. A file above the hard limit of its kind is an error that
// names its key and size.
//
// The details of new events go into packs, and the lines are told where;
// the packs are the caller's to write. With no packs each detail is a file
// of its own among those returned, which is how an import from the dump
// stores them.
//
// After Files the account stands as if it had been loaded from what it
// returned, and can be changed further.
func (a *Account) Files(ctx context.Context, source TokenSource, packs *DetailPacks) ([]Output, error) {
	if !a.dirty {
		return nil, nil
	}

	// First of all: the lines are copied into the files below.
	details, err := a.detailFiles(ctx, source, packs)
	if err != nil {
		return nil, err
	}

	if err := a.settleRelations(ctx); err != nil {
		return nil, err
	}

	// What the head shows of the members depends on which totals it shows,
	// so a change of either needs all members.
	members := a.members.dirty || (a.totals.dirty && (a.members.entries > 0 || a.members.pages > 0))
	if members {
		if err := a.loadMembers(ctx); err != nil {
			return nil, err
		}
	}

	out, err := a.totalsFiles(ctx, source)
	if err != nil {
		return nil, err
	}

	a.totals.dirty = false

	table := newFileTable(&a.table)
	head := &splitspb.Head{Account: a.info}

	if a.contract != nil {
		contract := clone(a.contract)
		contractRefs(contract, table.ref)
		setContract(head, contract)
	}

	if a.totals.count > 0 {
		head.Totals = &splitspb.Totals{Count: a.totals.count, Pages: a.totals.pages}

		for _, total := range a.headTotals() {
			copied := clone(total)
			table.ref(&copied.Token)
			head.Totals.Rows = append(head.Totals.Rows, copied)
		}
	}

	rows := a.members.rows[:min(len(a.members.rows), HeadMembers)]

	if members {
		shown := make(map[uint32]bool, len(head.GetTotals().GetRows()))
		for _, total := range a.headTotals() {
			shown[total.GetToken()] = true
		}

		var partial bool

		rows, partial = a.headMembers(shown)

		pages, err := a.membersFiles(ctx, source, partial)
		if err != nil {
			return nil, err
		}

		out = append(out, pages...)
		a.members.dirty = false
	}

	if a.members.entries > 0 {
		head.Members = &splitspb.Members{
			Count: a.members.count, Pages: a.members.pages, Entries: a.members.entries,
			TotalShare: a.members.total,
		}

		for _, member := range rows {
			copied := clone(member)
			memberRefs(copied, table.ref)
			head.Members.Rows = append(head.Members.Rows, copied)
		}
	}

	chunks, err := a.relationsFiles()
	if err != nil {
		return nil, err
	}

	out = append(out, chunks...)

	if a.relations.count > 0 {
		head.Relations = &splitspb.Relations{
			Count: a.relations.count, Chunks: a.relations.chunks, Rows: reversed(a.relations.head),
		}
	}

	if a.activity.next > 0 {
		head.Activity = &splitspb.Activity{Next: a.activity.next, Chunks: a.activity.chunks}

		for i := len(a.activity.lines) - 1; i >= 0; i-- {
			copied := clone(a.activity.lines[i])
			lineRefs(copied, table.ref)
			head.Activity.Lines = append(head.Activity.Lines, copied)
		}
	}

	log, err := a.activityFiles(ctx, source)
	if err != nil {
		return nil, err
	}

	out = append(append(out, log...), details...)

	tokens, err := table.tokens(ctx, source)
	if err != nil {
		return nil, err
	}

	head.Tokens = tokens
	key := files.HeadKey(a.chain, a.address)

	body, err := files.Encode(files.KindHead, key, head)
	if err != nil {
		return nil, err
	}

	a.dirty = false
	a.exists = true
	a.relations.headDirty = false

	return append(out, Output{Key: key, Kind: files.KindHead, Body: body}), nil
}
