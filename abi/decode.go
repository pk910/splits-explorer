package abi

import (
	"bytes"
	"errors"
	"fmt"
	"math/big"
)

// Decoding is strict about what the Solidity ABI coder guarantees: an
// address, bool, integer or bytesN whose unused bits are not clean is an
// error, as it is for a contract compiled with ABI coder v2. Padding after
// bytes and string values and unused bytes between or after values are not
// checked.

// errBudget is returned when a document asks for more values than its size
// can hold, which only happens when offsets point at each other.
var errBudget = errors.New("abi: encoded data references more values than it can hold")

// decoder carries the work budget of one decode call. Honest data cannot
// hold more values than it has words; the budget stops documents whose
// offsets alias each other from costing more than a small multiple of their
// size.
type decoder struct {
	budget int
}

func newDecoder(size int) *decoder {
	return &decoder{budget: 2*(size/wordSize) + 256}
}

func (d *decoder) spend() error {
	d.budget--
	if d.budget < 0 {
		return errBudget
	}

	return nil
}

// sequence decodes values laid out as a head followed by a tail. block
// starts at the head; offsets of dynamic values count from there.
func (d *decoder) sequence(count int, typeAt func(int) *abiType, block []byte) ([]any, error) {
	values := make([]any, 0, count)
	position := 0

	for i := range count {
		typ := typeAt(i)

		if position+typ.headSize > len(block) {
			return nil, fmt.Errorf("abi: data too short for %s at head offset %d", typ.canonical, position)
		}

		start := position

		if typ.dynamic {
			offset, err := readLength(block[position : position+wordSize])
			if err != nil || offset > len(block) {
				return nil, fmt.Errorf("abi: offset of %s out of range", typ.canonical)
			}

			start = offset
		}

		value, err := d.value(typ, block[start:])
		if err != nil {
			return nil, err
		}

		values = append(values, value)
		position += typ.headSize
	}

	return values, nil
}

func (d *decoder) tuple(types []*abiType, block []byte) ([]any, error) {
	return d.sequence(len(types), func(i int) *abiType { return types[i] }, block)
}

func (d *decoder) repeated(elem *abiType, count int, block []byte) ([]any, error) {
	// Each element takes at least its head, and an element without any
	// encoding (an empty tuple) still costs budget, so count is bounded
	// before anything is allocated.
	if elem.headSize > 0 && count > len(block)/elem.headSize {
		return nil, fmt.Errorf("abi: data too short for %d elements of %s", count, elem.canonical)
	}

	if count > d.budget {
		return nil, errBudget
	}

	return d.sequence(count, func(int) *abiType { return elem }, block)
}

// value decodes one value whose encoding starts at the beginning of data.
func (d *decoder) value(typ *abiType, data []byte) (any, error) {
	if err := d.spend(); err != nil {
		return nil, err
	}

	switch typ.kind {
	case kindTuple:
		return d.tuple(typ.components, data)
	case kindArray:
		return d.repeated(typ.elem, typ.size, data)
	case kindSlice:
		count, rest, err := readPrefix(typ, data)
		if err != nil {
			return nil, err
		}

		return d.repeated(typ.elem, count, rest)
	case kindBytes, kindString:
		length, rest, err := readPrefix(typ, data)
		if err != nil {
			return nil, err
		}

		if length > len(rest) {
			return nil, fmt.Errorf("abi: data too short for %s of %d bytes", typ.canonical, length)
		}

		if typ.kind == kindString {
			return string(rest[:length]), nil
		}

		return bytes.Clone(rest[:length]), nil
	default:
		if len(data) < wordSize {
			return nil, fmt.Errorf("abi: data too short for %s", typ.canonical)
		}

		return decodeWord(typ, data[:wordSize])
	}
}

// readPrefix reads the length word in front of a dynamic value.
func readPrefix(typ *abiType, data []byte) (length int, rest []byte, err error) {
	if len(data) < wordSize {
		return 0, nil, fmt.Errorf("abi: data too short for the length of %s", typ.canonical)
	}

	length, err = readLength(data[:wordSize])
	if err != nil {
		return 0, nil, fmt.Errorf("abi: length of %s out of range", typ.canonical)
	}

	return length, data[wordSize:], nil
}

// readLength reads a word that is an offset or a length. Anything that does
// not fit into 31 bits is out of range for data held in memory.
func readLength(word []byte) (int, error) {
	for _, b := range word[:wordSize-4] {
		if b != 0 {
			return 0, errors.New("abi: value out of range")
		}
	}

	value := int(word[28])<<24 | int(word[29])<<16 | int(word[30])<<8 | int(word[31])
	if value >= 1<<31 {
		return 0, errors.New("abi: value out of range")
	}

	return value, nil
}

