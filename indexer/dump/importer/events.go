package importer

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/pk910/splits-explorer/indexer/activity"
)

// Reasons for event rows and their satellite rows that are not imported.
const (
	reasonNoLine         = "event type has no line"
	reasonNoEventRow     = "event row is missing"
	reasonNoEventRef     = "row references no event"
	reasonBlockMismatch  = "block differs from the block of its event"
	reasonBadTransaction = "the row names no transaction hash"
	reasonBadData        = "column data is not an object of strings"

	anomalyDuplicateEventID = "event id occurs more than once"
	anomalyMissingUpstream  = "event names an upstream event the dump does not have"
	anomalyMissingSwap      = "swap named by an event is missing"
	anomalyUpstreamAlone    = "upstream copy without its event"
)

// partOfUpstream are the types without a line of their own whose events the
// line of the event they derive from needs.
var partOfUpstream = map[activity.Type]bool{
	activity.TokenWithdrawal: true,
}

// knownWithoutLine are the types that are left out by design.
var knownWithoutLine = map[activity.Type]bool{
	activity.TokenWithdrawal:           true,
	activity.WarehouseTransfer:         true,
	activity.WarehouseReceivedTransfer: true,
	activity.WarehouseSentTransfer:     true,
}

// counterparts pairs the event types whose lines name the account of the
// other: the two sides of a control transfer and of an NFT transfer.
var counterparts = map[activity.Type]activity.Type{
	activity.FromUserControlTransfer: activity.ToUserControlTransfer,
	activity.ToUserControlTransfer:   activity.FromUserControlTransfer,
	activity.NFTAdded:                activity.NFTRemoved,
	activity.NFTRemoved:              activity.NFTAdded,
}

// record is an event on its way through the sorts, with the ids that link
// it to others.
type record struct {
	id       string
	upstream string
	event    activity.Event
}

// ---------------------------------------------------------------------------
// Encoding of records in the sort files
// ---------------------------------------------------------------------------

func putBytes(out, value []byte) []byte {
	out = binary.AppendUvarint(out, uint64(len(value)))

	return append(out, value...)
}

func putString(out []byte, value string) []byte {
	out = binary.AppendUvarint(out, uint64(len(value)))

	return append(out, value...)
}

// putEvent encodes an event with the events derived from it and the event
// it derives from.
func putEvent(out []byte, event *activity.Event) []byte {
	out = putString(out, string(event.Type))
	out = putBytes(out, event.Account)
	out = binary.AppendUvarint(out, event.Block)
	out = binary.AppendUvarint(out, event.Timestamp)
	out = putBytes(out, event.TxHash)
	out = binary.AppendUvarint(out, uint64(event.LogIndex))
	out = putBytes(out, event.UpstreamAccount)
	out = putBytes(out, event.Token)

	keys := make([]string, 0, len(event.Data))
	for key := range event.Data {
		keys = append(keys, key)
	}

	sort.Strings(keys)

	out = binary.AppendUvarint(out, uint64(len(keys)))
	for _, key := range keys {
		out = putString(out, key)
		out = putString(out, event.Data[key])
	}

	out = binary.AppendUvarint(out, uint64(len(event.Balances)))
	for i := range event.Balances {
		out = putBytes(out, event.Balances[i].Token)
		out = putBytes(out, event.Balances[i].Amount)
	}

	out = binary.AppendUvarint(out, uint64(len(event.Swaps)))
	for i := range event.Swaps {
		item := &event.Swaps[i]
		out = putBytes(out, item.Account)
		out = putBytes(out, item.InputToken)
		out = putBytes(out, item.InputAmount)
		out = putBytes(out, item.OutputToken)
		out = putBytes(out, item.OutputAmount)
	}

	out = binary.AppendUvarint(out, uint64(len(event.Calls)))
	for i := range event.Calls {
		out = putBytes(out, event.Calls[i].To)
		out = putBytes(out, event.Calls[i].Data)
		out = putBytes(out, event.Calls[i].Value)
	}

	out = binary.AppendUvarint(out, uint64(len(event.Children)))
	for _, derived := range event.Children {
		out = putEvent(out, derived)
	}

	if event.Upstream == nil {
		return append(out, 0)
	}

	return putEvent(append(out, 1), event.Upstream)
}

func putRecord(item *record) []byte {
	out := make([]byte, 0, 256)
	out = putString(out, item.id)
	out = putString(out, item.upstream)

	return putEvent(out, &item.event)
}

