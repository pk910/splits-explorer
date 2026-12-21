package abi

import "golang.org/x/crypto/sha3"

// keccak256 hashes the concatenation of data with the original Keccak-256
// (the padding of Ethereum, not that of the SHA-3 standard).
func keccak256(data ...[]byte) []byte {
	hash := sha3.NewLegacyKeccak256()

	for _, part := range data {
		// A hash.Hash never returns an error from Write.
		_, _ = hash.Write(part)
	}

	return hash.Sum(make([]byte, 0, 32))
}
