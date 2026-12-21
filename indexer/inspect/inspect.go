// Package inspect turns one account of a store into a form meant for people
// and for tests of other readers: the folded state, the folded relations and
// the newest events as JSON.
package inspect

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spx"
	"github.com/pk910/splits-explorer/indexer/store"
)

// frameView describes one frame of a head for inspect --raw.
type frameView struct {
	Stream      string `json:"stream"`
	Codec       uint8  `json:"codec"`
	StoredBytes int    `json:"storedBytes"`
	Records     int    `json:"records"`
}

type headerView struct {
	Kind      string `json:"kind"`
	Version   uint8  `json:"version"`
	Flags     uint16 `json:"flags"`
	LastBatch uint64 `json:"lastBatch"`
}

// AccountView is one account in the form inspect prints.
type AccountView struct {
	Key            string            `json:"key"`
	HeadBytes      int               `json:"headBytes"`
	Header         headerView        `json:"header"`
	Frames         []frameView       `json:"frames,omitempty"`
	Directory      json.RawMessage   `json:"directory"`
	State          []json.RawMessage `json:"state"`
	Relations      []json.RawMessage `json:"relations"`
	EventCount     uint64            `json:"eventCount"`
	EventChunks    uint32            `json:"eventChunks"`
	RelationChunks uint32            `json:"relationChunks"`
	// Events are the newest events, newest first.
	Events []json.RawMessage `json:"events"`
}

func toJSON[T proto.Message](messages []T) ([]json.RawMessage, error) {
	out := make([]json.RawMessage, 0, len(messages))

	for _, message := range messages {
		encoded, err := protojson.Marshal(message)
		if err != nil {
			return nil, err
		}

		out = append(out, encoded)
	}

	return out, nil
}

// ParseAddress parses an address given on a command line, with or without
// the 0x prefix.
func ParseAddress(arg string) ([]byte, error) {
	address, err := hex.DecodeString(strings.TrimPrefix(strings.ToLower(arg), "0x"))
	if err != nil || len(address) != spx.AddressSize {
		return nil, fmt.Errorf("%q is not an address", arg)
	}

	return address, nil
}

func rawFrames(object []byte) ([]frameView, error) {
	reader, err := spx.NewReader(object)
	if err != nil {
		return nil, err
	}

	out := make([]frameView, 0, 4)

	for {
		frame, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}

		if err != nil {
			return nil, err
		}

		view := frameView{
			Stream:      frame.Stream.String(),
			Codec:       uint8(frame.Codec),
			StoredBytes: frame.StoredSize(),
			Records:     -1,
		}

		if records, err := frame.Records(); err == nil {
			view.Records = len(records)
		}

		out = append(out, view)
	}
}

// Account reads one account and puts it into the form inspect
// prints: folded state, folded relations and the newest events as JSON.
func Account(
	ctx context.Context,
	st store.Store,
	info chain.Info,
	address []byte,
	events int,
	raw bool,
) (*AccountView, error) {
	snap, err := account.Read(ctx, st, info.ID, address)
	if err != nil {
		return nil, err
	}

	view := &AccountView{
		Key:       spx.HeadKey(info.ID, address),
		HeadBytes: snap.HeadBytes,
		Header: headerView{
			Kind: snap.Header.Kind.String(), Version: snap.Header.Version,
			Flags: snap.Header.Flags, LastBatch: snap.Header.LastBatch,
		},
		EventCount:     snap.EventCount(),
		EventChunks:    snap.EventChunks(),
		RelationChunks: snap.RelationChunks(),
	}

	if view.Directory, err = protojson.Marshal(snap.Directory); err != nil {
		return nil, err
	}

	if view.State, err = toJSON(snap.State.Records()); err != nil {
		return nil, err
	}

	if view.Relations, err = toJSON(snap.Relations); err != nil {
		return nil, err
	}

	latest, err := snap.LatestEvents(ctx, events)
	if err != nil {
		return nil, err
	}

	if view.Events, err = toJSON(latest); err != nil {
		return nil, err
	}

	if raw {
		object, _, err := st.Get(ctx, view.Key)
		if err != nil {
			return nil, err
		}

		if view.Frames, err = rawFrames(object); err != nil {
			return nil, err
		}
	}

	return view, nil
}
