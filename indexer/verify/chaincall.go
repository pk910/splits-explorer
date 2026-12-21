package verify

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/rpc"
)

// ChainSource is the part of rpc.Client the chain check uses.
type ChainSource interface {
	Do(ctx context.Context, calls ...*rpc.Call) error
	BlockByTag(ctx context.Context, tag rpc.BlockTag) (*rpc.Block, error)
	Logs(ctx context.Context, filter *rpc.LogFilter) ([]rpc.Log, error)
}

// callGroup is the number of eth_calls handed to the client at once. The
// client paces them by the endpoint's rate, counting every call, but sends
// a group as one burst. Providers that meter by the second refuse part of a
// larger burst (measured 2026-12-21 on Infura while the key was also used
// elsewhere: single elements of a batch of 100, and at times of 10, come
// back as "Too Many Requests"; batches of 6 passed). So the groups are
// small, and a group the endpoint keeps refusing is cut in half.
const callGroup = 5

// A single call the endpoint does not take is tried again maxStalls times,
// stallPause apart, on top of the client's own attempts.
const maxStalls = 10

// stallPause is a variable so that tests need not wait.
var stallPause = 20 * time.Second

// The read functions of the contracts, by ABI file and signature.
var (
	fnGetHash         = mustFunction("polygon.SplitMain", "getHash(address)")
	fnGetETHBalance   = mustFunction("polygon.SplitMain", "getETHBalance(address)")
	fnGetERC20Balance = mustFunction("polygon.SplitMain", "getERC20Balance(address,address)")
	fnSplitHash       = mustFunction("PullSplit", "splitHash()")
	fnBalanceOf       = mustFunction("SplitsWarehouse", "balanceOf(address,uint256)")
)

func mustFunction(abiName, signature string) *abi.Function {
	declared, err := abi.Embedded(abiName)
	if err != nil {
		panic(fmt.Sprintf("verify: ABI %s: %v", abiName, err))
	}

	function, ok := declared.Function(signature)
	if !ok {
		panic(fmt.Sprintf("verify: ABI %s has no function %s", abiName, signature))
	}

	return function
}

func mustTopic(abiName, signature string) []byte {
	declared, err := abi.Embedded(abiName)
	if err != nil {
		panic(fmt.Sprintf("verify: ABI %s: %v", abiName, err))
	}

	event, ok := declared.Event(signature)
	if !ok {
		panic(fmt.Sprintf("verify: ABI %s has no event %s", abiName, signature))
	}

	return event.Topic
}

// read is one contract read and its outcome.
type read struct {
	to   []byte
	data []byte

	// out is the return data. reverted is set when the call reverted or
	// returned nothing (an address without code); err holds any other
	// failure of this one call.
	out      []byte
	reverted bool
	err      error
}

// blockLatest is the block parameter of a read at the head of the chain.
const blockLatest = string(rpc.TagLatest)

func blockNumber(number uint64) string {
	return "0x" + strconv.FormatUint(number, 16)
}

// readAll runs the reads at one block. It returns an error only if the
// endpoint could not be asked at all; the outcome of each read is in it.
func readAll(ctx context.Context, source ChainSource, block string, reads []*read) error {
	size, stalls := callGroup, 0

	for start := 0; start < len(reads); {
		group := reads[start:min(start+size, len(reads))]

		err := readGroup(ctx, source, block, group)

		switch {
		case err == nil:
			start += len(group)
			stalls = 0
		case ctx.Err() != nil:
			return ctx.Err()
		case size > 1:
			size = (size + 1) / 2
		case stalls < maxStalls && errors.Is(err, rpc.ErrUnavailable):
			// The client has given up after its own attempts. A check
			// that has made hundreds of reads waits rather than fails.
			stalls++

			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(stallPause):
			}
		default:
			return fmt.Errorf("verify: eth_call: %w", err)
		}
	}

	return nil
}

// readGroup sends one group of reads.
func readGroup(ctx context.Context, source ChainSource, block string, group []*read) error {
	calls := make([]*rpc.Call, 0, len(group))
	results := make([]string, len(group))

	for i, item := range group {
		encoded := "0x" + hex.EncodeToString(item.data)
		message := map[string]any{
			"to": "0x" + hex.EncodeToString(item.to),
			// "input" is the name of the specification; older nodes know
			// only "data".
			"input": encoded,
			"data":  encoded,
		}

		calls = append(calls, &rpc.Call{
			Method: "eth_call",
			Params: []any{message, block},
			Result: &results[i],
		})
	}

	if err := source.Do(ctx, calls...); err != nil {
		return err
	}

	for i, item := range group {
		item.out, item.reverted, item.err = nil, false, nil

		switch err := calls[i].Err; {
		case errors.Is(err, rpc.ErrReverted):
			item.reverted = true
		case err != nil:
			item.err = err
		default:
			out, err := hex.DecodeString(strings.TrimPrefix(results[i], "0x"))
			if err != nil {
				item.err = fmt.Errorf("verify: eth_call returned malformed data: %w", err)

				continue
			}

			item.out, item.reverted = out, len(out) == 0
		}
	}

	return nil
}

// outputWord returns the single 32-byte value a read returned.
func (r *read) outputWord() ([]byte, error) {
	switch {
	case r.err != nil:
		return nil, r.err
	case r.reverted:
		return nil, rpc.ErrReverted
	case len(r.out) != wordSize:
		return nil, fmt.Errorf("verify: eth_call returned %d bytes, want %d", len(r.out), wordSize)
	}

	return r.out, nil
}

func newRead(to []byte, function *abi.Function, inputs ...any) (*read, error) {
	data, err := function.EncodeInput(inputs...)
	if err != nil {
		return nil, fmt.Errorf("verify: encode %s: %w", function.Signature, err)
	}

	return &read{to: to, data: data}, nil
}

// tokenID is the id of a token in the warehouse: its address as a number.
func tokenID(token []byte) *big.Int {
	return new(big.Int).SetBytes(token)
}
