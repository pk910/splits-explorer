package importer

import (
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/pk910/splits-explorer/indexer/dump/pgdump"
)

var errFormat = errors.New("unexpected format")

// parseAddress decodes "0x" followed by 40 lower-case hex digits.
func parseAddress(s string) ([]byte, error) {
	if len(s) != 42 || !strings.HasPrefix(s, "0x") {
		return nil, errFormat
	}

	return parseLowerHex(s[2:])
}

// parseHash decodes "0x" followed by 64 lower-case hex digits.
func parseHash(s string) ([]byte, error) {
	if len(s) != 66 || !strings.HasPrefix(s, "0x") {
		return nil, errFormat
	}

	return parseLowerHex(s[2:])
}

// parseBytea decodes the hex output format of a bytea column: "\x" and an
// even number of lower-case hex digits.
func parseBytea(s string) ([]byte, error) {
	if !strings.HasPrefix(s, `\x`) {
		return nil, errFormat
	}

	return parseLowerHex(s[2:])
}

func parseLowerHex(s string) ([]byte, error) {
	out, err := hex.DecodeString(s)
	if err != nil || strings.ToLower(s) != s {
		return nil, errFormat
	}

	if out == nil {
		out = []byte{}
	}

	return out, nil
}

// parseAmount converts a canonical non-negative decimal integer to amount
// bytes: big-endian without leading zeros, empty for zero.
func parseAmount(s string) ([]byte, error) {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return nil, errFormat
	}

	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return nil, errFormat
		}
	}

	if len(s) <= 18 {
		value, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return nil, errFormat
		}

		return new(big.Int).SetUint64(value).Bytes(), nil
	}

	value, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return nil, errFormat
	}

	return value.Bytes(), nil
}

// parseUint parses a canonical non-negative decimal integer that fits 64 bits.
func parseUint(s string) (uint64, error) {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return 0, errFormat
	}

	value, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, errFormat
	}

	return value, nil
}

func parseBool(s string) (bool, error) {
	switch s {
	case "t":
		return true, nil
	case "f":
		return false, nil
	default:
		return false, errFormat
	}
}

// parseRange parses a graph-node block range: "[a,)" for a row that is still
// valid, "[a,b)" for one that was replaced or removed at block b.
func parseRange(s string) (lower, upper uint64, open bool, err error) {
	inner, ok := strings.CutPrefix(s, "[")
	if !ok {
		return 0, 0, false, errFormat
	}

	inner, ok = strings.CutSuffix(inner, ")")
	if !ok {
		return 0, 0, false, errFormat
	}

	low, high, ok := strings.Cut(inner, ",")
	if !ok {
		return 0, 0, false, errFormat
	}

	if lower, err = parseUint(low); err != nil {
		return 0, 0, false, err
	}

	if high == "" {
		return lower, 0, true, nil
	}

	if upper, err = parseUint(high); err != nil {
		return 0, 0, false, err
	}

	return lower, upper, false, nil
}

func isZeroAddress(address []byte) bool {
	for _, b := range address {
		if b != 0 {
			return false
		}
	}

	return true
}

func hexAddress(address []byte) string {
	return "0x" + hex.EncodeToString(address)
}

// skipRow is returned by row handlers for a row that is not imported. Its
// text is the reason shown in the report, so it must not contain row values.
type skipRow string

func (s skipRow) Error() string { return string(s) }

// fields reads typed columns of one row and remembers the first column that
// did not parse.
type fields struct {
	row *pgdump.Row
	bad string
}

func (f *fields) fail(column string) {
	if f.bad == "" {
		f.bad = column
	}
}

func (f *fields) text(column string) string {
	value, null := f.row.Get(column)
	if null {
		f.fail(column)
	}

	return value
}

func (f *fields) optText(column string) *string {
	value, null := f.row.Get(column)
	if null {
		return nil
	}

	return &value
}

func (f *fields) address(column string) []byte {
	out, err := parseAddress(f.text(column))
	if err != nil {
		f.fail(column)
	}

	return out
}

func (f *fields) optAddress(column string) []byte {
	value, null := f.row.Get(column)
	if null {
		return nil
	}

	out, err := parseAddress(value)
	if err != nil {
		f.fail(column)
	}

	return out
}

func (f *fields) bytea(column string) []byte {
	out, err := parseBytea(f.text(column))
	if err != nil {
		f.fail(column)
	}

	return out
}

func (f *fields) optBytea(column string) []byte {
	value, null := f.row.Get(column)
	if null {
		return nil
	}

	out, err := parseBytea(value)
	if err != nil {
		f.fail(column)
	}

	return out
}

func (f *fields) amount(column string) []byte {
	out, err := parseAmount(f.text(column))
	if err != nil {
		f.fail(column)
	}

	return out
}

// optAmount returns nil for a null column and a non-nil slice otherwise,
// which is how an optional bytes field tells "absent" from "zero".
func (f *fields) optAmount(column string) []byte {
	value, null := f.row.Get(column)
	if null {
		return nil
	}

	out, err := parseAmount(value)
	if err != nil {
		f.fail(column)
	}

	if out == nil {
		out = []byte{}
	}

	return out
}

// signedAmount reads an integer column that may be negative.
func (f *fields) signedAmount(column string) (amount []byte, negative bool) {
	text := f.text(column)

	digits, negative := strings.CutPrefix(text, "-")

	out, err := parseAmount(digits)
	if err != nil || (negative && len(out) == 0) {
		f.fail(column)
	}

	return out, negative
}

func (f *fields) uint(column string) uint64 {
	out, err := parseUint(f.text(column))
	if err != nil {
		f.fail(column)
	}

	return out
}

func (f *fields) optUint(column string) *uint64 {
	value, null := f.row.Get(column)
	if null {
		return nil
	}

	out, err := parseUint(value)
	if err != nil {
		f.fail(column)
	}

	return &out
}

func (f *fields) uint32(column string) uint32 {
	out := f.uint(column)
	if out > 1<<32-1 {
		f.fail(column)
	}

	return uint32(out)
}

func (f *fields) bool(column string) bool {
	out, err := parseBool(f.text(column))
	if err != nil {
		f.fail(column)
	}

	return out
}

func (f *fields) optBool(column string) *bool {
	value, null := f.row.Get(column)
	if null {
		return nil
	}

	out, err := parseBool(value)
	if err != nil {
		f.fail(column)
	}

	return &out
}

// err returns a skip reason if any column failed to parse, and the row's own
// error if a column does not exist.
func (f *fields) err() error {
	if err := f.row.Err(); err != nil {
		return err
	}

	if f.bad != "" {
		return skipRow(fmt.Sprintf("column %s has an unexpected format", f.bad))
	}

	return nil
}
