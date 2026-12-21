package abi

import (
	"fmt"
	"math/big"
)

// encodeSequence encodes values as a head followed by a tail.
func encodeSequence(types []*abiType, values []any) ([]byte, error) {
	if len(types) != len(values) {
		return nil, fmt.Errorf("abi: %d values for %d types", len(values), len(types))
	}

	head := make([]byte, 0, headLength(types))
	tail := make([]byte, 0, wordSize)
	headSize := headLength(types)

	for i, typ := range types {
		encoded, err := encodeValue(typ, values[i])
		if err != nil {
			return nil, err
		}

		if !typ.dynamic {
			head = append(head, encoded...)

			continue
		}

		head = append(head, lengthWord(headSize+len(tail))...)
		tail = append(tail, encoded...)
	}

	return append(head, tail...), nil
}

func repeatType(elem *abiType, count int) []*abiType {
	types := make([]*abiType, count)
	for i := range types {
		types[i] = elem
	}

	return types
}

func lengthWord(value int) []byte {
	word := make([]byte, wordSize)
	big.NewInt(int64(value)).FillBytes(word)

	return word
}

func padRight(data []byte) []byte {
	padded := make([]byte, (len(data)+wordSize-1)/wordSize*wordSize)
	copy(padded, data)

	return padded
}

func mismatch(typ *abiType, value any) error {
	return fmt.Errorf("abi: cannot encode %T as %s", value, typ.canonical)
}

// encodeValue encodes one value: a full word for an elementary type, the
// length-prefixed or head/tail form for the others.
func encodeValue(typ *abiType, value any) ([]byte, error) {
	switch typ.kind {
	case kindTuple, kindArray, kindSlice:
		items, ok := value.([]any)
		if !ok {
			return nil, mismatch(typ, value)
		}

		return encodeComposite(typ, items)
	case kindBytes:
		raw, ok := value.([]byte)
		if !ok {
			return nil, mismatch(typ, value)
		}

		return append(lengthWord(len(raw)), padRight(raw)...), nil
	case kindString:
		text, ok := value.(string)
		if !ok {
			return nil, mismatch(typ, value)
		}

		return append(lengthWord(len(text)), padRight([]byte(text))...), nil
	case kindAddress:
		raw, ok := value.([]byte)
		if !ok || len(raw) != 20 {
			return nil, mismatch(typ, value)
		}

		word := make([]byte, wordSize)
		copy(word[12:], raw)

		return word, nil
	case kindFixedBytes:
		raw, ok := value.([]byte)
		if !ok || len(raw) != typ.size {
			return nil, mismatch(typ, value)
		}

		return padRight(raw), nil
	case kindBool:
		flag, ok := value.(bool)
		if !ok {
			return nil, mismatch(typ, value)
		}

		word := make([]byte, wordSize)
		if flag {
			word[wordSize-1] = 1
		}

		return word, nil
	case kindUint, kindInt:
		return encodeInteger(typ, value)
	default:
		return nil, mismatch(typ, value)
	}
}

func encodeComposite(typ *abiType, items []any) ([]byte, error) {
	switch typ.kind {
	case kindTuple:
		return encodeSequence(typ.components, items)
	case kindArray:
		if len(items) != typ.size {
			return nil, fmt.Errorf("abi: %d elements for %s", len(items), typ.canonical)
		}

		return encodeSequence(repeatType(typ.elem, len(items)), items)
	default:
		body, err := encodeSequence(repeatType(typ.elem, len(items)), items)
		if err != nil {
			return nil, err
		}

		return append(lengthWord(len(items)), body...), nil
	}
}

// encodeInteger accepts *big.Int and, for convenience, Go's integer types.
func encodeInteger(typ *abiType, value any) ([]byte, error) {
	var number *big.Int

	switch typed := value.(type) {
	case *big.Int:
		if typed == nil {
			return nil, mismatch(typ, value)
		}

		number = typed
	case int:
		number = big.NewInt(int64(typed))
	case int64:
		number = big.NewInt(typed)
	case uint64:
		number = new(big.Int).SetUint64(typed)
	case uint32:
		number = big.NewInt(int64(typed))
	default:
		return nil, mismatch(typ, value)
	}

	if typ.kind == kindUint {
		if number.Sign() < 0 || number.BitLen() > typ.size {
			return nil, fmt.Errorf("abi: %s does not fit into %s", number, typ.canonical)
		}

		word := make([]byte, wordSize)
		number.FillBytes(word)

		return word, nil
	}

	limit := new(big.Int).Lsh(big.NewInt(1), uint(typ.size-1))
	if number.Cmp(limit) >= 0 || number.Cmp(new(big.Int).Neg(limit)) < 0 {
		return nil, fmt.Errorf("abi: %s does not fit into %s", number, typ.canonical)
	}

	// Two's complement in 256 bits.
	wrapped := new(big.Int).Set(number)
	if wrapped.Sign() < 0 {
		wrapped.Add(wrapped, twoTo256)
	}

	word := make([]byte, wordSize)
	wrapped.FillBytes(word)

	return word, nil
}

// encodeInput encodes a call: selector, then the arguments.
func encodeInput(f *Function, values []any) ([]byte, error) {
	types, err := argumentTypes(f.Inputs)
	if err != nil {
		return nil, err
	}

	encoded, err := encodeSequence(types, values)
	if err != nil {
		return nil, fmt.Errorf("%w (input of %s)", err, f.Signature)
	}

	out := make([]byte, 0, len(f.Selector)+len(encoded))
	out = append(out, f.Selector...)

	return append(out, encoded...), nil
}
