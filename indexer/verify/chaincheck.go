package verify

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"math/rand/v2"
	"sort"

	"github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"

	"github.com/pk910/splits-explorer/indexer/catalog"
	"github.com/pk910/splits-explorer/indexer/chain"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/rpc"
	"github.com/pk910/splits-explorer/indexer/splitspb"
	"github.com/pk910/splits-explorer/indexer/store"
)

// This file compares samples of a store with the chain:
// the hash of the stored recipients of a split with the hash the contracts
// keep, and stored balances with the balances the contracts report.
//
// The store stands at its cursor block and the chain has moved on, so the
// comparison is made at the latest block and a difference is then explained
// or not: a value that still was the stored one at the cursor block, or that
// an event after the cursor changed, is expected to differ.
//
// The comparison rules for balances follow from how the subgraph keeps
// them (helpers.ts, polygon.mapping.ts, splits-warehouse.mapping.ts):
//
//   - SplitMain credits a recipient with amount * allocation / 1e6 on every
//     distribution and leaves 1 wei behind on a withdrawal, as a gas
//     optimisation. The subgraph does the same arithmetic and sets the
//     balance to 1 on a withdrawal, so the stored balance of an account
//     that is not a split equals getETHBalance / getERC20Balance exactly.
//   - For an account that is itself a v1 split, SplitMain's getters add the
//     funds waiting in the split's own wallet, which the subgraph does not
//     follow, and the subgraph sets the split's balance to 1 on every
//     distribution whatever SplitMain held. Those balances cannot be
//     compared and are not sampled.
//   - The warehouse is an ERC-6909 token; the subgraph adds and subtracts
//     every Transfer, including the mint from and the burn to the zero
//     address. The stored balance of an owner equals balanceOf(owner, id)
//     exactly; the zero address's own entry is the negated supply and is
//     not sampled.
//
// What the subgraph gets wrong by its own code is reported as a known
// subgraph difference, apart from the unexplained cases; see knownQuirk.

// Names of the checks.
const (
	CheckSplitV1          = "split hash v1"
	CheckSplitV2          = "split hash v2"
	CheckSplitMainBalance = "SplitMain balance"
	CheckWarehouseBalance = "warehouse balance"
)

// Outcome is the result of one comparison.
type Outcome uint8

// Outcomes.
const (
	// OutcomeEqual: store and chain agree at the latest block.
	OutcomeEqual Outcome = iota + 1
	// OutcomeChanged: they differ, and the chain changed after the cursor.
	OutcomeChanged
	// OutcomeUnknownRecipients: the split is stored without recipients
	// (they could not be recovered from the transaction that set them), so
	// there is nothing to hash.
	OutcomeUnknownRecipients
	// OutcomeKnownDifference: they differ in a way the subgraph's own code
	// produces; the note names it.
	OutcomeKnownDifference
	// OutcomeDumpDefect: they differ because the Splits indexer lost the
	// transaction that changed the value; see dumpDefects.
	OutcomeDumpDefect
	// OutcomeUnexplained: they differ and nothing explains it.
	OutcomeUnexplained
)

// Case is one compared value.
type Case struct {
	Check   string
	Address []byte
	// Token is set for balances.
	Token []byte
	// Stored and Chain are the two values: hashes in hex, balances in
	// decimal. Chain is the value at the latest block.
	Stored  string
	Chain   string
	Outcome Outcome
	// Note says how a difference was explained, or what else is known.
	Note string

	read *read
	// atCursor is the chain's value at the cursor block, if the node gave it.
	atCursor string
	// recipientOf lists the v1 splits the account of a SplitMain balance is
	// a recipient of, for the search in the logs.
	recipientOf [][]byte
	account     *ledger.Account
}

// CheckCounts are the numbers of one check.
type CheckCounts struct {
	Name              string
	Sampled           int
	Equal             int
	Changed           int
	UnknownRecipients int
	KnownDifference   int
	DumpDefect        int
	Unexplained       int
	// NotComparable counts the values met while sampling that the rules of
	// this file exclude.
	NotComparable int
}

// ChainReport is the result of a chain check.
type ChainReport struct {
	Chain       string
	ChainID     uint64
	Seed        uint64
	CursorBlock uint64
	LatestBlock uint64
	// Explained says how differences were explained: "state at the cursor
	// block" or "logs since the cursor".
	Explained string
	Checks    []*CheckCounts
	// Cases holds every case that is not equal, unexplained ones first.
	Cases []*Case
}

