package verify

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"

	"github.com/sirupsen/logrus"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/rpc"
)

// How differences were explained, for the report.
const (
	explainedByState = "state at the cursor block"
	explainedByLogs  = "logs since the cursor"
	explainedByBoth  = "state at the cursor block, logs since the cursor where the node has no such state"
)

// maxTopicAlternatives bounds the addresses or topic alternatives of one
// eth_getLogs query.
const maxTopicAlternatives = 500

// explain decides for every difference whether it is expected because the
// chain changed after the cursor.
//
// The direct proof is the same read at the cursor block: the store claims to
// be the chain's state at that block. It needs a node that keeps old state.
// Where the node does not, the logs between the cursor and the latest block
// are searched for an event that changes the compared value.
func (c *chainCheck) explain(ctx context.Context, cursorBlock, latestBlock uint64) (string, error) {
	differing := make([]*Case, 0, 16)

	for _, item := range c.cases {
		if item.Outcome == 0 && item.read != nil {
			differing = append(differing, item)
		}
	}

	if len(differing) == 0 {
		return "", nil
	}

	c.log.WithField("differences", len(differing)).Info("explaining the differences")

	withoutState, err := c.explainByState(ctx, differing, cursorBlock)
	if err != nil {
		return "", err
	}

	how := explainedByState

	if len(withoutState) > 0 {
		how = explainedByBoth
		if len(withoutState) == len(differing) {
			how = explainedByLogs
		}

		if cursorBlock < latestBlock {
			err := c.explainByLogs(ctx, withoutState, cursorBlock+1, latestBlock)
			if err != nil {
				return "", err
			}
		}
	}

	if err := c.dumpDefects(ctx, differing); err != nil {
		return "", err
	}

	for _, item := range differing {
		if item.Outcome == 0 {
			if err := c.knownDifference(ctx, item); err != nil {
				return "", err
			}
		}
	}

	return how, nil
}

// explainByState repeats the reads at the cursor block. It returns the
// cases the node could not answer for.
func (c *chainCheck) explainByState(ctx context.Context, cases []*Case, cursorBlock uint64) ([]*Case, error) {
	reads := make([]*read, 0, len(cases))
	for _, item := range cases {
		reads = append(reads, &read{to: item.read.to, data: item.read.data})
	}

	if err := readAll(ctx, c.source, blockNumber(cursorBlock), reads); err != nil {
		// The node refuses the whole request: it keeps no old state.
		c.log.WithError(err).Warn("the node does not serve the cursor block; using logs")

		return cases, nil
	}

	withoutState := make([]*Case, 0, len(cases))

	for i, item := range cases {
		if reads[i].err != nil {
			withoutState = append(withoutState, item)

			continue
		}

		atCursor, err := chainValue(item.Check, reads[i])
		if err != nil {
			return nil, err
		}

		if atCursor == item.Stored {
			item.Outcome = OutcomeChanged
			item.Note = "equal at the cursor block"

			continue
		}

		item.atCursor = atCursor
		item.Note = "at the cursor block the chain had " + atCursor
	}

	if len(withoutState) > 0 {
		c.log.WithFields(logrus.Fields{
			"cases": len(withoutState), "cause": reads[indexOf(cases, withoutState[0])].err,
		}).Warn("the node does not serve the cursor block; using logs")
	}

	return withoutState, nil
}

func indexOf(cases []*Case, item *Case) int {
	for i := range cases {
		if cases[i] == item {
			return i
		}
	}

	return 0
}

// Events that change a compared value.
var (
	topicsSplitV1 = [][]byte{
		mustTopic("ethereum.SplitMain", "CreateSplit(address)"),
		mustTopic("ethereum.SplitMain", "UpdateSplit(address)"),
		mustTopic("polygon.SplitMain", "CreateSplit(address,address[],uint32[],uint32,address)"),
		mustTopic("polygon.SplitMain", "UpdateSplit(address,address[],uint32[],uint32)"),
	}
	topicSplitUpdated = mustTopic("PullSplit",
		"SplitUpdated((address[],uint256[],uint256,uint16))")
	topicDistributeETH = mustTopic("polygon.SplitMain",
		"DistributeETH(address,uint256,address)")
	topicDistributeERC20 = mustTopic("polygon.SplitMain",
		"DistributeERC20(address,address,uint256,address)")
	eventWithdrawal   = mustEvent("polygon.SplitMain", "Withdrawal(address,uint256,address[],uint256[])")
	topicWarehouseXfr = mustTopic("SplitsWarehouse",
		"Transfer(address,address,address,uint256,uint256)")
)

func mustEvent(abiName, signature string) *abi.Event {
	declared, err := abi.Embedded(abiName)
	if err != nil {
		panic(fmt.Sprintf("verify: ABI %s: %v", abiName, err))
	}

	event, ok := declared.Event(signature)
	if !ok {
		panic(fmt.Sprintf("verify: ABI %s has no event %s", abiName, signature))
	}

	return event
}

