package ledger

import (
	"math/big"

	"google.golang.org/protobuf/proto"

	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// Holding is a role an address holds in a contract, as the contract's own
// files say it.
type Holding struct {
	Address []byte
	Role    splitspb.Role
	// Index is the position in the contract's list: of a recipient among
	// the recipients, of a tranche among the tranches.
	Index uint32
	// Share and ShareTotal are set for recipients and holders.
	Share, ShareTotal []byte
}

func zeroAddress(address []byte) bool {
	for _, b := range address {
		if b != 0 {
			return false
		}
	}

	return true
}

// Holdings returns the roles the settings and the current members of a
// contract give to addresses. The relations in the files of those addresses
// follow from it: one relation for each holding, from the block it began
// until it ends.
//
// A controller, pending controller, owner or recipient of other tokens at
// the zero address means "none" and is no holding.
func Holdings(settings proto.Message, members []*splitspb.Member) []Holding {
	out := make([]Holding, 0, len(members)+2)

	add := func(address []byte, role splitspb.Role, index uint32) {
		out = append(out, Holding{Address: address, Role: role, Index: index})
	}

	optional := func(address []byte, role splitspb.Role) {
		if !zeroAddress(address) {
			add(address, role, 0)
		}
	}

	shares := func(role splitspb.Role) {
		total := new(big.Int)

		for _, member := range members {
			if !member.GetFormer() {
				total.Add(total, new(big.Int).SetBytes(member.GetShare()))
			}
		}

		for _, member := range members {
			if !member.GetFormer() {
				out = append(out, Holding{
					Address: member.GetAddress(), Role: role, Index: member.GetIndex(),
					Share: member.GetShare(), ShareTotal: total.Bytes(),
				})
			}
		}
	}

	switch contract := settings.(type) {
	case *splitspb.Split:
		optional(contract.GetController(), splitspb.Role_ROLE_CONTROLLER)
		optional(contract.GetPendingController(), splitspb.Role_ROLE_PENDING_CONTROLLER)
		shares(splitspb.Role_ROLE_RECIPIENT)
	case *splitspb.LiquidSplit:
		shares(splitspb.Role_ROLE_HOLDER)
	case *splitspb.Waterfall:
		optional(contract.GetNonWaterfallRecipient(), splitspb.Role_ROLE_NON_WATERFALL_RECIPIENT)

		for i, tranche := range contract.GetTranches() {
			add(tranche.GetRecipient(), splitspb.Role_ROLE_TRANCHE_RECIPIENT, uint32(i))
		}
	case *splitspb.Vesting:
		add(contract.GetBeneficiary(), splitspb.Role_ROLE_BENEFICIARY, 0)
	case *splitspb.Swapper:
		optional(contract.GetOwner(), splitspb.Role_ROLE_OWNER)
		add(contract.GetBeneficiary(), splitspb.Role_ROLE_BENEFICIARY, 0)
	case *splitspb.PassThroughWallet:
		optional(contract.GetOwner(), splitspb.Role_ROLE_OWNER)
		add(contract.GetPassThroughAccount(), splitspb.Role_ROLE_PASS_THROUGH, 0)
	}

	return out
}
