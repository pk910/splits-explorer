// Package inspect prints one file of a store in a form meant for people:
// the message it holds as JSON, with the kind its header names.
package inspect

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// addressSize is the length of an address in bytes.
const addressSize = 20

// View is one file in the form inspect prints.
type View struct {
	Key string `json:"key"`
	// Kind is the kind the header of the file names; empty for the objects
	// that are JSON as they are stored (the status, a chain's cursor).
	Kind string `json:"kind,omitempty"`
	// Bytes is the size of the file as it is stored.
	Bytes int `json:"bytes"`
	// File is the message of the file.
	File json.RawMessage `json:"file"`
}

// ErrUsage is returned for arguments that name no file.
var ErrUsage = errors.New("inspect: not the name of a file")

// messageOf returns an empty message of the kind of file.
func messageOf(kind files.Kind) (proto.Message, error) {
	switch kind {
	case files.KindHead:
		return &splitspb.Head{}, nil
	case files.KindActivityChunk:
		return &splitspb.ActivityChunk{}, nil
	case files.KindActivityIndex:
		return &splitspb.ActivityIndex{}, nil
	case files.KindDetail:
		return &splitspb.Detail{}, nil
	case files.KindMembersPage:
		return &splitspb.MembersPage{}, nil
	case files.KindRelationsChunk:
		return &splitspb.RelationsChunk{}, nil
	case files.KindTotalsPage:
		return &splitspb.TotalsPage{}, nil
	case files.KindFeed:
		return &splitspb.Feed{}, nil
	case files.KindFeedChunk:
		return &splitspb.FeedChunk{}, nil
	case files.KindPrices:
		return &splitspb.Prices{}, nil
	case files.KindTokenList:
		return &splitspb.Tokens{}, nil
	case files.KindContractList:
		return &splitspb.ContractList{}, nil
	case files.KindContractPage:
		return &splitspb.ContractPage{}, nil
	case files.KindListState:
		return &splitspb.ContractListState{}, nil
	case files.KindPriceState:
		return &splitspb.PriceState{}, nil
	case files.KindHintState:
		return &splitspb.HintState{}, nil
	case files.KindContracts:
		return &splitspb.ContractsChunk{}, nil
	case files.KindTokens:
		return &splitspb.TokensChunk{}, nil
	case files.KindJournal:
		return &splitspb.Journal{}, nil
	default:
		return nil, fmt.Errorf("inspect: no message for a file of %s", kind)
	}
}

// isJSON reports whether the object under a key is stored as JSON: the
// status of all chains and the cursor of a chain.
func isJSON(key string) bool {
	return key == files.StatusKey ||
		(files.IsPrivate(key) && strings.HasSuffix(key, "/x/cursor"))
}

// Decode turns the content of a file into the form inspect prints.
func Decode(key string, file []byte) (*View, error) {
	view := &View{Key: key, Bytes: len(file)}

	if isJSON(key) {
		if !json.Valid(file) {
			return nil, fmt.Errorf("inspect: %s is not JSON", key)
		}

		view.File = file

		return view, nil
	}

	kind, err := files.KindOf(file)
	if err != nil {
		return nil, fmt.Errorf("inspect: %s: %w", key, err)
	}

	message, err := messageOf(kind)
	if err != nil {
		return nil, fmt.Errorf("%w (%s)", err, key)
	}

	if err := files.Decode(kind, file, message); err != nil {
		return nil, fmt.Errorf("inspect: %s: %w", key, err)
	}

	if view.File, err = protojson.Marshal(message); err != nil {
		return nil, fmt.Errorf("inspect: %s: %w", key, err)
	}

	view.Kind = kind.String()

	return view, nil
}

// File reads one file of a store. A key without a file gives
// store.ErrNotFound.
func File(ctx context.Context, st store.Store, key string) (*View, error) {
	file, _, err := st.Get(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("inspect: %s: %w", key, err)
	}

	return Decode(key, file)
}

// ParseAddress parses an address given on a command line, with or without
// the 0x prefix.
func ParseAddress(arg string) ([]byte, error) {
	address, err := hex.DecodeString(strings.TrimPrefix(strings.ToLower(arg), "0x"))
	if err != nil || len(address) != addressSize {
		return nil, fmt.Errorf("%w: %q is not an address", ErrUsage, arg)
	}

	return address, nil
}

func number(arg string, bits int) (uint64, error) {
	n, err := strconv.ParseUint(arg, 10, bits)
	if err != nil {
		return 0, fmt.Errorf("%w: %q is not a number", ErrUsage, arg)
	}

	return n, nil
}

