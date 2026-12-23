import {
  mainnet,
  sepolia,
  hoodi,
  polygon,
  optimism,
  arbitrum,
  gnosis,
  bsc,
  zora,
  base,
  baseSepolia,
} from 'viem/chains'

import { SupportedChainId } from '~/constants/chains'
import { IAddress } from '~/types'

export const ADDRESS_ZERO = '0x0000000000000000000000000000000000000000'
export const WAREHOUSE_NATIVE_TOKEN =
  '0xEeeeeEeeeEeEeeEeEeEeeEEEeeeeEeeeeeeeEEeE'

// Some chains answer for their own currency under a token address as
// well: a contract there returns the caller's balance of the currency and
// calls itself by the currency's symbol. It is not a token of its own.
const LEGACY_NATIVE_TOKENS: { [chainId: number]: string[] } = {
  // The chains built on the OP stack.
  10: ['0xDeadDeAddeAddEAddeadDEaDDEAdDeaDDeAD0000'],
  8453: ['0xDeadDeAddeAddEAddeadDEaDDEAdDeaDDeAD0000'],
  7777777: ['0xDeadDeAddeAddEAddeadDEaDDEAdDeaDDeAD0000'],
  84532: ['0xDeadDeAddeAddEAddeadDEaDDEAdDeaDDeAD0000'],
  // Polygon.
  137: ['0x0000000000000000000000000000000000001010'],
}

// Whether the address is such a second face of the chain's own currency.
// What the store or a node says about it is left out: the currency is
// counted under its own entry already.
export const isLegacyNativeToken = (chainId: number, token: string): boolean =>
  (LEGACY_NATIVE_TOKENS[chainId] ?? []).some(
    (alias) => alias.toLowerCase() === token.toLowerCase(),
  )

// Whether the address stands for the chain's own currency without being
// the zero address the app knows it by: the warehouse's id of it, or one
// of the chain's token faces of it.
export const isNativeAlias = (chainId: number, token: string): boolean =>
  token.toLowerCase() === WAREHOUSE_NATIVE_TOKEN.toLowerCase() ||
  isLegacyNativeToken(chainId, token)

export const REVERSE_RECORDS_ADDRESS =
  '0x3671aE578E63FdF66ad4F3E12CC0c0d71Ac7510C'
export const CHAOS_LIQUID_SPLIT_ADDRESS =
  '0x8427e46826a520b1264B55f31fCB5DDFDc31E349'
export const DISTRIBUTE_AND_WITHDRAW_ADDRESS =
  '0xF7DD0083953b43F9936BCdB6684A1B62621BBFF6'

export const getSplitsWarehouseAddress = () => {
  return '0x8fb66F38cF86A3d5e8768f8F1754A24A6c661Fb8'
}

const SPLITS_UNI_V3_ORACLE_ADDRESS =
  '0x8E0E20Ea43A88214A0908F32Cd14395022e823A6'
const SPLITS_UNI_V3_ORACLE_ADDRESS_BASE =
  '0x6B99b2E868B6E3B8b259E296c4c6aBffbB1AaB94'
const SPLITS_UNI_V3_ORACLE_ADDRESS_OPTIMISM =
  '0x6D55930014eCAF994B9D71a9917364f91CB20345'
const SPLITS_UNI_V3_ORACLE_ADDRESS_POLYGON =
  '0x8DeF6ed1f27A02b26024C78aDcE2957d23DFD672'
const SPLITS_UNI_V3_ORACLE_ADDRESS_ARBITRUM =
  '0x8DeF6ed1f27A02b26024C78aDcE2957d23DFD672'
const SPLITS_UNI_V3_ORACLE_ADDRESS_SEPOLIA =
  '0x6B99b2E868B6E3B8b259E296c4c6aBffbB1AaB94'
export const getSplitsUniV3OracleAddress = (chainId: SupportedChainId) => {
  if (chainId === base.id) return SPLITS_UNI_V3_ORACLE_ADDRESS_BASE
  if (chainId === optimism.id) return SPLITS_UNI_V3_ORACLE_ADDRESS_OPTIMISM
  if (chainId === polygon.id) return SPLITS_UNI_V3_ORACLE_ADDRESS_POLYGON
  if (chainId === arbitrum.id) return SPLITS_UNI_V3_ORACLE_ADDRESS_ARBITRUM
  if (chainId === sepolia.id) return SPLITS_UNI_V3_ORACLE_ADDRESS_SEPOLIA
  return SPLITS_UNI_V3_ORACLE_ADDRESS
}