var errCutOff = errors.New("importer: sort record is cut off")

// decoder reads what the put functions wrote and remembers the first error.
type decoder struct {
	data []byte
	err  error
}

func (d *decoder) uvarint() uint64 {
	value, n := binary.Uvarint(d.data)
	if n <= 0 {
		d.err, d.data = errCutOff, nil

		return 0
	}

	d.data = d.data[n:]

	return value
}

// count reads a number of entries, each of which takes at least one byte.
func (d *decoder) count() int {
	n := d.uvarint()
	if n > uint64(len(d.data)) {
		d.err, d.data = errCutOff, nil

		return 0
	}

	return int(n)
}

func (d *decoder) bytes() []byte {
	n := d.count()
	if n == 0 {
		return nil
	}

	out := bytes.Clone(d.data[:n])
	d.data = d.data[n:]

	return out
}

func (d *decoder) string() string {
	n := d.count()
	out := string(d.data[:n])
	d.data = d.data[n:]

	return out
}

func (d *decoder) event() *activity.Event {
	event := &activity.Event{
		Type:      activity.Type(d.string()),
		Account:   d.bytes(),
		Block:     d.uvarint(),
		Timestamp: d.uvarint(),
		TxHash:    d.bytes(),
		LogIndex:  uint32(d.uvarint()),
	}
	event.UpstreamAccount = d.bytes()
	event.Token = d.bytes()

	if n := d.count(); n > 0 {
		event.Data = make(map[string]string, n)

		for range n {
			key := d.string()
			event.Data[key] = d.string()
		}
	}

	if n := d.count(); n > 0 {
		event.Balances = make([]activity.TokenValue, n)
		for i := range event.Balances {
			event.Balances[i] = activity.TokenValue{Token: d.bytes(), Amount: d.bytes()}
		}
	}

	if n := d.count(); n > 0 {
		event.Swaps = make([]activity.Swap, n)
		for i := range event.Swaps {
			event.Swaps[i] = activity.Swap{
				Account: d.bytes(), InputToken: d.bytes(), InputAmount: d.bytes(),
				OutputToken: d.bytes(), OutputAmount: d.bytes(),
			}
		}
	}

	if n := d.count(); n > 0 {
		event.Calls = make([]activity.Call, n)
		for i := range event.Calls {
			event.Calls[i] = activity.Call{To: d.bytes(), Data: d.bytes(), Value: d.bytes()}
		}
	}

	if n := d.count(); n > 0 {
		event.Children = make([]*activity.Event, 0, n)

		for range n {
			if d.err != nil {
				break
			}

			event.Children = append(event.Children, d.event())
		}
	}

	if len(d.data) == 0 {
		d.err = errCutOff

		return event
	}

	has := d.data[0]
	d.data = d.data[1:]

	if has == 1 && d.err == nil {
		event.Upstream = d.event()
	}

	return event
}

func readRecord(data []byte) (*record, error) {
	d := &decoder{data: data}
	item := &record{id: d.string(), upstream: d.string()}
	item.event = *d.event()

	if d.err != nil {
		return nil, d.err
	}

	return item, nil
}

// ---------------------------------------------------------------------------
// Rows
// ---------------------------------------------------------------------------

const txHashHexLen = 64

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}

	return true
}

// txHashOfID returns the transaction hash an event id holds. Ids have the
// shape "{prefix}-0x{64 hex}-{log index}{suffix}".
func txHashOfID(id string) []byte {
	for from := 0; ; {
		pos := strings.Index(id[from:], "-0x")
		if pos < 0 {
			return nil
		}

		pos += from
		from = pos + 1

		start := pos + 3
		end := start + txHashHexLen

		if pos == 0 || end >= len(id) || id[end] != '-' || !isLowerHex(id[start:end]) {
			continue
		}

		hash, err := hex.DecodeString(id[start:end])
		if err != nil {
			continue
		}

		return hash
	}
}

// parseData reads the data column: a JSON object whose values are strings.
func parseData(raw string) (map[string]string, error) {
	var data map[string]string
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return nil, err
	}

	return data, nil
}

// satellites are the rows of the three small tables that belong to events,
// keyed by event id.
type satellites struct {
	calls    map[string][]satellite[indexedCall]
	balances map[string][]satellite[activity.TokenValue]
	swaps    map[string][]satellite[activity.Swap]
	// swapByID finds a swap by its own row id, for the events that name one.
	swapByID map[string]activity.Swap
}

