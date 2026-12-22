import {
  mainnet,
  sepolia,
  hoodi,
  polygon,
  optimism,
  arbitrum,
  gnosis,
  bsc,
  base,
  baseSepolia,
  zora,
  Chain,
} from 'viem/chains'

import { ALCHEMY_API_KEY, RPC_URL_OVERRIDES } from '~/config'
import { PUBLIC_RPC_URLS } from '~/constants/rpc'
import { IAddress } from '~/types'

type WagmiChainList = [Chain, ...Chain[]]

// The RPC endpoints of a chain, in the order they are tried:
// NEXT_PUBLIC_RPC_URL_<chainId> if set, then the keyless public endpoints of
// ~/constants/rpc. (The Alchemy branch is upstream's and never taken: this
// copy has no provider key.) There is no websocket; new events are picked up
// by polling.
const getRpcEndpoints = (
  chain: Chain,
  alchemyNetwork?: string,
): { rpcUrls: string[]; websocketUrls: string[] } => {
  const override = RPC_URL_OVERRIDES[chain.id]
  const publicUrls = PUBLIC_RPC_URLS[chain.id] ?? [
    ...chain.rpcUrls.default.http,
  ]
  if (override) {
    return {
      rpcUrls: [override, ...publicUrls.filter((url) => url !== override)],
      websocketUrls: [],
    }
  }

  if (ALCHEMY_API_KEY && alchemyNetwork) {
    return {
      rpcUrls: [
        `https://${alchemyNetwork}.g.alchemy.com/v2/${ALCHEMY_API_KEY}`,
      ],
      websocketUrls: [
        `wss://${alchemyNetwork}.g.alchemy.com/v2/${ALCHEMY_API_KEY}`,
      ],
    }
  }

  return { rpcUrls: publicUrls, websocketUrls: [] }
}

const SupportedChainsList: WagmiChainList = [
  // prodnets (sorted by usage)
  mainnet,
  optimism,
  polygon,
  base,
  zora,
  arbitrum,
  gnosis,
  bsc,
  // testnets
  sepolia,
  hoodi,
  baseSepolia,
]

export type SupportedChain = (typeof SupportedChainsList)[number]
export type SupportedChainId = SupportedChain['id']

enum SupportedNetwork {
  ETHEREUM = 'ethereum',
  POLYGON = 'polygon',
  OPTIMISM = 'optimism',
  ARBITRUM = 'arbitrum',
  GNOSIS = 'xdai',
  BSC = 'binance',
  ZORA = 'zora',
  BASE = 'base',
}

export interface L1ChainInfo {
  readonly viemChain: Chain
  readonly explorer: string
  readonly explorerName: string
  readonly network: SupportedNetwork
  readonly label: string
  readonly logoUrl: string
  readonly colors: {
    assetsBar: string
  }
  readonly rpcUrls: string[]
  readonly websocketUrls: string[]
  readonly nativeCurrency: {
    name: string
    symbol: string
    decimals: number
    logoUri: string
    coingeckoId: string
  }
  readonly ensCoinType: number
  readonly supportsEns: boolean
  readonly supportsReverseEns: boolean
  readonly openseaName?: string
  readonly wrappedNativeTokenAddress?: IAddress
  readonly supportsWaterfall?: boolean
  readonly supportsLiquidSplits?: boolean
  readonly supportsSwapper?: boolean
  readonly defaultDistributionThreshold?: number
  readonly gasPriceGwei?: number
  readonly jiffyscanName?: string
  readonly blockscoutURL?: string
}

export type ChainInfo = {
  readonly [chainId in SupportedChainId]: L1ChainInfo
}

