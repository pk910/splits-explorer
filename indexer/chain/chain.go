// Package chain describes the chains the indexer knows: their names in the
// Splits indexer, their chain ids and whether they are followed.
package chain

import (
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
	// Testnet chains carry test traffic. They have their own feed like any
	// chain and stay out of the feed over all chains.
	Testnet bool
}

// known lists every chain of the Splits dump, and Hoodi, which the dump
// does not have: it is indexed from its first block.
var known = []Info{
	{Name: "mainnet", ID: 1},
	{Name: "optimism", ID: 10},
	{Name: "bsc", ID: 56},
	{Name: "xdai", ID: 100},
	{Name: "matic", ID: 137},
	{Name: "base", ID: 8453},
	{Name: "holesky", ID: 17000, Frozen: true, Testnet: true},
	{Name: "arbitrum-one", ID: 42161},
	{Name: "blast", ID: 81457, Frozen: true},
	{Name: "base-sepolia", ID: 84532, Testnet: true},
	{Name: "hoodi", ID: 560048, Testnet: true},
	{Name: "zora", ID: 7777777},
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
