package hints

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"strings"

	"github.com/pk910/splits-explorer/indexer/chain"
)

// balanceOfCall is the selector of balanceOf(address): 0x70a08231.
var balanceOfCall = []byte{0x70, 0xa0, 0x82, 0x31}

// maxAnswer bounds what is read of an answer.
const maxAnswer = 1 << 20

// reader reads a chain through one public endpoint at one block. Every
// read waits for its turn in the budget first.
type reader struct {
	client   *http.Client
	endpoint string
	block    uint64
	turn     func(ctx context.Context) error
}

var _ chain.Caller = (*reader)(nil)

func (r *reader) request(ctx context.Context, method string, params ...any) (json.RawMessage, error) {
	if err := r.turn(ctx); err != nil {
		return nil, err
	}

	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := r.client.Do(req)
	if err != nil {
		// The error of the client carries the address, which is public.
		return nil, err
	}

	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("hints: the endpoint answered %d", resp.StatusCode)
	}

	var answer struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}

	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, fmt.Errorf("hints: the endpoint's answer: %w", err)
	}

	if answer.Error != nil {
		// Code 3 is what nodes give a call that reverted; some say it in
		// words only.
		if answer.Error.Code == 3 || strings.Contains(strings.ToLower(answer.Error.Message), "revert") {
			return nil, chain.ErrReverted
		}

		return nil, fmt.Errorf("hints: the endpoint answered error %d: %s", answer.Error.Code, answer.Error.Message)
	}

	return answer.Result, nil
}

// finalized returns the number of the finalized block.
func (r *reader) finalized(ctx context.Context) (uint64, error) {
	result, err := r.request(ctx, "eth_getBlockByNumber", "finalized", false)
	if err != nil {
		return 0, err
	}

	var block struct {
		Number string `json:"number"`
	}

	if err := json.Unmarshal(result, &block); err != nil || !strings.HasPrefix(block.Number, "0x") {
		return 0, errors.New("hints: the endpoint returned no finalized block")
	}

	return strconv.ParseUint(block.Number[2:], 16, 64)
}

// Call runs eth_call at the reader's block.
func (r *reader) Call(ctx context.Context, to, data []byte) ([]byte, error) {
	result, err := r.request(ctx, "eth_call",
		map[string]string{"to": "0x" + hex.EncodeToString(to), "data": "0x" + hex.EncodeToString(data)},
		"0x"+strconv.FormatUint(r.block, 16))
	if err != nil {
		return nil, err
	}

	var encoded string
	if err := json.Unmarshal(result, &encoded); err != nil || !strings.HasPrefix(encoded, "0x") {
		return nil, errors.New("hints: the endpoint returned no call result")
	}

	return hex.DecodeString(encoded[2:])
}

// balanceOf returns what an address holds of a token. A token that reverts
// or returns nothing holds nothing.
func (r *reader) balanceOf(ctx context.Context, token, holder []byte) (*big.Int, error) {
	data := make([]byte, 0, len(balanceOfCall)+32)
	data = append(data, balanceOfCall...)
	data = append(data, make([]byte, 12)...)
	data = append(data, holder...)

	out, err := r.Call(ctx, token, data)
	if errors.Is(err, chain.ErrReverted) {
		return new(big.Int), nil
	}

	if err != nil {
		return nil, err
	}

	if len(out) != 32 {
		return new(big.Int), nil
	}

	return new(big.Int).SetBytes(out), nil
}

// nativeBalance returns what an address holds of the chain's own currency
// at the reader's block.
func (r *reader) nativeBalance(ctx context.Context, holder []byte) (*big.Int, error) {
	result, err := r.request(ctx, "eth_getBalance", "0x"+hex.EncodeToString(holder), "0x"+strconv.FormatUint(r.block, 16))
	if err != nil {
		return nil, err
	}

	var encoded string
	if err := json.Unmarshal(result, &encoded); err != nil || !strings.HasPrefix(encoded, "0x") {
		return nil, errors.New("hints: the endpoint returned no balance")
	}

	balance, ok := new(big.Int).SetString(encoded[2:], 16)
	if !ok {
		return nil, errors.New("hints: the endpoint returned no balance")
	}

	return balance, nil
}
