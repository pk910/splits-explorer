// Turns the values of the files into the values the app works with.

import { getAddress, toHex } from 'viem'

import { ADDRESS_ZERO, WAREHOUSE_NATIVE_TOKEN } from '~/constants/addresses'
import {
  AccountType,
  ParentKind,
  Token,
  TokenAmount,
} from '~/data/records/splits/v1/files_pb'
import { TokenInfo } from '~/data/types'
import { IAccountType, IAddress, IBalance } from '~/types'

// An address is 20 bytes. Where a file leaves one out it means "none".
export const toAddress = (bytes: Uint8Array | undefined): IAddress =>
  bytes && bytes.length === 20
    ? getAddress(toHex(bytes))
    : (ADDRESS_ZERO as IAddress)

export const toHash = (bytes: Uint8Array): string => toHex(bytes)

// An amount is big-endian bytes without leading zeros; no bytes is zero.
export const toBigInt = (
  bytes: Uint8Array | undefined,
  negative = false,
): bigint => {
  if (!bytes || bytes.length === 0) return 0n
  const value = BigInt(toHex(bytes))
  return negative ? -value : value
}

export const toNumber = (bytes: Uint8Array | undefined): number =>
  Number(toBigInt(bytes))

export type ContractKind = IAccountType['type'] | 'oracle'

const ACCOUNT_TYPES: { [type in AccountType]?: ContractKind } = {
  [AccountType.USER]: 'user',
  [AccountType.SPLIT]: 'split',
  [AccountType.SPLIT_V2]: 'splitV2',
  [AccountType.SPLIT_V2O1]: 'splitV2o1',
  [AccountType.SPLIT_V2O2]: 'splitV2o2',
  [AccountType.VESTING]: 'vesting',
  [AccountType.WATERFALL]: 'waterfall',
  [AccountType.LIQUID_SPLIT]: 'liquidSplit',
  [AccountType.SWAPPER]: 'swapper',
  [AccountType.PASS_THROUGH_WALLET]: 'passThroughWallet',
  [AccountType.ORACLE]: 'oracle',
}

export const toContractKind = (type: AccountType): ContractKind | undefined =>
  ACCOUNT_TYPES[type]

// The type of an account of the protocol. An oracle is not one.
export const toAccountType = (
  type: AccountType,
): IAccountType['type'] | undefined => {
  const kind = ACCOUNT_TYPES[type]
  return kind === 'oracle' ? undefined : kind
}

const PARENT_KINDS: { [kind in ParentKind]?: string } = {
  [ParentKind.LIQUID_SPLIT]: 'liquidSplit',
  [ParentKind.RECOUP]: 'recoup',
  [ParentKind.DIVERSIFIER]: 'diversifier',
}

export const toParentKind = (kind: ParentKind): string | undefined =>
  PARENT_KINDS[kind]

// The token table of one file. Other parts of the file name a token by its
// position here.
export class TokenTable {
  readonly tokens: TokenInfo[]

  constructor(chainId: number, tokens: Token[]) {
    this.tokens = tokens.map((token) => ({
      address: toAddress(token.address),
      symbol: token.symbol,
      decimals: token.decimals,
    }))
    rememberTokens(chainId, this.tokens)
  }

  // The chain's own currency is the zero address for the app. The
  // warehouse has an address of its own for it; both mean the same.
  address(position: number): IAddress {
    const address = this.tokens[position]?.address
    return !address || address === WAREHOUSE_NATIVE_TOKEN
      ? (ADDRESS_ZERO as IAddress)
      : address
  }

  amount(entry: TokenAmount): { token: IAddress; amount: bigint } {
    return {
      token: this.address(entry.token),
      amount: toBigInt(entry.amount, entry.negative),
    }
  }

  // Amounts by token address. Zero amounts are left out.
  balances(entries: TokenAmount[]): IBalance {
    return entries.reduce((balances, entry) => {
      const { token, amount } = this.amount(entry)
      if (amount !== 0n) balances[token] = (balances[token] ?? 0n) + amount
      return balances
    }, {} as IBalance)
  }
}

// Symbols and decimals the files read so far have named, by chain and
// address. A token a file names needs no request to the chain.
const known = new Map<string, { symbol: string; decimals: number }>()

const rememberTokens = (chainId: number, tokens: TokenInfo[]): void => {
  tokens.forEach(({ address, symbol, decimals }) => {
    if (symbol !== undefined && decimals !== undefined)
      known.set(`${chainId}:${address}`, { symbol, decimals })
  })
}

export const knownToken = (
  chainId: number,
  address: string,
): { symbol: string; decimals: number } | undefined => {
  const hit = known.get(`${chainId}:${address}`)
  if (hit) return hit
  try {
    return known.get(`${chainId}:${getAddress(address)}`)
  } catch {
    return undefined
  }
}
