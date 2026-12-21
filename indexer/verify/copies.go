package verify

import (
	"fmt"
	"sort"
	"sync"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/copies"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// Copies checks the data a store keeps in more than one place. An account's
// object carries copies of what its page lists about other addresses (see
// package copies). Every copy must equal what the rules of that package give
// for the originals as they are in the store.
//
// Feed it every account of a chain, then ask for the differences. It is safe
// for concurrent use.
type Copies struct {
	mu sync.Mutex

	accounts map[string]*spxpb.Account
	infos    map[string]copies.Info
	// records holds the contract records of every account, oracles the
	// oracle record of every oracle address.
	records map[string][]*spxpb.StateRecord
	oracles map[string]*spxpb.StateRecord
	// relations holds every stored relation by holder and key, without
	// its latest activity, which is in activity; seen holds what each
	// holder's own events say that activity is.
	relations map[relationKey][]byte
	activity  map[relationKey]uint64
	seen      map[string]copies.Activity
	// earned holds, per contract, what its recipients' own token amounts
	// say; copied what the contract's recipient amounts say; distributed an
	// account's own distribution totals.
	earned      map[string]map[string]*spxpb.RecipientAmount
	copied      map[string][]*spxpb.RecipientAmount
	distributed map[string][]*spxpb.TokenValue
}

type relationKey struct {
	holder, contract string
	role             spxpb.Role
	idx              uint32
}

// NewCopies returns an empty check.
func NewCopies() *Copies {
	return &Copies{
		accounts:    make(map[string]*spxpb.Account, 1<<12),
		infos:       make(map[string]copies.Info, 1<<12),
		records:     make(map[string][]*spxpb.StateRecord, 1<<10),
		oracles:     make(map[string]*spxpb.StateRecord, 16),
		relations:   make(map[relationKey][]byte, 1<<12),
		activity:    make(map[relationKey]uint64, 1<<12),
		seen:        make(map[string]copies.Activity, 1<<12),
		earned:      make(map[string]map[string]*spxpb.RecipientAmount, 1<<10),
		copied:      make(map[string][]*spxpb.RecipientAmount, 1<<10),
		distributed: make(map[string][]*spxpb.TokenValue, 1<<10),
	}
}

var copyMarshal = proto.MarshalOptions{Deterministic: true}

// Account takes in one account of the chain. activity is what the account's
// own events say about its last activity through each contract.
func (c *Copies) Account(snap *account.Snapshot, activity copies.Activity) {
	self := string(snap.Address)
	state := snap.State

	c.mu.Lock()
	defer c.mu.Unlock()

	c.seen[self] = activity

	if acct := state.Account(); acct != nil {
		c.accounts[self] = acct
		c.infos[self] = copies.InfoOf(acct, state.Split())
	}

	for _, record := range state.Records() {
		switch rec := record.GetRecord().(type) {
		case *spxpb.StateRecord_Split, *spxpb.StateRecord_Waterfall, *spxpb.StateRecord_Vesting,
			*spxpb.StateRecord_LiquidSplit, *spxpb.StateRecord_Swapper,
			*spxpb.StateRecord_PassThroughWallet:
			c.records[self] = append(c.records[self], record)
		case *spxpb.StateRecord_Univ3Oracle, *spxpb.StateRecord_ChainlinkOracle,
			*spxpb.StateRecord_UnknownOracle:
			// An address that holds a real oracle and an unknown one is a
			// real oracle: the unknown record only says a swapper named
			// the address before the factory created it.
			if _, unknown := rec.(*spxpb.StateRecord_UnknownOracle); !unknown || c.oracles[self] == nil {
				c.oracles[self] = record
			}
		case *spxpb.StateRecord_RecipientAmount:
			c.copied[self] = append(c.copied[self], rec.RecipientAmount)
		case *spxpb.StateRecord_TokenAmount:
			c.amount(self, rec.TokenAmount)
		}
	}

	for _, rel := range snap.Relations {
		key := relationKey{
			holder: self, contract: string(rel.GetContract()), role: rel.GetRole(), idx: rel.GetIdx(),
		}

		// The latest activity is a fact of the pair, not of the contract;
		// it is compared with the holder's events, the rest with the
		// contract's records.
		plain, ok := proto.Clone(rel).(*spxpb.Relation)
		if !ok {
			continue
		}

		plain.LatestActivity = 0

		encoded, err := copyMarshal.Marshal(plain)
		if err != nil {
			continue
		}

		c.relations[key] = encoded
		c.activity[key] = rel.GetLatestActivity()
	}
}

func (c *Copies) amount(self string, amount *spxpb.TokenAmount) {
	switch amount.GetKind() {
	case spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_DISTRIBUTED:
		c.distributed[self] = append(c.distributed[self],
			&spxpb.TokenValue{Token: amount.GetToken(), Amount: amount.GetAmount()})
	case spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_EARNINGS, spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_WITHDRAWN:
		contract := string(amount.GetContract())

		perContract := c.earned[contract]
		if perContract == nil {
			perContract = make(map[string]*spxpb.RecipientAmount, 4)
			c.earned[contract] = perContract
		}

		key := self + string(amount.GetToken())

		entry := perContract[key]
		if entry == nil {
			entry = &spxpb.RecipientAmount{Recipient: []byte(self), Token: amount.GetToken()}
			perContract[key] = entry
		}

		if amount.GetKind() == spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_EARNINGS {
			entry.Earned, entry.EarnedNegative = amount.GetAmount(), amount.GetNegative()
		} else {
			entry.Withdrawn, entry.WithdrawnNegative = amount.GetAmount(), amount.GetNegative()
		}
	}
}

func (c *Copies) lookup(address []byte) copies.Info {
	return c.infos[string(address)]
}

// recipientAmounts returns what the originals say a split's recipients
// earned from it, in key order.
func (c *Copies) recipientAmounts(split string) []*spxpb.RecipientAmount {
	out := make([]*spxpb.RecipientAmount, 0, len(c.earned[split]))
	for _, amount := range c.earned[split] {
		out = append(out, amount)
	}

	copies.SortRecipientAmounts(out)

	return out
}

func sameAmounts(a, b []*spxpb.RecipientAmount) bool {
	if len(a) != len(b) {
		return false
	}

	for i := range a {
		if !proto.Equal(a[i], b[i]) {
			return false
		}
	}

	return true
}

// Differences returns the number of copies that differ from their original
// and a description of up to limit of them, in a fixed order.
func (c *Copies) Differences(limit int) (count int64, samples []string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	found := make([]string, 0, 16)
	note := func(address string, format string, args ...any) {
		found = append(found, HexAddr([]byte(address))+": "+fmt.Sprintf(format, args...))
	}

	expected := make(map[relationKey][]byte, len(c.relations))
	liquidOf := make(map[string]string, 16)

	for address, records := range c.records {
		for _, record := range records {
			// Account types and recipient counts of the addresses it names.
			filled, ok := proto.Clone(record).(*spxpb.StateRecord)
			if !ok {
				continue
			}

			copies.Fill(filled, c.lookup)

			if !proto.Equal(filled, record) {
				note(address, "the record names an address with an account type or recipient count "+
					"that is not that address's")
			}

			for _, target := range copies.Relations([]byte(address), c.accounts[address], record) {
				encoded, err := copyMarshal.Marshal(target.Relation)
				if err != nil {
					continue
				}

				expected[relationKey{
					holder: string(target.Address), contract: address,
					role: target.Relation.GetRole(), idx: target.Relation.GetIdx(),
				}] = encoded
			}

			switch rec := record.GetRecord().(type) {
			case *spxpb.StateRecord_Swapper:
				oracleType, pairs := copies.OraclePairs(c.oracles[string(rec.Swapper.GetOracle())])
				want := &spxpb.Swapper{OracleType: oracleType, OraclePairs: pairs}
				have := &spxpb.Swapper{OracleType: rec.Swapper.GetOracleType(), OraclePairs: rec.Swapper.GetOraclePairs()}

				if !proto.Equal(want, have) {
					note(address, "the swapper's copy of its oracle's type and pairs differs from oracle %s",
						HexAddr(rec.Swapper.GetOracle()))
				}
			case *spxpb.StateRecord_LiquidSplit:
				payout := string(rec.LiquidSplit.GetSplit())
				liquidOf[payout] = address

				want := append([]*spxpb.TokenValue(nil), c.distributed[payout]...)
				copies.SortTokenValues(want)

				if !proto.Equal(&spxpb.LiquidSplit{SplitDistributions: want},
					&spxpb.LiquidSplit{SplitDistributions: rec.LiquidSplit.GetSplitDistributions()}) {
					note(address, "the liquid split's copy of its payout split's distributions differs from split %s",
						HexAddr(rec.LiquidSplit.GetSplit()))
				}

				if !sameAmounts(c.recipientAmounts(payout), c.copied[address]) {
					note(address, "the liquid split's recipient amounts differ from what the recipients "+
						"of its payout split %s earned", HexAddr(rec.LiquidSplit.GetSplit()))
				}
			case *spxpb.StateRecord_Split:
				if !sameAmounts(c.recipientAmounts(address), c.copied[address]) {
					note(address, "the split's recipient amounts differ from what its recipients earned")
				}
			}
		}
	}

	// A split names the liquid split it is the payout split of.
	for address, records := range c.records {
		for _, record := range records {
			if split := record.GetSplit(); split != nil && string(split.GetLiquidSplit()) != liquidOf[address] {
				note(address, "the split names liquid split %s, its liquid split is %s",
					HexAddr(split.GetLiquidSplit()), HexAddr([]byte(liquidOf[address])))
			}
		}
	}

	// Recipient amounts in an account that is neither a split nor a liquid
	// split have no original.
	for address, amounts := range c.copied {
		if len(amounts) > 0 && !copies.HoldsRecipientAmounts(c.infos[address].Type) {
			note(address, "recipient amounts in an account that is neither a split nor a liquid split")
		}
	}

	for key, want := range expected {
		have, ok := c.relations[key]

		switch {
		case !ok:
			note(key.holder, "relation %s to %s is missing", key.role, HexAddr([]byte(key.contract)))
		case string(have) != string(want):
			note(key.holder, "relation %s to %s differs from the contract's records: has %s, want %s",
				key.role, HexAddr([]byte(key.contract)), describeRelation(have), describeRelation(want))
		}
	}

	for key, have := range c.activity {
		if want := c.seen[key.holder].Of([]byte(key.contract)); have != want {
			note(key.holder, "relation %s to %s has latest activity %d, the address's last event from that contract is at %d",
				key.role, HexAddr([]byte(key.contract)), have, want)
		}
	}

	for key := range c.relations {
		if _, ok := expected[key]; !ok {
			note(key.holder, "relation %s to %s follows from no record of that contract",
				key.role, HexAddr([]byte(key.contract)))
		}
	}

	sort.Strings(found)

	if len(found) > limit {
		samples = found[:limit]
	} else {
		samples = found
	}

	return int64(len(found)), samples
}

func describeRelation(encoded []byte) string {
	rel := &spxpb.Relation{}
	if err := proto.Unmarshal(encoded, rel); err != nil {
		return "?"
	}

	return fmt.Sprintf("{since %d type %q parent %q paused %t ownership %x of %x fee %x direction %q split %x}",
		rel.GetSinceBlock(), rel.GetContractType().SubgraphName(), rel.GetParent().SubgraphName(),
		rel.GetPaused(), rel.GetOwnership(), rel.GetTotalOwnership(),
		rel.GetDistributorFee(), rel.GetDirection().SubgraphName(), rel.GetSplit())
}
