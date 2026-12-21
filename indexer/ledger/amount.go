package ledger

import (
	"bytes"
	"math/big"
)

// Signed returns the value of an amount field and its sign flag.
func Signed(amount []byte, negative bool) *big.Int {
	value := new(big.Int).SetBytes(amount)
	if negative {
		value.Neg(value)
	}

	return value
}

// Unsigned returns the amount field and the sign flag of a value. Zero is
// the empty amount and never negative.
func Unsigned(value *big.Int) (amount []byte, negative bool) {
	if value == nil || value.Sign() == 0 {
		return nil, false
	}

	return new(big.Int).Abs(value).Bytes(), value.Sign() < 0
}

// Add returns an amount field and its sign flag after delta was added.
func Add(amount []byte, negative bool, delta *big.Int) ([]byte, bool) {
	return Unsigned(new(big.Int).Add(Signed(amount, negative), delta))
}

// compareAmounts orders two amount fields by value. Amounts are big-endian
// without leading zeros, so the longer one is the larger.
func compareAmounts(a, b []byte) int {
	a, b = bytes.TrimLeft(a, "\x00"), bytes.TrimLeft(b, "\x00")
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}

		return 1
	}

	return bytes.Compare(a, b)
}
