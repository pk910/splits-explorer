package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"strings"

	"github.com/pk910/splits-explorer/indexer/chain"
)

// This file is the only place that knows how the two ERC-20 metadata calls
// are encoded. Package abi has the general codec, but its implementation is
// built by another stream; once it is there, erc20Symbol and erc20Decimals
// can be rewritten on top of abi.Embedded("ERC20") without touching their
// callers.

var (
	// symbolCall is the calldata of symbol(): the selector 0x95d89b41.
	symbolCall = []byte{0x95, 0xd8, 0x9b, 0x41}
	// decimalsCall is the calldata of decimals(): the selector 0x313ce567.
	decimalsCall = []byte{0x31, 0x3c, 0xe5, 0x67}
)

const abiWord = 32

// abiUint reads a 32-byte big-endian word as a uint64. ok is false if the
// word is incomplete or the value does not fit.
func abiUint(data []byte) (value uint64, ok bool) {
	if len(data) < abiWord {
		return 0, false
	}

	for _, b := range data[:abiWord-8] {
		if b != 0 {
			return 0, false
		}
	}

	return binary.BigEndian.Uint64(data[abiWord-8 : abiWord]), true
}

// decodeABIString decodes return data that holds a single ABI string. Bytes
// that are not UTF-8 become U+FFFD, as in the decoder the subgraph ran on.
func decodeABIString(data []byte) (string, bool) {
	offset, ok := abiUint(data)
	if !ok || offset > uint64(len(data)) {
		return "", false
	}

	rest := data[offset:]

	length, ok := abiUint(rest)
	if !ok || length > uint64(len(rest)-abiWord) {
		return "", false
	}

	return strings.ToValidUTF8(string(rest[abiWord:abiWord+length]), "\uFFFD"), true
}

// read runs one metadata call. ok is false if the call reverted; an error is
// anything else, in particular a failing RPC endpoint, which must not be
// mistaken for a token without metadata.
func read(ctx context.Context, caller chain.Caller, token, calldata []byte) (out []byte, ok bool, err error) {
	out, err = caller.Call(ctx, token, calldata)
	if errors.Is(err, chain.ErrReverted) {
		return nil, false, nil
	}

	if err != nil {
		return nil, false, err
	}

	return out, true, nil
}

// erc20Symbol reads symbol() of a token at the latest block. ok is false if
// the call reverts or does not return an ABI string (some old tokens return
// bytes32); the subgraph's try_symbol() reports both as "reverted".
func erc20Symbol(ctx context.Context, caller chain.Caller, token []byte) (symbol string, ok bool, err error) {
	out, ok, err := read(ctx, caller, token, symbolCall)
	if err != nil || !ok {
		return "", false, err
	}

	symbol, ok = decodeABIString(out)

	return symbol, ok, nil
}

// erc20Decimals reads decimals() of a token at the latest block. ok is false
// if the call reverts or returns no number that fits the schema's Int.
func erc20Decimals(ctx context.Context, caller chain.Caller, token []byte) (decimals int32, ok bool, err error) {
	out, ok, err := read(ctx, caller, token, decimalsCall)
	if err != nil || !ok {
		return 0, false, err
	}

	value, ok := abiUint(out)
	if !ok || value > math.MaxInt32 {
		return 0, false, nil
	}

	return int32(value), true, nil
}