type indexedCall struct {
	call  activity.Call
	index uint64
}

type satellite[T any] struct {
	value T
	block uint64
	used  bool
}

func (c *chainImport) loadSatellites(ctx context.Context) (*satellites, error) {
	sat := &satellites{
		calls:    make(map[string][]satellite[indexedCall], 64),
		balances: make(map[string][]satellite[activity.TokenValue], 256),
		swaps:    make(map[string][]satellite[activity.Swap], 256),
		swapByID: make(map[string]activity.Swap, 256),
	}

	err := c.eachRow(ctx, "calls", func(f *fields, _ span) error {
		call := activity.Call{To: f.bytea("to"), Data: f.bytea("data"), Value: f.amount("value")}
		block := f.uint(blockColumn)
		eventID := f.optText("event")

		if err := f.err(); err != nil {
			return err
		}

		if eventID == nil {
			return skipRow(reasonNoEventRef)
		}

		// The id is "{tx hash}-{to}-{position}".
		parts := strings.Split(f.text("id"), "-")

		index, err := parseUint(parts[len(parts)-1])
		if err != nil {
			return skipRow(reasonBadID)
		}

		sat.calls[*eventID] = append(sat.calls[*eventID],
			satellite[indexedCall]{value: indexedCall{call: call, index: index}, block: block})

		return nil
	})
	if err != nil {
		return nil, err
	}

	err = c.eachRow(ctx, "pass_through_funds_balances", func(f *fields, _ span) error {
		eventID := f.text("pass_through_funds_event")
		balance := activity.TokenValue{Token: f.address("token"), Amount: f.amount("amount")}
		block := f.uint(blockColumn)

		if err := f.err(); err != nil {
			return err
		}

		if err := expectID(f, eventID, f.text("token")); err != nil {
			return err
		}

		sat.balances[eventID] = append(sat.balances[eventID],
			satellite[activity.TokenValue]{value: balance, block: block})

		return nil
	})
	if err != nil {
		return nil, err
	}

	err = c.eachRow(ctx, "swap_diversifier_funds_balances", func(f *fields, _ span) error {
		eventID := f.text("owner_swap_diversifier_funds_event")
		row := activity.Swap{
			InputToken: f.address("input_token"), InputAmount: f.amount("input_amount"),
			OutputToken: f.address("output_token"), OutputAmount: f.amount("output_amount"),
		}
		block := f.uint(blockColumn)

		if err := f.err(); err != nil {
			return err
		}

		// The id is "{event id}-{account}-{input token}-{output token}".
		id := f.text("id")
		rest, ok := strings.CutPrefix(id, eventID+"-")
		middle, hasTail := strings.CutSuffix(rest, "-"+f.text("input_token")+"-"+f.text("output_token"))

		account, err := parseAddress(middle)
		if !ok || !hasTail || err != nil {
			return skipRow(reasonBadID)
		}

		row.Account = account

		sat.swaps[eventID] = append(sat.swaps[eventID], satellite[activity.Swap]{value: row, block: block})
		sat.swapByID[id] = row

		return nil
	})
	if err != nil {
		return nil, err
	}

	return sat, nil
}

