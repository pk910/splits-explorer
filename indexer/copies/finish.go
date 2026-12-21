package copies

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/account"
	"github.com/pk910/splits-explorer/indexer/spxpb"
)

// addressSize is the length of an address. A field that holds anything else
// names nobody.
const addressSize = 20

// Files is the view of the store that one batch works on.
type Files interface {
	// Loaded returns the account files the batch has loaded so far.
	Loaded() []*account.File
	// Account returns the batch's file of an address, loading it on first
	// use. The same address always gives the same file.
	Account(ctx context.Context, address []byte) (*account.File, error)
	// Contracts returns the address of every contract account of the chain,
	// those created in this batch included.
	Contracts() [][]byte
}

// Finish brings every copy in line with its original for the accounts a
// batch changed. Handlers change originals only: account records, the
// settings and entries of contract records, token amounts, oracle records.
// Finish derives from them, by the rules of this package, what other
// accounts carry about them, and writes it into those accounts' files:
//
//   - the relations of every contract whose configuration the batch changed
//     (its settings, its recipients, holders or tranches, its type): new and
//     changed ones are written, those that no longer follow are removed;
//   - in a liquid split that is new or names another split, the
//     distributions and recipient amounts of its payout split, and in that
//     split the liquid split's address;
//   - in a split, and in the liquid split it names, the recipient amount of
//     every earnings or withdrawals amount the batch changed; in the liquid
//     split a split names, that split's changed distribution totals;
//   - in every contract record the batch wrote, the account types of the
//     addresses it names, and in every contract that names an address whose
//     type changed.
//
// A copy in another address's object is written only by a batch that writes
// to that object anyway: an event of a contract leaves the addresses related
// to it alone. The exceptions are a change of a contract's configuration and
// a change of an address's type, which are rare and rewrite what carries a
// copy of them.
//
// Finish reads the files of related addresses and nothing else; sealed
// relation chunks are read only for an address whose type changed, to find
// the contracts that carry the copy.
//
// It runs once, when all logs of the batch have been handled and before the
// files are committed.
func Finish(ctx context.Context, files Files) error {
	loaded := files.Loaded()
	changed := make([]*account.File, 0, len(loaded))

	for _, file := range loaded {
		if len(file.PendingState()) > 0 {
			changed = append(changed, file)
		}
	}

	// The files are in no order; what is written must not depend on it.
	sort.Slice(changed, func(i, j int) bool {
		return bytes.Compare(changed[i].Address(), changed[j].Address()) < 0
	})

	f := &finisher{
		files:  files,
		loaded: make(map[string]struct{}, len(loaded)),
		filled: make(map[string]struct{}, len(changed)),
	}

	for _, file := range loaded {
		f.loaded[string(file.Address())] = struct{}{}
	}

	for _, file := range loaded {
		f.loaded[string(file.Address())] = struct{}{}
	}

	steps := []func(context.Context, *account.File) error{
		f.relations, f.liquidSplit, f.newSplit, f.amounts, f.ownTypes, f.namedTypes,
	}

	for _, step := range steps {
		for _, file := range changed {
			if err := step(ctx, file); err != nil {
				return fmt.Errorf("copies: account 0x%x: %w", file.Address(), err)
			}
		}
	}

	return nil
}

type finisher struct {
	files Files
	// loaded holds the addresses whose files the batch has loaded.
	loaded map[string]struct{}
	// filled holds the contracts whose type copies were brought up to date
	// already.
	filled map[string]struct{}
}

func (f *finisher) file(ctx context.Context, address []byte) (*account.File, error) {
	file, err := f.files.Account(ctx, address)
	if err != nil {
		return nil, fmt.Errorf("account 0x%x: %w", address, err)
	}

	f.loaded[string(address)] = struct{}{}

	return file, nil
}

// written reports whether the batch gave a record another content. A file's
// state holds the stored record until something sets another one, so the
// usual answer costs one comparison of pointers.
func written(before, after proto.Message) bool {
	return before != after && !proto.Equal(before, after)
}

func cloneRecord(record *spxpb.StateRecord) (*spxpb.StateRecord, error) {
	clone, ok := proto.Clone(record).(*spxpb.StateRecord)
	if !ok {
		return nil, errors.New("clone of a state record has the wrong type")
	}

	return clone, nil
}

type relationKey struct {
	target string
	role   spxpb.Role
	idx    uint32
}

func keyOf(target Target) relationKey {
	return relationKey{
		target: string(target.Address), role: target.Relation.GetRole(), idx: target.Relation.GetIdx(),
	}
}

// stateRelations returns the relations that follow from a contract's
// records.
func stateRelations(address []byte, state *account.State) []Target {
	records := state.Contracts()
	out := make([]Target, 0, 4)

	for _, record := range records {
		out = append(out, Relations(address, state.Account(), record)...)
	}

	return out
}

