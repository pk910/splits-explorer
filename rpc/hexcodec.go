package rpc

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// hexBytes is binary data in JSON-RPC: "0x" followed by hex digits.
type hexBytes []byte

func (b *hexBytes) UnmarshalJSON(raw []byte) error {
	var text *string
	if err := json.Unmarshal(raw, &text); err != nil {
		return fmt.Errorf("rpc: data is not a string: %w", err)
	}

	if text == nil {
		*b = nil

		return nil
	}

	decoded, err := decodeHex(*text)
	if err != nil {
		return err
	}

	*b = decoded

	return nil
}

// decodeHex decodes "0x…" data. An odd number of digits is accepted, as
// some nodes drop a leading zero.
func decodeHex(text string) ([]byte, error) {
	digits, ok := strings.CutPrefix(text, "0x")
	if !ok {
		return nil, errors.New("rpc: data without 0x prefix")
	}

	if len(digits)%2 == 1 {
		digits = "0" + digits
	}

	decoded, err := hex.DecodeString(digits)
	if err != nil {
		return nil, errors.New("rpc: data is not hexadecimal")
	}

	return decoded, nil
}

// encodeHex writes data the way JSON-RPC wants it.
func encodeHex(data []byte) string {
	return "0x" + hex.EncodeToString(data)
}

// hexUint is a quantity in JSON-RPC: "0x" followed by hex digits without
// leading zeros. A JSON null leaves it at zero and unset.
type hexUint struct {
	value uint64
	set   bool
}

func (q *hexUint) UnmarshalJSON(raw []byte) error {
	var text *string
	if err := json.Unmarshal(raw, &text); err != nil {
		return fmt.Errorf("rpc: quantity is not a string: %w", err)
	}

	if text == nil {
		*q = hexUint{}

		return nil
	}

	value, err := decodeQuantity(*text)
	if err != nil {
		return err
	}

	*q = hexUint{value: value, set: true}

	return nil
}

func decodeQuantity(text string) (uint64, error) {
	digits, ok := strings.CutPrefix(text, "0x")
	if !ok || digits == "" {
		return 0, errors.New("rpc: quantity without 0x prefix")
	}

	value, err := strconv.ParseUint(digits, 16, 64)
	if err != nil {
		return 0, errors.New("rpc: quantity is not a 64-bit hexadecimal number")
	}

	return value, nil
}

func encodeQuantity(value uint64) string {
	return "0x" + strconv.FormatUint(value, 16)
}

// hexBig is a quantity that may exceed 64 bits.
type hexBig struct {
	value *big.Int
}

func (q *hexBig) UnmarshalJSON(raw []byte) error {
	var text *string
	if err := json.Unmarshal(raw, &text); err != nil {
		return fmt.Errorf("rpc: quantity is not a string: %w", err)
	}

	if text == nil {
		q.value = nil

		return nil
	}

	digits, ok := strings.CutPrefix(*text, "0x")
	if !ok || digits == "" {
		return errors.New("rpc: quantity without 0x prefix")
	}

	value, ok := new(big.Int).SetString(digits, 16)
	if !ok {
		return errors.New("rpc: quantity is not hexadecimal")
	}

	q.value = value

	return nil
}
