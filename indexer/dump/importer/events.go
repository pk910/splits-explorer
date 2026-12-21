package importer

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/copies"
	"github.com/pk910/splits-explorer/indexer/feed"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// Reasons for event rows and their satellite rows that are not imported.
const (
	reasonEventDropped   = "event type is not stored (event policy)"
	reasonNoEventRow     = "event row is missing or not stored"
	reasonNoEventRef     = "row references no event"
	reasonBlockMismatch  = "block differs from the block of its event"
	reasonBadTransaction = "column transaction is not the transaction hash of the id"

	anomalyDuplicateEventID   = "event id occurs more than once"
	anomalyEmbedOnlyTopLevel  = "embedded-only event without stored upstream event kept as entry"
	anomalyUpstreamWithoutRow = "upstream copy without its event"
)

var marshal = proto.MarshalOptions{Deterministic: true}

// Tags of the first sort: a record under an id is either the event with that
// id or an event that names that id as its upstream event.
const (
	tagSelf  byte = 0
	tagChild byte = 1
)

// Kinds of the second sort: under an event's position there is the event
// itself and, if it derives from another event, a copy of that event.
const (
	kindBase     byte = 0
	kindUpstream byte = 1
	// kindPatch carries fields of an event that only its siblings know.
	kindPatch byte = 2
)

// eventSatellites are the rows of the three small tables that belong to
// events, keyed by event id.
type eventSatellites struct {
	calls        map[string][]satellite[*spxpb.Call]
	balances     map[string][]satellite[*spxpb.TokenValue]
	swapBalances map[string][]satellite[*spxpb.SwapDiversifierBalance]
	// swapByID finds a swap balance by its own row id, for the events that
	// refer to one.
	swapByID map[string]*spxpb.SwapDiversifierBalance
}

type satellite[T any] struct {
	value T
	block uint64
	used  bool
}

func (c *chainImport) loadSatellites(ctx context.Context) (*eventSatellites, error) {
	sat := &eventSatellites{
		calls:        make(map[string][]satellite[*spxpb.Call], 64),
		balances:     make(map[string][]satellite[*spxpb.TokenValue], 256),
		swapBalances: make(map[string][]satellite[*spxpb.SwapDiversifierBalance], 256),
		swapByID:     make(map[string]*spxpb.SwapDiversifierBalance, 256),
	}

	err := c.eachRow(ctx, "calls", func(f *fields, _ uint64) error {
		call := &spxpb.Call{To: f.bytea("to"), Data: f.bytea("data"), Value: f.amount("value")}
		block := f.uint(blockColumn)
		eventID := f.optText("event")

		if err := f.err(); err != nil {
			return err
		}

		if eventID == nil {
			return skipRow(reasonNoEventRef)
		}

		// The id is "{tx hash}-{to}-{position}". The transaction hash is
		// checked against the event when the call is attached.
		id := f.text("id")
		parts := strings.Split(id, "-")

		idx, idxErr := parseUint(parts[len(parts)-1])
		if len(parts) == 3 && idxErr == nil && idx <= 1<<32-1 && parts[1] == hexAddress(call.GetTo()) &&
			strings.HasPrefix(*eventID, "wece-"+parts[0]+"-") {
			call.Idx = uint32(idx)
		} else {
			call.RawId = id
		}

		sat.calls[*eventID] = append(sat.calls[*eventID], satellite[*spxpb.Call]{value: call, block: block})

		return nil
	})
	if err != nil {
		return nil, err
	}

	err = c.eachRow(ctx, "pass_through_funds_balances", func(f *fields, _ uint64) error {
		eventID := f.text("pass_through_funds_event")
		balance := &spxpb.TokenValue{Token: f.address("token"), Amount: f.amount("amount")}
		block := f.uint(blockColumn)

		if err := f.err(); err != nil {
			return err
		}

		if err := expectID(f, eventID, f.text("token")); err != nil {
			return err
		}

		sat.balances[eventID] = append(sat.balances[eventID],
			satellite[*spxpb.TokenValue]{value: balance, block: block})

		return nil
	})
	if err != nil {
		return nil, err
	}

	err = c.eachRow(ctx, "swap_diversifier_funds_balances", func(f *fields, _ uint64) error {
		eventID := f.text("owner_swap_diversifier_funds_event")
		balance := &spxpb.SwapDiversifierBalance{
			InputToken:   f.address("input_token"),
			InputAmount:  f.amount("input_amount"),
			OutputToken:  f.address("output_token"),
			OutputAmount: f.amount("output_amount"),
		}
		block := f.uint(blockColumn)

		if err := f.err(); err != nil {
			return err
		}

		// The id is "{event id}-{account}-{input token}-{output token}".
		id := f.text("id")
		rest, ok := strings.CutPrefix(id, eventID+"-")
		tail := "-" + f.text("input_token") + "-" + f.text("output_token")
		middle, hasTail := strings.CutSuffix(rest, tail)

		holder, addrErr := parseAddress(middle)
		if ok && hasTail && addrErr == nil {
			balance.Account = holder
		} else {
			balance.RawId = id
		}

		sat.swapBalances[eventID] = append(sat.swapBalances[eventID],
			satellite[*spxpb.SwapDiversifierBalance]{value: balance, block: block})
		sat.swapByID[id] = balance

		return nil
	})
	if err != nil {
		return nil, err
	}

	return sat, nil
}

