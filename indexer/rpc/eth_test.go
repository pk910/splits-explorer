package rpc

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/pk910/splits-explorer/indexer/rpc/rpctest"
)

func hash(fill byte) string { return "0x" + strings.Repeat(hex.EncodeToString([]byte{fill}), 32) }

func address(fill byte) string { return "0x" + strings.Repeat(hex.EncodeToString([]byte{fill}), 20) }

func filled(fill byte, size int) []byte {
	out := make([]byte, size)
	for i := range out {
		out[i] = fill
	}

	return out
}

func logJSON(block uint64, index uint64, extra map[string]any) map[string]any {
	log := map[string]any{
		"address":          address(0xaa),
		"topics":           []string{hash(0x01), hash(0x02)},
		"data":             "0x0102",
		"blockNumber":      rpctest.Quantity(block),
		"blockHash":        hash(0xbb),
		"transactionHash":  hash(0xcc),
		"transactionIndex": "0x3",
		"logIndex":         rpctest.Quantity(index),
		"removed":          false,
	}

	for key, value := range extra {
		log[key] = value
	}

	return log
}

// fakeNode answers the typed methods with fixed data.
func fakeNode(t *testing.T, filters *[]map[string]any) rpctest.Handler {
	t.Helper()

	return func(method string, params []json.RawMessage) (any, *rpctest.Error) {
		switch method {
		case "eth_chainId":
			return "0x2105", nil
		case "eth_getBlockByNumber":
			var reference string
			require.NoError(t, json.Unmarshal(params[0], &reference))

			var full bool
			require.NoError(t, json.Unmarshal(params[1], &full))
			require.False(t, full)

			switch reference {
			case "finalized":
				return map[string]any{
					"number": "0x64", "hash": hash(0x11), "parentHash": hash(0x10), "timestamp": "0x6502b0c0",
					"transactions": []string{},
				}, nil
			case "latest":
				return map[string]any{"number": "0x70", "hash": hash(0x12), "parentHash": hash(0x11),
					"timestamp": "0x6502b100"}, nil
			case "safe":
				return nil, &rpctest.Error{Code: -32602, Message: "invalid argument 0: unknown tag"}
			case "0x3e7":
				return nil, nil
			case "0x3e8":
				return map[string]any{"number": "0x1", "hash": hash(0x13), "timestamp": "0x1"}, nil
			}

			number, err := decodeQuantity(reference)
			require.NoError(t, err)

			return map[string]any{
				"number": reference, "hash": hash(byte(number)), "parentHash": hash(byte(number - 1)),
				"timestamp": rpctest.Quantity(1_700_000_000 + number*12),
			}, nil
		case "eth_getLogs":
			var filter map[string]any
			require.NoError(t, json.Unmarshal(params[0], &filter))

			*filters = append(*filters, filter)

			switch filter["fromBlock"] {
			case "0x1":
				return []any{
					logJSON(1, 0, nil),
					logJSON(2, 5, map[string]any{"blockTimestamp": "0x6502b0c0", "data": "0x"}),
				}, nil
			case "0x2":
				return nil, nil
			case "0x3":
				return nil, &rpctest.Error{Code: -32602, Message: "range 19999 exceeds limit of 10000"}
			case "0x4":
				return []any{logJSON(99, 0, nil)}, nil
			case "0x5":
				return []any{logJSON(5, 0, map[string]any{"topics": []string{"0x01"}})}, nil
			default:
				return nil, &rpctest.Error{Code: -32005, Message: "query returned more than 10000 results. " +
					"Try with this block range [0x6, 0x8]."}
			}
		case "eth_getTransactionByHash":
			var requested string
			require.NoError(t, json.Unmarshal(params[0], &requested))

			switch requested {
			case hash(0x01):
				return map[string]any{
					"hash": requested, "from": address(0x0a), "to": address(0x0b), "input": "0x7601f782",
					"value": "0xde0b6b3a7640000", "blockNumber": "0x10", "transactionIndex": "0x2",
				}, nil
			case hash(0x02):
				return map[string]any{
					"hash": requested, "from": address(0x0a), "to": nil, "input": "0x",
					"value": "0x0", "blockNumber": nil, "transactionIndex": nil,
				}, nil
			default:
				return nil, nil
			}
		case "eth_getTransactionReceipt":
			var requested string
			require.NoError(t, json.Unmarshal(params[0], &requested))

			if requested != hash(0x01) {
				return nil, nil
			}

			return map[string]any{
				"transactionHash": requested, "blockNumber": "0x10", "transactionIndex": "0x2",
				"from": address(0x0a), "to": address(0x0b), "contractAddress": nil, "status": "0x1",
				"logs": []any{logJSON(16, 7, nil)},
			}, nil
		case "eth_call":
			var message map[string]string
			require.NoError(t, json.Unmarshal(params[0], &message))

			var block string
			require.NoError(t, json.Unmarshal(params[1], &block))
			require.Equal(t, "latest", block)
			require.Equal(t, message["input"], message["data"])

			switch message["to"] {
			case address(0x01):
				return "0x" + strings.Repeat("00", 31) + "12", nil
			case address(0x02):
				return nil, &rpctest.Error{Code: 3, Message: "execution reverted"}
			case address(0x03):
				return "0x", nil
			default:
				return message["input"], nil
			}
		default:
			return nil, &rpctest.Error{Code: -32601, Message: "the method " + method + " does not exist"}
		}
	}
}

