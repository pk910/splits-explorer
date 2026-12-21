package protocol

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/chain"
)

// This file holds what the two ExecCalls handlers of the area share
// (swapper.mapping.ts and pass-through-wallet.mapping.ts): the calls of the
// event and the reading of the transaction's other logs. The subgraph
// declares both handlers with "receipt: true" and walks event.receipt.logs.

// TransactionLogReader is implemented by a Txn that can return all logs of a
// transaction. The ExecCalls handlers of swappers and of diversifier wallets
// need them: besides the log being handled they look at every ERC-20
// Transfer and WETH Deposit and Withdrawal the transaction emitted, from any
// contract.
//
// It is not part of Txn, whose definition is frozen. A Txn that does not
// implement it makes those handlers fail with ErrNoTransactionLogs.
type TransactionLogReader interface {
	// TransactionLogs returns the logs of the transaction's receipt, in
	// log order. Only Address, Topics and Data of the logs are used. The
	// logs of a mined transaction never change, so reading them later
	// than the subgraph did gives the same result.
	TransactionLogs(ctx context.Context, txHash []byte) ([]chain.Log, error)
}

// ErrNoTransactionLogs is returned by a handler that needs the logs of a
// transaction when the Txn cannot provide them.
var ErrNoTransactionLogs = errors.New("protocol: the batch view cannot read transaction logs")

// ErrMalformedLog is returned for a Transfer, Deposit or Withdrawal log
// without the indexed arguments the mappings read. The subgraph stops on
// such a log (an index past the end of the topics).
var ErrMalformedLog = errors.New("protocol: log lacks the topics of its event")

// transactionLogs is event.receipt.logs.
func (r *logRun) transactionLogs(ctx context.Context) ([]chain.Log, error) {
	reader, ok := r.txn.(TransactionLogReader)
	if !ok {
		return nil, fmt.Errorf("%w (transaction %s)", ErrNoTransactionLogs, r.txHash)
	}

	logs, err := reader.TransactionLogs(ctx, r.log.TxHash)
	if err != nil {
		return nil, fmt.Errorf("protocol: logs of transaction %s: %w", r.txHash, err)
	}

	return logs, nil
}

func mustTopic(text string) []byte {
	topic, err := hex.DecodeString(text)
	if err != nil || len(topic) != 32 {
		panic("protocol: bad topic constant " + text)
	}

	return topic
}

// TRANSFER_EVENT_TOPIC, WETH_DEPOSIT_EVENT_TOPIC and
// WETH_WITHDRAWAL_EVENT_TOPIC of helpers.ts: Transfer(address,address,uint256),
// Deposit(address,uint256) and Withdrawal(address,uint256).
var (
	topicTransfer       = mustTopic("ddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef")
	topicWethDeposit    = mustTopic("e1fffcc4923d04b559f4d29a8bfc6cda04eb5b0d3c460751c2402c5c5cc9109c")
	topicWethWithdrawal = mustTopic("7fcf532c15f0a6db0bd6d0e038bea71d30d808c7d98cb3bf7268a95bf5081b65")
)

// fundsKind tells which of the three events a log of a transaction is.
type fundsKind uint8

const (
	fundsNone fundsKind = iota
	fundsTransfer
	fundsWethDeposit
	fundsWethWithdrawal
)

// fundsLog is what the ExecCalls handlers read from a log of the
// transaction.
type fundsLog struct {
	kind fundsKind
	// token is the emitting contract.
	token []byte
	// from is the sender of a Transfer, the depositor of a Deposit and the
	// account a Withdrawal pays out to.
	from []byte
	// to is the receiver of a Transfer.
	to     []byte
	amount *big.Int
}

// topicAddress is getAddressHexFromBytes32 of helpers.ts: the last 20 bytes
// of a topic.
func topicAddress(log *chain.Log, index int) ([]byte, error) {
	if index >= len(log.Topics) || len(log.Topics[index]) != 32 {
		return nil, fmt.Errorf("%w: log %d of %s has %d topics", ErrMalformedLog, log.LogIndex,
			hexAddress(log.TxHash), len(log.Topics))
	}

	return log.Topics[index][12:], nil
}

// movedFunds classifies a log of the transaction and reads it the way the
// mappings do. The amount is the whole data of the log read as one
// big-endian number, whatever its length: an ERC-721 Transfer, which has the
// same topic and no data, gives zero.
func movedFunds(log *chain.Log) (fundsLog, error) {
	if len(log.Topics) == 0 {
		return fundsLog{}, nil
	}

	out := fundsLog{token: log.Address, amount: new(big.Int).SetBytes(log.Data)}

	switch {
	case bytes.Equal(log.Topics[0], topicTransfer):
		out.kind = fundsTransfer
	case bytes.Equal(log.Topics[0], topicWethDeposit):
		out.kind = fundsWethDeposit
	case bytes.Equal(log.Topics[0], topicWethWithdrawal):
		out.kind = fundsWethWithdrawal
	default:
		return fundsLog{}, nil
	}

	var err error

	if out.from, err = topicAddress(log, 1); err != nil {
		return fundsLog{}, err
	}

	if out.kind == fundsTransfer {
		if out.to, err = topicAddress(log, 2); err != nil {
			return fundsLog{}, err
		}
	}

	return out, nil
}

// execCall is one call of an ExecCalls event, without its calldata.
type execCall struct {
	to    []byte
	value *big.Int
}

// execCalls reads the calls of an ExecCalls event:
// (address to, uint256 value, bytes data)[] calls.
func execCalls(args abi.Args) ([]execCall, error) {
	list, err := argList(args, "calls")
	if err != nil {
		return nil, err
	}

	out := make([]execCall, 0, len(list))

	for _, item := range list {
		tuple, err := tupleValue(item, "call", 3)
		if err != nil {
			return nil, err
		}

		var call execCall

		if call.to, err = addressValue(tuple[0], "call.to"); err != nil {
			return nil, err
		}

		if call.value, err = uintValue(tuple[1], "call.value"); err != nil {
			return nil, err
		}

		out = append(out, call)
	}

	return out, nil
}