// attach moves the satellite rows of an event into it.
func attach[T any](
	c *chainImport,
	table string,
	rows []satellite[T],
	event *spxpb.Event,
	add func(value T),
) {
	for i := range rows {
		rows[i].used = true

		if rows[i].block != event.GetBlock() {
			// The store has no place for a block of its own on these rows.
			c.report.skip(table, reasonBlockMismatch, 1)

			continue
		}

		add(rows[i].value)
	}
}

func countUnused[T any](c *chainImport, table string, rows map[string][]satellite[T]) {
	for _, list := range rows {
		for _, row := range list {
			if !row.used {
				c.report.skip(table, reasonNoEventRow, 1)
			}
		}
	}
}

// eventFromRow builds the event of one account_events row. The returned
// event has Account and UpstreamRawId set: both are needed while events are
// joined and are cleared where the final event does not carry them.
func (c *chainImport) eventFromRow(f *fields, lower uint64, sat *eventSatellites) (*spxpb.Event, error) {
	typeName := f.text("event_type")
	typ := spxpb.AccountEventTypeFromName(typeName)
	id := f.text("id")

	event := &spxpb.Event{
		Type:            typ,
		Block:           lower,
		Timestamp:       f.uint("timestamp"),
		LogIndex:        f.uint("log_index"),
		Account:         f.address("account"),
		UpstreamAccount: f.optAddress("upstream_account"),
	}

	upstream := f.optText("upstream_event_id")
	transaction := f.optText("transaction")
	data := f.optText("data")

	if err := f.err(); err != nil {
		return nil, err
	}

	if typ == spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_UNSPECIFIED {
		return nil, skipRow(reasonUnknownType)
	}

	if c.imp.cfg.Events.Dropped(typ) {
		return nil, skipRow(reasonEventDropped)
	}

	if !event.SetID(id) {
		c.report.EventIDFallbacks[spxpb.EventIDShape(id)]++
	}

	if transaction == nil {
		event.NoTransaction = len(event.GetTxHash()) > 0
	} else {
		hash, err := parseHash(*transaction)
		if err != nil {
			return nil, skipRow(reasonBadTransaction)
		}

		if len(event.GetTxHash()) == 0 {
			event.TxHash = hash
		} else if !bytes.Equal(hash, event.GetTxHash()) {
			event.TransactionOverride = hash
		}
	}

	if data != nil && !event.SetData(*data) {
		c.report.EventDataFallbacks++
	}

	if upstream != nil {
		event.UpstreamRawId = *upstream
	}

	if event.UpstreamAccount != nil {
		event.UpstreamAccountType = c.accountRecords[string(event.GetUpstreamAccount())].GetType()
	}

	attach(c, "calls", sat.calls[id], event, func(call *spxpb.Call) {
		event.Calls = append(event.Calls, call)
	})
	attach(c, "pass_through_funds_balances", sat.balances[id], event, func(b *spxpb.TokenValue) {
		event.Balances = append(event.Balances, b)
	})
	attach(c, "swap_diversifier_funds_balances", sat.swapBalances[id], event,
		func(b *spxpb.SwapDiversifierBalance) {
			event.SwapBalances = append(event.SwapBalances, b)
		})

	// The dump's row order within a block is arbitrary. These lists are
	// stored in the order the handlers produce them, so that a store built
	// from the dump and one built from the chain are the same.
	sort.SliceStable(event.Calls, func(i, j int) bool {
		return event.Calls[i].GetIdx() < event.Calls[j].GetIdx()
	})
	sort.SliceStable(event.Balances, func(i, j int) bool {
		return bytes.Compare(event.Balances[i].GetToken(), event.Balances[j].GetToken()) < 0
	})
	sort.SliceStable(event.SwapBalances, func(i, j int) bool {
		a, b := event.SwapBalances[i], event.SwapBalances[j]

		if c := bytes.Compare(a.GetAccount(), b.GetAccount()); c != 0 {
			return c < 0
		}

		if c := bytes.Compare(a.GetInputToken(), b.GetInputToken()); c != 0 {
			return c < 0
		}

		return bytes.Compare(a.GetOutputToken(), b.GetOutputToken()) < 0
	})

	// A receiveOwnerSwappedDiversifierFundsEvent names one swapped amount of
	// another account's event in its data. The old server looked that row up
	// by id; here a copy travels with the event.
	if typ == spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_OWNER_SWAPPED_DIVERSIFIER_FUNDS {
		if ref, ok := event.DataValue("swapDiversifierFundsBalance"); ok {
			if balance := sat.swapByID[ref]; balance != nil {
				event.SwapBalances = append(event.SwapBalances, balance)
			} else {
				c.report.anomaly("swap balance named by an event is missing")
			}
		}
	}

	return event, nil
}