// attach hands the satellite rows of an event to add.
func attach[T any](c *chainImport, table string, rows []satellite[T], block uint64, add func(value T)) {
	for i := range rows {
		rows[i].used = true

		if rows[i].block != block {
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

// eventFromRow builds the event of one account_events row.
func (c *chainImport) eventFromRow(f *fields, lower uint64, sat *satellites) (*record, error) {
	id := f.text("id")
	item := &record{id: id, event: activity.Event{
		Type:            activity.Type(f.text("event_type")),
		Account:         f.address("account"),
		Block:           lower,
		Timestamp:       f.uint("timestamp"),
		LogIndex:        f.uint32("log_index"),
		UpstreamAccount: f.optAddress("upstream_account"),
	}}
	event := &item.event

	upstream := f.optText("upstream_event_id")
	transaction := f.optText("transaction")
	data := f.optText("data")

	if err := f.err(); err != nil {
		return nil, err
	}

	if _, ok := activity.KindOf(event.Type); !ok && !knownWithoutLine[event.Type] {
		return nil, skipRow(reasonUnknownType)
	}

	if upstream != nil {
		item.upstream = *upstream
	}

	event.TxHash = txHashOfID(id)

	if event.TxHash == nil && transaction != nil {
		hash, err := parseHash(*transaction)
		if err != nil {
			return nil, skipRow(reasonBadTransaction)
		}

		event.TxHash = hash
	}

	if data != nil {
		parsed, err := parseData(*data)
		if err != nil {
			return nil, skipRow(reasonBadData)
		}

		event.Data = parsed
	}

	if event.Type == activity.WaterfallFunds {
		event.Token = c.waterfallTokens[hexAddress(event.Account)]
	}

	var calls []indexedCall

	attach(c, "calls", sat.calls[id], lower, func(call indexedCall) { calls = append(calls, call) })
	sort.SliceStable(calls, func(i, j int) bool { return calls[i].index < calls[j].index })

	for i := range calls {
		event.Calls = append(event.Calls, calls[i].call)
	}

	attach(c, "pass_through_funds_balances", sat.balances[id], lower, func(value activity.TokenValue) {
		event.Balances = append(event.Balances, value)
	})
	attach(c, "swap_diversifier_funds_balances", sat.swaps[id], lower, func(value activity.Swap) {
		event.Swaps = append(event.Swaps, value)
	})

	// The event of an address a swap paid names that one swap in its data.
	if event.Type == activity.ReceiveOwnerSwappedDiversifierFunds {
		if row, ok := sat.swapByID[event.Data["swapDiversifierFundsBalance"]]; ok {
			event.Swaps = []activity.Swap{row}
		} else {
			c.report.anomaly(anomalyMissingSwap)
		}
	}

	return item, nil
}

// ---------------------------------------------------------------------------
// Joining events
// ---------------------------------------------------------------------------

// Tags of the first sort: a record under an id is either the event with that
// id or an event that names that id as its upstream event.
const (
	tagSelf  byte = 0
	tagChild byte = 1
)

// Kinds of the second sort: under an event's position there is the event
// itself, with the events derived from it, and a copy of the event it
// derives from.
const (
	kindBase     byte = 0
	kindUpstream byte = 1
)

func idSortKey(id string, tag byte) []byte {
	key := make([]byte, 0, len(id)+2)
	key = append(key, id...)

	return append(key, 0, tag)
}

const positionKeyPrefix = 20 + 8 + 8

func positionKey(item *record, kind byte) []byte {
	key := make([]byte, 0, positionKeyPrefix+len(item.id)+2)
	key = append(key, item.event.Account...)
	key = binary.BigEndian.AppendUint64(key, item.event.Block)
	key = binary.BigEndian.AppendUint64(key, uint64(item.event.LogIndex))
	key = append(key, item.id...)

	return append(key, 0, kind)
}

// importEvents reads the chain's events, joins every event with the event it
// derives from and with the events derived from it, and hands the events
// that have a line to emit, grouped by address.
//
// The join runs on disk: one chain alone has millions of events. The first
// sort brings each event together with its derived events (by id); the
// second brings each event together with the copy of its upstream event (by
// address and position).
func (c *chainImport) importEvents(
	ctx context.Context,
	emit func(address []byte, events []*activity.Event) error,
) error {
	sat, err := c.loadSatellites(ctx)
	if err != nil {
		return err
	}

	byID := newSorter(c.dir, "events-by-id", c.imp.cfg.SortMemoryBytes)

	defer byID.Close()

	err = c.eachRow(ctx, "account_events", current(func(f *fields, lower uint64) error {
		item, err := c.eventFromRow(f, lower, sat)
		if err != nil {
			return err
		}

		_, hasLine := activity.KindOf(item.event.Type)
		encoded := putRecord(item)

		if hasLine {
			if err := byID.Add(idSortKey(item.id, tagSelf), encoded); err != nil {
				return err
			}
		} else {
			c.report.skip("account_events", reasonNoLine, 1)
		}

		if item.upstream != "" && (hasLine || partOfUpstream[item.event.Type]) {
			return byID.Add(idSortKey(item.upstream, tagChild), encoded)
		}

		return nil
	}))
	if err != nil {
		return err
	}

	countUnused(c, "calls", sat.calls)
	countUnused(c, "pass_through_funds_balances", sat.balances)
	countUnused(c, "swap_diversifier_funds_balances", sat.swaps)

	byPosition := newSorter(c.dir, "events-by-position", c.imp.cfg.SortMemoryBytes)

	defer byPosition.Close()

	if err := c.joinByID(ctx, byID, byPosition); err != nil {
		return err
	}

	return c.joinByPosition(ctx, byPosition, emit)
}

// stub returns what the line of another event needs of an event: its type,
// its address and its values.
func stub(event *activity.Event) *activity.Event {
	return &activity.Event{
		Type: event.Type, Account: event.Account, Block: event.Block, LogIndex: event.LogIndex,
		Data: event.Data,
	}
}

// joinByID walks the first sort. Per id it sees the event with that id
// followed by the events derived from it.
func (c *chainImport) joinByID(ctx context.Context, byID, byPosition *sorter) error {
	var (
		groupID  string
		selves   []*record
		children []*record
	)

	flush := func() error {
		defer func() {
			selves = selves[:0]
			children = children[:0]
		}()

		if len(selves) > 1 {
			c.report.Anomalies[anomalyDuplicateEventID] += int64(len(selves) - 1)
		}

		if len(selves) == 0 {
			for _, child := range children {
				if _, hasLine := activity.KindOf(child.event.Type); hasLine {
					c.report.anomaly(anomalyMissingUpstream)
				}
			}

			return nil
		}

		parent := selves[0]

		// The order of derived events is that of their logs, then of their
		// ids: the dump's own order is arbitrary.
		sort.SliceStable(children, func(i, j int) bool {
			if children[i].event.LogIndex != children[j].event.LogIndex {
				return children[i].event.LogIndex < children[j].event.LogIndex
			}

			return children[i].id < children[j].id
		})

		upstream := stub(&parent.event)
		upstream.Balances = parent.event.Balances

		for _, child := range children {
			parent.event.Children = append(parent.event.Children, stub(&child.event))

			if _, hasLine := activity.KindOf(child.event.Type); !hasLine {
				continue
			}

			// The two sides of a transfer name each other: the copy of the
			// upstream event carries the other side along.
			copied := *upstream

			if other, ok := counterparts[child.event.Type]; ok {
				for _, sibling := range children {
					if sibling.event.Type == other {
						copied.Children = append(copied.Children, stub(&sibling.event))
					}
				}
			}

			// The key is the child's position; the value the upstream event.
			if err := byPosition.Add(positionKey(child, kindUpstream), putEvent(nil, &copied)); err != nil {
				return err
			}
		}

		c.report.MaxChildren = max(c.report.MaxChildren, len(children))

		for _, self := range selves {
			self.event.Children = parent.event.Children

			if err := byPosition.Add(positionKey(self, kindBase), putEvent(nil, &self.event)); err != nil {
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

		item, err := readRecord(value)
		if err != nil {
			return err
		}

		if tag == tagSelf {
			selves = append(selves, item)
		} else {
			children = append(children, item)
		}

		return nil
	})
	if err != nil {
		return err
	}

	return flush()
}

// joinByPosition walks the second sort: per address, in order, each event
// followed by the copy of its upstream event if it has one.
func (c *chainImport) joinByPosition(
	ctx context.Context,
	byPosition *sorter,
	emit func(address []byte, events []*activity.Event) error,
) error {
	var (
		account    []byte
		events     []*activity.Event
		pendingKey []byte
	)

	flush := func() error {
		if len(events) == 0 {
			return nil
		}

		out := events
		events = nil

		return emit(account, out)
	}

	count := 0

	err := byPosition.Iterate(func(key, value []byte) error {
		if count++; count%8192 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}

		if len(key) < positionKeyPrefix+2 {
			return errors.New("importer: sort key is too short")
		}

		address, position, kind := key[:20], key[:len(key)-1], key[len(key)-1]

		if !bytes.Equal(address, account) {
			if err := flush(); err != nil {
				return err
			}

			account = bytes.Clone(address)
			pendingKey = pendingKey[:0]
		}

		d := &decoder{data: value}
		event := d.event()

		if d.err != nil {
			return d.err
		}

		if kind == kindBase {
			events = append(events, event)
			pendingKey = append(pendingKey[:0], position...)

			return nil
		}

		if len(events) == 0 || !bytes.Equal(position, pendingKey) {
			c.report.anomaly(anomalyUpstreamAlone)

			return nil
		}

		events[len(events)-1].Upstream = event

		return nil
	})
	if err != nil {
		return err
	}

	return flush()
}