func TestTypedMethods(t *testing.T) {
	var filters []map[string]any

	server := rpctest.NewServer(t, fakeNode(t, &filters))
	client, _ := newTestClient(t, Config{MaxBatchSize: 3}, server)
	ctx := context.Background()

	t.Run("chain id", func(t *testing.T) {
		id, err := client.ChainID(ctx)
		require.NoError(t, err)
		assert.Equal(t, uint64(8453), id)
	})

	t.Run("blocks", func(t *testing.T) {
		finalized, err := client.BlockByTag(ctx, TagFinalized)
		require.NoError(t, err)
		assert.Equal(t, &Block{
			Number: 100, Hash: filled(0x11, 32), ParentHash: filled(0x10, 32), Timestamp: 0x6502b0c0,
		}, finalized)

		latest, err := client.BlockByTag(ctx, TagLatest)
		require.NoError(t, err)
		assert.Equal(t, uint64(112), latest.Number)

		_, err = client.BlockByTag(ctx, TagSafe)
		var failure *Error
		require.ErrorAs(t, err, &failure)

		block, err := client.BlockByNumber(ctx, 20)
		require.NoError(t, err)
		assert.Equal(t, uint64(20), block.Number)
		assert.Equal(t, uint64(1_700_000_240), block.Timestamp)

		_, err = client.BlockByNumber(ctx, 999)
		require.ErrorIs(t, err, ErrNotFound)

		before := len(server.Batches())
		blocks, err := client.BlocksByNumber(ctx, []uint64{5, 9, 7, 8, 6})
		require.NoError(t, err)
		require.Len(t, blocks, 5)

		for i, number := range []uint64{5, 9, 7, 8, 6} {
			assert.Equal(t, number, blocks[i].Number)
			assert.Equal(t, 1_700_000_000+number*12, blocks[i].Timestamp)
		}

		assert.Equal(t, []int{3, 2}, server.Batches()[before:])

		_, err = client.BlocksByNumber(ctx, []uint64{5, 999})
		require.ErrorIs(t, err, ErrNotFound)

		// A node that answers with another block than the one asked for.
		_, err = client.BlocksByNumber(ctx, []uint64{1000})
		require.ErrorContains(t, err, "asked for block 1000")

		none, err := client.BlocksByNumber(ctx, nil)
		require.NoError(t, err)
		assert.Empty(t, none)
	})

	t.Run("logs", func(t *testing.T) {
		filters = nil

		logs, err := client.Logs(ctx, &LogFilter{
			FromBlock: 1, ToBlock: 2,
			Addresses: [][]byte{filled(0xaa, 20), filled(0xab, 20)},
			Topics:    [][][]byte{{filled(0x01, 32), filled(0x09, 32)}, nil, {filled(0x03, 32)}},
		})
		require.NoError(t, err)
		require.Len(t, logs, 2)

		assert.Equal(t, Log{
			Address: filled(0xaa, 20), Topics: [][]byte{filled(0x01, 32), filled(0x02, 32)},
			Data: []byte{1, 2}, BlockNumber: 1, BlockHash: filled(0xbb, 32), TxHash: filled(0xcc, 32),
			TxIndex: 3, LogIndex: 0,
		}, logs[0])
		assert.True(t, logs[1].HasTimestamp)
		assert.Equal(t, uint64(0x6502b0c0), logs[1].Timestamp)
		assert.Equal(t, []byte{}, logs[1].Data)
		assert.Equal(t, uint64(5), logs[1].LogIndex)

		assert.Equal(t, map[string]any{
			"fromBlock": "0x1", "toBlock": "0x2",
			"address": []any{address(0xaa), address(0xab)},
			"topics":  []any{[]any{hash(0x01), hash(0x09)}, nil, []any{hash(0x03)}},
		}, filters[0])

		empty, err := client.Logs(ctx, &LogFilter{FromBlock: 2, ToBlock: 2})
		require.NoError(t, err)
		assert.Empty(t, empty)
		assert.Equal(t, map[string]any{"fromBlock": "0x2", "toBlock": "0x2"}, filters[1])

		_, err = client.Logs(ctx, &LogFilter{FromBlock: 3, ToBlock: 20002})
		require.ErrorIs(t, err, ErrRangeTooLarge)
		assert.True(t, IsLimit(err))

		_, err = client.Logs(ctx, &LogFilter{FromBlock: 6, ToBlock: 5000})
		require.ErrorIs(t, err, ErrTooManyResults)

		var failure *Error
		require.ErrorAs(t, err, &failure)
		assert.True(t, failure.HasSuggestion)
		assert.Equal(t, uint64(8), failure.SuggestedTo)

		// A log outside the range, a malformed topic, a reversed range.
		_, err = client.Logs(ctx, &LogFilter{FromBlock: 4, ToBlock: 4})
		require.ErrorContains(t, err, "returned a log of block 99")

		_, err = client.Logs(ctx, &LogFilter{FromBlock: 5, ToBlock: 5})
		require.ErrorContains(t, err, "malformed topic")

		_, err = client.Logs(ctx, &LogFilter{FromBlock: 5, ToBlock: 4})
		require.Error(t, err)
	})

	t.Run("transactions", func(t *testing.T) {
		transaction, err := client.TransactionByHash(ctx, filled(0x01, 32))
		require.NoError(t, err)
		assert.Equal(t, &Transaction{
			Hash: filled(0x01, 32), From: filled(0x0a, 20), To: filled(0x0b, 20),
			Input: []byte{0x76, 0x01, 0xf7, 0x82}, Value: big.NewInt(1_000_000_000_000_000_000),
			BlockNumber: 16, Index: 2, Mined: true,
		}, transaction)

		pending, err := client.TransactionByHash(ctx, filled(0x02, 32))
		require.NoError(t, err)
		assert.Nil(t, pending.To)
		assert.False(t, pending.Mined)
		assert.Equal(t, []byte{}, pending.Input)
		assert.Equal(t, 0, pending.Value.Sign())

		_, err = client.TransactionByHash(ctx, filled(0x03, 32))
		require.ErrorIs(t, err, ErrNotFound)

		receipt, err := client.TransactionReceipt(ctx, filled(0x01, 32))
		require.NoError(t, err)
		assert.True(t, receipt.Success)
		assert.Equal(t, uint64(16), receipt.BlockNumber)
		assert.Nil(t, receipt.ContractAddress)
		require.Len(t, receipt.Logs, 1)
		assert.Equal(t, uint64(7), receipt.Logs[0].LogIndex)

		_, err = client.TransactionReceipt(ctx, filled(0x03, 32))
		require.ErrorIs(t, err, ErrNotFound)
	})

	t.Run("call", func(t *testing.T) {
		result, err := client.CallContract(ctx, filled(0x01, 20), []byte{0x31, 0x3c, 0xe5, 0x67})
		require.NoError(t, err)
		assert.Equal(t, byte(18), result[31])

		_, err = client.CallContract(ctx, filled(0x02, 20), []byte{1})
		require.ErrorIs(t, err, ErrReverted)

		empty, err := client.CallContract(ctx, filled(0x03, 20), []byte{1})
		require.NoError(t, err)
		assert.Empty(t, empty)

		echoed, err := client.CallContract(ctx, filled(0x04, 20), []byte{0xde, 0xad})
		require.NoError(t, err)
		assert.Equal(t, []byte{0xde, 0xad}, echoed)
	})

}

