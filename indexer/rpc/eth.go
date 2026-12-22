package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
)

// BlockTag names a block by its role.
type BlockTag string

// Block tags.
const (
	TagLatest    BlockTag = "latest"
	TagSafe      BlockTag = "safe"
	TagFinalized BlockTag = "finalized"
)

// Block holds the header fields the indexer uses.
type Block struct {
	Number     uint64
	Hash       []byte
	ParentHash []byte
	// Timestamp is the Unix time of the block in seconds.
	Timestamp uint64
}

// UnmarshalJSON reads a block as eth_getBlockByNumber returns it.
func (b *Block) UnmarshalJSON(raw []byte) error {
	var wire struct {
		Number     hexUint  `json:"number"`
		Hash       hexBytes `json:"hash"`
		ParentHash hexBytes `json:"parentHash"`
		Timestamp  hexUint  `json:"timestamp"`
	}

	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}

	if !wire.Number.set || !wire.Timestamp.set {
		return errors.New("rpc: block without number or timestamp")
	}

	*b = Block{
		Number:     wire.Number.value,
		Hash:       wire.Hash,
		ParentHash: wire.ParentHash,
		Timestamp:  wire.Timestamp.value,
	}

	return nil
}

// LogFilter selects logs. Both block bounds are inclusive.
type LogFilter struct {
	FromBlock uint64
	ToBlock   uint64
	// Addresses restricts the emitting contracts; empty means any.
	Addresses [][]byte
	// Topics restricts the topics by position: a log matches if, for every
	// position with alternatives, its topic is one of them. An empty
	// position matches anything.
	Topics [][][]byte
}

func (f *LogFilter) params() map[string]any {
	params := map[string]any{
		"fromBlock": encodeQuantity(f.FromBlock),
		"toBlock":   encodeQuantity(f.ToBlock),
	}

	if len(f.Addresses) > 0 {
		addresses := make([]string, 0, len(f.Addresses))
		for _, address := range f.Addresses {
			addresses = append(addresses, encodeHex(address))
		}

		params["address"] = addresses
	}

	if len(f.Topics) > 0 {
		topics := make([]any, 0, len(f.Topics))

		for _, alternatives := range f.Topics {
			if len(alternatives) == 0 {
				topics = append(topics, nil)

				continue
			}

			encoded := make([]string, 0, len(alternatives))
			for _, topic := range alternatives {
				encoded = append(encoded, encodeHex(topic))
			}

			topics = append(topics, encoded)
		}

		params["topics"] = topics
	}

	return params
}

// Log is an event log as a node returns it.
type Log struct {
	Address     []byte
	Topics      [][]byte
	Data        []byte
	BlockNumber uint64
	BlockHash   []byte
	TxHash      []byte
	TxIndex     uint32
	LogIndex    uint64
	// Timestamp is the block's Unix time if the node reports it with the
	// log (field blockTimestamp); HasTimestamp tells whether it did.
	Timestamp    uint64
	HasTimestamp bool
	// Removed is set by a node for a log of a block that was reorganised
	// away.
	Removed bool
}

// UnmarshalJSON reads a log as eth_getLogs and receipts hold it.
func (l *Log) UnmarshalJSON(raw []byte) error {
	var wire struct {
		Address        hexBytes   `json:"address"`
		Topics         []hexBytes `json:"topics"`
		Data           hexBytes   `json:"data"`
		BlockNumber    hexUint    `json:"blockNumber"`
		BlockHash      hexBytes   `json:"blockHash"`
		BlockTimestamp hexUint    `json:"blockTimestamp"`
		TxHash         hexBytes   `json:"transactionHash"`
		TxIndex        hexUint    `json:"transactionIndex"`
		LogIndex       hexUint    `json:"logIndex"`
		Removed        bool       `json:"removed"`
	}

	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}

	if len(wire.Address) != 20 || len(wire.TxHash) != 32 {
		return errors.New("rpc: log with a malformed address or transaction hash")
	}

	// A pending log has no block; the indexer never asks for those.
	if !wire.BlockNumber.set || !wire.LogIndex.set || !wire.TxIndex.set {
		return errors.New("rpc: log without block number, transaction index or log index")
	}

	if wire.TxIndex.value > 1<<32-1 {
		return errors.New("rpc: log with a transaction index out of range")
	}

	topics := make([][]byte, 0, len(wire.Topics))

	for _, topic := range wire.Topics {
		if len(topic) != 32 {
			return errors.New("rpc: log with a malformed topic")
		}

		topics = append(topics, topic)
	}

	*l = Log{
		Address:      wire.Address,
		Topics:       topics,
		Data:         wire.Data,
		BlockNumber:  wire.BlockNumber.value,
		BlockHash:    wire.BlockHash,
		TxHash:       wire.TxHash,
		TxIndex:      uint32(wire.TxIndex.value),
		LogIndex:     wire.LogIndex.value,
		Timestamp:    wire.BlockTimestamp.value,
		HasTimestamp: wire.BlockTimestamp.set,
		Removed:      wire.Removed,
	}

	if l.Data == nil {
		l.Data = []byte{}
	}

	return nil
}

