package ledger

import (
	"context"
	"fmt"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// TokenSource knows the symbol and decimals of tokens. A token it knows
// nothing about is returned with its address alone.
type TokenSource interface {
	Token(ctx context.Context, address []byte) (*splitspb.Token, error)
}

// tokenTable is the token table of an account while it is in memory. Every
// message the account holds names its tokens by their position here. A file
// that is written gets a table of its own with only the tokens it mentions
// (fileTable); a file that is read has its positions translated on the way
// in (adopt).
type tokenTable struct {
	addresses [][]byte
	positions map[string]uint32
}

func (t *tokenTable) position(address []byte) uint32 {
	if position, ok := t.positions[string(address)]; ok {
		return position
	}

	if t.positions == nil {
		t.positions = make(map[string]uint32, 8)
	}

	position := uint32(len(t.addresses))
	t.addresses = append(t.addresses, append([]byte(nil), address...))
	t.positions[string(address)] = position

	return position
}

func (t *tokenTable) address(position uint32) []byte {
	if int(position) >= len(t.addresses) {
		return nil
	}

	return t.addresses[position]
}

// adopt takes in the table of a file that was read and returns, for each
// position in the file, the position in this table.
func (t *tokenTable) adopt(tokens []*splitspb.Token) []uint32 {
	mapping := make([]uint32, len(tokens))
	for i, token := range tokens {
		mapping[i] = t.position(token.GetAddress())
	}

	return mapping
}

// translate rewrites a position read from a file. A position the file's
// table does not have is an error of the file.
func translate(mapping []uint32, position *uint32) error {
	if int(*position) >= len(mapping) {
		return fmt.Errorf("ledger: token position %d outside a table of %d tokens", *position, len(mapping))
	}

	*position = mapping[*position]

	return nil
}

// fileTable builds the token table of one file that is written.
type fileTable struct {
	source    *tokenTable
	positions map[uint32]uint32
	order     []uint32
}

func newFileTable(source *tokenTable) *fileTable {
	return &fileTable{source: source, positions: make(map[uint32]uint32, 8)}
}

// ref rewrites a position of the account's table into the file's.
func (f *fileTable) ref(position *uint32) {
	mapped, ok := f.positions[*position]
	if !ok {
		mapped = uint32(len(f.order))
		f.order = append(f.order, *position)
		f.positions[*position] = mapped
	}

	*position = mapped
}

// tokens returns the file's table with what is known about each token.
func (f *fileTable) tokens(ctx context.Context, source TokenSource) ([]*splitspb.Token, error) {
	out := make([]*splitspb.Token, 0, len(f.order))

	for _, position := range f.order {
		address := f.source.address(position)

		token, err := source.Token(ctx, address)
		if err != nil {
			return nil, fmt.Errorf("ledger: token %x: %w", address, err)
		}

		entry := &splitspb.Token{Address: address}
		if token != nil {
			entry.Symbol, entry.Decimals = token.Symbol, token.Decimals
		}

		out = append(out, entry)
	}

	return out, nil
}

// The functions below visit every token position of a message.

func lineRefs(line *splitspb.Line, visit func(*uint32)) {
	for _, amount := range line.GetAmounts() {
		visit(&amount.Token)
	}
}

func memberRefs(member *splitspb.Member, visit func(*uint32)) {
	for _, amount := range member.GetEarned() {
		visit(&amount.Token)
	}
}

func swapTotalRefs(totals []*splitspb.SwapTotal, visit func(*uint32)) {
	for _, total := range totals {
		visit(&total.InputToken)

		for _, output := range total.GetOutputs() {
			visit(&output.Token)
		}
	}
}

// contractRefs visits the token positions of the settings of a contract.
func contractRefs(contract proto.Message, visit func(*uint32)) {
	switch settings := contract.(type) {
	case *splitspb.Waterfall:
		visit(&settings.Token)
	case *splitspb.Vesting:
		for _, stream := range settings.GetStreams() {
			visit(&stream.Token)
		}
	case *splitspb.Swapper:
		visit(&settings.OutputToken)

		for _, override := range settings.GetOverrides() {
			visit(&override.Base)
			visit(&override.Quote)
		}

		swapTotalRefs(settings.GetSwapTotals(), visit)
	case *splitspb.PassThroughWallet:
		swapTotalRefs(settings.GetSwapTotals(), visit)
	case *splitspb.Oracle:
		for _, pair := range settings.GetPairs() {
			visit(&pair.Base)
			visit(&pair.Quote)
		}
	}
}

func detailRefs(detail *splitspb.Detail, visit func(*uint32)) {
	switch body := detail.GetBody().(type) {
	case *splitspb.Detail_Amounts:
		for _, amount := range body.Amounts.GetAmounts() {
			visit(&amount.Token)
		}
	case *splitspb.Detail_Swaps:
		for _, swap := range body.Swaps.GetSwaps() {
			visit(&swap.InputToken)
			visit(&swap.OutputToken)
		}
	}
}

// translating returns a visitor that translates positions read from a file
// and keeps the first error.
func translating(mapping []uint32, failure *error) func(*uint32) {
	return func(position *uint32) {
		if err := translate(mapping, position); err != nil && *failure == nil {
			*failure = err
		}
	}
}

func clone[T proto.Message](message T) T {
	copied, _ := proto.Clone(message).(T)

	return copied
}