func TestHexCodec(t *testing.T) {
	good := map[string][]byte{"0x": {}, "0x00": {0}, "0xabc": {0x0a, 0xbc}, "0xDEAD": {0xde, 0xad}}
	for text, want := range good {
		decoded, err := decodeHex(text)
		require.NoError(t, err, text)
		assert.Equal(t, want, decoded)
	}

	for _, text := range []string{"", "00", "0xzz", "x"} {
		_, err := decodeHex(text)
		require.Error(t, err, text)
	}

	for text, want := range map[string]uint64{"0x0": 0, "0x10": 16, "0xffffffffffffffff": 1<<64 - 1} {
		value, err := decodeQuantity(text)
		require.NoError(t, err, text)
		assert.Equal(t, want, value)
		assert.Equal(t, text, encodeQuantity(value))
	}

	for _, text := range []string{"", "0x", "10", "0x10000000000000000", "0xg"} {
		_, err := decodeQuantity(text)
		require.Error(t, err, text)
	}

	var transaction Transaction
	require.Error(t, json.Unmarshal([]byte(`{"hash":5}`), &transaction))
	require.Error(t, json.Unmarshal([]byte(`{"hash":"0x01","from":"0x02"}`), &transaction))

	var block Block
	require.Error(t, json.Unmarshal([]byte(`{"hash":"`+hash(1)+`"}`), &block))

	var log Log
	require.Error(t, json.Unmarshal([]byte(`{"address":"0x01"}`), &log))
}
