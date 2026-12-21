package spx

import (
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

// KeyPrefix starts every key of format version 1.
const KeyPrefix = "v1/"

// ManifestKey is the key of the object that lists the chains of a store.
const ManifestKey = KeyPrefix + "manifest"

// AddressSize is the size of an account address in bytes.
const AddressSize = 20

func chainPrefix(chainID uint64) string {
	return KeyPrefix + strconv.FormatUint(chainID, 10) + "/"
}

// CursorKey returns the key of a chain's cursor object.
func CursorKey(chainID uint64) string {
	return chainPrefix(chainID) + "cursor"
}

// AccountPrefix returns the prefix shared by all account objects of a chain.
func AccountPrefix(chainID uint64) string {
	return chainPrefix(chainID) + "a/"
}

// HeadKey returns the key of an account's head.
func HeadKey(chainID uint64, address []byte) string {
	return AccountPrefix(chainID) + hex.EncodeToString(address)
}

// EventChunkKey returns the key of a sealed event chunk.
func EventChunkKey(chainID uint64, address []byte, seq uint32) string {
	return fmt.Sprintf("%s/e/%06d", HeadKey(chainID, address), seq)
}

// RelationChunkKey returns the key of a sealed relation chunk.
func RelationChunkKey(chainID uint64, address []byte, seq uint32) string {
	return fmt.Sprintf("%s/r/%06d", HeadKey(chainID, address), seq)
}

// LargeStateKey returns the key of an account's large state object.
func LargeStateKey(chainID uint64, address []byte, gen uint32) string {
	return fmt.Sprintf("%s/s/%06d", HeadKey(chainID, address), gen)
}

// ContractsKey returns the key of the head of a chain's contract registry.
func ContractsKey(chainID uint64) string {
	return chainPrefix(chainID) + "reg/contracts"
}

// TokensKey returns the key of the head of a chain's token registry.
func TokensKey(chainID uint64) string {
	return chainPrefix(chainID) + "reg/tokens"
}

// RegistryChunkKey returns the key of a sealed chunk of a registry, given the
// key of the registry's head.
func RegistryChunkKey(headKey string, seq uint32) string {
	return fmt.Sprintf("%s/%06d", headKey, seq)
}

// FeedKey returns the key of the head of a chain's activity feed.
func FeedKey(chainID uint64) string {
	return chainPrefix(chainID) + "feed"
}

// FeedChunkKey returns the key of a sealed chunk of a chain's activity feed.
func FeedChunkKey(chainID uint64, seq uint32) string {
	return fmt.Sprintf("%s/%06d", FeedKey(chainID), seq)
}

// JournalKey returns the key of the journal object of one batch.
func JournalKey(chainID, batch uint64) string {
	return fmt.Sprintf("%sj/%010d", chainPrefix(chainID), batch)
}

// ParseHeadKey reports whether key is an account head key of the chain and
// returns the address if it is.
func ParseHeadKey(chainID uint64, key string) ([]byte, bool) {
	rest, ok := strings.CutPrefix(key, AccountPrefix(chainID))
	if !ok || len(rest) != 2*AddressSize {
		return nil, false
	}

	address, err := hex.DecodeString(rest)
	if err != nil || hex.EncodeToString(address) != rest {
		return nil, false
	}

	return address, true
}