// Unexplained returns the number of unexplained differences.
func (r *ChainReport) Unexplained() int {
	total := 0
	for _, check := range r.Checks {
		total += check.Unexplained
	}

	return total
}

// ChainOptions configures a chain check.
type ChainOptions struct {
	// Sample is the number of values compared per check. Zero means 200.
	Sample int
	// Seed makes the sample reproducible.
	Seed uint64
	// MaxLogRange is the largest block range of one eth_getLogs query.
	// Zero means 10,000.
	MaxLogRange uint64
	// Concurrency bounds the reads from the store. Zero means 16.
	Concurrency int
}

const (
	defaultChainSample    = 200
	defaultChainLogRange  = 10_000
	defaultChainReads     = 16
	balancesPerAccount    = 3
	accountShards         = 256
	minAccountsRead       = 5_000
	accountsReadPerSample = 50
	progressEvery         = 100
)

func (o ChainOptions) withDefaults() ChainOptions {
	if o.Sample <= 0 {
		o.Sample = defaultChainSample
	}

	if o.MaxLogRange == 0 {
		o.MaxLogRange = defaultChainLogRange
	}

	if o.Concurrency <= 0 {
		o.Concurrency = defaultChainReads
	}

	return o
}

type chainCheck struct {
	log       logrus.FieldLogger
	st        store.Store
	contracts chain.Contracts
	source    ChainSource
	opts      ChainOptions
	rng       *rand.Rand

	chainID   uint64
	catalog   *catalog.Catalog
	splitMain []byte
	warehouse []byte

	// mark records what a log found by a watch means for a case.
	mark func(item *Case, log *rpc.Log, what string)

	counts map[string]*CheckCounts
	cases  []*Case
}

// Chain compares samples of one chain of a store with the chain itself. It
// only reads, from the store and from the node.
func Chain(
	ctx context.Context,
	log logrus.FieldLogger,
	st store.Store,
	info chain.Info,
	contracts chain.Contracts,
	source ChainSource,
	opts ChainOptions,
) (*ChainReport, error) {
	opts = opts.withDefaults()

	c := &chainCheck{
		log:       log.WithField("package", "verify"),
		st:        st,
		contracts: contracts,
		source:    source,
		opts:      opts,
		rng:       rand.New(rand.NewPCG(opts.Seed, 0x73706c697473)), //nolint:gosec // a sample, not a secret
		chainID:   contracts.ChainID(),
		counts:    make(map[string]*CheckCounts, 4),
	}

	c.splitMain, _, _ = contracts.Address(chain.SourceSplitMain)
	c.warehouse, _, _ = contracts.Address(chain.SourceSplitsWarehouse)

	report := &ChainReport{Chain: info.Name, ChainID: c.chainID, Seed: opts.Seed}

	for _, name := range []string{
		CheckSplitV1, CheckSplitV2, CheckSplitMainBalance, CheckWarehouseBalance,
	} {
		c.counts[name] = &CheckCounts{Name: name}
		report.Checks = append(report.Checks, c.counts[name])
	}

	cursor, err := ReadCursor(ctx, st, c.chainID)
	if err != nil {
		return nil, err
	}

	report.CursorBlock = cursor.Block

	if c.catalog, err = catalog.Load(ctx, Reader(st), c.chainID, cursor.Catalog); err != nil {
		return nil, err
	}

	if err := c.sampleSplits(ctx); err != nil {
		return nil, err
	}

	if err := c.sampleBalances(ctx); err != nil {
		return nil, err
	}

	if err := c.compare(ctx); err != nil {
		return nil, err
	}

	// Read after the comparison, so that the block bounds every read made.
	latest, err := source.BlockByTag(ctx, rpc.TagLatest)
	if err != nil {
		return nil, fmt.Errorf("verify: latest block: %w", err)
	}

	report.LatestBlock = latest.Number

	if report.Explained, err = c.explain(ctx, cursor.Block, latest.Number); err != nil {
		return nil, err
	}

	c.finish(report)

	return report, nil
}

