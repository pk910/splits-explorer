// Looks for balances a contract holds in tokens its page does not list.
//
// The page reads a contract's balance for the tokens the store names for
// it. A token that reached the contract by a plain transfer is not among
// them. The tokens of the chain that have a price are the short list worth
// asking about: the contract's balance of each is read from a node, many
// tokens to a call.

import { Abi, erc20Abi } from 'viem'

import { IAddress, IBalance } from '~/types'

// How many tokens one call asks about, and the fewest a call is cut down
// to before it counts as failed. A node that refuses a call gets it again
// in halves: one token that burns all the gas must not sink the others.
export const SCAN_TOKENS_PER_CALL = 200
export const SCAN_FEWEST_PER_CALL = 10

// What of a node's client the scan needs.
export type ScanClient = {
  multicall: (args: {
    contracts: {
      address: IAddress
      abi: Abi
      functionName: string
      args: unknown[]
    }[]
    allowFailure: true
    batchSize: number
  }) => Promise<{ status: 'success' | 'failure'; result?: unknown }[]>
  getBalance: (args: { address: IAddress }) => Promise<bigint>
}

export type ScanProgress = {
  checked: number
  total: number
}

export type ScanResult = ScanProgress & {
  found: IBalance
  // Tokens whose balance could not be read because the node refused.
  failed: number
  // Those tokens, for another try.
  unread: IAddress[]
  wasCancelled: boolean
}

// One call for all of them, however long it gets.
const ONE_CALL = 1_000_000

const chunks = <T>(items: T[], size: number): T[][] =>
  Array.from({ length: Math.ceil(items.length / size) }, (_, i) =>
    items.slice(i * size, (i + 1) * size),
  )

// The holder's balance of each token, undefined where the token does not
// answer. Rejects if the node refuses the call.
const balancesOf = async (
  client: ScanClient,
  holder: IAddress,
  tokens: IAddress[],
): Promise<(bigint | undefined)[]> => {
  const results = await client.multicall({
    contracts: tokens.map((token) => ({
      address: token,
      abi: erc20Abi as Abi,
      functionName: 'balanceOf',
      args: [holder],
    })),
    allowFailure: true,
    batchSize: ONE_CALL,
  })
  return results.map(({ status, result }) =>
    status === 'success' && typeof result === 'bigint' ? result : undefined,
  )
}

// The balances of `holder` in `tokens` that are above zero. Never rejects:
// what could not be read is counted in `failed`.
export const scanBalances = async (
  client: ScanClient,
  holder: IAddress,
  tokens: IAddress[],
  {
    signal,
    onProgress,
    nativeBalance,
  }: {
    signal?: AbortSignal
    onProgress?: (progress: ScanProgress) => void
    // What the holder has of the chain's own currency, if known.
    nativeBalance?: bigint
  } = {},
): Promise<ScanResult> => {
  const found: IBalance = {}
  let checked = 0
  const unread: IAddress[] = []
  const total = tokens.length

  // Reads a group of tokens, in halves if the node refuses the whole.
  const read = async (group: IAddress[]): Promise<void> => {
    if (signal?.aborted) return
    try {
      const balances = await balancesOf(client, holder, group)
      group.forEach((token, index) => {
        const balance = balances[index]
        // A token that reports exactly the holder's balance of the
        // chain's own currency is that currency under a token address.
        if (balance !== undefined && balance > 0n && balance !== nativeBalance)
          found[token] = balance
      })
      checked += group.length
    } catch {
      if (group.length <= SCAN_FEWEST_PER_CALL) {
        unread.push(...group)
        checked += group.length
      } else {
        const half = Math.ceil(group.length / 2)
        await read(group.slice(0, half))
        await read(group.slice(half))
        return
      }
    }
    onProgress?.({ checked, total })
  }

  onProgress?.({ checked, total })
  await chunks(tokens, SCAN_TOKENS_PER_CALL).reduce(async (before, group) => {
    await before
    await read(group)
  }, Promise.resolve())

  return {
    found,
    checked,
    total,
    failed: unread.length,
    unread,
    wasCancelled: !!signal?.aborted,
  }
}

export type TokenLookup =
  | { kind: 'held'; symbol: string; decimals: number; balance: bigint }
  | { kind: 'none'; symbol: string }
  | { kind: 'notToken' }
  // The chain's own currency under a token address.
  | { kind: 'native' }

// What a contract holds of one token a visitor names: its symbol, its
// decimals and the balance, in one call. Rejects if the node refuses.
export const lookUpToken = async (
  client: ScanClient,
  holder: IAddress,
  token: IAddress,
  // What the holder has of the chain's own currency, if known.
  nativeBalance?: bigint,
): Promise<TokenLookup> => {
  const call = (functionName: string, args: unknown[] = []) => ({
    address: token,
    abi: erc20Abi as Abi,
    functionName,
    args,
  })
  const [symbol, decimals, balance] = await client.multicall({
    contracts: [call('symbol'), call('decimals'), call('balanceOf', [holder])],
    allowFailure: true,
    batchSize: ONE_CALL,
  })
  if (
    symbol.status !== 'success' ||
    decimals.status !== 'success' ||
    balance.status !== 'success' ||
    typeof symbol.result !== 'string' ||
    typeof decimals.result !== 'number' ||
    typeof balance.result !== 'bigint'
  )
    return { kind: 'notToken' }
  if (balance.result > 0n && balance.result === nativeBalance)
    return { kind: 'native' }
  return balance.result > 0n
    ? {
        kind: 'held',
        symbol: symbol.result,
        decimals: decimals.result,
        balance: balance.result,
      }
    : { kind: 'none', symbol: symbol.result }
}
