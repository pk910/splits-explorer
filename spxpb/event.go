package spxpb

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
)

// Event ids of the Splits subgraph are strings such as
// "rec-de-0x{tx hash}-{log index}-0x{recipient}". An Event stores them in
// parts and rebuilds the string on demand; ids that do not have the shape
// "{prefix}-0x{64 hex}-{log index}{suffix}" are kept verbatim in raw_id.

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

// SplitEventID splits an event id into its parts. ok is false if the id does
// not have the expected shape.
func SplitEventID(id string) (prefix string, txHash []byte, logIndex uint64, suffix string, ok bool) {
	for from := 0; ; {
		pos := strings.Index(id[from:], "-0x")
		if pos < 0 {
			return "", nil, 0, "", false
		}

		pos += from
		from = pos + 1

		start := pos + 3
		end := start + txHashHexLen

		if end >= len(id) || id[end] != '-' || !isLowerHex(id[start:end]) {
			continue
		}

		digits := end + 1
		stop := digits

		for stop < len(id) && id[stop] >= '0' && id[stop] <= '9' {
			stop++
		}

		if stop == digits || (stop < len(id) && id[stop] != '-') {
			continue
		}

		index, err := strconv.ParseUint(id[digits:stop], 10, 64)
		if err != nil {
			continue
		}

		hash, err := hex.DecodeString(id[start:end])
		if err != nil || pos == 0 {
			continue
		}

		return id[:pos], hash, index, id[stop:], true
	}
}

// ID returns the event's original string id.
func (x *Event) ID() string {
	if x.GetRawId() != "" || (x.GetIdPrefix() == "" && len(x.GetTxHash()) == 0) {
		return x.GetRawId()
	}

	return x.GetIdPrefix() + "-0x" + hex.EncodeToString(x.GetTxHash()) + "-" +
		strconv.FormatUint(x.GetLogIndex(), 10) + x.GetIdSuffix()
}

// SetID stores an event id. LogIndex must be set before. If the id can be
// rebuilt from its parts it is stored in parts and SetID returns true;
// otherwise it is kept verbatim and SetID returns false.
func (x *Event) SetID(id string) bool {
	prefix, txHash, logIndex, suffix, ok := SplitEventID(id)
	if ok && logIndex == x.GetLogIndex() {
		x.IdPrefix, x.TxHash, x.IdSuffix, x.RawId = prefix, txHash, suffix, ""

		if x.ID() == id {
			return true
		}
	}

	x.IdPrefix, x.TxHash, x.IdSuffix, x.RawId = "", nil, "", id

	return false
}

// EventIDShape returns an id with its variable parts replaced by
// placeholders, for reports: "rec-de-TX-N-ADDR".
func EventIDShape(id string) string {
	parts := strings.Split(id, "-")

	for i, part := range parts {
		switch {
		case len(part) == 2+txHashHexLen && strings.HasPrefix(part, "0x"):
			parts[i] = "TX"
		case len(part) == 42 && strings.HasPrefix(part, "0x"):
			parts[i] = "ADDR"
		case part != "" && strings.Trim(part, "0123456789") == "":
			parts[i] = "N"
		}
	}

	return strings.Join(parts, "-")
}

// parseFlatJSON decodes a JSON object whose values are all strings, keeping
// the order of the keys.
func parseFlatJSON(raw string) ([]*KeyValue, error) {
	dec := json.NewDecoder(strings.NewReader(raw))

	open, err := dec.Token()
	if err != nil {
		return nil, err
	}

	if delim, ok := open.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("not an object")
	}

	pairs := make([]*KeyValue, 0, 4)

	for dec.More() {
		keyToken, err := dec.Token()
		if err != nil {
			return nil, err
		}

		key, ok := keyToken.(string)
		if !ok {
			return nil, errors.New("key is not a string")
		}

		valueToken, err := dec.Token()
		if err != nil {
			return nil, err
		}

		value, ok := valueToken.(string)
		if !ok {
			return nil, errors.New("value is not a string")
		}

		pairs = append(pairs, &KeyValue{Key: key, Value: value})
	}

	if _, err := dec.Token(); err != nil {
		return nil, err
	}

	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing data")
	}

	return pairs, nil
}

func appendJSONString(out []byte, s string) []byte {
	const hexDigits = "0123456789abcdef"

	out = append(out, '"')

	for i := 0; i < len(s); i++ {
		c := s[i]

		switch {
		case c == '"' || c == '\\':
			out = append(out, '\\', c)
		case c < 0x20:
			out = append(out, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&0x0f])
		default:
			out = append(out, c)
		}
	}

	return append(out, '"')
}

func buildFlatJSON(pairs []*KeyValue) string {
	out := make([]byte, 0, 64)
	out = append(out, '{')

	for i, pair := range pairs {
		if i > 0 {
			out = append(out, ',')
		}

		out = appendJSONString(out, pair.GetKey())
		out = append(out, ':')
		out = appendJSONString(out, pair.GetValue())
	}

	return string(append(out, '}'))
}

// SetData stores the event's data string as the subgraph wrote it. A flat
// JSON object of strings is stored as key/value pairs; SetData then returns
// true. Anything that the pairs would not reproduce byte for byte, including
// an empty object, is kept verbatim in raw_data.
func (x *Event) SetData(raw string) bool {
	pairs, err := parseFlatJSON(raw)
	if err == nil && len(pairs) > 0 && buildFlatJSON(pairs) == raw {
		x.Data, x.RawData = pairs, nil

		return true
	}

	x.Data, x.RawData = pairs, &raw

	return false
}

// DataString returns the event's original data string. ok is false if the
// event has no data (a null column in the dump).
func (x *Event) DataString() (data string, ok bool) {
	if x.RawData != nil {
		return x.GetRawData(), true
	}

	if len(x.GetData()) == 0 {
		return "", false
	}

	return buildFlatJSON(x.GetData()), true
}

// DataValue returns the value of a data key.
func (x *Event) DataValue(key string) (string, bool) {
	for _, pair := range x.GetData() {
		if pair.GetKey() == key {
			return pair.GetValue(), true
		}
	}

	return "", false
}

// UpstreamID returns the id of the event this one derives from, or "" if it
// has none.
func (x *Event) UpstreamID() string {
	if x.GetUpstreamEvent() != nil {
		return x.GetUpstreamEvent().ID()
	}

	return x.GetUpstreamRawId()
}

// Transaction returns the transaction hash the source row references. ok is
// false if the row has no transaction reference.
func (x *Event) Transaction() (hash []byte, ok bool) {
	switch {
	case x.GetNoTransaction():
		return nil, false
	case len(x.GetTransactionOverride()) > 0:
		return x.GetTransactionOverride(), true
	case len(x.GetTxHash()) > 0:
		return x.GetTxHash(), true
	default:
		return nil, false
	}
}
