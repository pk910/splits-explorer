package verify

import (
	"context"
	"fmt"
	"math/big"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// The subgraph keeps an account's balance in SplitMain by its own
// arithmetic, and on every chain but Ethereum that arithmetic has a flaw:
// handleWithdrawal of polygon.mapping.ts guards the ETH part of a withdrawal
// with "if (ethAmount)", which is true for every BigInt, zero included. A
// withdrawal of tokens only therefore sets the stored ETH balance to 1,
// while SplitMain leaves the ETH balance alone. From then on the stored
// balance is off by a constant, until a withdrawal that does take ETH sets
// both to 1.
//
// The store also holds the account's events, which are what happened on the
// chain. Replaying them by SplitMain's rules gives the balance SplitMain
// must hold; where that is the chain's value, the events and the chain agree
// and only the subgraph's running balance is wrong.

// ledger is the result of replaying an account's events for one token.
type ledger struct {
	balance *big.Int
	// emptyWithdrawals counts the withdrawals that list the token with
	// amount zero after the last one that took some.
	emptyWithdrawals int
}

func eventValue(event *spxpb.Event, key string) string {
	for _, pair := range event.GetData() {
		if pair.GetKey() == key {
			return pair.GetValue()
		}
	}

	return ""
}

// eventAmount returns the amount of an event if the event is about the
// token.
func eventAmount(event *spxpb.Event, token []byte) (*big.Int, bool) {
	if eventValue(event, "token") != HexAddr(token) {
		return nil, false
	}

	amount, ok := new(big.Int).SetString(eventValue(event, "amount"), 10)

	return amount, ok
}

// replaySplitMain rebuilds the balance of the case's account and token in
// SplitMain from the account's stored events: a share of a v1 split's
// distribution and a distributor fee add to it; a withdrawal that takes
// some leaves 1, one that takes nothing changes nothing.
func (c *chainCheck) replaySplitMain(ctx context.Context, item *Case) (*ledger, error) {
	out := &ledger{balance: new(big.Int)}

	err := item.snapshot.Events(ctx, func(event *spxpb.Event) error {
		switch event.GetType() {
		case spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_RECEIVE_DISTRIBUTION,
			spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_DISTRIBUTE_DISTRIBUTION:
			// Only v1 splits pay into SplitMain.
			split, ok := c.reg.Contract(event.GetUpstreamAccount())
			if !ok || !isSplitV1(split.GetType()) {
				return nil
			}

			if amount, ok := eventAmount(event, item.Token); ok {
				out.balance.Add(out.balance, amount)
			}
		case spxpb.AccountEventType_ACCOUNT_EVENT_TYPE_WITHDRAWAL:
			for _, child := range event.GetChildren() {
				amount, ok := eventAmount(child, item.Token)

				switch {
				case !ok:
				case amount.Sign() == 0:
					out.emptyWithdrawals++
				default:
					out.balance.SetInt64(1)
					out.emptyWithdrawals = 0
				}
			}
		default:
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("verify: events of %s: %w", HexAddr(item.Address), err)
	}

	return out, nil
}

// knownDifference recognises the differences that the subgraph's own code
// produces. They are reported apart from the unexplained ones.
func (c *chainCheck) knownDifference(ctx context.Context, item *Case) error {
	if item.Check != CheckSplitMainBalance || item.snapshot == nil {
		return nil
	}

	replayed, err := c.replaySplitMain(ctx, item)
	if err != nil {
		return err
	}

	// The store claims the state at the cursor block; without that state
	// the latest block has to do.
	onChain := item.Chain
	if item.atCursor != "" {
		onChain = item.atCursor
	}

	if replayed.balance.String() != onChain {
		item.Note = joinNotes(item.Note, "a replay of the account's stored events gives "+
			replayed.balance.String())

		return nil
	}

	if isZero(item.Token) && replayed.emptyWithdrawals > 0 && !c.contracts.Feature(chain.FeatureEthereum) {
		item.Outcome = OutcomeKnownDifference
		item.Note = joinNotes(item.Note, fmt.Sprintf(
			"a replay of the account's stored events gives the chain's value; the subgraph set "+
				"the ETH balance to 1 on %d withdrawal(s) that took no ETH", replayed.emptyWithdrawals))

		return nil
	}

	item.Note = joinNotes(item.Note, "a replay of the account's stored events gives the chain's value")

	return nil
}

func joinNotes(first, second string) string {
	if first == "" {
		return second
	}

	return first + "; " + second
}
