package verify

import (
	"context"
	"encoding/hex"
	"fmt"

	"github.com/pk910/splits-explorer/indexer/rpc"
)

// blockRange is a range of blocks, both ends included.
type blockRange struct {
	from, to uint64
}

// lostCallHandlers lists, by chain id, the blocks in which the Splits
// indexer ran no call handler of SplitMain. On Ethereum the subgraph
// accounts withdrawals and distributions in call handlers
// (ethereum.mapping.ts), so the dump lacks what the transactions of these
// blocks did: withdrawals did not lower a balance, distributions credited
// nobody, splits were not created or updated. Found on 2026-12-21 while the
// mainnet handlers were built: blocks 26,226,488 to 26,233,826 (the last
// transaction handled before is in block 26,225,751, the first after in
// 26,235,381) and block 26,279,108.
//
// A variable so that tests can name blocks of their own chain.
var lostCallHandlers = map[uint64][]blockRange{
	1: {{26_226_488, 26_233_826}, {26_279_108, 26_279_108}},
}

func markDumpDefect(item *Case, log *rpc.Log, what string) {
	if item.Outcome != 0 {
		return
	}

	item.Outcome = OutcomeDumpDefect
	item.Note = joinNotes(item.Note, fmt.Sprintf(
		"%s in block %d, transaction 0x%s, which the Splits indexer did not account",
		what, log.BlockNumber, hex.EncodeToString(log.TxHash)))
}

// dumpDefects looks at the differences nothing has explained so far: a v1
// split or a balance in SplitMain that an event in the blocks of
// lostCallHandlers touched differs because the dump is wrong there, not the
// import. Such cases are reported apart; nothing is corrected.
func (c *chainCheck) dumpDefects(ctx context.Context, cases []*Case) error {
	ranges := lostCallHandlers[c.chainID]
	if len(ranges) == 0 || c.splitMain == nil {
		return nil
	}

	open := make([]*Case, 0, len(cases))

	for _, item := range cases {
		if item.Outcome == 0 && (item.Check == CheckSplitV1 || item.Check == CheckSplitMainBalance) {
			open = append(open, item)
		}
	}

	if len(open) == 0 {
		return nil
	}

	c.mark = markDumpDefect
	watches := c.watches(open)

	for _, blocks := range ranges {
		if err := c.searchLogs(ctx, watches, blocks.from, blocks.to); err != nil {
			return err
		}
	}

	return nil
}