func isSplitV1(typ splitspb.AccountType) bool {
	return typ == splitspb.AccountType_ACCOUNT_TYPE_SPLIT
}

func isSplitV2(typ splitspb.AccountType) bool {
	switch typ {
	case splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2,
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O1,
		splitspb.AccountType_ACCOUNT_TYPE_SPLIT_V2O2:
		return true
	default:
		return false
	}
}

// pick returns up to count of the addresses, chosen by the seed. The order
// of the input does not matter.
func (c *chainCheck) pick(addresses [][]byte, count int) [][]byte {
	sort.Slice(addresses, func(i, j int) bool { return bytes.Compare(addresses[i], addresses[j]) < 0 })
	c.rng.Shuffle(len(addresses), func(i, j int) { addresses[i], addresses[j] = addresses[j], addresses[i] })

	return addresses[:min(count, len(addresses))]
}

// accounts reads the files of the addresses, in their order. An address
// without a head gives nil.
func (c *chainCheck) accounts(ctx context.Context, addresses [][]byte) ([]*ledger.Account, error) {
	out := make([]*ledger.Account, len(addresses))

	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(c.opts.Concurrency)

	for i, address := range addresses {
		group.Go(func() error {
			account, err := ledger.Load(ctx, Reader(c.st), c.chainID, address)
			if err != nil {
				return err
			}

			if account.Exists() {
				out[i] = account
			}

			return nil
		})
	}

	if err := group.Wait(); err != nil {
		return nil, fmt.Errorf("verify: %w", err)
	}

	return out, nil
}

func (c *chainCheck) add(item *Case) {
	c.counts[item.Check].Sampled++
	c.cases = append(c.cases, item)
}

// sampleSplits draws the splits of both generations from the followed
// contracts and prepares the comparison of their hashes.
func (c *chainCheck) sampleSplits(ctx context.Context) error {
	var v1, v2 [][]byte

	for _, contract := range c.catalog.Contracts() {
		switch {
		case isSplitV1(contract.GetType()):
			v1 = append(v1, contract.GetAddress())
		case isSplitV2(contract.GetType()):
			v2 = append(v2, contract.GetAddress())
		}
	}

	if c.splitMain == nil {
		v1 = nil
	}

	for _, generation := range []struct {
		check     string
		addresses [][]byte
	}{
		{CheckSplitV1, c.pick(v1, c.opts.Sample)},
		{CheckSplitV2, c.pick(v2, c.opts.Sample)},
	} {
		accounts, err := c.accounts(ctx, generation.addresses)
		if err != nil {
			return err
		}

		for i, address := range generation.addresses {
			item, err := c.splitCase(ctx, generation.check, address, accounts[i])
			if err != nil {
				return err
			}

			c.add(item)
		}

		c.log.WithFields(logrus.Fields{
			"check": generation.check, "sampled": len(generation.addresses),
		}).Info("splits read from the store")
	}

	return nil
}

func (c *chainCheck) splitCase(
	ctx context.Context,
	check string,
	address []byte,
	account *ledger.Account,
) (*Case, error) {
	item := &Case{Check: check, Address: address}

	var (
		split   *splitspb.Split
		members []*splitspb.Member
		err     error
	)

	if account != nil {
		split = account.Split()

		if members, err = account.Members(ctx); err != nil {
			return nil, fmt.Errorf("verify: members of %s: %w", HexAddr(address), err)
		}
	}

	if split.GetRecipientsUnknown() {
		item.Outcome = OutcomeUnknownRecipients

		return item, nil
	}

	if check == CheckSplitV1 {
		item.Stored = storedHash(split, members, HashSplitV1)
		item.read, err = newRead(c.splitMain, fnGetHash, address)
	} else {
		item.Stored = storedHash(split, members, HashSplitV2)
		item.read, err = newRead(address, fnSplitHash)
	}

	return item, err
}

// storedHash formats the hash of a stored split. A followed contract
// without split settings, or with values no contract can have produced, has
// no hash; the text put in its place cannot equal one, so the case is
// reported.
func storedHash(
	split *splitspb.Split,
	members []*splitspb.Member,
	hash func(*splitspb.Split, []*splitspb.Member) ([]byte, error),
) string {
	if split == nil {
		return "(no split settings)"
	}

	value, err := hash(split, members)
	if err != nil {
		return "(" + err.Error() + ")"
	}

	return "0x" + hex.EncodeToString(value)
}

