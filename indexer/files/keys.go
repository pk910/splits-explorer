package files

import (
	"encoding/hex"
	"strconv"
	"strings"
)

// Prefix is the version of the format: every key of the store starts with it.
const Prefix = "v1/"

// Keys that do not belong to a chain.
const (
	// StatusKey is the JSON object that says how far every chain is indexed.
	StatusKey = Prefix + "status"
	// GlobalFeedKey is the feed over all chains.
	GlobalFeedKey = Prefix + "feed"
)

func chainPrefix(chain uint64) string {
	return Prefix + strconv.FormatUint(chain, 10) + "/"
}

// HeadKey is the key of the head of an address. The files of the address
// have this key as their prefix, followed by a slash.
func HeadKey(chain uint64, address []byte) string {
	return chainPrefix(chain) + "a/" + hex.EncodeToString(address)
}

func numbered(chain uint64, address []byte, list string, number uint64) string {
	return HeadKey(chain, address) + "/" + list + "/" + strconv.FormatUint(number, 10)
}

// ActivityChunkKey is the key of chunk n of an address's activity; chunk 0
// is the oldest.
func ActivityChunkKey(chain uint64, address []byte, n uint32) string {
	return numbered(chain, address, "e", uint64(n))
}

// ActivityIndexKey is the key of the index of an address's activity chunks.
func ActivityIndexKey(chain uint64, address []byte) string {
	return HeadKey(chain, address) + "/ei"
}

// DetailKey is the key of the detail of event number seq of an address.
func DetailKey(chain uint64, address []byte, seq uint64) string {
	return numbered(chain, address, "d", seq)
}

// DetailPackKey is the key of pack n of the details that a batch of the
// chain produced.
func DetailPackKey(chain, batch uint64, n uint32) string {
	return chainPrefix(chain) + "p/" + strconv.FormatUint(batch, 10) + "/" + strconv.FormatUint(uint64(n), 10)
}

// MembersPageKey is the key of page n of a contract's members.
func MembersPageKey(chain uint64, address []byte, n uint32) string {
	return numbered(chain, address, "m", uint64(n))
}

// RelationsChunkKey is the key of chunk n of an address's relations; chunk
// 0 is the oldest.
func RelationsChunkKey(chain uint64, address []byte, n uint32) string {
	return numbered(chain, address, "r", uint64(n))
}

// TotalsPageKey is the key of page n of an address's token totals.
func TotalsPageKey(chain uint64, address []byte, n uint32) string {
	return numbered(chain, address, "t", uint64(n))
}

// FeedKey is the key of a chain's feed.
func FeedKey(chain uint64) string {
	return chainPrefix(chain) + "feed"
}

// FeedChunkKey is the key of chunk n of a chain's feed; chunk 0 is the
// oldest.
func FeedChunkKey(chain uint64, n uint32) string {
	return FeedKey(chain) + "/" + strconv.FormatUint(uint64(n), 10)
}

// ContractListKey is the key of the index of a list of a chain's contracts.
// series is "all" or the name of a type of contract.
func ContractListKey(chain uint64, series string) string {
	return chainPrefix(chain) + "c/" + series
}

// ContractPageKey is the key of page n of a list of a chain's contracts;
// page 0 is the oldest.
func ContractPageKey(chain uint64, series string, n uint32) string {
	return ContractListKey(chain, series) + "/" + strconv.FormatUint(uint64(n), 10)
}

// ContractListStateKey is the key of what the lists of a chain's contracts
// reflect of the registry.
func ContractListStateKey(chain uint64) string {
	return PrivatePrefix(chain) + "lists"
}

// TokenListKey is the key of the list of a chain's tokens.
func TokenListKey(chain uint64) string {
	return chainPrefix(chain) + "tokens"
}

// TokenListPageKey is the key of page n of the list of a chain's tokens.
func TokenListPageKey(chain uint64, n uint32) string {
	return TokenListKey(chain) + "/" + strconv.FormatUint(uint64(n), 10)
}

// PricesKey is the key of the prices of a chain's tokens.
func PricesKey(chain uint64) string {
	return chainPrefix(chain) + "prices"
}

// PricesPageKey is the key of page n of the prices of a chain's tokens.
func PricesPageKey(chain uint64, n uint32) string {
	return PricesKey(chain) + "/" + strconv.FormatUint(uint64(n), 10)
}

// The indexer's own state of a chain lives under x/ and is not readable
// without credentials.

// PrivatePrefix is the prefix of the indexer's own state of a chain.
func PrivatePrefix(chain uint64) string {
	return chainPrefix(chain) + "x/"
}

// CursorKey is the key of the JSON object that says which batch a chain's
// store reflects.
func CursorKey(chain uint64) string {
	return PrivatePrefix(chain) + "cursor"
}

// ContractsKey is the key of chunk n of a chain's contract registry.
func ContractsKey(chain uint64, n uint32) string {
	return PrivatePrefix(chain) + "contracts/" + strconv.FormatUint(uint64(n), 10)
}

// TokensKey is the key of chunk n of what is known about a chain's tokens.
func TokensKey(chain uint64, n uint32) string {
	return PrivatePrefix(chain) + "tokens/" + strconv.FormatUint(uint64(n), 10)
}

// PriceStateKey is the key of what the indexer remembers about the prices
// of a chain's tokens.
func PriceStateKey(chain uint64) string {
	return PrivatePrefix(chain) + "prices"
}

// HintStateKey is the key of the reports of held tokens the indexer has
// taken over for a chain.
func HintStateKey(chain uint64) string {
	return PrivatePrefix(chain) + "hints"
}

// JournalKey is the key of the journal of a batch.
func JournalKey(chain uint64, batch uint64) string {
	return PrivatePrefix(chain) + "j/" + strconv.FormatUint(batch, 10)
}

// IsPrivate reports whether a key belongs to the indexer's own state.
func IsPrivate(key string) bool {
	rest, ok := strings.CutPrefix(key, Prefix)
	if !ok {
		return false
	}

	_, after, ok := strings.Cut(rest, "/")

	return ok && strings.HasPrefix(after, "x/")
}
