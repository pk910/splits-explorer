import type { Chain } from 'viem'
import {
  arbitrum,
  base,
  baseSepolia,
  bsc,
  gnosis,
  mainnet,
  optimism,
  optimismSepolia,
  polygon,
  sepolia,
  zora,
  zoraSepolia,
} from 'viem/chains'

// The chains the indexer covered. Used only for native token symbol and
// decimals.
const CHAINS: Chain[] = [
  mainnet,
  optimism,
  polygon,
  base,
  zora,
  bsc,
  gnosis,
  arbitrum,
  baseSepolia,
  optimismSepolia,
  zoraSepolia,
  sepolia,
]

const CHAINS_BY_ID = new Map(CHAINS.map((chain) => [chain.id, chain]))

export const getChain = (chainId: number): Chain | undefined =>
  CHAINS_BY_ID.get(chainId)