// Key returns the key of the file that command line arguments name:
//
//	<key>                             the key itself, starting with "v1/"
//	status                            the status of all chains
//	feed                              the feed over all chains
//	<chain> feed [n]                  a chain's feed, or its chunk n
//	<chain> cursor                    a chain's cursor
//	<chain> prices [n]                the prices of a chain's tokens, or
//	                                  their page n
//	<chain> tokens [n]                the list of a chain's tokens, or its
//	                                  page n
//	<chain> contracts <series> [n]    a list of a chain's contracts ("all"
//	                                  or the name of a type), or its page n
//	<chain> price-state               what the indexer remembers about them
//	<chain> <address>                 the head of an address
//	<chain> <address> ei              the index of its activity chunks
//	<chain> <address> e|d|m|r|t <n>   activity chunk n, the detail of event
//	                                  n, members page n, relations chunk n,
//	                                  totals page n
//
// chainID resolves the first argument of the forms that have a chain.
func Key(args []string, chainID func(name string) (uint64, error)) (string, error) {
	if len(args) == 1 {
		switch {
		case args[0] == "status":
			return files.StatusKey, nil
		case args[0] == "feed":
			return files.GlobalFeedKey, nil
		case strings.HasPrefix(args[0], files.Prefix):
			return args[0], nil
		default:
			return "", fmt.Errorf("%w: %q is neither a key nor status nor feed", ErrUsage, args[0])
		}
	}

	if len(args) < 2 || len(args) > 4 {
		return "", fmt.Errorf("%w: %d arguments", ErrUsage, len(args))
	}

	chain, err := chainID(args[0])
	if err != nil {
		return "", err
	}

	rest := args[2:]

	switch args[1] {
	case "prices":
		if len(rest) == 0 {
			return files.PricesKey(chain), nil
		}

		if len(rest) > 1 {
			return "", fmt.Errorf("%w: prices takes one page number", ErrUsage)
		}

		n, err := number(rest[0], 32)
		if err != nil {
			return "", err
		}

		return files.PricesPageKey(chain, uint32(n)), nil
	case "tokens":
		if len(rest) == 0 {
			return files.TokenListKey(chain), nil
		}

		if len(rest) > 1 {
			return "", fmt.Errorf("%w: tokens takes one page number", ErrUsage)
		}

		n, err := number(rest[0], 32)
		if err != nil {
			return "", err
		}

		return files.TokenListPageKey(chain, uint32(n)), nil
	case "contracts":
		if len(rest) == 0 || len(rest) > 2 {
			return "", fmt.Errorf("%w: contracts takes a series and at most a page number", ErrUsage)
		}

		if len(rest) == 1 {
			return files.ContractListKey(chain, rest[0]), nil
		}

		n, err := number(rest[1], 32)
		if err != nil {
			return "", err
		}

		return files.ContractPageKey(chain, rest[0], uint32(n)), nil
	case "price-state":
		if len(rest) != 0 {
			return "", fmt.Errorf("%w: price-state takes no argument", ErrUsage)
		}

		return files.PriceStateKey(chain), nil
	case "feed":
		if len(rest) == 0 {
			return files.FeedKey(chain), nil
		}

		if len(rest) > 1 {
			return "", fmt.Errorf("%w: feed takes one chunk number", ErrUsage)
		}

		n, err := number(rest[0], 32)
		if err != nil {
			return "", err
		}

		return files.FeedChunkKey(chain, uint32(n)), nil
	case "cursor":
		if len(rest) != 0 {
			return "", fmt.Errorf("%w: cursor takes no argument", ErrUsage)
		}

		return files.CursorKey(chain), nil
	}

	address, err := ParseAddress(args[1])
	if err != nil {
		return "", err
	}

	switch {
	case len(rest) == 0:
		return files.HeadKey(chain, address), nil
	case len(rest) == 1 && rest[0] == "ei":
		return files.ActivityIndexKey(chain, address), nil
	case len(rest) != 2:
		return "", fmt.Errorf("%w: want one of e, d, m, r, t with a number, or ei", ErrUsage)
	}

	if rest[0] == "d" {
		seq, err := number(rest[1], 64)
		if err != nil {
			return "", err
		}

		return files.DetailKey(chain, address, seq), nil
	}

	n, err := number(rest[1], 32)
	if err != nil {
		return "", err
	}

	switch rest[0] {
	case "e":
		return files.ActivityChunkKey(chain, address, uint32(n)), nil
	case "m":
		return files.MembersPageKey(chain, address, uint32(n)), nil
	case "r":
		return files.RelationsChunkKey(chain, address, uint32(n)), nil
	case "t":
		return files.TotalsPageKey(chain, address, uint32(n)), nil
	default:
		return "", fmt.Errorf("%w: %q is none of e, d, m, r, t", ErrUsage, rest[0])
	}
}
