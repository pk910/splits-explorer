package protocol

import (
	"context"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// Event id prefixes of the subgraph (helpers.ts and the mapping files).
const (
	prefixSetSplit             = "sse"
	prefixAdded                = "add"
	prefixRemoved              = "rem"
	prefixReceive              = "rec"
	prefixDistribute           = "d"
	prefixDistribution         = "de"
	prefixToken                = "t"
	prefixWithdrawal           = "we"
	prefixControlTransfer      = "ct"
	prefixFromUser             = "fu"
	prefixToUser               = "tu"
	prefixWalletExecCall       = "wece"
	prefixOwnershipTransferred = "ote"
	prefixDistributionPaused   = "dpe"
	prefixDistributeFeeUpdated = "dfe"
	prefixWithdrawConfigUpdate = "wwce"
	prefixNonceInvalidation    = "wnie"
	prefixOperatorSet          = "wose"
	prefixApproval             = "wae"
	prefixWarehouseTransfer    = "wte"
	prefixWarehouseWithdraw    = "wwe"
	prefixReceivedTransfer     = "wrte"
)

// idSeparator joins the parts of an id (helpers.ts ID_SEPARATOR).
const idSeparator = "-"

// jointID is createJointId of helpers.ts.
func jointID(parts ...string) string {
	return strings.Join(parts, idSeparator)
}

// hexAddress is Address.toHexString(): "0x" and lowercase hex.
func hexAddress(address []byte) string {
	return "0x" + hex.EncodeToString(address)
}

// pair is one named value of an event.
type pair struct {
	key, value string
}

// pendingEvent is an AccountEvent entity a handler has saved while its log
// is being processed. The subgraph links events by id; the id is what a
// second save of the same entity replaces.
type pendingEvent struct {
	id string
	// upstreamID is the subgraph's upstreamEventId, or "".
	upstreamID string
	event      *activity.Event
}

// setData is encodeDataJSON of helpers.ts: the named values of the event.
// Like the original it leaves out names whose value is empty.
func (e *pendingEvent) setData(pairs ...pair) {
	e.event.Data = make(map[string]string, len(pairs))

	for _, p := range pairs {
		if p.value != "" {
			e.event.Data[p.key] = p.value
		}
	}
}

// eventSet collects the events of one log. The subgraph saves each event as
// an entity of its own and links them by id; a line needs its event with
// everything linked to it (who was paid by a distribution, what a recipient
// received from which one). So handlers save into this set and the lines
// are written once the handler is done.
//
// All upstream references the mappings make stay within one log.
type eventSet struct {
	order []*pendingEvent
	byID  map[string]*pendingEvent
}

// save stores an event under its id. Saving an id a second time replaces the
// first event, as saving an entity does; the event keeps its first position.
func (s *eventSet) save(e *pendingEvent) {
	if s.byID == nil {
		s.byID = make(map[string]*pendingEvent, 8)
	}

	if previous, ok := s.byID[e.id]; ok {
		*previous = *e

		return
	}

	s.byID[e.id] = e
	s.order = append(s.order, e)
}

// lineResolver gives a line what it needs beyond its event: token positions
// in the table of the account the line is written for, and account types as
// the batch's accounts have them now.
type lineResolver struct {
	ctx     context.Context //nolint:containedctx // lives for one call of activity.Line
	run     *logRun
	account *ledger.Account
	failure error
}

var _ activity.Resolver = (*lineResolver)(nil)

func (l *lineResolver) Token(address []byte) uint32 { return l.account.Token(address) }

func (l *lineResolver) AccountType(address []byte) splitspb.AccountType {
	if len(address) != addressSize || l.failure != nil {
		return splitspb.AccountType_ACCOUNT_TYPE_UNSPECIFIED
	}

	named, err := l.run.account(l.ctx, address)
	if err != nil {
		l.failure = err

		return splitspb.AccountType_ACCOUNT_TYPE_UNSPECIFIED
	}

	return named.Type()
}

// writtenLine is a line of the log's events with the account it goes to.
type writtenLine struct {
	line   *splitspb.Line
	detail *splitspb.Detail
}

// flush links the collected events and appends the line of each event that
// has one to the log of the address the event stands under. An event that
// names an upstream event becomes one of that event's children; children
// are kept in the order of their ids.
//
// The lines one log gives an address are appended in the order of
// activity.Less, so that the log of an address is the same wherever its
// lines come from.
func (s *eventSet) flush(ctx context.Context, r *logRun) error {
	ordered := append([]*pendingEvent(nil), s.order...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].id < ordered[j].id })

	for _, e := range ordered {
		e.event.Upstream, e.event.Children = nil, nil
	}

	for _, e := range ordered {
		if upstream, ok := s.byID[e.upstreamID]; ok && e.upstreamID != "" {
			e.event.Upstream = upstream.event
			upstream.event.Children = append(upstream.event.Children, e.event)
		}
	}

	lines := make(map[string][]writtenLine, len(ordered))
	accounts := make([]*ledger.Account, 0, len(ordered))

	for _, e := range ordered {
		if _, ok := activity.KindOf(e.event.Type); !ok {
			continue
		}

		account, err := r.account(ctx, e.event.Account)
		if err != nil {
			return fmt.Errorf("protocol: event %s: %w", e.id, err)
		}

		// A line is written only where the page of that kind of account
		// lists it; the type is the one the address has at this log.
		if !activity.Shown(account.Type(), e.event.Type) {
			continue
		}

		resolver := &lineResolver{ctx: ctx, run: r, account: account}

		line, detail, err := activity.Line(e.event, resolver)
		if err == nil {
			err = resolver.failure
		}

		if err != nil {
			return fmt.Errorf("protocol: event %s: %w", e.id, err)
		}

		key := string(account.Address())
		if _, known := lines[key]; !known {
			accounts = append(accounts, account)
		}

		lines[key] = append(lines[key], writtenLine{line: line, detail: detail})
	}

	batch := r.txn.Batch()

	for _, account := range accounts {
		written := lines[string(account.Address())]

		sort.SliceStable(written, func(i, j int) bool {
			return activity.Less(written[i].line, written[j].line)
		})

		for _, entry := range written {
			if _, err := account.Append(ctx, entry.line, entry.detail); err != nil {
				return fmt.Errorf("protocol: log of %s: %w", hexAddress(account.Address()), err)
			}

			batch.lines = append(batch.lines, FeedLine{Account: account, Line: entry.line})
		}
	}

	return nil
}
