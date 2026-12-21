package protocol

import (
	"context"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/spxpb"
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

// pair is one key of an event's data object.
type pair struct {
	key, value string
}

// encodeData is encodeDataJSON of helpers.ts: a flat JSON object of strings
// in insertion order, without spaces. Like the original it leaves out keys
// whose value is empty.
func encodeData(pairs ...pair) string {
	var out strings.Builder

	out.WriteByte('{')

	first := true

	for _, p := range pairs {
		if p.value == "" {
			continue
		}

		if !first {
			out.WriteByte(',')
		}

		first = false

		writeJSONString(&out, p.key)
		out.WriteByte(':')
		writeJSONString(&out, p.value)
	}

	out.WriteByte('}')

	return out.String()
}

func writeJSONString(out *strings.Builder, s string) {
	const hexDigits = "0123456789abcdef"

	out.WriteByte('"')

	for i := 0; i < len(s); i++ {
		c := s[i]

		switch {
		case c == '"' || c == '\\':
			out.WriteByte('\\')
			out.WriteByte(c)
		case c < 0x20:
			out.WriteString("\\u00")
			out.WriteByte(hexDigits[c>>4])
			out.WriteByte(hexDigits[c&0x0f])
		default:
			out.WriteByte(c)
		}
	}

	out.WriteByte('"')
}

// pendingEvent is an AccountEvent entity a handler has saved while its log
// is being processed.
type pendingEvent struct {
	id string
	// account is the address whose file the event belongs to.
	account []byte
	// upstreamID is the subgraph's upstreamEventId, or "".
	upstreamID string
	event      *spxpb.Event
}

// eventSet collects the events of one log. The subgraph saves each event as
// an entity of its own and links them by id; the store wants every event
// complete when it is emitted (the upstream copy inside a derived event, the
// children inside their upstream event). So handlers save into this set and
// the set is written out once the handler is done.
//
// All upstream references the mappings in scope make stay within one log.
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

// embeddedCopy returns the copy of an event that is stored inside another
// one: with its account, without an upstream event and children of its own.
// The copy of an upstream event keeps the id of its own upstream event, a
// child copy does not (the importer does the same).
func embeddedCopy(e *pendingEvent, asUpstream bool) (*spxpb.Event, error) {
	clone, ok := proto.Clone(e.event).(*spxpb.Event)
	if !ok {
		return nil, fmt.Errorf("protocol: event %s: clone has the wrong type", e.id)
	}

	clone.UpstreamEvent = nil
	clone.UpstreamRawId = ""
	clone.Children = nil
	clone.Account = append([]byte(nil), e.account...)

	if asUpstream {
		clone.UpstreamRawId = e.upstreamID
	}

	return clone, nil
}

// flush links the collected events and appends them to their accounts'
// files, following the event policy: dropped types are
// neither emitted nor embedded, embedded-only types appear only as children
// of their upstream event. An embedded-only event whose upstream event is
// not stored becomes an entry of its own, as in the importer.
//
// All events of a log share timestamp and log index, so they are emitted in
// the order of their ids: the importer orders an account's events by
// (timestamp, log index, id).
func (s *eventSet) flush(ctx context.Context, txn Txn) error {
	policy := txn.Policy()

	stored := func(id string) (*pendingEvent, bool) {
		e, ok := s.byID[id]

		return e, ok && !policy.Dropped(e.event.GetType())
	}

	ordered := make([]*pendingEvent, 0, len(s.order))
	children := make(map[string][]*pendingEvent, len(s.order))

	for _, e := range s.order {
		if policy.Dropped(e.event.GetType()) {
			continue
		}

		// A derived event says what kind of account it derives from, as that
		// account is now, so that a line about the event needs no other
		// object. It is set before the copies below are made.
		if upstream := e.event.GetUpstreamAccount(); len(upstream) > 0 {
			file, err := txn.Account(ctx, upstream)
			if err != nil {
				return fmt.Errorf("protocol: event %s: %w", e.id, err)
			}

			e.event.UpstreamAccountType = file.State().Type()
		}

		ordered = append(ordered, e)

		if e.upstreamID != "" {
			children[e.upstreamID] = append(children[e.upstreamID], e)
		}
	}

	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].id < ordered[j].id })

	for _, e := range ordered {
		upstream, hasUpstream := stored(e.upstreamID)
		if hasUpstream && policy.EmbeddedOnly(e.event.GetType()) {
			continue
		}

		derived := children[e.id]
		sort.SliceStable(derived, func(i, j int) bool { return derived[i].id < derived[j].id })

		for _, child := range derived {
			clone, err := embeddedCopy(child, false)
			if err != nil {
				return err
			}

			e.event.Children = append(e.event.Children, clone)
		}

		switch {
		case hasUpstream:
			clone, err := embeddedCopy(upstream, true)
			if err != nil {
				return err
			}

			e.event.UpstreamEvent = clone
		case e.upstreamID != "":
			// The upstream event is not stored: keep its id.
			e.event.UpstreamRawId = e.upstreamID
		}

		file, err := txn.Account(ctx, e.account)
		if err != nil {
			return fmt.Errorf("protocol: event %s: %w", e.id, err)
		}

		if err := file.Emit(e.event); err != nil {
			return fmt.Errorf("protocol: event %s: %w", e.id, err)
		}
	}

	return nil
}