// merge with @usedapp & own utils getExplorer etc
export const CHAIN_INFO: ChainInfo = {
  [mainnet.id]: {
    viemChain: mainnet,
    explorer: 'https://etherscan.io/',
    explorerName: 'Etherscan',
    network: SupportedNetwork.ETHEREUM,
    label: 'Ethereum',
    logoUrl: '/networks/ethereum_logo.svg',
    colors: {
      assetsBar: 'rgb(107, 138, 255)',
    },
    ...getRpcEndpoints(mainnet, 'eth-mainnet'),
    nativeCurrency: {
      name: 'ETH',
      symbol: 'ETH',
      decimals: 18,
      logoUri:
        'https://assets.trustwalletapp.com/blockchains/ethereum/info/logo.png',
      coingeckoId: 'ethereum',
    },
    ensCoinType: 60,
    supportsEns: true,
    supportsReverseEns: true,
    openseaName: 'ethereum',
    wrappedNativeTokenAddress: '0xC02aaA39b223FE8D0A0e5C4F27eAD9083C756Cc2',
    supportsSwapper: true,
    supportsWaterfall: true,
    supportsLiquidSplits: true,
    defaultDistributionThreshold: 1,
    gasPriceGwei: 10,
    blockscoutURL: 'https://eth.blockscout.com/',
  },
  [sepolia.id]: {
    viemChain: sepolia,
    explorer: 'https://sepolia.etherscan.io/',
    explorerName: 'Etherscan',
    network: SupportedNetwork.ETHEREUM,
    label: 'Sepolia',
    logoUrl: '/networks/ethereum_logo_testnet.svg',
    colors: {
      assetsBar: 'rgb(120, 120, 120)',
    },
    ...getRpcEndpoints(sepolia, 'eth-sepolia'),
    nativeCurrency: {
      name: 'Sepolia ETH',
      symbol: 'ETH',
      decimals: 18,
      logoUri:
        'https://assets.trustwalletapp.com/blockchains/ethereum/info/logo.png',
      coingeckoId: 'ethereum',
    },
    ensCoinType: 60,
    supportsEns: true,
    supportsReverseEns: true,
    openseaName: 'sepolia',
    wrappedNativeTokenAddress: '0xfFf9976782d46CC05630D1f6eBAb18b2324d6B14',
    supportsSwapper: true,
    supportsWaterfall: true,
    supportsLiquidSplits: true,
    jiffyscanName: 'sepolia',
    blockscoutURL: 'https://eth-sepolia.blockscout.com/',
  },
  // Hoodi has the warehouse and the v2 split factories only.
  [hoodi.id]: {
    viemChain: hoodi,
    explorer: 'https://hoodi.etherscan.io/',
    explorerName: 'Etherscan',
    network: SupportedNetwork.ETHEREUM,
    label: 'Hoodi',
    logoUrl: '/networks/ethereum_logo_testnet.svg',
    colors: {
      assetsBar: 'rgb(120, 120, 120)',
    },
    ...getRpcEndpoints(hoodi),
    nativeCurrency: {
      name: 'Hoodi ETH',
      symbol: 'ETH',
      decimals: 18,
      logoUri:
        'https://assets.trustwalletapp.com/blockchains/ethereum/info/logo.png',
      coingeckoId: 'ethereum',
    },
    ensCoinType: 60,
    supportsEns: true,
    supportsReverseEns: true,
  },
  [polygon.id]: {
    viemChain: polygon,
    explorer: 'https://polygonscan.com/',
    explorerName: 'Polygonscan',
    network: SupportedNetwork.POLYGON,
    label: 'Polygon',
    logoUrl: '/networks/polygon_logo.svg',
    colors: {
      assetsBar: 'rgb(149, 88, 255)',
    },
    ...getRpcEndpoints(polygon, 'polygon-mainnet'),
    nativeCurrency: {
      name: 'MATIC',
      symbol: 'MATIC',
      decimals: 18,
      logoUri:
        'https://assets.trustwalletapp.com/blockchains/polygon/info/logo.png',
      coingeckoId: 'matic-network',
    },
    ensCoinType: 2147483785,
    supportsEns: true,
    supportsReverseEns: false,
    openseaName: 'matic',
    wrappedNativeTokenAddress: '0x0d500B1d8E8eF31E21C99d1Db9A6444d3ADf1270',
    defaultDistributionThreshold: 100,
    gasPriceGwei: 50,
    supportsSwapper: true,
    supportsWaterfall: true,
    supportsLiquidSplits: true,
    jiffyscanName: 'matic',
  },
  [optimism.id]: {
    viemChain: optimism,
    explorer: 'https://optimistic.etherscan.io/',
    explorerName: 'OP Explorer',
    network: SupportedNetwork.OPTIMISM,
    label: 'Optimism',
    logoUrl: '/networks/optimism_logo.svg',
    colors: {
      assetsBar: 'rgb(255, 4, 32)',
    },
    ...getRpcEndpoints(optimism, 'opt-mainnet'),
    nativeCurrency: {
      name: 'ETH',
      symbol: 'ETH',
      decimals: 18,
      logoUri:
        'https://assets.trustwalletapp.com/blockchains/ethereum/info/logo.png',
      coingeckoId: 'ethereum',
    },
    ensCoinType: 2147483658,
    supportsEns: true,
    supportsReverseEns: false,
    openseaName: 'optimism',
    wrappedNativeTokenAddress: '0x4200000000000000000000000000000000000006',
    defaultDistributionThreshold: 0.01,
    gasPriceGwei: 0.001,
    supportsSwapper: true,
    supportsWaterfall: true,
    supportsLiquidSplits: true,
    jiffyscanName: 'optimism',
    blockscoutURL: 'https://optimism.blockscout.com/',
  },
  [arbitrum.id]: {
    viemChain: arbitrum,
    explorer: 'https://arbiscan.io/',
    explorerName: 'Arbiscan',
    network: SupportedNetwork.ARBITRUM,
    label: 'Arbitrum',
    logoUrl: '/networks/arbitrum_logo.svg',
    colors: {
      assetsBar: 'rgb(61, 71, 89)',
    },
    ...getRpcEndpoints(arbitrum, 'arb-mainnet'),
    nativeCurrency: {
      name: 'ETH',
      symbol: 'ETH',
      decimals: 18,
      logoUri:
        'https://assets.trustwalletapp.com/blockchains/ethereum/info/logo.png',
      coingeckoId: 'ethereum',
    },
    ensCoinType: 2147525809,
    supportsEns: true,
    supportsReverseEns: false,
    openseaName: 'arbitrum',
    wrappedNativeTokenAddress: '0x82aF49447D8a07e3bd95BD0d56f35241523fBab1',
    defaultDistributionThreshold: 0.01,
    gasPriceGwei: 0.001,
    supportsSwapper: true,
    supportsWaterfall: true,
    supportsLiquidSplits: true,
  },
  [gnosis.id]: {
    viemChain: gnosis,
    explorer: 'https://gnosisscan.io/',
    explorerName: 'Gnosisscan',
    network: SupportedNetwork.GNOSIS,
    label: 'Gnosis',
    logoUrl: '/networks/gnosis_logo.svg',
    colors: {
      assetsBar: 'rgb(72, 104, 88)',
    },
    ...getRpcEndpoints(gnosis),
    nativeCurrency: {
      name: 'xDai',
      symbol: 'xDai',
      decimals: 18,
      logoUri:
        'https://assets.trustwalletapp.com/blockchains/xdai/info/logo.png',
      coingeckoId: 'xdai',
    },
    ensCoinType: 2147483748,
    supportsEns: true,
    supportsReverseEns: false,
    supportsWaterfall: true,
    supportsLiquidSplits: true,
  },
  [bsc.id]: {
    viemChain: bsc,
    explorer: 'https://bscscan.com/',
    explorerName: 'BSCscan',
    network: SupportedNetwork.BSC,
    label: 'BSC',
    logoUrl: '/networks/bsc_logo.svg',
    colors: {
      assetsBar: 'rgb(234, 178, 0)',
    },
    ...getRpcEndpoints(bsc),
    nativeCurrency: {
      name: 'BNB',
      symbol: 'BNB',
      decimals: 18,
      logoUri:
        'https://assets.trustwalletapp.com/blockchains/binance/info/logo.png',
      coingeckoId: 'binancecoin',
    },
    ensCoinType: 2147483704,
    supportsEns: true,
    supportsReverseEns: false,
    openseaName: 'bsc',
    supportsWaterfall: true,
    supportsLiquidSplits: true,
  },
  [zora.id]: {
    viemChain: zora,
    explorer: 'https://explorer.zora.energy/',
    explorerName: 'Zora Explorer',
    network: SupportedNetwork.ZORA,
    label: 'Zora',
    logoUrl: '/networks/zora_logo.svg',
    colors: {
      assetsBar: 'rgb(57, 77, 174)',
    },
    ...getRpcEndpoints(zora),
    nativeCurrency: {
      name: 'ETH',
      symbol: 'ETH',
      decimals: 18,
      logoUri:
        'https://assets.trustwalletapp.com/blockchains/ethereum/info/logo.png',
      coingeckoId: 'ethereum',
    },
    ensCoinType: -1, // ens not supported
    supportsEns: false,
    supportsReverseEns: false,
    supportsWaterfall: true,
    supportsLiquidSplits: true,
    defaultDistributionThreshold: 0.01,
    gasPriceGwei: 0.001,
    blockscoutURL: 'https://explorer.zora.energy/',
  },
  [base.id]: {
    viemChain: base,
    explorer: 'https://basescan.org/',
    explorerName: 'Basescan',
    network: SupportedNetwork.BASE,
    label: 'Base',
    logoUrl: '/networks/base_logo.svg',
    colors: {
      assetsBar: 'rgb(0, 82, 255)',
    },
    ...getRpcEndpoints(base, 'base-mainnet'),
    nativeCurrency: {
      name: 'ETH',
      symbol: 'ETH',
      decimals: 18,
      logoUri:
        'https://assets.trustwalletapp.com/blockchains/ethereum/info/logo.png',
      coingeckoId: 'ethereum',
    },
    ensCoinType: 2147492101,
    supportsEns: true,
    supportsReverseEns: false,
    defaultDistributionThreshold: 0.01,
    gasPriceGwei: 0.001,
    supportsSwapper: true,
    supportsWaterfall: true,
    supportsLiquidSplits: true,
    wrappedNativeTokenAddress: '0x4200000000000000000000000000000000000006',
    openseaName: 'base',
    jiffyscanName: 'base',
    blockscoutURL: 'https://base.blockscout.com/',
  },
  [baseSepolia.id]: {
    viemChain: baseSepolia,
    explorer: 'https://base-sepolia.blockscout.com/',
    explorerName: 'Explorer',
    network: SupportedNetwork.BASE,
    label: 'Base Sepolia',
    logoUrl: '/networks/base_logo_testnet.svg',
    colors: {
      assetsBar: 'rgb(120, 120, 120)',
    },
    ...getRpcEndpoints(baseSepolia, 'base-sepolia'),
    nativeCurrency: {
      name: 'ETH',
      symbol: 'ETH',
      decimals: 18,
      logoUri:
        'https://assets.trustwalletapp.com/blockchains/ethereum/info/logo.png',
      coingeckoId: 'ethereum',
    },
    ensCoinType: 2147492101,
    supportsEns: true,
    supportsReverseEns: false,
    defaultDistributionThreshold: 0.01,
    gasPriceGwei: 0.001,
    jiffyscanName: 'base-sepolia',
    blockscoutURL: 'https://base-sepolia.blockscout.com/',
  },
}

export const SUPPORTED_CHAINS: WagmiChainList = SupportedChainsList
// Full list includes networks available for viewing, including v1-only networks.
export const FULL_CHAIN_SUPPORT_LIST = Object.keys(CHAIN_INFO).map(
  (chainId) => CHAIN_INFO[parseInt(chainId)].viemChain,
) as WagmiChainList
export const TESTNETS = [sepolia, hoodi, baseSepolia]

// Chain IDs that support Ethereum ABI (as opposed to Polygon ABI)
export const SPLIT_MAIN_ETHEREUM_ABI_CHAINS = [mainnet]

export const FULL_CHAIN_ID_SUPPORT_LIST: SupportedChainId[] =
  FULL_CHAIN_SUPPORT_LIST.map((chain) => chain.id)
