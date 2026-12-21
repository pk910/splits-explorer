// Object keys, relative to the store's version prefix (v1/). Mirrors the Go
// package `spx` (keys.go); docs/format.md section 1.

const seq = (n: number): string => n.toString().padStart(6, '0')

// Lower-case hex without 0x, as used in keys. Returns undefined for anything
// that is not a 20-byte address.
export const addressKey = (address: string): string | undefined => {
  const hex = address.toLowerCase().replace(/^0x/, '')
  return /^[0-9a-f]{40}$/.test(hex) ? hex : undefined
}

export const manifestKey = (): string => 'manifest'

export const cursorKey = (chainId: number): string => `${chainId}/cursor`

export const headKey = (chainId: number, address: string): string =>
  `${chainId}/a/${address}`

export const eventChunkKey = (
  chainId: number,
  address: string,
  n: number,
): string => `${headKey(chainId, address)}/e/${seq(n)}`

export const relationChunkKey = (
  chainId: number,
  address: string,
  n: number,
): string => `${headKey(chainId, address)}/r/${seq(n)}`

export const largeStateKey = (
  chainId: number,
  address: string,
  generation: number,
): string => `${headKey(chainId, address)}/s/${seq(generation)}`

// The activity feed of a chain: head and sealed chunks.
export const feedKey = (chainId: number): string => `${chainId}/feed`

export const feedChunkKey = (chainId: number, n: number): string =>
  `${feedKey(chainId)}/${seq(n)}`

export const tokensKey = (chainId: number): string => `${chainId}/reg/tokens`

export const registryChunkKey = (head: string, n: number): string =>
  `${head}/${seq(n)}`