func idSortKey(id string, tag byte) []byte {
	key := make([]byte, 0, len(id)+2)
	key = append(key, id...)

	return append(key, 0, tag)
}

func positionKey(event *spxpb.Event, id string, kind byte) []byte {
	key := make([]byte, 0, 36+len(id)+2)
	key = append(key, event.GetAccount()...)
	key = binary.BigEndian.AppendUint64(key, event.GetTimestamp())
	key = binary.BigEndian.AppendUint64(key, event.GetLogIndex())
	key = append(key, id...)

	return append(key, 0, kind)
}

// embedded returns the copy of an event that is stored inside another event:
// with its account, without its own upstream copy and children.
func embedded(event *spxpb.Event, keepUpstreamID bool) *spxpb.Event {
	out, ok := proto.Clone(event).(*spxpb.Event)
	if !ok {
		return event
	}

	out.UpstreamEvent = nil
	out.Children = nil

	if !keepUpstreamID {
		out.UpstreamRawId = ""
	}

	return out
}

// counterpartTypes pairs the event types whose events name each other's
// account as the other party.
var counterpartTypes = map[spxpb.AccountEventType]spxpb.AccountEventType{
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_FROM_USER_CONTROL_TRANSFER: spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_TO_USER_CONTROL_TRANSFER,
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_TO_USER_CONTROL_TRANSFER:   spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_FROM_USER_CONTROL_TRANSFER,
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_NFT_ADDED:                  spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_NFT_REMOVED,
	spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_NFT_REMOVED:                spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_NFT_ADDED,
}

// counterparty returns the account of the sibling that is the other party of
// an event, or nil if the event has none.
func counterparty(event *spxpb.Event, siblings []*spxpb.Event) []byte {
	want, ok := counterpartTypes[event.GetType()]
	if !ok {
		return nil
	}

	for _, sibling := range siblings {
		if sibling.GetType() == want {
			return sibling.GetAccount()
		}
	}

	return nil
}

