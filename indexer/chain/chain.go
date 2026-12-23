// Package chain describes the chains the indexer knows: their names in the
// Splits indexer, their chain ids and whether they are followed.
package chain

import (
	"encoding/hex"
	"fmt"
	"sort"
)

// Info identifies one chain.
type Info struct {
	// Name is the chain's name in keys of the configuration and in the
	// status file: the one of the Splits subgraph and of the dump's
	// _gs_chain column where they have the chain ("mainnet", "matic",
	// "xdai", "arbitrum-one", ...).
	Name string
	// ID is the EIP-155 chain id.
	ID uint64
	// Frozen chains are imported once and not indexed afterwards: the
	// chain is shut down or Splits published no subgraph
	// configuration for it.
	Frozen bool
	// NativeAliases are addresses that stand for the chain's own currency
	// besides the zero address: contracts that show an account's native
	// balance as the balance of a token. See IsNativeAlias.
	NativeAliases []string
	// Testnet chains carry test traffic. They have their own feed like any
	// chain and stay out of the feed over all chains.
	Testnet bool
}

// Addresses that are another face of a chain's own currency.
const (
	// warehouseNative is the id the Splits warehouse gives the native
	// currency in its events, on every chain. No contract answers for it.
	warehouseNative = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	// legacyERC20ETH is the OP stack's ERC-20 view of ETH: its balanceOf
	// is the account's ETH balance.
	legacyERC20ETH = "deaddeaddeaddeaddeaddeaddeaddeaddead0000"
	// polygonNative is Polygon's native token as an ERC-20: its balanceOf
	// is the account's POL balance.
	polygonNative = "0000000000000000000000000000000000001010"
)

// known lists every chain of the Splits dump, and Hoodi, which the dump
// does not have: it is indexed from its first block.
var known = []Info{
	{Name: "mainnet", ID: 1},
	{Name: "optimism", ID: 10, NativeAliases: []string{legacyERC20ETH}},
	{Name: "bsc", ID: 56},
	{Name: "xdai", ID: 100},
	{Name: "matic", ID: 137, NativeAliases: []string{polygonNative}},
	{Name: "base", ID: 8453},
	{Name: "holesky", ID: 17000, Frozen: true, Testnet: true},
	{Name: "arbitrum-one", ID: 42161},
	{Name: "blast", ID: 81457, Frozen: true},
	{Name: "base-sepolia", ID: 84532, Testnet: true},
	{Name: "hoodi", ID: 560048, Testnet: true},
	{Name: "zora", ID: 7777777, NativeAliases: []string{legacyERC20ETH}},
	{Name: "sepolia", ID: 11155111, Testnet: true},
	{Name: "optimism-sepolia", ID: 11155420, Frozen: true, Testnet: true},
	{Name: "zora-sepolia", ID: 999999999, Frozen: true, Testnet: true},
}

// All returns every known chain, ordered by chain id.
func All() []Info {
	out := append([]Info(nil), known...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })

	return out
}

// ByName returns the chain with the given indexer name.
func ByName(name string) (Info, error) {
	for _, info := range known {
		if info.Name == name {
			return info, nil
		}
	}

	return Info{}, fmt.Errorf("chain: unknown chain %q", name)
}

// IsNativeAlias reports whether an address stands for the native currency
// of the chain with the given id without being the zero address: the id
// the Splits warehouse uses on every chain, or a contract of the chain
// that shows native balances as those of a token. Such an address is no
// token of its own: what an account holds of it is its native balance, and
// listing or pricing it would count that balance twice.
func IsNativeAlias(id uint64, address []byte) bool {
	text := hex.EncodeToString(address)
	if text == warehouseNative {
		return true
	}

	for _, info := range known {
		if info.ID != id {
			continue
		}

		for _, alias := range info.NativeAliases {
			if alias == text {
				return true
			}
		}
	}

	return false
}

// IsTestnet reports whether the chain with the given id is a testnet. A
// chain that is not known is none.
func IsTestnet(id uint64) bool {
	for _, info := range known {
		if info.ID == id {
			return info.Testnet
		}
	}

	return false
}

// ByID returns the chain with the given chain id.
func ByID(id uint64) (Info, error) {
	for _, info := range known {
		if info.ID == id {
			return info, nil
		}
	}

	return Info{}, fmt.Errorf("chain: unknown chain id %d", id)
}