func contractsWritten(file *account.File) bool {
	before, after := file.Base().Contracts(), file.State().Contracts()
	if len(before) != len(after) {
		return true
	}

	for i := range after {
		if written(before[i], after[i]) {
			return true
		}
	}

	return false
}

// relations writes the difference between the relations that followed from a
// contract's records when the batch started and those that follow now. A
// relation carries only what a change of the contract's configuration
// changes (its settings, its recipients, holders or tranches, its type), so
// the contract's activity, which moves none of that, writes no relation.
func (f *finisher) relations(ctx context.Context, file *account.File) error {
	base, state := file.Base(), file.State()
	if !written(base.Account(), state.Account()) && !contractsWritten(file) {
		return nil
	}

	before := stateRelations(file.Address(), base)
	after := stateRelations(file.Address(), state)

	if len(before) == 0 && len(after) == 0 {
		return nil
	}

	old := make(map[relationKey]*spxpb.Relation, len(before))
	for _, target := range before {
		old[keyOf(target)] = target.Relation
	}

	kept := make(map[relationKey]struct{}, len(after))

	for _, target := range after {
		key := keyOf(target)
		kept[key] = struct{}{}

		if proto.Equal(old[key], target.Relation) {
			continue
		}

		holder, err := f.file(ctx, target.Address)
		if err != nil {
			return err
		}

		holder.AddRelation(target.Relation)
	}

	for _, target := range before {
		if _, ok := kept[keyOf(target)]; ok {
			continue
		}

		holder, err := f.file(ctx, target.Address)
		if err != nil {
			return err
		}

		holder.RemoveRelation(target.Relation.GetRole(), file.Address(), target.Relation.GetIdx(),
			state.Account().GetLatestBlock())
	}

	return nil
}

// distributions returns an account's own distribution totals as a liquid
// split carries them.
func distributions(state *account.State) []*spxpb.TokenValue {
	out := make([]*spxpb.TokenValue, 0, 2)

	for _, amount := range state.Amounts() {
		if amount.GetKind() == spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_DISTRIBUTED {
			out = append(out, &spxpb.TokenValue{Token: amount.GetToken(), Amount: amount.GetAmount()})
		}
	}

	SortTokenValues(out)

	return out
}

// setDistributions writes a payout split's distribution totals into its
// liquid split.
func setDistributions(liquid *account.File, payout *account.State) error {
	current := liquid.State().LiquidSplit()
	if current == nil {
		return nil
	}

	want := distributions(payout)
	if proto.Equal(&spxpb.LiquidSplit{SplitDistributions: want},
		&spxpb.LiquidSplit{SplitDistributions: current.GetSplitDistributions()}) {
		return nil
	}

	next, ok := proto.Clone(current).(*spxpb.LiquidSplit)
	if !ok {
		return errors.New("clone of a liquid split has the wrong type")
	}

	next.SplitDistributions = want
	liquid.Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_LiquidSplit{LiquidSplit: next}})

	return nil
}

func setRecipientAmount(holder *account.File, amount *spxpb.RecipientAmount) {
	if proto.Equal(holder.State().RecipientAmount(amount.GetRecipient(), amount.GetToken()), amount) {
		return
	}

	holder.Set(&spxpb.StateRecord{Record: &spxpb.StateRecord_RecipientAmount{RecipientAmount: amount}})
}

func setLiquidSplit(payout *account.File, liquid []byte) error {
	split := payout.State().Split()
	if split == nil || bytes.Equal(split.GetLiquidSplit(), liquid) {
		return nil
	}

	next, ok := proto.Clone(split).(*spxpb.Split)
	if !ok {
		return errors.New("clone of a split has the wrong type")
	}

	next.LiquidSplit = liquid
	payout.SetSplit(next)

	return nil
}

// link gives a liquid split and its payout split what they carry of each
// other: the split the liquid split's address, the liquid split the split's
// distribution totals and recipient amounts, and no other recipient amounts.
// After that the two are kept in step change by change (amounts).
func link(liquid, payout *account.File) error {
	if err := setLiquidSplit(payout, liquid.Address()); err != nil {
		return err
	}

	if err := setDistributions(liquid, payout.State()); err != nil {
		return err
	}

	want := payout.State().RecipientAmounts()
	kept := make(map[string]struct{}, len(want))

	for _, amount := range want {
		kept[string(amount.GetRecipient())+string(amount.GetToken())] = struct{}{}

		setRecipientAmount(liquid, amount)
	}

	for _, amount := range liquid.State().RecipientAmounts() {
		if _, ok := kept[string(amount.GetRecipient())+string(amount.GetToken())]; !ok {
			liquid.Delete(account.RecipientAmountKey(amount.GetRecipient(), amount.GetToken()))
		}
	}

	return nil
}

