// Package abi decodes event logs and calldata from contract ABI JSON files
// and computes keccak-256 hashes. It has no Ethereum library underneath.
//
// The exported API in this file is a frozen contract between chain access
// (which implements it) and the handlers (which use it). Change it only
// through the lead of the build.
//
// Decoded values use these Go types:
//
//	address            []byte, 20 bytes
//	bool               bool
//	uintN, intN        *big.Int
//	bytesN, bytes      []byte
//	string             string
//	T[], T[k]          []any, one element per item
//	tuple              []any, one element per component, in ABI order
package abi

import (
	"errors"
	"fmt"
	"math/big"
)

// ErrNotImplemented is returned by the parts of this package that are not
// built yet.
var ErrNotImplemented = errors.New("abi: not implemented")

// Keccak256 returns the keccak-256 hash of the concatenation of data.
func Keccak256(data ...[]byte) []byte {
	return keccak256(data...)
}

// ABI is the parsed ABI of one contract.
type ABI struct {
	events    map[string]*Event
	functions map[string]*Function
}

// Parse parses an ABI JSON document.
func Parse(document []byte) (*ABI, error) {
	return parse(document)
}

// Embedded returns the ABI of a contract shipped with the indexer, by the
// file name it has in the subgraph repository without ".json", for example
// "SplitMain" or "SplitFactoryV2.1".
func Embedded(name string) (*ABI, error) {
	return embedded(name)
}

// Event returns the event with the given canonical signature, for example
// "CreateSplit(address,address[],uint32[],uint32,address)". Tuples are
// written in parentheses.
func (a *ABI) Event(signature string) (*Event, bool) {
	event, ok := a.events[signature]

	return event, ok
}

// EventByTopic returns the event whose signature hashes to topic.
func (a *ABI) EventByTopic(topic []byte) (*Event, bool) {
	for _, event := range a.events {
		if string(event.Topic) == string(topic) {
			return event, true
		}
	}

	return nil, false
}

// Function returns the function with the given canonical signature.
func (a *ABI) Function(signature string) (*Function, bool) {
	function, ok := a.functions[signature]

	return function, ok
}

// Argument is one input of an event or a function.
type Argument struct {
	Name    string
	Type    string
	Indexed bool
	// typ is the parsed type; its definition belongs to the implementation.
	typ *abiType
}

// Event is one event of an ABI.
type Event struct {
	Name string
	// Signature is the canonical signature, the preimage of Topic.
	Signature string
	// Topic is the 32-byte keccak-256 hash of Signature.
	Topic  []byte
	Inputs []Argument
}

// Decode decodes a log of this event. Indexed and non-indexed arguments come
// back together, in the order of the ABI. An indexed argument of a dynamic
// type is its 32-byte hash, as it is in the log.
func (e *Event) Decode(topics [][]byte, data []byte) (Args, error) {
	return decodeEvent(e, topics, data)
}

// Function is one function of an ABI.
type Function struct {
	Name      string
	Signature string
	// Selector is the first four bytes of the keccak-256 hash of Signature.
	Selector []byte
	Inputs   []Argument
	Outputs  []Argument
}

// DecodeInput decodes calldata of this function, with or without the
// four-byte selector in front.
func (f *Function) DecodeInput(calldata []byte) (Args, error) {
	return decodeInput(f, calldata)
}

// EncodeInput encodes a call of this function, selector included. values
// follow the type mapping of the package documentation.
func (f *Function) EncodeInput(values ...any) ([]byte, error) {
	return encodeInput(f, values)
}

// DecodeOutput decodes the return data of a call of this function.
func (f *Function) DecodeOutput(data []byte) (Args, error) {
	return decodeOutput(f, data)
}

// Args are decoded arguments, addressable by position and by name.
type Args struct {
	names  []string
	values []any
}

// NewArgs builds arguments from names and values, for tests and for code
// that produces decoded values by other means.
func NewArgs(names []string, values []any) Args {
	return Args{names: names, values: values}
}

// Len returns the number of arguments.
func (a Args) Len() int { return len(a.values) }

// At returns the argument at a position.
func (a Args) At(index int) any {
	if index < 0 || index >= len(a.values) {
		return nil
	}

	return a.values[index]
}

// Get returns the argument with a name.
func (a Args) Get(name string) (any, bool) {
	for i, candidate := range a.names {
		if candidate == name {
			return a.values[i], true
		}
	}

	return nil, false
}

func argAs[T any](a Args, name string) (T, error) {
	var zero T

	value, ok := a.Get(name)
	if !ok {
		return zero, fmt.Errorf("abi: no argument %q", name)
	}

	typed, ok := value.(T)
	if !ok {
		return zero, fmt.Errorf("abi: argument %q is %T, not %T", name, value, zero)
	}

	return typed, nil
}

// Address returns a named address argument.
func (a Args) Address(name string) ([]byte, error) { return argAs[[]byte](a, name) }

// Bytes returns a named bytes or bytesN argument.
func (a Args) Bytes(name string) ([]byte, error) { return argAs[[]byte](a, name) }

// Uint returns a named integer argument.
func (a Args) Uint(name string) (*big.Int, error) { return argAs[*big.Int](a, name) }

// Bool returns a named bool argument.
func (a Args) Bool(name string) (bool, error) { return argAs[bool](a, name) }

// String returns a named string argument.
func (a Args) String(name string) (string, error) { return argAs[string](a, name) }

// Slice returns a named array or tuple argument.
func (a Args) Slice(name string) ([]any, error) { return argAs[[]any](a, name) }
