package importer

import (
	"context"
	"encoding/binary"
	"fmt"
	"math/big"
	"sort"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/activity"
	"github.com/pk910/splits-explorer/indexer/files"
	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// nothing is the store an import builds on: every address starts without
// files.
type nothing struct{}

func (nothing) Read(context.Context, string) ([]byte, bool, error) { return nil, false, nil }

// resolver gives the lines of one address their token positions and the
// account types the dump has.
type resolver struct {
	account *ledger.Account
	chain   *chainImport
}

var _ activity.Resolver = resolver{}

func (r resolver) Token(address []byte) uint32 { return r.account.Token(address) }

func (r resolver) AccountType(address []byte) splitspb.AccountType { return r.chain.typeOf(address) }

type accountJob struct {
	address []byte
	events  []*activity.Event
}

// accountPart returns the account part of an address: its account row, or for an
// oracle that is no account of the protocol the oracle's.
func (c *chainImport) accountPart(address []byte) *splitspb.Account {
	if row := c.accounts[string(address)]; row != nil {
		return &splitspb.Account{
			Type: row.kind, Parent: c.parents[string(address)], CreatedBlock: row.created,
		}
	}

	if oracle := c.oracles[string(address)]; oracle != nil {
		return &splitspb.Account{Type: splitspb.AccountType_ACCOUNT_TYPE_ORACLE, CreatedBlock: oracle.created}
	}

	return nil
}

// earnedFrom returns the earnings rows that the members of a contract
// carry: those of a split, and for a liquid split those of the split behind
// it.
func (c *chainImport) earnedFrom(address []byte) []earning {
	if liquid := c.liquidSplits[string(address)]; liquid != nil {
		return c.earnings[string(liquid.settings.GetSplit())]
	}

	return c.earnings[string(address)]
}

func (c *chainImport) setTotals(ctx context.Context, account *ledger.Account) error {
	address := account.Address()
	perToken := c.totals[string(address)]

	set := func(token []byte, sums *total) error {
		return account.UpdateTotal(ctx, token, sums.block, func(row *splitspb.Total) {
			row.Earned, row.EarnedNegative = ledger.Unsigned(sums.earned)
			row.Withdrawn, row.WithdrawnNegative = ledger.Unsigned(sums.withdrawn)
			row.SplitMainBalance, row.SplitMainBalanceNegative = ledger.Unsigned(sums.splitMain)
			row.WarehouseBalance, row.WarehouseBalanceNegative = ledger.Unsigned(sums.warehouse)
			row.Distributed, _ = ledger.Unsigned(sums.distributed)
		})
	}

	// A liquid split carries what the split behind it distributed.
	if liquid := c.liquidSplits[string(address)]; liquid != nil {
		merged := make(map[string]*total, len(perToken))

		for token, sums := range perToken {
			copied := *sums
			if sums.distributed != nil {
				copied.distributed = new(big.Int).Set(sums.distributed)
			}

			merged[token] = &copied
		}

		for token, behind := range c.totals[string(liquid.settings.GetSplit())] {
			if behind.distributed == nil {
				continue
			}

			sums := merged[token]
			if sums == nil {
				sums = &total{}
				merged[token] = sums
			}

			sums.add(&sums.distributed, behind.distributed, behind.block)
		}

		perToken = merged
	}

	tokens := make([]string, 0, len(perToken))
	for token := range perToken {
		tokens = append(tokens, token)
	}

	sort.Strings(tokens)

	for _, token := range tokens {
		if err := set([]byte(token), perToken[token]); err != nil {
			return err
		}
	}

	return nil
}

type builtLine struct {
	line   *splitspb.Line
	detail *splitspb.Detail
}

// build returns the account of an address with everything the dump says
// about it.
func (c *chainImport) build(ctx context.Context, job *accountJob) (*ledger.Account, error) {
	address := job.address
	account := ledger.New(c.info.ID, address, nothing{})

	if info := c.accountPart(address); info != nil {
		account.SetInfo(info)
	}

	if settings := c.settingsOf(address, account.Token); settings != nil {
		account.SetContract(settings)
	}

	if members := c.membersOf(address); len(members) > 0 {
		if err := account.SetMembers(ctx, members); err != nil {
			return nil, err
		}
	}

	for _, row := range c.earnedFrom(address) {
		err := account.UpdateEarned(ctx, row.account, row.token, c.typeOf(row.account),
			func(amount *splitspb.TokenAmount) {
				amount.Amount, amount.Negative = ledger.Add(amount.GetAmount(), amount.GetNegative(), row.amount)
			})
		if err != nil {
			return nil, err
		}
	}

	if err := c.setTotals(ctx, account); err != nil {
		return nil, err
	}

	for _, relation := range c.relations[string(address)] {
		account.AddRelation(relation)
	}

	lines := make([]builtLine, 0, len(job.events))
	names := resolver{account: account, chain: c}

	for _, event := range job.events {
		line, detail, err := activity.Line(event, names)
		if err != nil {
			return nil, err
		}

		// The type is the one the address has in the dump.
		if line != nil && activity.Shown(account.Type(), event.Type) {
			lines = append(lines, builtLine{line: line, detail: detail})
		}
	}

	sort.SliceStable(lines, func(i, j int) bool { return activity.Less(lines[i].line, lines[j].line) })

	for i := range lines {
		if _, err := account.Append(ctx, lines[i].line, lines[i].detail); err != nil {
			return nil, err
		}
	}

	return account, nil
}

// writeAccount builds the files of one address and writes them. The lines
// of a contract also go to the sort of the chain's feed.
func (c *chainImport) writeAccount(ctx context.Context, job *accountJob) error {
	account, err := c.build(ctx, job)
	if err != nil {
		return fmt.Errorf("importer: address %x: %w", job.address, err)
	}

	if isContract(account.Type()) {
		lines, err := account.Lines(ctx)
		if err != nil {
			return err
		}

		if err := c.feedLines(account, lines); err != nil {
			return err
		}
	}

	outputs, err := account.Files(ctx, c.tokens, nil)
	if err != nil {
		return fmt.Errorf("importer: address %x: %w", job.address, err)
	}

	chunks := 0

	for i := range outputs {
		if outputs[i].Kind == files.KindActivityChunk {
			chunks++
		}

		if err := c.put(ctx, &outputs[i]); err != nil {
			return err
		}
	}

	c.report.mu.Lock()
	c.report.Lines += int64(account.NextSeq())
	c.report.AddressesByChunks[chunkClass(chunks)]++
	c.report.mu.Unlock()

	return nil
}

// put writes one file of the import.
func (c *chainImport) put(ctx context.Context, output *ledger.Output) error {
	if output.Remove {
		return fmt.Errorf("importer: %s would be removed, which an import never does", output.Key)
	}

	if err := c.imp.write(ctx, output.Key, output.Body, output.Sealed); err != nil {
		return err
	}

	c.report.file(output.Kind.String(), output.Key, len(output.Body), files.LimitOf(output.Kind).Target)

	return nil
}

// feedLines adds the lines of a contract to the sort of the chain's feed.
// A line travels with the addresses of its tokens, since its positions mean
// nothing outside the account.
func (c *chainImport) feedLines(account *ledger.Account, lines []*splitspb.Line) error {
	c.feedMu.Lock()
	defer c.feedMu.Unlock()

	for _, line := range lines {
		encoded, err := proto.Marshal(line)
		if err != nil {
			return fmt.Errorf("importer: encode line: %w", err)
		}

		value := make([]byte, 0, 24+len(encoded)+20*len(line.GetAmounts()))
		value = append(value, byte(account.Type()))
		value = putBytes(value, encoded)

		for _, amount := range line.GetAmounts() {
			value = putBytes(value, account.TokenAddress(amount.GetToken()))
		}

		key := make([]byte, 0, 40)
		key = binary.BigEndian.AppendUint64(key, line.GetBlock())
		key = binary.BigEndian.AppendUint32(key, line.GetLogIndex())
		key = append(key, account.Address()...)
		key = binary.BigEndian.AppendUint64(key, line.GetSeq())

		if err := c.feedSort.Add(key, value); err != nil {
			return err
		}
	}

	return nil
}