// balance is one stored balance met while sampling.
type balance struct {
	token  []byte
	amount *big.Int
}

// sampleBalances draws accounts and takes their balances in SplitMain and
// in the warehouse.
//
// The store has no list of the accounts that hold a balance, and listing a
// chain's half a million heads to draw a few hundred would be wasteful.
// Addresses are hashes, so the 256 key prefixes by first address byte are
// equal random parts of the accounts: whole parts are read, in an order the
// seed decides, until both checks have their sample.
func (c *chainCheck) sampleBalances(ctx context.Context) error {
	if c.splitMain == nil && c.warehouse == nil {
		return nil
	}

	var (
		pools     = make(map[string][]*Case, 2)
		limit     = max(minAccountsRead, accountsReadPerSample*c.opts.Sample)
		readTotal = 0
	)

	enough := func() bool {
		return (c.splitMain == nil || len(pools[CheckSplitMainBalance]) >= c.opts.Sample) &&
			(c.warehouse == nil || len(pools[CheckWarehouseBalance]) >= c.opts.Sample)
	}

	for _, shard := range c.rng.Perm(accountShards) {
		if enough() || readTotal >= limit {
			break
		}

		var addresses [][]byte

		digits := hex.EncodeToString([]byte{byte(shard)})

		err := Addresses(ctx, c.st, c.chainID, digits, func(address []byte) error {
			addresses = append(addresses, address)

			return nil
		})
		if err != nil {
			return err
		}

		addresses = c.pick(addresses, len(addresses))

		accounts, err := c.accounts(ctx, addresses)
		if err != nil {
			return err
		}

		readTotal += len(addresses)

		for _, account := range accounts {
			if account == nil {
				continue
			}

			if err := c.accountBalances(ctx, account, pools); err != nil {
				return err
			}
		}
	}

	for _, check := range []string{CheckSplitMainBalance, CheckWarehouseBalance} {
		pool := pools[check]
		c.rng.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })

		for _, item := range pool[:min(c.opts.Sample, len(pool))] {
			c.add(item)
		}

		c.log.WithFields(logrus.Fields{
			"check": check, "sampled": min(c.opts.Sample, len(pool)), "accountsRead": readTotal,
		}).Info("balances read from the store")
	}

	return nil
}

// accountBalances adds the comparable balances of one account to the pools,
// at most balancesPerAccount per check so that an account with thousands of
// tokens does not make up the sample.
func (c *chainCheck) accountBalances(ctx context.Context, account *ledger.Account, pools map[string][]*Case) error {
	var inSplitMain, inWarehouse []balance

	address := account.Address()

	totals, err := account.Totals(ctx)
	if err != nil {
		return fmt.Errorf("verify: totals of %s: %w", HexAddr(address), err)
	}

	// A total does not say whether the address ever had a balance in a
	// contract: a balance of zero is taken as none.
	for _, total := range totals {
		token := account.TokenAddress(total.GetToken())
		if len(token) != addressSize {
			continue
		}

		if c.splitMain != nil && len(total.GetSplitMainBalance()) > 0 {
			inSplitMain = append(inSplitMain, balance{
				token:  token,
				amount: ledger.Signed(total.GetSplitMainBalance(), total.GetSplitMainBalanceNegative()),
			})
		}

		if c.warehouse != nil && len(total.GetWarehouseBalance()) > 0 {
			inWarehouse = append(inWarehouse, balance{
				token:  token,
				amount: ledger.Signed(total.GetWarehouseBalance(), total.GetWarehouseBalanceNegative()),
			})
		}
	}

	// A v1 split's balance in SplitMain: see the rules at the top.
	if isSplitV1(account.Type()) {
		c.counts[CheckSplitMainBalance].NotComparable += len(inSplitMain)
		inSplitMain = nil
	}

	// The zero address's warehouse entry is the negated supply.
	if isZero(address) {
		c.counts[CheckWarehouseBalance].NotComparable += len(inWarehouse)
		inWarehouse = nil
	}

	var recipientOf [][]byte

	if len(inSplitMain) > 0 {
		relations, err := account.Relations(ctx)
		if err != nil {
			return fmt.Errorf("verify: relations of %s: %w", HexAddr(address), err)
		}

		for _, relation := range relations {
			if relation.GetRole() == splitspb.Role_ROLE_RECIPIENT && !relation.GetEnded() &&
				isSplitV1(relation.GetContractType()) {
				recipientOf = append(recipientOf, relation.GetContract())
			}
		}
	}

	for _, entry := range c.pickBalances(inSplitMain) {
		item := &Case{
			Check: CheckSplitMainBalance, Address: address, Token: entry.token,
			Stored: entry.amount.String(), recipientOf: recipientOf, account: account,
		}

		var err error

		if isZero(entry.token) {
			item.read, err = newRead(c.splitMain, fnGetETHBalance, address)
		} else {
			item.read, err = newRead(c.splitMain, fnGetERC20Balance, address, entry.token)
		}

		if err != nil {
			return err
		}

		pools[item.Check] = append(pools[item.Check], item)
	}

	for _, entry := range c.pickBalances(inWarehouse) {
		item := &Case{
			Check: CheckWarehouseBalance, Address: address, Token: entry.token,
			Stored: entry.amount.String(), account: account,
		}

		var err error

		item.read, err = newRead(c.warehouse, fnBalanceOf, address, tokenID(entry.token))
		if err != nil {
			return err
		}

		pools[item.Check] = append(pools[item.Check], item)
	}

	return nil
}