// importEvents reads the chain's events, joins every event with the event it
// derives from and with the events derived from it, and hands the finished
// events to emit, grouped by account and ordered by (timestamp, log index,
// id) within an account.
//
// The join runs on disk: Base alone has 3.6 million events. The first sort
// brings each event together with its derived events (by id); the second
// brings each event together with the copy of its upstream event (by account
// and position).
func (c *chainImport) importEvents(
	ctx context.Context,
	emit func(address []byte, events [][]byte, activity copies.Activity) error,
) error {
	sat, err := c.loadSatellites(ctx)
	if err != nil {
		return err
	}

	policy := c.imp.cfg.Events
	byID := newSorter(c.dir, "events-by-id", c.imp.cfg.SortMemoryBytes)

	defer byID.Close()

	err = c.eachRow(ctx, "account_events", func(f *fields, lower uint64) error {
		event, err := c.eventFromRow(f, lower, sat)
		if err != nil {
			return err
		}

		encoded, err := marshal.Marshal(event)
		if err != nil {
			return fmt.Errorf("encode event: %w", err)
		}

		if !policy.EmbeddedOnly(event.GetType()) {
			contract, _ := c.reg.Contract(event.GetAccount())
			c.feed.add(feed.EntryOf(event.GetAccount(), contract.GetType(), event))
		}

		upstream := event.GetUpstreamRawId()

		// An embedded-only event exists only inside its upstream event. One
		// that names no upstream event has nowhere to go and stays an entry.
		if !policy.EmbeddedOnly(event.GetType()) || upstream == "" {
			if upstream == "" && policy.EmbeddedOnly(event.GetType()) {
				c.report.anomaly(anomalyEmbedOnlyTopLevel)
			}

			if err := byID.Add(idSortKey(event.ID(), tagSelf), encoded); err != nil {
				return err
			}
		}

		if upstream != "" {
			return byID.Add(idSortKey(upstream, tagChild), encoded)
		}

		return nil
	})
	if err != nil {
		return err
	}

	countUnused(c, "calls", sat.calls)
	countUnused(c, "pass_through_funds_balances", sat.balances)
	countUnused(c, "swap_diversifier_funds_balances", sat.swapBalances)

	byPosition := newSorter(c.dir, "events-by-position", c.imp.cfg.SortMemoryBytes)

	defer byPosition.Close()

	if err := c.joinByID(ctx, byID, byPosition); err != nil {
		return err
	}

	return c.joinByPosition(ctx, byPosition, emit)
}

// joinByID walks the first sort. Per id it sees the event with that id (if
// stored) followed by the events derived from it.
func (c *chainImport) joinByID(ctx context.Context, byID, byPosition *sorter) error {
	policy := c.imp.cfg.Events

	var (
		groupID  string
		selves   []*spxpb.Event
		children []*spxpb.Event
	)

	flush := func() error {
		if len(selves) == 0 && len(children) == 0 {
			return nil
		}

		defer func() {
			selves = selves[:0]
			children = children[:0]
		}()

		if len(selves) > 1 {
			c.report.Anomalies[anomalyDuplicateEventID] += int64(len(selves) - 1)
		}

		if len(selves) == 0 {
			// The upstream event is not stored. Embedded-only events would
			// vanish with it, so they become entries of their own; the
			// others already are entries and keep the upstream id as text.
			for _, child := range children {
				c.report.MissingUpstream[child.GetType().SubgraphName()]++

				if !policy.EmbeddedOnly(child.GetType()) {
					continue
				}

				c.report.anomaly(anomalyEmbedOnlyTopLevel)

				if err := c.addPosition(byPosition, child, kindBase, child); err != nil {
					return err
				}
			}

			return nil
		}

		parent := selves[0]

		sort.SliceStable(children, func(i, j int) bool {
			if children[i].GetLogIndex() != children[j].GetLogIndex() {
				return children[i].GetLogIndex() < children[j].GetLogIndex()
			}

			return children[i].ID() < children[j].ID()
		})

		// Some derived events come in pairs that name each other's account:
		// the two sides of a control transfer, the two sides of an NFT
		// transfer. Each learns the other party here, where both are at hand.
		for _, child := range children {
			if party := counterparty(child, children); party != nil {
				child.Counterparty = party

				patch := &spxpb.Event{Counterparty: party}
				if err := c.addPosition(byPosition, child, kindPatch, patch); err != nil {
					return err
				}
			}
		}

		if len(children) > 0 {
			copyOfParent := embedded(parent, true)

			for _, child := range children {
				parent.Children = append(parent.Children, embedded(child, false))

				if policy.EmbeddedOnly(child.GetType()) {
					continue
				}

				if err := c.addPosition(byPosition, child, kindUpstream, copyOfParent); err != nil {
					return err
				}

				c.report.EmbeddedUpstreams++
			}

			c.report.EmbeddedChildren += int64(len(children))
			c.report.MaxChildren = max(c.report.MaxChildren, len(children))
		}

		for _, self := range selves {
			if err := c.addPosition(byPosition, self, kindBase, self); err != nil {
				return err
			}
		}

		return nil
	}

	count := 0

	err := byID.Iterate(func(key, value []byte) error {
		if count++; count%8192 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}

		if len(key) < 2 {
			return errors.New("importer: sort key is too short")
		}

		id, tag := string(key[:len(key)-2]), key[len(key)-1]

		if id != groupID {
			if err := flush(); err != nil {
				return err
			}

			groupID = id
		}

		event := &spxpb.Event{}
		if err := proto.Unmarshal(value, event); err != nil {
			return fmt.Errorf("importer: decode event: %w", err)
		}

		if tag == tagSelf {
			selves = append(selves, event)
		} else {
			children = append(children, event)
		}

		return nil
	})
	if err != nil {
		return err
	}

	return flush()
}