// Transaction holds the fields of a transaction the indexer uses.
type Transaction struct {
	Hash []byte
	From []byte
	// To is nil for a contract creation.
	To    []byte
	Input []byte
	Value *big.Int
	// BlockNumber and Index are set only if Mined is.
	BlockNumber uint64
	Index       uint32
	Mined       bool
}

// UnmarshalJSON reads a transaction as eth_getTransactionByHash returns it.
func (t *Transaction) UnmarshalJSON(raw []byte) error {
	var wire struct {
		Hash        hexBytes `json:"hash"`
		From        hexBytes `json:"from"`
		To          hexBytes `json:"to"`
		Input       hexBytes `json:"input"`
		Value       hexBig   `json:"value"`
		BlockNumber hexUint  `json:"blockNumber"`
		Index       hexUint  `json:"transactionIndex"`
	}

	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}

	if len(wire.Hash) != 32 || len(wire.From) != 20 || (wire.To != nil && len(wire.To) != 20) {
		return errors.New("rpc: transaction with a malformed hash or address")
	}

	if wire.Index.value > 1<<32-1 {
		return errors.New("rpc: transaction index out of range")
	}

	*t = Transaction{
		Hash:        wire.Hash,
		From:        wire.From,
		To:          wire.To,
		Input:       wire.Input,
		Value:       wire.Value.value,
		BlockNumber: wire.BlockNumber.value,
		Index:       uint32(wire.Index.value),
		Mined:       wire.BlockNumber.set,
	}

	if t.Value == nil {
		t.Value = new(big.Int)
	}

	if t.Input == nil {
		t.Input = []byte{}
	}

	return nil
}

// Receipt holds the fields of a transaction receipt the indexer uses.
type Receipt struct {
	TxHash      []byte
	BlockNumber uint64
	Index       uint32
	From        []byte
	// To is nil for a contract creation.
	To []byte
	// ContractAddress is the address a creation transaction deployed to.
	ContractAddress []byte
	// Success is false if the transaction reverted.
	Success bool
	Logs    []Log
}

// UnmarshalJSON reads a receipt as eth_getTransactionReceipt returns it.
func (r *Receipt) UnmarshalJSON(raw []byte) error {
	var wire struct {
		TxHash          hexBytes `json:"transactionHash"`
		BlockNumber     hexUint  `json:"blockNumber"`
		Index           hexUint  `json:"transactionIndex"`
		From            hexBytes `json:"from"`
		To              hexBytes `json:"to"`
		ContractAddress hexBytes `json:"contractAddress"`
		Status          hexUint  `json:"status"`
		Logs            []Log    `json:"logs"`
	}

	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}

	if len(wire.TxHash) != 32 || !wire.BlockNumber.set {
		return errors.New("rpc: receipt without transaction hash or block number")
	}

	if wire.Index.value > 1<<32-1 {
		return errors.New("rpc: transaction index out of range")
	}

	*r = Receipt{
		TxHash:          wire.TxHash,
		BlockNumber:     wire.BlockNumber.value,
		Index:           uint32(wire.Index.value),
		From:            wire.From,
		To:              wire.To,
		ContractAddress: wire.ContractAddress,
		// Receipts from before Byzantium have a state root and no status;
		// none of the contracts followed here is that old.
		Success: wire.Status.set && wire.Status.value == 1,
		Logs:    wire.Logs,
	}

	return nil
}

// one sends a single call and returns its outcome.
func (c *client) one(ctx context.Context, call *Call) error {
	if err := c.Do(ctx, call); err != nil {
		return err
	}

	if call.Err != nil {
		return call.Err
	}

	if call.null {
		return fmt.Errorf("%w: %s", ErrNotFound, call.Method)
	}

	return nil
}

