package verify

import (
	"bytes"
	"context"
	"fmt"
	"math/big"

	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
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
// The store also holds the account's log, which is what happened on the
// chain. Replaying it by SplitMain's rules gives the balance SplitMain
// must hold; where that is the chain's value, the log and the chain agree
// and only the subgraph's running balance is wrong.

// replay is the result of replaying an account's log for one token.
type replay struct {
	balance *big.Int
	// emptyWithdrawals counts the withdrawals that list the token with
	// amount zero after the last one that took some.
	emptyWithdrawals int
}

// withdrawn returns the amounts of a withdrawal: those on the line, or all
// of them from its detail when the line could not hold them.
func withdrawn(ctx context.Context, account *ledger.Account, line *splitspb.Line) ([]*splitspb.TokenAmount, error) {
	if !line.GetDetail() {
		return line.GetAmounts(), nil
	}

	detail, err := account.Detail(ctx, line.GetSeq())
	if err != nil {
		return nil, err
	}

	return detail.GetAmounts().GetAmounts(), nil
}

// replaySplitMain rebuilds the balance of the case's account and token in
// SplitMain from the account's log: a share of a v1 split's distribution
// and a distributor fee add to it; a withdrawal that takes some leaves 1,
// one that takes nothing changes nothing.
func (c *chainCheck) replaySplitMain(ctx context.Context, item *Case) (*replay, error) {
	out := &replay{balance: new(big.Int)}
	account := item.account

	lines, err := account.Lines(ctx)
	if err != nil {
		return nil, fmt.Errorf("verify: log of %s: %w", HexAddr(item.Address), err)
	}

	about := func(amount *splitspb.TokenAmount) bool {
		return bytes.Equal(account.TokenAddress(amount.GetToken()), item.Token)
	}

	for _, line := range lines {
		switch line.GetKind() {
		case splitspb.EventKind_EVENT_KIND_DISTRIBUTION_RECEIVED,
			splitspb.EventKind_EVENT_KIND_DISTRIBUTION_FEE_RECEIVED:
			// Only v1 splits pay into SplitMain.
			split, ok := c.catalog.Contract(line.GetContract())
			if !ok || !isSplitV1(split.GetType()) || len(line.GetAmounts()) == 0 {
				continue
			}

			if amount := line.GetAmounts()[0]; about(amount) {
				out.balance.Add(out.balance, ledger.Signed(amount.GetAmount(), amount.GetNegative()))
			}
		case splitspb.EventKind_EVENT_KIND_WITHDRAWAL:
			amounts, err := withdrawn(ctx, account, line)
			if err != nil {
				return nil, fmt.Errorf("verify: log of %s: %w", HexAddr(item.Address), err)
			}

			for _, amount := range amounts {
				switch {
				case !about(amount):
				case len(amount.GetAmount()) == 0:
					out.emptyWithdrawals++
				default:
					out.balance.SetInt64(1)
					out.emptyWithdrawals = 0
				}
			}
		default:
		}
	}

	return out, nil
}

// knownDifference recognises the differences that the subgraph's own code
// produces. They are reported apart from the unexplained ones.
func (c *chainCheck) knownDifference(ctx context.Context, item *Case) error {
	if item.Check != CheckSplitMainBalance || item.account == nil {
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
		item.Note = joinNotes(item.Note, "a replay of the account's log gives "+
			replayed.balance.String())

		return nil
	}

	if isZero(item.Token) && replayed.emptyWithdrawals > 0 && !c.contracts.Feature(chain.FeatureEthereum) {
		item.Outcome = OutcomeKnownDifference
		item.Note = joinNotes(item.Note, fmt.Sprintf(
			"a replay of the account's log gives the chain's value; the subgraph set "+
				"the ETH balance to 1 on %d withdrawal(s) that took no ETH", replayed.emptyWithdrawals))

		return nil
	}

	item.Note = joinNotes(item.Note, "a replay of the account's log gives the chain's value")

	return nil
}

func joinNotes(first, second string) string {
	if first == "" {
		return second
	}

	return first + "; " + second
}