// watch is one eth_getLogs query without its block range, and what a log it
// finds means.
type watch struct {
	addresses [][]byte
	topics    [][][]byte
	// minTopics is the number of topics hit reads.
	minTopics int
	hit       func(log *rpc.Log)
}

func addressTopic(address []byte) []byte {
	topic := make([]byte, wordSize)
	copy(topic[wordSize-len(address):], address)

	return topic
}

// topicIs reports whether a topic is the given address.
func topicIs(topic, address []byte) bool {
	return bytes.Equal(topic, addressTopic(address))
}

func markChanged(item *Case, log *rpc.Log, what string) {
	if item.Outcome != 0 {
		return
	}

	item.Outcome = OutcomeChanged
	item.Note = fmt.Sprintf("%s in block %d, transaction 0x%s",
		what, log.BlockNumber, hex.EncodeToString(log.TxHash))
}

// byKey groups cases by a key and returns the keys in first-seen order.
func byKey(cases []*Case, keys func(item *Case) [][]byte) (map[string][]*Case, [][]byte) {
	grouped := make(map[string][]*Case, len(cases))
	order := make([][]byte, 0, len(cases))

	for _, item := range cases {
		for _, key := range keys(item) {
			if _, seen := grouped[string(key)]; !seen {
				order = append(order, key)
			}

			grouped[string(key)] = append(grouped[string(key)], item)
		}
	}

	return grouped, order
}

func ownTopic(item *Case) [][]byte { return [][]byte{addressTopic(item.Address)} }

// chunks cuts keys into groups of at most maxTopicAlternatives.
func chunks(keys [][]byte) [][][]byte {
	out := make([][][]byte, 0, len(keys)/maxTopicAlternatives+1)

	for start := 0; start < len(keys); start += maxTopicAlternatives {
		out = append(out, keys[start:min(start+maxTopicAlternatives, len(keys))])
	}

	return out
}

func casesOf(cases []*Case, check string) []*Case {
	out := make([]*Case, 0, len(cases))

	for _, item := range cases {
		if item.Check == check {
			out = append(out, item)
		}
	}

	return out
}

// watches builds the log queries that find a change of the cases' values.
func (c *chainCheck) watches(cases []*Case) []watch {
	out := make([]watch, 0, 8)

	// v1 splits: SplitMain announces every new set of recipients.
	grouped, keys := byKey(casesOf(cases, CheckSplitV1), ownTopic)
	for _, part := range chunks(keys) {
		out = append(out, watch{
			addresses: [][]byte{c.splitMain},
			topics:    [][][]byte{topicsSplitV1, part},
			minTopics: 2,
			hit: func(log *rpc.Log) {
				for _, item := range grouped[string(log.Topics[1])] {
					c.mark(item, log, "split updated")
				}
			},
		})
	}

	// v2 splits: the wallet itself emits SplitUpdated.
	wallets, addresses := byKey(casesOf(cases, CheckSplitV2),
		func(item *Case) [][]byte { return [][]byte{item.Address} })
	for _, part := range chunks(addresses) {
		out = append(out, watch{
			addresses: part,
			topics:    [][][]byte{{topicSplitUpdated}},
			minTopics: 1,
			hit: func(log *rpc.Log) {
				for _, item := range wallets[string(log.Address)] {
					c.mark(item, log, "split updated")
				}
			},
		})
	}

	out = append(out, c.splitMainBalanceWatches(casesOf(cases, CheckSplitMainBalance))...)

	// Warehouse balances: every change is a Transfer from or to the owner.
	owners, ownerTopics := byKey(casesOf(cases, CheckWarehouseBalance), ownTopic)
	for _, part := range chunks(ownerTopics) {
		for _, position := range []int{1, 2} {
			topics := [][][]byte{{topicWarehouseXfr}, nil, nil}
			topics[position] = part

			out = append(out, watch{
				addresses: [][]byte{c.warehouse},
				topics:    topics,
				minTopics: 4,
				hit: func(log *rpc.Log) {
					for _, item := range owners[string(log.Topics[position])] {
						if topicIs(log.Topics[3], item.Token) {
							c.mark(item, log, "warehouse transfer")
						}
					}
				},
			})
		}
	}

	return out
}

// distributedToken returns the token of a DistributeETH or DistributeERC20
// log; ETH is the zero address, as in the store.
func distributedToken(log *rpc.Log) []byte {
	if bytes.Equal(log.Topics[0], topicDistributeERC20) && len(log.Topics) > 2 {
		return log.Topics[2][wordSize-addressSize:]
	}

	return make([]byte, addressSize)
}