// liquidSplit links a liquid split that is new, or names another split than
// before, with its payout split. A split it named before no longer names it.
func (f *finisher) liquidSplit(ctx context.Context, file *account.File) error {
	before, liquid := file.Base().LiquidSplit(), file.State().LiquidSplit()
	if liquid == nil || (before != nil && bytes.Equal(before.GetSplit(), liquid.GetSplit())) {
		return nil
	}

	if len(before.GetSplit()) == addressSize {
		old, err := f.file(ctx, before.GetSplit())
		if err != nil {
			return err
		}

		if bytes.Equal(old.State().Split().GetLiquidSplit(), file.Address()) {
			if err := setLiquidSplit(old, nil); err != nil {
				return err
			}
		}
	}

	if len(liquid.GetSplit()) != addressSize {
		return nil
	}

	payout, err := f.file(ctx, liquid.GetSplit())
	if err != nil {
		return err
	}

	return link(file, payout)
}

// newSplit links a split that is new with the liquid split that controls it
// and names it as its payout split. A liquid split of the factory exists
// before its payout split does, so when it was linked there was no split to
// give its address to.
func (f *finisher) newSplit(ctx context.Context, file *account.File) error {
	split := file.State().Split()
	if split == nil || file.Base().Split() != nil || len(split.GetLiquidSplit()) > 0 ||
		len(split.GetController()) != addressSize || isZero(split.GetController()) {
		return nil
	}

	controller, err := f.file(ctx, split.GetController())
	if err != nil {
		return err
	}

	if !bytes.Equal(controller.State().LiquidSplit().GetSplit(), file.Address()) {
		return nil
	}

	return link(controller, file)
}

// recipientAmount builds the copy of what an address earned from a contract
// and withdrew from it in one token, from the address's own amounts. It is
// nil if the address has neither amount.
func recipientAmount(state *account.State, recipient, contract, token []byte) *spxpb.RecipientAmount {
	earned := state.TokenAmount(spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_EARNINGS, contract, token)
	withdrawn := state.TokenAmount(spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_WITHDRAWN, contract, token)

	if earned == nil && withdrawn == nil {
		return nil
	}

	return &spxpb.RecipientAmount{
		Recipient: recipient, Token: token,
		Earned: earned.GetAmount(), EarnedNegative: earned.GetNegative(),
		Withdrawn: withdrawn.GetAmount(), WithdrawnNegative: withdrawn.GetNegative(),
	}
}

// amounts carries the token amounts the batch changed in an account to the
// accounts that hold a copy: what the account earned from a split and
// withdrew from it to that split and to the liquid split the split names;
// what a split distributed to its liquid split.
func (f *finisher) amounts(ctx context.Context, file *account.File) error {
	type pairKey struct{ contract, token string }

	done := make(map[pairKey]struct{}, 4)
	distributed := false

	for _, record := range file.PendingState() {
		amount := record.GetTokenAmount()

		switch amount.GetKind() {
		case spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_DISTRIBUTED:
			distributed = true
		case spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_EARNINGS,
			spxpb.TokenAmountKind_TOKEN_AMOUNT_KIND_WITHDRAWN:
			key := pairKey{string(amount.GetContract()), string(amount.GetToken())}
			if _, ok := done[key]; ok || len(amount.GetContract()) != addressSize {
				continue
			}

			done[key] = struct{}{}

			err := f.earned(ctx, file, amount.GetContract(), amount.GetToken())
			if err != nil {
				return err
			}
		}
	}

	if !distributed {
		return nil
	}

	liquid := file.State().Split().GetLiquidSplit()
	if len(liquid) != addressSize {
		return nil
	}

	liquidFile, err := f.file(ctx, liquid)
	if err != nil {
		return err
	}

	return setDistributions(liquidFile, file.State())
}

// earned writes what an account earned from one contract in one token into
// that contract, if it is a split, and into the split's liquid split.
func (f *finisher) earned(ctx context.Context, file *account.File, contract, token []byte) error {
	split, err := f.file(ctx, contract)
	if err != nil {
		return err
	}

	if !IsSplit(split.State().Type()) {
		return nil
	}

	amount := recipientAmount(file.State(), file.Address(), contract, token)
	if amount == nil {
		return nil
	}

	setRecipientAmount(split, amount)

	liquid := split.State().Split().GetLiquidSplit()
	if len(liquid) != addressSize {
		return nil
	}

	liquidFile, err := f.file(ctx, liquid)
	if err != nil {
		return err
	}

	setRecipientAmount(liquidFile, amount)

	return nil
}