// decodeWord decodes an elementary value from its 32-byte word.
func decodeWord(typ *abiType, word []byte) (any, error) {
	switch typ.kind {
	case kindAddress:
		if !allZero(word[:12]) {
			return nil, errors.New("abi: address has non-zero padding")
		}

		return bytes.Clone(word[12:]), nil
	case kindBool:
		if !allZero(word[:31]) || word[31] > 1 {
			return nil, errors.New("abi: bool is neither 0 nor 1")
		}

		return word[31] == 1, nil
	case kindUint:
		value := wordInt(word)
		if value.BitLen() > typ.size {
			return nil, fmt.Errorf("abi: value does not fit into %s", typ.canonical)
		}

		return value, nil
	case kindInt:
		value := wordInt(word)
		if word[0]&0x80 != 0 {
			value.Sub(value, twoTo256)
		}

		// BitLen of a negative number is that of its absolute value; -2^(n-1)
		// is the one negative value whose absolute value needs n bits.
		limit := new(big.Int).Lsh(big.NewInt(1), uint(typ.size-1))
		if value.Cmp(limit) >= 0 || value.Cmp(new(big.Int).Neg(limit)) < 0 {
			return nil, fmt.Errorf("abi: value does not fit into %s", typ.canonical)
		}

		return value, nil
	case kindFixedBytes:
		if !allZero(word[typ.size:]) {
			return nil, fmt.Errorf("abi: %s has non-zero padding", typ.canonical)
		}

		return bytes.Clone(word[:typ.size]), nil
	default:
		return nil, fmt.Errorf("abi: %s is not an elementary type", typ.canonical)
	}
}

// wordInt reads a word as an unsigned number. Zero comes back in the same
// form as big.NewInt(0), so decoded values compare equal to literals.
func wordInt(word []byte) *big.Int {
	if allZero(word) {
		return new(big.Int)
	}

	return new(big.Int).SetBytes(word)
}

var twoTo256 = new(big.Int).Lsh(big.NewInt(1), 256)

func allZero(data []byte) bool {
	for _, b := range data {
		if b != 0 {
			return false
		}
	}

	return true
}

func argumentTypes(arguments []Argument) ([]*abiType, error) {
	types := make([]*abiType, 0, len(arguments))

	for i := range arguments {
		if arguments[i].typ == nil {
			return nil, fmt.Errorf("abi: argument %d (%s) has no parsed type", i, arguments[i].Name)
		}

		types = append(types, arguments[i].typ)
	}

	return types, nil
}

func argumentNames(arguments []Argument) []string {
	names := make([]string, 0, len(arguments))

	for i := range arguments {
		names = append(names, arguments[i].Name)
	}

	return names
}

// decodeArguments decodes an ABI-encoded argument list.
func decodeArguments(arguments []Argument, data []byte) (Args, error) {
	types, err := argumentTypes(arguments)
	if err != nil {
		return Args{}, err
	}

	values, err := newDecoder(len(data)).tuple(types, data)
	if err != nil {
		return Args{}, err
	}

	return Args{names: argumentNames(arguments), values: values}, nil
}

// decodeEvent decodes a log. topics[0] must be the event's topic.
func decodeEvent(e *Event, topics [][]byte, data []byte) (Args, error) {
	if len(topics) == 0 || !bytes.Equal(topics[0], e.Topic) {
		return Args{}, fmt.Errorf("abi: log is not a %s event", e.Signature)
	}

	plain := make([]Argument, 0, len(e.Inputs))
	indexed := 0

	for i := range e.Inputs {
		if e.Inputs[i].Indexed {
			indexed++
		} else {
			plain = append(plain, e.Inputs[i])
		}
	}

	if len(topics)-1 != indexed {
		return Args{}, fmt.Errorf("abi: %s has %d indexed arguments, the log has %d topics",
			e.Signature, indexed, len(topics))
	}

	decoded, err := decodeArguments(plain, data)
	if err != nil {
		return Args{}, fmt.Errorf("%w (event %s)", err, e.Signature)
	}

	values := make([]any, 0, len(e.Inputs))
	nextTopic, nextPlain := 1, 0

	for i := range e.Inputs {
		input := &e.Inputs[i]

		if !input.Indexed {
			values = append(values, decoded.values[nextPlain])
			nextPlain++

			continue
		}

		topic := topics[nextTopic]
		nextTopic++

		value, err := decodeTopic(input, topic)
		if err != nil {
			return Args{}, fmt.Errorf("%w (event %s, argument %d)", err, e.Signature, i)
		}

		values = append(values, value)
	}

	return Args{names: argumentNames(e.Inputs), values: values}, nil
}

// decodeTopic decodes an indexed argument. Only elementary types are stored
// as themselves; of every other type the log holds the keccak-256 hash,
// which is returned as it is.
func decodeTopic(input *Argument, topic []byte) (any, error) {
	if len(topic) != wordSize {
		return nil, fmt.Errorf("abi: topic has %d bytes", len(topic))
	}

	if input.typ == nil {
		return nil, fmt.Errorf("abi: argument %s has no parsed type", input.Name)
	}

	if !input.typ.elementary() {
		return bytes.Clone(topic), nil
	}

	return decodeWord(input.typ, topic)
}

// decodeInput decodes calldata. If it starts with the function's selector,
// the selector is removed first; calldata of a function never starts with
// those four bytes otherwise, because its first word is an offset, an
// address or a small number. Bytes after the encoded arguments are ignored,
// so a call embedded in a longer input can be decoded from its start.
func decodeInput(f *Function, calldata []byte) (Args, error) {
	if len(calldata) >= len(f.Selector) && bytes.Equal(calldata[:len(f.Selector)], f.Selector) {
		calldata = calldata[len(f.Selector):]
	}

	decoded, err := decodeArguments(f.Inputs, calldata)
	if err != nil {
		return Args{}, fmt.Errorf("%w (input of %s)", err, f.Signature)
	}

	return decoded, nil
}

// decodeOutput decodes return data.
func decodeOutput(f *Function, data []byte) (Args, error) {
	decoded, err := decodeArguments(f.Outputs, data)
	if err != nil {
		return Args{}, fmt.Errorf("%w (output of %s)", err, f.Signature)
	}

	return decoded, nil
}
