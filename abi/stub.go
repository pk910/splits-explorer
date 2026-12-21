package abi

// This file holds the not-yet-built internals behind the frozen API of
// abi.go. The chain access stream replaces it.

type abiType struct{}

func keccak256(_ ...[]byte) []byte { return nil }

func parse(_ []byte) (*ABI, error) { return nil, ErrNotImplemented }

func embedded(_ string) (*ABI, error) { return nil, ErrNotImplemented }

func decodeEvent(_ *Event, _ [][]byte, _ []byte) (Args, error) {
	return Args{}, ErrNotImplemented
}

func decodeInput(_ *Function, _ []byte) (Args, error) { return Args{}, ErrNotImplemented }

func encodeInput(_ *Function, _ []any) ([]byte, error) { return nil, ErrNotImplemented }

func decodeOutput(_ *Function, _ []byte) (Args, error) { return Args{}, ErrNotImplemented }