// splitMainBalanceWatches covers what changes an account's balance in
// SplitMain: a withdrawal, a distribution of a split the account is a
// recipient of, and a distribution the account is paid the distributor fee
// for. A split that named the account only after the cursor is not known to
// the store, so its distributions are not found.
func (c *chainCheck) splitMainBalanceWatches(cases []*Case) []watch {
	out := make([]watch, 0, 4)

	accounts, accountTopics := byKey(cases, ownTopic)
	for _, part := range chunks(accountTopics) {
		out = append(out,
			watch{
				addresses: [][]byte{c.splitMain},
				topics:    [][][]byte{{eventWithdrawal.Topic}, part},
				minTopics: 2,
				hit: func(log *rpc.Log) {
					for _, item := range accounts[string(log.Topics[1])] {
						if withdrew(log, item.Token) {
							c.mark(item, log, "withdrawal")
						}
					}
				},
			},
			watch{
				addresses: [][]byte{c.splitMain},
				topics:    [][][]byte{{topicDistributeETH}, nil, part},
				minTopics: 3,
				hit: func(log *rpc.Log) {
					for _, item := range accounts[string(log.Topics[2])] {
						if isZero(item.Token) {
							c.mark(item, log, "distributor fee")
						}
					}
				},
			},
			watch{
				addresses: [][]byte{c.splitMain},
				topics:    [][][]byte{{topicDistributeERC20}, nil, nil, part},
				minTopics: 4,
				hit: func(log *rpc.Log) {
					for _, item := range accounts[string(log.Topics[3])] {
						if bytes.Equal(distributedToken(log), item.Token) {
							c.mark(item, log, "distributor fee")
						}
					}
				},
			})
	}

	splits, splitTopics := byKey(cases, func(item *Case) [][]byte {
		topics := make([][]byte, 0, len(item.recipientOf))
		for _, split := range item.recipientOf {
			topics = append(topics, addressTopic(split))
		}

		return topics
	})
	for _, part := range chunks(splitTopics) {
		out = append(out, watch{
			addresses: [][]byte{c.splitMain},
			topics:    [][][]byte{{topicDistributeETH, topicDistributeERC20}, part},
			minTopics: 2,
			hit: func(log *rpc.Log) {
				for _, item := range splits[string(log.Topics[1])] {
					if bytes.Equal(distributedToken(log), item.Token) {
						c.mark(item, log, "distribution")
					}
				}
			},
		})
	}

	return out
}

// withdrew reports whether a Withdrawal log took the token out; ETH is the
// zero address. A log that cannot be decoded counts as a change.
func withdrew(log *rpc.Log, token []byte) bool {
	args, err := eventWithdrawal.Decode(log.Topics, log.Data)
	if err != nil {
		return true
	}

	if isZero(token) {
		amount, err := args.Uint("ethAmount")

		return err != nil || amount.Sign() != 0
	}

	tokens, err := args.Slice("tokens")
	if err != nil {
		return true
	}

	for _, withdrawn := range tokens {
		if raw, ok := withdrawn.([]byte); ok && bytes.Equal(raw, token) {
			return true
		}
	}

	return false
}

// explainByLogs searches the blocks after the cursor for events that change
// the compared values. All cases share the queries, so the cost depends on
// the distance to the cursor, not on the number of differences.
func (c *chainCheck) explainByLogs(ctx context.Context, cases []*Case, from, to uint64) error {
	c.mark = markChanged
	watches := c.watches(cases)

	c.log.WithFields(logrus.Fields{
		"from": from, "to": to, "queries": len(watches),
	}).Info("searching the logs since the cursor")

	return c.searchLogs(ctx, watches, from, to)
}

// searchLogs runs the watches over a block range, in parts the node accepts.
func (c *chainCheck) searchLogs(ctx context.Context, watches []watch, from, to uint64) error {
	step := c.opts.MaxLogRange

	for from <= to {
		end := min(to, from+step-1)

		limited, err := c.searchRange(ctx, watches, from, end)
		if err != nil {
			return err
		}

		if limited {
			if step == 1 {
				return fmt.Errorf("verify: the node refuses the logs of the single block %d", from)
			}

			step = (step + 1) / 2

			continue
		}

		from = end + 1
	}

	return nil
}

// searchRange runs every watch over one block range. It reports whether the
// node found the range too wide.
func (c *chainCheck) searchRange(ctx context.Context, watches []watch, from, to uint64) (bool, error) {
	for i := range watches {
		logs, err := c.source.Logs(ctx, &rpc.LogFilter{
			FromBlock: from, ToBlock: to,
			Addresses: watches[i].addresses, Topics: watches[i].topics,
		})
		if rpc.IsLimit(err) {
			return true, nil
		}

		if err != nil {
			return false, fmt.Errorf("verify: logs of blocks %d to %d: %w", from, to, err)
		}

		for j := range logs {
			if !logs[j].Removed && len(logs[j].Topics) >= watches[i].minTopics {
				watches[i].hit(&logs[j])
			}
		}
	}

	return false, nil
}