// storedTypes returns the account types a contract record carries, one per
// address and in the order of Named: what Fill wrote.
func storedTypes(record *spxpb.StateRecord) []spxpb.AccountType {
	switch rec := record.GetRecord().(type) {
	case *spxpb.StateRecord_Split:
		out := make([]spxpb.AccountType, 0, len(rec.Split.GetRecipients())+2)
		out = append(out, rec.Split.GetControllerType(), rec.Split.GetPendingControllerType())

		for _, recipient := range rec.Split.GetRecipients() {
			out = append(out, recipient.GetAccountType())
		}

		return out
	case *spxpb.StateRecord_Waterfall:
		out := make([]spxpb.AccountType, 0, len(rec.Waterfall.GetTranches())+1)
		out = append(out, rec.Waterfall.GetNonWaterfallRecipientType())

		for _, tranche := range rec.Waterfall.GetTranches() {
			out = append(out, tranche.GetRecipientType())
		}

		return out
	case *spxpb.StateRecord_Vesting:
		return []spxpb.AccountType{rec.Vesting.GetBeneficiaryType()}
	case *spxpb.StateRecord_LiquidSplit:
		out := make([]spxpb.AccountType, 0, len(rec.LiquidSplit.GetHolders()))
		for _, holder := range rec.LiquidSplit.GetHolders() {
			out = append(out, holder.GetAccountType())
		}

		return out
	case *spxpb.StateRecord_Swapper:
		return []spxpb.AccountType{rec.Swapper.GetOwnerType(), rec.Swapper.GetBeneficiaryType()}
	case *spxpb.StateRecord_PassThroughWallet:
		return []spxpb.AccountType{
			rec.PassThroughWallet.GetOwnerType(), rec.PassThroughWallet.GetPassThroughAccountType(),
		}
	default:
		return nil
	}
}

// knownTypes returns the types that the stored records of a contract carry
// for the addresses they name. They are current unless the batch changed
// the address: a change of type rewrites every record that names it.
func knownTypes(base *account.State) map[string]spxpb.AccountType {
	known := make(map[string]spxpb.AccountType, 4)

	for _, record := range base.Contracts() {
		named, types := Named(record), storedTypes(record)
		if len(named) != len(types) {
			continue
		}

		for i, address := range named {
			known[string(address)] = types[i]
		}
	}

	return known
}

// fill brings the type copies of a contract's records up to date. trust
// says that the types its stored records carry are current, so that only
// the files of addresses it did not name before, and of those the batch has
// loaded anyway, are looked at.
func (f *finisher) fill(ctx context.Context, file *account.File, trust bool) error {
	if _, ok := f.filled[string(file.Address())]; ok {
		return nil
	}

	f.filled[string(file.Address())] = struct{}{}

	var (
		failed error
		known  map[string]spxpb.AccountType
	)

	if trust {
		known = knownTypes(file.Base())
	}

	lookup := func(address []byte) spxpb.AccountType {
		if len(address) != addressSize || failed != nil {
			return spxpb.AccountType_ACCOUNT_TYPE_UNSPECIFIED
		}

		if typ, ok := known[string(address)]; ok {
			if _, loaded := f.loaded[string(address)]; !loaded {
				return typ
			}
		}

		named, err := f.file(ctx, address)
		if err != nil {
			failed = err

			return spxpb.AccountType_ACCOUNT_TYPE_UNSPECIFIED
		}

		return named.State().Type()
	}

	for _, record := range file.State().Contracts() {
		next, err := cloneRecord(record)
		if err != nil {
			return err
		}

		Fill(next, lookup)

		if failed != nil {
			return failed
		}

		if !proto.Equal(record, next) {
			file.Set(next)
		}
	}

	return nil
}

// ownTypes fills the type copies of a contract record the batch wrote.
func (f *finisher) ownTypes(ctx context.Context, file *account.File) error {
	if !contractsWritten(file) {
		return nil
	}

	return f.fill(ctx, file, true)
}

// namedTypes carries a change of an address's type to the contracts that
// name the address: an address gets its account, or a user address becomes a
// contract. They are found through the address's own relations, the sealed
// ones included.
//
// The zero address is named where it means "none" (a split without a
// controller) and has no relation there. It changes once, when it gets its
// account record; then every contract of the chain is looked at.
func (f *finisher) namedTypes(ctx context.Context, file *account.File) error {
	if file.Base().Type() == file.State().Type() {
		return nil
	}

	if isZero(file.Address()) {
		for _, address := range f.files.Contracts() {
			contract, err := f.file(ctx, address)
			if err != nil {
				return err
			}

			if err := f.fill(ctx, contract, false); err != nil {
				return err
			}
		}
	}

	relations, err := file.Relations(ctx)
	if err != nil {
		return err
	}

	for _, rel := range relations {
		contract, err := f.file(ctx, rel.GetContract())
		if err != nil {
			return err
		}

		if err := f.fill(ctx, contract, false); err != nil {
			return err
		}
	}

	return nil
}
