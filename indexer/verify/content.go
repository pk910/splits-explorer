// Package verify compares stores: two stores of a chain with each other,
// address by address, and samples of a store with the chain itself.
//
// Everything is read through package ledger, the way the indexer reads it.
package verify

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/status"
	"github.com/pk910/splits-explorer/indexer/store"
)

type storeReader struct {
	st store.Store
}

// Reader returns the files of a store for package ledger.
func Reader(st store.Store) ledger.Reader { return storeReader{st: st} }

func (r storeReader) Read(ctx context.Context, key string) ([]byte, bool, error) {
	data, _, err := r.st.Get(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return nil, false, nil
	}

	if err != nil {
		return nil, false, err
	}

	return data, true, nil
}

// HexAddr formats an address or hash: 0x and lower-case hex digits.
func HexAddr(value []byte) string { return "0x" + hex.EncodeToString(value) }

const addressDigits = 40

// Addresses calls fn for every address of a chain that has a head whose
// key starts with the given hex digits of an address, in ascending order.
func Addresses(ctx context.Context, st store.Store, chain uint64, digits string, fn func(address []byte) error) error {
	prefix := files.HeadKey(chain, nil)

	err := st.List(ctx, prefix+digits, func(key string) error {
		rest := strings.TrimPrefix(key, prefix)
		if len(rest) != addressDigits {
			return nil
		}

		address, err := hex.DecodeString(rest)
		if err != nil {
			return nil //nolint:nilerr // not the key of a head
		}

		return fn(address)
	})
	if err != nil {
		return fmt.Errorf("verify: list the addresses of chain %d: %w", chain, err)
	}

	return nil
}

// ErrNoCursor is returned for a chain that has no cursor in a store.
var ErrNoCursor = errors.New("verify: the store has no cursor for the chain")

// ReadCursor reads the cursor of a chain.
func ReadCursor(ctx context.Context, st store.Store, chain uint64) (*status.Cursor, error) {
	data, _, err := st.Get(ctx, files.CursorKey(chain))
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w (chain %d)", ErrNoCursor, chain)
	}

	if err != nil {
		return nil, fmt.Errorf("verify: read the cursor of chain %d: %w", chain, err)
	}

	return status.DecodeCursor(data)
}

// tokenFields are the names of the fields that hold the position of a token
// in the token table of a file.
var tokenFields = map[protoreflect.Name]bool{
	"token": true, "input_token": true, "output_token": true, "base": true, "quote": true,
}

// Text renders a message of the store as text in which every token is its
// address, so that the content of two files can be compared whatever the
// order of their token tables. token returns the address at a position.
func Text(message proto.Message, token func(position uint32) []byte) string {
	if message == nil {
		return ""
	}

	var out strings.Builder

	writeMessage(&out, message.ProtoReflect(), token)

	return out.String()
}

func writeMessage(out *strings.Builder, message protoreflect.Message, token func(uint32) []byte) {
	fields := message.Descriptor().Fields()
	first := true

	out.WriteByte('{')

	for i := range fields.Len() {
		field := fields.Get(i)
		isToken := field.Kind() == protoreflect.Uint32Kind && tokenFields[field.Name()]

		// A token at position 0 is the default value of its field and
		// still a token.
		if !message.Has(field) && !isToken {
			continue
		}

		if !first {
			out.WriteByte(' ')
		}

		first = false

		out.WriteString(string(field.Name()))
		out.WriteByte('=')

		value := message.Get(field)

		switch {
		case isToken:
			out.WriteString(HexAddr(token(uint32(value.Uint()))))
		case field.IsList():
			list := value.List()

			out.WriteByte('[')

			for n := range list.Len() {
				if n > 0 {
					out.WriteByte(' ')
				}

				writeValue(out, field, list.Get(n), token)
			}

			out.WriteByte(']')
		default:
			writeValue(out, field, value, token)
		}
	}

	out.WriteByte('}')
}

func writeValue(out *strings.Builder, field protoreflect.FieldDescriptor, value protoreflect.Value, token func(uint32) []byte) {
	switch field.Kind() {
	case protoreflect.MessageKind:
		writeMessage(out, value.Message(), token)
	case protoreflect.BytesKind:
		out.WriteString(HexAddr(value.Bytes()))
	case protoreflect.EnumKind:
		if named := field.Enum().Values().ByNumber(value.Enum()); named != nil {
			out.WriteString(string(named.Name()))
		} else {
			out.WriteString(strconv.Itoa(int(value.Enum())))
		}
	case protoreflect.StringKind:
		out.WriteString(strconv.Quote(value.String()))
	default:
		out.WriteString(value.String())
	}
}
