package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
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

// accountView is what inspect prints.
type accountView struct {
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

func parseChainArg(arg string) (chain.Info, error) {
	return chain.ByName(arg)
}

func parseAddressArg(arg string) ([]byte, error) {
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

// buildAccountView reads one account and puts it into the form inspect
// prints: folded state, folded relations and the newest events as JSON.
func buildAccountView(
	ctx context.Context,
	st store.Store,
	info chain.Info,
	address []byte,
	events int,
	raw bool,
) (*accountView, error) {
	snap, err := account.Read(ctx, st, info.ID, address)
	if err != nil {
		return nil, err
	}

	view := &accountView{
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

func newInspectCommand(log *logrus.Logger) *cobra.Command {
	var (
		configPath string
		events     int
		raw        bool
	)

	cmd := &cobra.Command{
		Use:   "inspect <chain> <address>",
		Short: "Print one account of the store as JSON",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()

			cfg, err := loadConfig(configPath)
			if err != nil {
				return err
			}

			info, err := parseChainArg(args[0])
			if err != nil {
				return err
			}

			address, err := parseAddressArg(args[1])
			if err != nil {
				return err
			}

			st, err := cfg.openStore(ctx, log)
			if err != nil {
				return err
			}

			view, err := buildAccountView(ctx, st, info, address, events, raw)
			if err != nil {
				return err
			}

			encoder := json.NewEncoder(cmd.OutOrStdout())
			encoder.SetIndent("", "  ")

			return encoder.Encode(view)
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "configuration file")
	cmd.Flags().IntVar(&events, "events", 10, "number of newest events to print")
	cmd.Flags().BoolVar(&raw, "raw", false, "also list the frames of the head")

	return cmd
}
