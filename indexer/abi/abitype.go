package abi

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const wordSize = 32

// maxStaticSize bounds the encoded size of a static type, so that a hostile
// ABI document ("uint256[4611686018427387904]") cannot overflow sizes.
const maxStaticSize = 1 << 24

type typeKind uint8

const (
	kindAddress typeKind = iota + 1
	kindBool
	kindUint
	kindInt
	kindFixedBytes
	kindBytes
	kindString
	// kindSlice is T[], kindArray is T[k].
	kindSlice
	kindArray
	kindTuple
)

// abiType is one parsed Solidity ABI type.
type abiType struct {
	kind typeKind
	// size is the number of bits of an integer, the number of bytes of a
	// bytesN, or the length of a fixed array.
	size int
	// elem is the element type of a slice or an array.
	elem *abiType
	// components are the member types of a tuple.
	components []*abiType
	// canonical is the type as it appears in a signature: tuples in
	// parentheses.
	canonical string
	// dynamic types are encoded in the tail and referenced by an offset.
	dynamic bool
	// headSize is the number of bytes the type takes in a head: 32 for a
	// dynamic type, the full encoded size for a static one.
	headSize int
}

// elementary reports whether a value of the type fits into one word and is
// stored as itself in a topic when indexed.
func (t *abiType) elementary() bool {
	switch t.kind {
	case kindAddress, kindBool, kindUint, kindInt, kindFixedBytes:
		return true
	default:
		return false
	}
}

// jsonArgument is an input, output or tuple component in an ABI document.
type jsonArgument struct {
	Name       string         `json:"name"`
	Type       string         `json:"type"`
	Indexed    bool           `json:"indexed"`
	Components []jsonArgument `json:"components"`
}

// parseType builds the type of an ABI JSON argument. typ is the "type"
// string ("uint32[]", "tuple[2][]", ...), components the members if the base
// type is a tuple.
func parseType(typ string, components []jsonArgument) (*abiType, error) {
	if strings.HasSuffix(typ, "]") {
		return parseArrayType(typ, components)
	}

	switch {
	case typ == "tuple":
		return parseTupleType(components)
	case typ == "address":
		return staticType(kindAddress, 160, typ), nil
	case typ == "bool":
		return staticType(kindBool, 0, typ), nil
	case typ == "string":
		return &abiType{kind: kindString, canonical: typ, dynamic: true, headSize: wordSize}, nil
	case typ == "bytes":
		return &abiType{kind: kindBytes, canonical: typ, dynamic: true, headSize: wordSize}, nil
	case typ == "uint":
		return staticType(kindUint, 256, "uint256"), nil
	case typ == "int":
		return staticType(kindInt, 256, "int256"), nil
	case strings.HasPrefix(typ, "uint"):
		return parseSizedType(kindUint, typ, typ[4:])
	case strings.HasPrefix(typ, "int"):
		return parseSizedType(kindInt, typ, typ[3:])
	case strings.HasPrefix(typ, "bytes"):
		return parseSizedType(kindFixedBytes, typ, typ[5:])
	default:
		return nil, fmt.Errorf("abi: unsupported type %q", typ)
	}
}

func staticType(kind typeKind, size int, canonical string) *abiType {
	return &abiType{kind: kind, size: size, canonical: canonical, headSize: wordSize}
}

func parseSizedType(kind typeKind, typ, digits string) (*abiType, error) {
	size, err := strconv.Atoi(digits)
	if err != nil || strconv.Itoa(size) != digits {
		return nil, fmt.Errorf("abi: unsupported type %q", typ)
	}

	valid := size >= 8 && size <= 256 && size%8 == 0
	if kind == kindFixedBytes {
		valid = size >= 1 && size <= 32
	}

	if !valid {
		return nil, fmt.Errorf("abi: unsupported type %q", typ)
	}

	return staticType(kind, size, typ), nil
}

func parseArrayType(typ string, components []jsonArgument) (*abiType, error) {
	open := strings.LastIndexByte(typ, '[')
	if open <= 0 {
		return nil, fmt.Errorf("abi: malformed type %q", typ)
	}

	elem, err := parseType(typ[:open], components)
	if err != nil {
		return nil, err
	}

	length := typ[open+1 : len(typ)-1]
	if length == "" {
		return &abiType{
			kind:      kindSlice,
			elem:      elem,
			canonical: elem.canonical + "[]",
			dynamic:   true,
			headSize:  wordSize,
		}, nil
	}

	size, err := strconv.Atoi(length)
	if err != nil || size < 0 || strconv.Itoa(size) != length {
		return nil, fmt.Errorf("abi: malformed type %q", typ)
	}

	array := &abiType{
		kind:      kindArray,
		size:      size,
		elem:      elem,
		canonical: elem.canonical + "[" + length + "]",
		dynamic:   elem.dynamic && size > 0,
		headSize:  wordSize,
	}

	if !array.dynamic {
		if elem.headSize != 0 && size > maxStaticSize/elem.headSize {
			return nil, fmt.Errorf("abi: type %q is too large", typ)
		}

		array.headSize = size * elem.headSize
	}

	return array, nil
}

func parseTupleType(components []jsonArgument) (*abiType, error) {
	tuple := &abiType{
		kind:       kindTuple,
		components: make([]*abiType, 0, len(components)),
	}

	names := make([]string, 0, len(components))
	staticSize := 0

	for i := range components {
		member, err := parseType(components[i].Type, components[i].Components)
		if err != nil {
			return nil, err
		}

		tuple.components = append(tuple.components, member)
		names = append(names, member.canonical)
		tuple.dynamic = tuple.dynamic || member.dynamic
		staticSize += member.headSize

		if staticSize > maxStaticSize {
			return nil, errors.New("abi: tuple type is too large")
		}
	}

	tuple.canonical = "(" + strings.Join(names, ",") + ")"
	tuple.headSize = staticSize

	if tuple.dynamic {
		tuple.headSize = wordSize
	}

	return tuple, nil
}

// headLength returns the size of the head of a sequence of types.
func headLength(types []*abiType) int {
	total := 0
	for _, typ := range types {
		total += typ.headSize
	}

	return total
}
