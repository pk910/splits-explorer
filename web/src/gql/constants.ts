import {
  mainnet,
  optimism,
  bsc,
  gnosis,
  polygon,
  base,
  zora,
  arbitrum,
  baseSepolia,
  optimismSepolia,
  sepolia,
  zoraSepolia,
} from 'viem/chains'

// These names come from goldsky
export const CHAIN_ID_TO_NAME: { [key: number]: string } = {
  [mainnet.id]: 'mainnet',
  [optimism.id]: 'optimism',
  [polygon.id]: 'matic',
  [base.id]: 'base',
  [zora.id]: 'zora',

  [bsc.id]: 'bsc',
  [gnosis.id]: 'xdai',
  [arbitrum.id]: 'arbitrum-one',

  [baseSepolia.id]: 'base-sepolia',
  [optimismSepolia.id]: 'optimism-sepolia',
  [zoraSepolia.id]: 'zora-sepolia',
  [sepolia.id]: 'sepolia',
}

export const CHAIN_NAME_TO_ID = Object.keys(CHAIN_ID_TO_NAME).reduce(
  (acc, chainId) => {
    const numId = parseInt(chainId)
    const name = CHAIN_ID_TO_NAME[numId]
    acc[name] = numId
    return acc
  },
  {} as { [key: string]: number },
)

export const WAREHOUSE_ADDRESS = '0x8fb66F38cF86A3d5e8768f8F1754A24A6c661Fb8'