// addPosition adds payload to the second sort at the position of at.
func (c *chainImport) addPosition(byPosition *sorter, at *spxpb.Event, kind byte, payload *spxpb.Event) error {
	encoded, err := marshal.Marshal(payload)
	if err != nil {
		return fmt.Errorf("importer: encode event: %w", err)
	}

	return byPosition.Add(positionKey(at, at.ID(), kind), encoded)
}

// joinByPosition walks the second sort: per account, in order, each event
// followed by the copy of its upstream event if it has one.
func (c *chainImport) joinByPosition(
	ctx context.Context,
	byPosition *sorter,
	emit func(address []byte, events [][]byte, activity copies.Activity) error,
) error {
	var (
		account    []byte
		events     [][]byte
		activity   = make(copies.Activity, 4)
		pending    *spxpb.Event
		pendingKey []byte
	)

	finish := func() error {
		if pending == nil {
			return nil
		}

		// A top-level event belongs to the account whose object holds it.
		pending.Account = nil
		activity.Note(pending)

		if pending.GetUpstreamEvent() != nil {
			pending.UpstreamRawId = ""
		}

		encoded, err := marshal.Marshal(pending)
		if err != nil {
			return fmt.Errorf("importer: encode event: %w", err)
		}

		events = append(events, encoded)
		pending = nil
		c.report.Events++

		return nil
	}

	flushAccount := func() error {
		if err := finish(); err != nil {
			return err
		}

		if len(events) == 0 {
			return nil
		}

		out, seen := events, activity
		events, activity = nil, make(copies.Activity, 4)

		return emit(account, out, seen)
	}

	count := 0

	err := byPosition.Iterate(func(key, value []byte) error {
		if count++; count%8192 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}

		if len(key) < 38 {
			return errors.New("importer: sort key is too short")
		}

		address, position, kind := key[:20], key[:len(key)-1], key[len(key)-1]

		if !bytes.Equal(address, account) {
			if err := flushAccount(); err != nil {
				return err
			}

			account = append([]byte(nil), address...)
		}

		event := &spxpb.Event{}
		if err := proto.Unmarshal(value, event); err != nil {
			return fmt.Errorf("importer: decode event: %w", err)
		}

		if kind == kindBase {
			if err := finish(); err != nil {
				return err
			}

			pending = event
			pendingKey = append(pendingKey[:0], position...)

			return nil
		}

		if pending == nil || !bytes.Equal(position, pendingKey) {
			c.report.anomaly(anomalyUpstreamWithoutRow)

			return nil
		}

		if kind == kindPatch {
			pending.Counterparty = event.GetCounterparty()

			return nil
		}

		pending.UpstreamEvent = event

		return nil
	})
	if err != nil {
		return err
	}

	return flushAccount()
}