export const SPLITS_DONATION_ADDRESS = // donations.0xsplits.eth
  '0xF8843981e7846945960f53243cA2Fd42a579f719'
export const SPLITS_ADDRESS = '0xEc8Bfc8637247cEe680444BA1E25fA5e151Ba342' // old splits.eth
export const SPLITS_SAVINGS_ADDRESS =
  '0x99469Aa9C7B83F16349c77f5cc7B629fBc2617a1' // splits.eth

export const MAKER_ERC20_ADDRESS = '0x9f8F72aA9304c8B593d555F12eF6589cC3A579A2'
export const RETH_ERC20_ADDRESS = '0xae78736Cd615f374D3085123A210448E74Fc6393'
export const CBETH_ERC20_ADDRESS = '0xBe9895146f7AF43049ca1c1AE358B0541Ea49704'

export const POPULAR_TOKENS: { [chainId in SupportedChainId]: IAddress[] } = {
  [mainnet.id]: [
    ADDRESS_ZERO,
    '0x6b175474e89094c44da98b954eedeac495271d0f', // DAI
    '0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48', // USDC
    '0xdAC17F958D2ee523a2206206994597C13D831ec7', // USDT
  ],
  [sepolia.id]: [ADDRESS_ZERO],
  [hoodi.id]: [ADDRESS_ZERO],
  [polygon.id]: [
    ADDRESS_ZERO,
    '0x7ceB23fD6bC0adD59E62ac25578270cFf1b9f619', // WETH
    '0x2791bca1f2de4661ed88a30c99a7a9449aa84174', // USDC
    '0x0d500B1d8E8eF31E21C99d1Db9A6444d3ADf1270', // WMATIC
    '0xc2132D05D31c914a87C6611C10748AEb04B58e8F', // USDT
  ],
  [optimism.id]: [
    ADDRESS_ZERO,
    '0x4200000000000000000000000000000000000042', // OP
    '0xda10009cbd5d07dd0cecc66161fc93d7c9000da1', // DAI
    '0x0b2C639c533813f4Aa9D7837CAf62653d097Ff85', // USDC
    '0x4200000000000000000000000000000000000006', // ETH
    '0x1F32b1c2345538c0c6f582fCB022739c4A194Ebb', // WSTETH,
    '0x94b008aA00579c1307B0EF2c499aD98a8ce58e58', // USDT
  ],
  [arbitrum.id]: [
    ADDRESS_ZERO,
    '0xda10009cbd5d07dd0cecc66161fc93d7c9000da1', // DAI
    '0xaf88d065e77c8cC2239327C5EDb3A432268e5831', // USDC
    '0xFd086bC7CD5C481DCC9C85ebE478A1C0b69FCbb9', // USDT
  ],
  [gnosis.id]: [
    ADDRESS_ZERO,
    '0xddafbb505ad214d7b80b1f830fccc89b60fb7a83', // USDC
  ],
  [bsc.id]: [
    ADDRESS_ZERO,
    '0x8ac76a51cc950d9822d68b83fe1ad97b32cd580d', // USDC
  ],
  [zora.id]: [ADDRESS_ZERO, '0x4200000000000000000000000000000000000006'], // WETH
  [base.id]: [
    ADDRESS_ZERO,
    '0x4200000000000000000000000000000000000006', // WETH
    '0x833589fCD6eDb6E08f4c7C32D4f71b54bdA02913', // USDC
    '0x60a3E35Cc302bFA44Cb288Bc5a4F316Fdb1adb42', // EURC
    '0x50c5725949a6f0c72e6c4a641f24049a917db0cb', // DAI,
    '0x0578d8A44db98B23BF096A382e016e29a5Ce0ffe', // HIGHER,
    '0x4ed4E862860beD51a9570b96d89aF5E1B0Efefed', // DEGEN,
    '0xfde4C96c8593536E31F229EA8f37b2ADa2699bb2', // USDT
  ],
  [baseSepolia.id]: [ADDRESS_ZERO],
}

export const TOKEN_BLACKLIST: { [key: number]: string[] } = {
  [mainnet.id]: [
    '0x68Ca006dB91312Cd60a2238Ce775bE5F9f738bBa',
    '0x956F824B5a37673c6fC4a6904186cB3BA499349B',
    '0x525fC44CBE181C1108c209091B5EEc5a5028190d',
    '0xe72c7D093Ac50C57e47f4f2674243A4FfF68F0F2',
    '0x643695D282f6BA237afe27FFE0Acd89a86b50d3e',
  ],
}
