import { bsc, holesky, sepolia } from 'viem/chains'

export const ADDRESS_ZERO = '0x0000000000000000000000000000000000000000'

// SplitMain (Splits v1). Same addresses as getSplitMainAddress in
// @0xsplits/splits-sdk.
const SPLIT_MAIN_ADDRESS = '0x2ed6c4B5dA6378c7897AC67Ba9e43102Feb694EE'
const SPLIT_MAIN_ADDRESS_BY_CHAIN: { [chainId: number]: string } = {
  [bsc.id]: '0x5924cD81dC672151527B1E4b5Ef57B69cBD07Eda',
  [holesky.id]: '0xfC8a305728051367797DADE6Aa0344E0987f5286',
  [sepolia.id]: '0x54E4a6014D36c381fC43b7E24A1492F556139a6F',
}

export const getSplitMainAddress = (chainId: number): string =>
  SPLIT_MAIN_ADDRESS_BY_CHAIN[chainId] ?? SPLIT_MAIN_ADDRESS
