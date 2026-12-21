package verify

import (
	"errors"
	"fmt"
	"math/big"
	"sort"

	"github.com/pk910/splits-explorer/indexer/abi"
	"github.com/pk910/splits-explorer/indexer/splitspb"
)

// The contracts of Splits do not store the recipients of a split, only a
// hash of them. Both functions below rebuild that hash from the settings and
// the members of a stored split, so that it can be compared with what the
// chain holds.

const (
	addressSize = 20
	wordSize    = 32
)

// ErrSplitNotHashable is returned for a stored split whose values cannot
// have come from the contracts: an address that is not 20 bytes, an
// allocation that does not fit the contract's integer type.
var ErrSplitNotHashable = errors.New("verify: split cannot be hashed")

// orderedRecipients returns the current members in the order the contract
// hashed them: the order of the arrays in the call, which the store keeps as
// the index of a member.
func orderedRecipients(members []*splitspb.Member) []*splitspb.Member {
	recipients := make([]*splitspb.Member, 0, len(members))

	for _, member := range members {
		if !member.GetFormer() {
			recipients = append(recipients, member)
		}
	}

	sort.SliceStable(recipients, func(i, j int) bool {
		return recipients[i].GetIndex() < recipients[j].GetIndex()
	})

	return recipients
}

// word returns a big-endian integer as a 32-byte word.
func word(value []byte) ([]byte, error) {
	if len(value) > wordSize {
		return nil, fmt.Errorf("%w: integer of %d bytes", ErrSplitNotHashable, len(value))
	}

	out := make([]byte, wordSize)
	copy(out[wordSize-len(value):], value)

	return out, nil
}

func uintWord(value uint64) []byte {
	out := make([]byte, wordSize)
	new(big.Int).SetUint64(value).FillBytes(out)

	return out
}

func addressWord(address []byte) ([]byte, error) {
	if len(address) != addressSize {
		return nil, fmt.Errorf("%w: address of %d bytes", ErrSplitNotHashable, len(address))
	}

	return word(address)
}

// HashSplitV1 returns the hash SplitMain keeps for a Splits v1 split:
//
//	keccak256(abi.encodePacked(accounts, percentAllocations, distributorFee))
//
// with address[] accounts, uint32[] percentAllocations and uint32
// distributorFee (SplitMain._hashSplit). In packed encoding the elements of
// an array are padded to 32 bytes each and the array has no length prefix;
// a value that is not in an array takes its own size, so the fee is four
// bytes. SplitMain requires the accounts in ascending order; the stored index
// is the position in the call and reproduces that order.
func HashSplitV1(split *splitspb.Split, members []*splitspb.Member) ([]byte, error) {
	recipients := orderedRecipients(members)
	packed := make([]byte, 0, 2*wordSize*len(recipients)+4)

	for _, recipient := range recipients {
		encoded, err := addressWord(recipient.GetAddress())
		if err != nil {
			return nil, err
		}

		packed = append(packed, encoded...)
	}

	for _, recipient := range recipients {
		if len(recipient.GetShare()) > 4 {
			return nil, fmt.Errorf("%w: allocation wider than uint32", ErrSplitNotHashable)
		}

		encoded, err := word(recipient.GetShare())
		if err != nil {
			return nil, err
		}

		packed = append(packed, encoded...)
	}

	fee := split.GetDistributorFee()
	if len(fee) > 4 {
		return nil, fmt.Errorf("%w: distributor fee wider than uint32", ErrSplitNotHashable)
	}

	packed = append(packed, make([]byte, 4-len(fee))...)
	packed = append(packed, fee...)

	return abi.Keccak256(packed), nil
}

// HashSplitV2 returns the hash a Splits v2 wallet keeps (splitHash()):
//
//	keccak256(abi.encode(split))
//
// with the struct SplitV2Lib.Split { address[] recipients; uint256[]
// allocations; uint256 totalAllocation; uint16 distributionIncentive }
// (SplitV2Lib.getHash). A struct with dynamic members is encoded like a
// one-element tuple: a word with the offset of the struct (0x20), then the
// struct's head of four words (offsets of the two arrays relative to the
// start of the struct, total allocation, incentive), then each array as its
// length followed by its elements.
//
// The contract checks that totalAllocation is the sum of the allocations
// before it stores a split, so the sum is used.
// v2 does not sort the recipients: they are hashed in the order given.
func HashSplitV2(split *splitspb.Split, members []*splitspb.Member) ([]byte, error) {
	recipients := orderedRecipients(members)
	count := uint64(len(recipients))

	incentive := split.GetDistributorFee()
	if len(incentive) > 2 {
		return nil, fmt.Errorf("%w: distribution incentive wider than uint16", ErrSplitNotHashable)
	}

	total := new(big.Int)
	accounts := make([]byte, 0, wordSize*len(recipients))
	allocations := make([]byte, 0, wordSize*len(recipients))

	for _, recipient := range recipients {
		encoded, err := addressWord(recipient.GetAddress())
		if err != nil {
			return nil, err
		}

		accounts = append(accounts, encoded...)

		if encoded, err = word(recipient.GetShare()); err != nil {
			return nil, err
		}

		allocations = append(allocations, encoded...)
		total.Add(total, new(big.Int).SetBytes(recipient.GetShare()))
	}

	if total.BitLen() > 8*wordSize {
		return nil, fmt.Errorf("%w: total allocation wider than uint256", ErrSplitNotHashable)
	}

	const headWords = 4

	encoded := make([]byte, 0, wordSize*(1+headWords+2)+len(accounts)+len(allocations))
	encoded = append(encoded, uintWord(wordSize)...)
	// Offsets count from the start of the struct, which is after the first
	// word. The recipients follow the head, the allocations follow them.
	encoded = append(encoded, uintWord(headWords*wordSize)...)
	encoded = append(encoded, uintWord((headWords+1+count)*wordSize)...)
	encoded = append(encoded, total.FillBytes(make([]byte, wordSize))...)

	incentiveWord, err := word(incentive)
	if err != nil {
		return nil, err
	}

	encoded = append(encoded, incentiveWord...)
	encoded = append(encoded, uintWord(count)...)
	encoded = append(encoded, accounts...)
	encoded = append(encoded, uintWord(count)...)
	encoded = append(encoded, allocations...)

	return abi.Keccak256(encoded), nil
}
