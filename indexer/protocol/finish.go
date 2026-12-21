package protocol

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/pk910/splits-explorer/indexer/ledger"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// The files of an address list the roles it holds in contracts
// (splitspb.Relation). They follow from the contracts' own files: the
// settings and the current members of a contract give its roles
// (ledger.Holdings). Handlers change contracts only. What that means for
// the addresses named is recorded log by log, with the block of the log,
// and written into those addresses' files by Finish.

// ErrNoRelation is returned when a role a contract gave before the batch is
// not among the relations of the address that held it.
var ErrNoRelation = errors.New("protocol: relation of a role is missing")

// roleKey identifies a role in a contract: who holds it, which role, and
// the position in the contract's list.
type roleKey struct {
	holder string
	role   splitspb.Role
	index  uint32
}

// contractRoles is what the relations of a contract's holders say: the
// roles, and the type and parent kind of the contract.
type contractRoles struct {
	accountType splitspb.AccountType
	parent      splitspb.ParentKind
	holdings    map[roleKey]ledger.Holding
}

type roleChangeKind uint8

const (
	roleBegins roleChangeKind = iota
	roleEnds
	roleChanges
)

// roleChange is one change of a role, to be written into the holder's
// files. relation holds the relation that begins, or the values a relation
// that changes gets.
type roleChange struct {
	kind     roleChangeKind
	contract []byte
	holder   []byte
	relation *splitspb.Relation
}

// rolesOf returns the roles a contract gives as its files stand now.
func rolesOf(ctx context.Context, account *ledger.Account) (*contractRoles, error) {
	roles := &contractRoles{
		accountType: account.Type(),
		parent:      account.Info().GetParent(),
	}

	settings := account.Contract()

	var members []*splitspb.Member

	// Only splits and liquid splits give roles to their members; the list
	// of any other contract is not read for this.
	switch settings.(type) {
	case *splitspb.Split, *splitspb.LiquidSplit:
		all, err := account.Members(ctx)
		if err != nil {
			return nil, fmt.Errorf("protocol: members of %s: %w", hexAddress(account.Address()), err)
		}

		members = all
	}

	var holdings []ledger.Holding
	if settings != nil {
		holdings = ledger.Holdings(settings, members)
	}

	roles.holdings = make(map[roleKey]ledger.Holding, len(holdings))

	for _, holding := range holdings {
		roles.holdings[roleKey{string(holding.Address), holding.Role, holding.Index}] = holding
	}

	return roles, nil
}

// touch is called before a log changes the settings, the members or the
// account part of a contract. The first time in a batch it keeps the roles
// the contract gave until then.
func (r *logRun) touch(ctx context.Context, account *ledger.Account) error {
	batch := r.txn.Batch()
	key := string(account.Address())

	if _, known := batch.contracts[key]; !known {
		roles, err := rolesOf(ctx, account)
		if err != nil {
			return err
		}

		batch.contracts[key] = roles
	}

	for _, address := range r.touched {
		if bytes.Equal(address, account.Address()) {
			return nil
		}
	}

	r.touched = append(r.touched, account.Address())

	return nil
}

func sortedKeys(holdings map[roleKey]ledger.Holding) []roleKey {
	keys := make([]roleKey, 0, len(holdings))
	for key := range holdings {
		keys = append(keys, key)
	}

	sort.Slice(keys, func(i, j int) bool {
		x, y := keys[i], keys[j]

		switch {
		case x.holder != y.holder:
			return x.holder < y.holder
		case x.role != y.role:
			return x.role < y.role
		default:
			return x.index < y.index
		}
	})

	return keys
}

// recordRoles compares the roles of every contract the log touched with
// those it gave before the log and records the differences: a role that is
// new begins in the block of the log, one that is gone ends, and one whose
// share, total, contract type or parent kind differs changes.
func (r *logRun) recordRoles(ctx context.Context) error {
	batch := r.txn.Batch()

	for _, address := range r.touched {
		account, err := r.account(ctx, address)
		if err != nil {
			return err
		}

		before := batch.contracts[string(address)]

		after, err := rolesOf(ctx, account)
		if err != nil {
			return err
		}

		batch.contracts[string(address)] = after
		about := before.accountType != after.accountType || before.parent != after.parent

		for _, key := range sortedKeys(after.holdings) {
			holding := after.holdings[key]
			relation := &splitspb.Relation{
				Contract: address, ContractType: after.accountType, Parent: after.parent,
				Role: holding.Role, Index: holding.Index,
				Share: holding.Share, ShareTotal: holding.ShareTotal,
				SinceBlock: r.log.Block,
			}

			old, held := before.holdings[key]

			switch {
			case !held:
				batch.changes = append(batch.changes, roleChange{
					kind: roleBegins, contract: address, holder: holding.Address, relation: relation,
				})
			case about || !bytes.Equal(old.Share, holding.Share) ||
				!bytes.Equal(old.ShareTotal, holding.ShareTotal):
				batch.changes = append(batch.changes, roleChange{
					kind: roleChanges, contract: address, holder: holding.Address, relation: relation,
				})
			}
		}

		for _, key := range sortedKeys(before.holdings) {
			if _, kept := after.holdings[key]; kept {
				continue
			}

			holding := before.holdings[key]
			batch.changes = append(batch.changes, roleChange{
				kind: roleEnds, contract: address, holder: holding.Address,
				relation: &splitspb.Relation{Role: holding.Role, Index: holding.Index},
			})
		}
	}

	r.touched = nil

	return nil
}