func (c *chainCheck) pickBalances(entries []balance) []balance {
	c.rng.Shuffle(len(entries), func(i, j int) { entries[i], entries[j] = entries[j], entries[i] })

	return entries[:min(balancesPerAccount, len(entries))]
}

func isZero(value []byte) bool {
	for _, b := range value {
		if b != 0 {
			return false
		}
	}

	return true
}

// chainValue formats what a read returned the way the stored value of the
// case's check is formatted.
func chainValue(check string, result *read) (string, error) {
	out, err := result.outputWord()

	switch {
	case errors.Is(err, rpc.ErrReverted):
		return "(reverted)", nil
	case err != nil:
		return "", err
	case check == CheckSplitV1 || check == CheckSplitV2:
		return "0x" + hex.EncodeToString(out), nil
	default:
		return new(big.Int).SetBytes(out).String(), nil
	}
}

// compare reads every sampled value at the latest block.
func (c *chainCheck) compare(ctx context.Context) error {
	pending := make([]*Case, 0, len(c.cases))
	reads := make([]*read, 0, len(c.cases))

	for _, item := range c.cases {
		if item.read != nil {
			pending = append(pending, item)
			reads = append(reads, item.read)
		}
	}

	c.log.WithField("calls", len(reads)).Info("reading the chain at the latest block")

	// In parts, so that a long run shows where it is.
	for start := 0; start < len(reads); start += progressEvery {
		end := min(start+progressEvery, len(reads))

		if err := readAll(ctx, c.source, blockLatest, reads[start:end]); err != nil {
			return err
		}

		c.log.WithFields(logrus.Fields{"done": end, "calls": len(reads)}).Debug("chain read")
	}

	for _, item := range pending {
		value, err := chainValue(item.Check, item.read)
		if err != nil {
			return fmt.Errorf("verify: %s of %s: %w", item.Check, HexAddr(item.Address), err)
		}

		item.Chain = value
		if item.Chain == item.Stored {
			item.Outcome = OutcomeEqual
		}
	}

	return nil
}

// finish counts the outcomes and collects the cases worth listing.
func (c *chainCheck) finish(report *ChainReport) {
	for _, item := range c.cases {
		counts := c.counts[item.Check]

		switch item.Outcome {
		case OutcomeEqual:
			counts.Equal++
		case OutcomeChanged:
			counts.Changed++
		case OutcomeUnknownRecipients:
			counts.UnknownRecipients++
		case OutcomeKnownDifference:
			counts.KnownDifference++
		case OutcomeDumpDefect:
			counts.DumpDefect++
		default:
			item.Outcome = OutcomeUnexplained
			counts.Unexplained++
		}

		if item.Outcome != OutcomeEqual && item.Outcome != OutcomeUnknownRecipients {
			report.Cases = append(report.Cases, item)
		}
	}

	sort.SliceStable(report.Cases, func(i, j int) bool {
		return report.Cases[i].Outcome > report.Cases[j].Outcome
	})
}