func (c *client) ChainID(ctx context.Context) (uint64, error) {
	var id hexUint

	if err := c.one(ctx, &Call{Method: "eth_chainId", Result: &id}); err != nil {
		return 0, err
	}

	return id.value, nil
}

func (c *client) BlockByNumber(ctx context.Context, number uint64) (*Block, error) {
	return c.block(ctx, encodeQuantity(number))
}

func (c *client) BlockByTag(ctx context.Context, tag BlockTag) (*Block, error) {
	return c.block(ctx, string(tag))
}

func (c *client) block(ctx context.Context, reference string) (*Block, error) {
	block := new(Block)

	// false: transaction hashes only; the transactions are not needed.
	call := &Call{Method: "eth_getBlockByNumber", Params: []any{reference, false}, Result: block}
	if err := c.one(ctx, call); err != nil {
		return nil, err
	}

	// The endpoint that named a block has it: log queries up to this block
	// may go to it without asking where it stands.
	if call.by != nil {
		call.by.saw(block.Number)
	}

	return block, nil
}

func (c *client) BlocksByNumber(ctx context.Context, numbers []uint64) ([]*Block, error) {
	blocks := make([]*Block, len(numbers))
	calls := make([]*Call, len(numbers))

	for i, number := range numbers {
		blocks[i] = new(Block)
		calls[i] = &Call{
			Method: "eth_getBlockByNumber",
			Params: []any{encodeQuantity(number), false},
			Result: blocks[i],
		}
	}

	if err := c.Do(ctx, calls...); err != nil {
		return nil, err
	}

	for i, call := range calls {
		switch {
		case call.Err != nil:
			return nil, fmt.Errorf("block %d: %w", numbers[i], call.Err)
		case call.null:
			return nil, fmt.Errorf("%w: block %d", ErrNotFound, numbers[i])
		case blocks[i].Number != numbers[i]:
			return nil, fmt.Errorf("rpc: asked for block %d, got block %d", numbers[i], blocks[i].Number)
		}
	}

	return blocks, nil
}

func (c *client) Logs(ctx context.Context, filter *LogFilter) ([]Log, error) {
	if filter.FromBlock > filter.ToBlock {
		return nil, fmt.Errorf("rpc: log filter from block %d to block %d", filter.FromBlock, filter.ToBlock)
	}

	logs := make([]Log, 0, 64)

	call := &Call{Method: "eth_getLogs", Params: []any{filter.params()}, Result: &logs}
	if err := c.logs(ctx, call, filter.ToBlock-filter.FromBlock+1, filter.ToBlock); err != nil {
		return nil, err
	}

	if call.Err != nil {
		return nil, call.Err
	}

	// A null result is an empty list on some nodes.
	for i := range logs {
		if logs[i].BlockNumber < filter.FromBlock || logs[i].BlockNumber > filter.ToBlock {
			return nil, fmt.Errorf("rpc: eth_getLogs for blocks %d..%d returned a log of block %d",
				filter.FromBlock, filter.ToBlock, logs[i].BlockNumber)
		}
	}

	return logs, nil
}

func (c *client) TransactionByHash(ctx context.Context, hash []byte) (*Transaction, error) {
	transaction := new(Transaction)

	call := &Call{Method: "eth_getTransactionByHash", Params: []any{encodeHex(hash)}, Result: transaction}
	if err := c.one(ctx, call); err != nil {
		return nil, err
	}

	return transaction, nil
}

func (c *client) TransactionReceipt(ctx context.Context, hash []byte) (*Receipt, error) {
	receipt := new(Receipt)

	call := &Call{Method: "eth_getTransactionReceipt", Params: []any{encodeHex(hash)}, Result: receipt}
	if err := c.one(ctx, call); err != nil {
		return nil, err
	}

	return receipt, nil
}

func (c *client) CallContract(ctx context.Context, to, data []byte) ([]byte, error) {
	var result hexBytes

	message := map[string]any{"to": encodeHex(to)}
	if len(data) > 0 {
		// "input" is the name of the specification; older nodes know only
		// "data". Nodes that know both accept them together if they agree.
		message["input"] = encodeHex(data)
		message["data"] = encodeHex(data)
	}

	call := &Call{Method: "eth_call", Params: []any{message, string(TagLatest)}, Result: &result}
	if err := c.Do(ctx, call); err != nil {
		return nil, err
	}

	if call.Err != nil {
		return nil, call.Err
	}

	if result == nil {
		return []byte{}, nil
	}

	return result, nil
}