// Finish ends a batch. The engine calls it once, when all logs of the batch
// are handled and before the files are written. It writes into the files of
// other addresses what follows from the changes the handlers made:
//
//   - the roles that began, ended or changed, as relations of the addresses
//     that hold them, in the order the logs made the changes;
//   - the account type of an address that got one or turned from a user
//     into a contract, in the contracts that show it next to the address.
//     They are found through the address's relations.
//
// Finish may load further accounts through the batch view.
func Finish(ctx context.Context, txn Txn) error {
	batch := txn.Batch()

	for i := range batch.changes {
		if err := applyRoleChange(ctx, txn, &batch.changes[i]); err != nil {
			return err
		}
	}

	batch.changes = nil

	addresses := make([]string, 0, len(batch.accounts))

	for address, account := range batch.accounts {
		if account.Type() != account.TypeBefore() {
			addresses = append(addresses, address)
		}
	}

	// The accounts are in no order; what is written must not depend on it.
	sort.Strings(addresses)

	for _, address := range addresses {
		if err := carryType(ctx, txn, batch.accounts[address]); err != nil {
			return err
		}
	}

	return nil
}

func applyRoleChange(ctx context.Context, txn Txn, change *roleChange) error {
	holder, err := txn.Account(ctx, change.holder)
	if err != nil {
		return fmt.Errorf("protocol: account %s: %w", hexAddress(change.holder), err)
	}

	relation := change.relation
	found := true

	switch change.kind {
	case roleBegins:
		holder.AddRelation(relation)
	case roleEnds:
		found, err = holder.EndRelation(ctx, relation.GetRole(), change.contract, relation.GetIndex())
	case roleChanges:
		found, err = holder.UpdateRelation(ctx, relation.GetRole(), change.contract, relation.GetIndex(),
			func(stored *splitspb.Relation) {
				stored.ContractType, stored.Parent = relation.GetContractType(), relation.GetParent()
				stored.Share, stored.ShareTotal = relation.GetShare(), relation.GetShareTotal()
			})
	}

	if err != nil {
		return fmt.Errorf("protocol: relations of %s: %w", hexAddress(change.holder), err)
	}

	if !found {
		return fmt.Errorf("%w: %s as %s %d of %s", ErrNoRelation, hexAddress(change.holder),
			relation.GetRole(), relation.GetIndex(), hexAddress(change.contract))
	}

	return nil
}

// carryType writes the account type of an address into the files of the
// contracts that show it: the member lists of the splits and liquid splits
// it is or was a member of, the tranches it receives of a waterfall, the
// vesting modules it is the beneficiary of and the wallets it is the
// pass-through account of. Types on lines of a log are those at the time
// the line was written and stay.
func carryType(ctx context.Context, txn Txn, account *ledger.Account) error {
	relations, err := account.Relations(ctx)
	if err != nil {
		return fmt.Errorf("protocol: relations of %s: %w", hexAddress(account.Address()), err)
	}

	address, accountType := account.Address(), account.Type()
	done := make(map[string]struct{}, len(relations))

	for _, relation := range relations {
		key := string(relation.GetContract()) + relation.GetRole().String()
		if _, seen := done[key]; seen {
			continue
		}

		done[key] = struct{}{}

		contract, err := txn.Account(ctx, relation.GetContract())
		if err != nil {
			return fmt.Errorf("protocol: account %s: %w", hexAddress(relation.GetContract()), err)
		}

		switch relation.GetRole() {
		case splitspb.Role_ROLE_RECIPIENT, splitspb.Role_ROLE_HOLDER:
			if err := contract.SetMemberType(ctx, address, accountType); err != nil {
				return fmt.Errorf("protocol: members of %s: %w", hexAddress(contract.Address()), err)
			}
		case splitspb.Role_ROLE_TRANCHE_RECIPIENT:
			if stored := contract.Waterfall(); stored != nil {
				waterfall := clone(stored)

				for _, tranche := range waterfall.GetTranches() {
					if bytes.Equal(tranche.GetRecipient(), address) {
						tranche.RecipientType = accountType
					}
				}

				contract.SetContract(waterfall)
			}
		case splitspb.Role_ROLE_BENEFICIARY:
			if stored := contract.Vesting(); stored != nil && bytes.Equal(stored.GetBeneficiary(), address) {
				vesting := clone(stored)
				vesting.BeneficiaryType = accountType
				contract.SetContract(vesting)
			}
		case splitspb.Role_ROLE_PASS_THROUGH:
			stored := contract.PassThroughWallet()
			if stored != nil && bytes.Equal(stored.GetPassThroughAccount(), address) {
				wallet := clone(stored)
				wallet.PassThroughAccountType = accountType
				contract.SetContract(wallet)
			}
		}
	}

	return nil
}
