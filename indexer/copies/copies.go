// Package copies holds the rules for the data a store keeps in more than one
// place. A page reads the objects of the address it shows and nothing per
// related address, so an account carries copies of what its page lists about
// others: in each relation the facts of the contract it points to, next to
// each address a contract names that address's account type, and in a
// contract what its recipients earned from it.
//
// Every copy is a function of the original records. The importer, the
// indexer and the check that copies equal their originals all use the
// functions here, so that there is one definition of each copy.
package copies

import (
	"bytes"
	"math/big"
	"sort"

	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// Info is what copies say about another address.
type Info struct {
	// Type is the address's account type; unspecified if it has no account.
	Type spxpb.AccountType
	// RecipientCount is the number of its recipients if it is a split.
	RecipientCount uint32
}

// Lookup returns what is known about an address.
type Lookup func(address []byte) Info

// IsSplit reports whether an account type is one of the split kinds.
func IsSplit(accountType spxpb.AccountType) bool {
	switch accountType {
	case spxpb.AccountType_ACCOUNT_TYPE_SPLIT,
		spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
		spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1,
		spxpb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2:
		return true
	default:
		return false
	}
}

// HoldsRecipientAmounts reports whether accounts of a type carry what their
// recipients earned from them: splits and liquid splits.
func HoldsRecipientAmounts(accountType spxpb.AccountType) bool {
	return IsSplit(accountType) || accountType == spxpb.AccountType_ACCOUNT_TYPE_LIQUID_SPLIT
}

// InfoOf returns the Info of an account from its own records.
func InfoOf(account *spxpb.Account, split *spxpb.Split) Info {
	info := Info{Type: account.GetType()}
	if IsSplit(info.Type) {
		info.RecipientCount = uint32(len(split.GetRecipients()))
	}

	return info
}

func isZero(address []byte) bool {
	for _, b := range address {
		if b != 0 {
			return false
		}
	}

	return true
}

// Fill sets, in a contract record, the copies about the addresses it names:
// their account types and, for recipients, holders, tranche recipients and a
// beneficiary, their recipient counts. It changes the record in place.
func Fill(record *spxpb.StateRecord, lookup Lookup) {
	switch rec := record.GetRecord().(type) {
	case *spxpb.StateRecord_Split:
		split := rec.Split
		split.ControllerType = lookup(split.GetController()).Type
		split.PendingControllerType = lookup(split.GetPendingController()).Type

		for _, recipient := range split.GetRecipients() {
			info := lookup(recipient.GetAccount())
			recipient.AccountType, recipient.RecipientCount = info.Type, info.RecipientCount
		}
	case *spxpb.StateRecord_Waterfall:
		waterfall := rec.Waterfall
		waterfall.NonWaterfallRecipientType = lookup(waterfall.GetNonWaterfallRecipient()).Type

		for _, tranche := range waterfall.GetTranches() {
			info := lookup(tranche.GetRecipient())
			tranche.RecipientType, tranche.RecipientCount = info.Type, info.RecipientCount
		}
	case *spxpb.StateRecord_Vesting:
		info := lookup(rec.Vesting.GetBeneficiary())
		rec.Vesting.BeneficiaryType, rec.Vesting.BeneficiaryRecipientCount = info.Type, info.RecipientCount
	case *spxpb.StateRecord_LiquidSplit:
		for _, holder := range rec.LiquidSplit.GetHolders() {
			info := lookup(holder.GetAccount())
			holder.AccountType, holder.RecipientCount = info.Type, info.RecipientCount
		}
	case *spxpb.StateRecord_Swapper:
		rec.Swapper.OwnerType = lookup(rec.Swapper.GetOwner()).Type
		rec.Swapper.BeneficiaryType = lookup(rec.Swapper.GetBeneficiary()).Type
	case *spxpb.StateRecord_PassThroughWallet:
		rec.PassThroughWallet.OwnerType = lookup(rec.PassThroughWallet.GetOwner()).Type
		rec.PassThroughWallet.PassThroughAccountType = lookup(rec.PassThroughWallet.GetPassThroughAccount()).Type
	}
}

// Named returns the addresses a contract record names and carries copies
// about: the addresses whose change of type or recipient count means the
// record has to be filled again.
func Named(record *spxpb.StateRecord) [][]byte {
	switch rec := record.GetRecord().(type) {
	case *spxpb.StateRecord_Split:
		out := make([][]byte, 0, len(rec.Split.GetRecipients())+2)
		out = append(out, rec.Split.GetController(), rec.Split.GetPendingController())

		for _, recipient := range rec.Split.GetRecipients() {
			out = append(out, recipient.GetAccount())
		}

		return out
	case *spxpb.StateRecord_Waterfall:
		out := make([][]byte, 0, len(rec.Waterfall.GetTranches())+1)
		out = append(out, rec.Waterfall.GetNonWaterfallRecipient())

		for _, tranche := range rec.Waterfall.GetTranches() {
			out = append(out, tranche.GetRecipient())
		}

		return out
	case *spxpb.StateRecord_Vesting:
		return [][]byte{rec.Vesting.GetBeneficiary()}
	case *spxpb.StateRecord_LiquidSplit:
		out := make([][]byte, 0, len(rec.LiquidSplit.GetHolders()))
		for _, holder := range rec.LiquidSplit.GetHolders() {
			out = append(out, holder.GetAccount())
		}

		return out
	case *spxpb.StateRecord_Swapper:
		return [][]byte{rec.Swapper.GetOwner(), rec.Swapper.GetBeneficiary()}
	case *spxpb.StateRecord_PassThroughWallet:
		return [][]byte{rec.PassThroughWallet.GetOwner(), rec.PassThroughWallet.GetPassThroughAccount()}
	default:
		return nil
	}
}

// Target is a relation and the address whose object holds it.
type Target struct {
	Address  []byte
	Relation *spxpb.Relation
}

func sum[T any](items []T, amount func(T) []byte) []byte {
	total := new(big.Int)
	for _, item := range items {
		total.Add(total, new(big.Int).SetBytes(amount(item)))
	}

	return total.Bytes()
}

// Relations returns every relation that follows from a contract's records:
// one per address that has a role in the contract, each carrying the copies
// of the contract's own facts. account is the contract's account record and
// record its contract record.
//
// A relation's latest_activity is not set here: it is not a fact of the
// contract but of the pair, the time of the last event filed under the
// related address that came from the contract (see Activity). Whoever writes
// a relation sets it.
//
// Controllers, owners, pending controllers and non-waterfall recipients at
// the zero address mean "none" and give no relation.
func Relations(address []byte, account *spxpb.Account, record *spxpb.StateRecord) []Target {
	base := func(role spxpb.Role, since uint64) *spxpb.Relation {
		return &spxpb.Relation{
			Role: role, Contract: address, SinceBlock: since,
			ContractType: account.GetType(),
		}
	}

	out := make([]Target, 0, 4)

	add := func(target []byte, rel *spxpb.Relation) {
		out = append(out, Target{Address: target, Relation: rel})
	}

	optional := func(target []byte, rel *spxpb.Relation) {
		if !isZero(target) {
			add(target, rel)
		}
	}

	switch rec := record.GetRecord().(type) {
	case *spxpb.StateRecord_Split:
		split := rec.Split
		total := sum(split.GetRecipients(), (*spxpb.Recipient).GetOwnership)

		of := func(role spxpb.Role, since uint64) *spxpb.Relation {
			rel := base(role, since)
			rel.Parent, rel.Paused = split.GetParent(), split.GetPaused()
			rel.DistributorFee, rel.Direction = split.GetDistributorFee(), split.GetDirection()

			return rel
		}

		optional(split.GetController(), of(spxpb.Role_ROLE_CONTROLLER, split.GetChangedBlock()))
		optional(split.GetPendingController(), of(spxpb.Role_ROLE_PENDING_CONTROLLER, split.GetChangedBlock()))

		for _, recipient := range split.GetRecipients() {
			rel := of(spxpb.Role_ROLE_RECIPIENT, recipient.GetSinceBlock())
			rel.Idx, rel.Ownership, rel.TotalOwnership = recipient.GetIdx(), recipient.GetOwnership(), total
			add(recipient.GetAccount(), rel)
		}
	case *spxpb.StateRecord_Waterfall:
		waterfall := rec.Waterfall

		of := func(role spxpb.Role, since uint64) *spxpb.Relation {
			rel := base(role, since)
			rel.Parent = waterfall.GetParent()

			return rel
		}

		optional(waterfall.GetNonWaterfallRecipient(),
			of(spxpb.Role_ROLE_NON_WATERFALL_RECIPIENT, waterfall.GetChangedBlock()))

		for _, tranche := range waterfall.GetTranches() {
			rel := of(spxpb.Role_ROLE_TRANCHE_RECIPIENT, tranche.GetSinceBlock())
			rel.Idx = tranche.GetIdx()
			add(tranche.GetRecipient(), rel)
		}
	case *spxpb.StateRecord_Vesting:
		rel := base(spxpb.Role_ROLE_BENEFICIARY, rec.Vesting.GetChangedBlock())
		rel.Parent = rec.Vesting.GetParent()
		add(rec.Vesting.GetBeneficiary(), rel)
	case *spxpb.StateRecord_LiquidSplit:
		liquid := rec.LiquidSplit
		total := sum(liquid.GetHolders(), (*spxpb.Holder).GetOwnership)

		for _, holder := range liquid.GetHolders() {
			rel := base(spxpb.Role_ROLE_HOLDER, holder.GetSinceBlock())
			rel.Parent, rel.Ownership, rel.TotalOwnership = liquid.GetParent(), holder.GetOwnership(), total
			rel.DistributorFee, rel.Split = liquid.GetDistributorFee(), liquid.GetSplit()
			add(holder.GetAccount(), rel)
		}
	case *spxpb.StateRecord_Swapper:
		swapper := rec.Swapper

		of := func(role spxpb.Role) *spxpb.Relation {
			rel := base(role, swapper.GetChangedBlock())
			rel.Parent, rel.Paused = swapper.GetParent(), swapper.GetPaused()

			return rel
		}

		optional(swapper.GetOwner(), of(spxpb.Role_ROLE_OWNER))
		add(swapper.GetBeneficiary(), of(spxpb.Role_ROLE_BENEFICIARY))
		optional(swapper.GetOracle(), of(spxpb.Role_ROLE_ORACLE))
	case *spxpb.StateRecord_PassThroughWallet:
		wallet := rec.PassThroughWallet

		of := func(role spxpb.Role) *spxpb.Relation {
			rel := base(role, wallet.GetChangedBlock())
			rel.Parent, rel.Paused = wallet.GetParent(), wallet.GetPaused()

			return rel
		}

		optional(wallet.GetOwner(), of(spxpb.Role_ROLE_OWNER))
		add(wallet.GetPassThroughAccount(), of(spxpb.Role_ROLE_PASS_THROUGH))
	}

	return out
}

// Activity collects, for one address, the time of the last event that
// involved it through each contract: the highest timestamp of the events
// filed under the address whose upstream account is that contract. This is
// the latest_activity of the address's relations to the contract.
//
// It follows the rule that a copy in another address's object is only
// updated by an event that already writes to that object: an event of the
// contract that is not filed under the address does not count.
type Activity map[string]uint64

// Note takes in one event filed under the address.
func (a Activity) Note(event *spxpb.Event) {
	if len(event.GetUpstreamAccount()) == 0 {
		return
	}

	if contract := string(event.GetUpstreamAccount()); event.GetTimestamp() > a[contract] {
		a[contract] = event.GetTimestamp()
	}
}

// Of returns the latest activity of the address through a contract; 0 if no
// event of the address came from it.
func (a Activity) Of(contract []byte) uint64 {
	return a[string(contract)]
}

// OraclePairs returns the type of an oracle and the token pairs it knows,
// ordered by base and quote, from the oracle's own record. A record that is
// not an oracle gives the unspecified type.
func OraclePairs(record *spxpb.StateRecord) (spxpb.OracleType, []*spxpb.TokenPair) {
	var (
		oracleType spxpb.OracleType
		pairs      []*spxpb.TokenPair
	)

	switch rec := record.GetRecord().(type) {
	case *spxpb.StateRecord_Univ3Oracle:
		oracleType = rec.Univ3Oracle.GetBase().GetType()

		for _, detail := range rec.Univ3Oracle.GetPairDetails() {
			pairs = append(pairs, &spxpb.TokenPair{Base: detail.GetBase(), Quote: detail.GetQuote()})
		}
	case *spxpb.StateRecord_ChainlinkOracle:
		oracleType = rec.ChainlinkOracle.GetBase().GetType()

		for _, detail := range rec.ChainlinkOracle.GetPairDetails() {
			pairs = append(pairs, &spxpb.TokenPair{Base: detail.GetBase(), Quote: detail.GetQuote()})
		}
	case *spxpb.StateRecord_UnknownOracle:
		oracleType = rec.UnknownOracle.GetBase().GetType()
	}

	sort.SliceStable(pairs, func(i, j int) bool {
		if c := bytes.Compare(pairs[i].GetBase(), pairs[j].GetBase()); c != 0 {
			return c < 0
		}

		return bytes.Compare(pairs[i].GetQuote(), pairs[j].GetQuote()) < 0
	})

	return oracleType, pairs
}

// SortTokenValues orders token amounts by token.
func SortTokenValues(values []*spxpb.TokenValue) {
	sort.SliceStable(values, func(i, j int) bool {
		return bytes.Compare(values[i].GetToken(), values[j].GetToken()) < 0
	})
}

// SortRecipientAmounts orders recipient amounts by recipient and token, the
// order of their keys in the state.
func SortRecipientAmounts(amounts []*spxpb.RecipientAmount) {
	sort.SliceStable(amounts, func(i, j int) bool {
		if c := bytes.Compare(amounts[i].GetRecipient(), amounts[j].GetRecipient()); c != 0 {
			return c < 0
		}

		return bytes.Compare(amounts[i].GetToken(), amounts[j].GetToken()) < 0
	})
}
