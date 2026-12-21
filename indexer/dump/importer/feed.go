package importer

import (
	"context"
	"fmt"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// feedFlushLines is the number of lines after which the full chunks of a
// feed are written, so that a chain's whole feed is never held in memory.
const feedFlushLines = 20000

// writeFeed builds the chain's feed from the lines the addresses left in
// the feed sort, which gives them in the order of the feed.
func (c *chainImport) writeFeed(ctx context.Context) (*ledger.Feed, error) {
	feed, err := ledger.LoadFeed(ctx, nothing{}, c.info.ID)
	if err != nil {
		return nil, err
	}

	// Files that are written again while the feed grows: the open chunk and
	// the feed itself. Only their last state is written.
	open := make(map[string]ledger.Output, 2)

	flush := func() error {
		outputs, err := feed.Files(ctx, c.tokens)
		if err != nil {
			return err
		}

		for i := range outputs {
			if !outputs[i].Sealed {
				open[outputs[i].Key] = outputs[i]

				continue
			}

			delete(open, outputs[i].Key)

			if err := c.put(ctx, &outputs[i]); err != nil {
				return err
			}
		}

		return nil
	}

	count := 0

	err = c.feedSort.Iterate(func(key, value []byte) error {
		if len(key) != 8+4+20+8 || len(value) == 0 {
			return fmt.Errorf("importer: feed sort record is cut off")
		}

		d := &decoder{data: value[1:]}
		line := &splitspb.Line{}

		if err := proto.Unmarshal(d.bytes(), line); err != nil {
			return fmt.Errorf("importer: decode line: %w", err)
		}

		// The line names its tokens by position in the table of an account
		// that stands for the contract here.
		contract := ledger.New(c.info.ID, key[12:32], nothing{})
		contract.SetInfo(&splitspb.Account{Type: splitspb.AccountType(value[0])})

		for _, amount := range line.GetAmounts() {
			amount.Token = contract.Token(d.bytes())
		}

		if d.err != nil {
			return d.err
		}

		if err := feed.Append(ctx, contract, line); err != nil {
			return err
		}

		if count++; count%feedFlushLines == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}

			return flush()
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	if err := flush(); err != nil {
		return nil, err
	}

	for _, key := range sortedKeys(open) {
		output := open[key]
		if err := c.put(ctx, &output); err != nil {
			return nil, err
		}
	}

	c.report.FeedLines = int64(count)

	return feed, nil
}

// feedKind is the name the report gives the feed over all chains: the kind
// of its file.
var feedKind = files.KindFeed.String()
