// Token prices in USD, from DefiLlama's public price API, asked from the
// browser. No key, and the API allows requests from any origin.
//
//   GET https://coins.llama.fi/prices/current/<chain>:<address>,<chain>:<address>,...
//
// A token the API does not know, or whose price it is not confident of, has
// no price. So has every token while the API cannot be reached: the app then
// shows token amounts, as it does without prices.

import { SupportedChainId } from '~/constants/chains'

const PRICE_API = 'https://coins.llama.fi/prices/current'

// DefiLlama's names of the chains, each checked against the API with the
// chain's native token (2026-12-21). Testnets are not listed and are never
// priced.
const PRICE_CHAIN_NAMES: { [chainId: number]: string } = {
  1: 'ethereum',
  10: 'optimism',
  56: 'bsc',
  100: 'xdai',
  137: 'polygon',
  8453: 'base',
  42161: 'arbitrum',
  7777777: 'zora',
}

// The native token is the zero address, for the API as for this app. The
// Splits warehouse has its own id for it.
const ZERO_ADDRESS = '0x0000000000000000000000000000000000000000'
const WAREHOUSE_NATIVE_TOKEN = '0xeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee'

// Below this the API itself doubts the price.
const MIN_CONFIDENCE = 0.9
const CACHE_MS = 5 * 60 * 1000
// After a failed request the same tokens are not asked again at once.
const FAILURE_CACHE_MS = 30 * 1000
const REQUEST_TIMEOUT_MS = 8_000
// Longest URL sent. About 110 tokens fit; more are split over requests.
const MAX_URL_LENGTH = 6_000

export type TokenRef = { chainId: SupportedChainId | number; token: string }

type Cached = { price: number | undefined; until: number }
const cache = new Map<string, Cached>()

const coinId = ({ chainId, token }: TokenRef): string | undefined => {
  const chain = PRICE_CHAIN_NAMES[chainId]
  if (!chain) return undefined
  const address = token.toLowerCase()
  return `${chain}:${address === WAREHOUSE_NATIVE_TOKEN ? ZERO_ADDRESS : address}`
}

type ApiCoin = { price?: number; confidence?: number }

const request = async (ids: string[]): Promise<{ [id: string]: ApiCoin }> => {
  const response = await fetch(`${PRICE_API}/${ids.join(',')}`, {
    signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
  })
  if (!response.ok) throw new Error(`Price API answered ${response.status}`)
  const body = (await response.json()) as { coins?: { [id: string]: ApiCoin } }
  return body.coins ?? {}
}

// One retry, then give up.
const requestWithRetry = async (ids: string[]) => {
  try {
    return await request(ids)
  } catch {
    return request(ids)
  }
}

export const splitIntoRequests = (ids: string[]): string[][] => {
  const groups: string[][] = []
  let length = PRICE_API.length
  ids.forEach((id) => {
    const last = groups.at(-1)
    if (!last || length + id.length + 1 > MAX_URL_LENGTH) {
      groups.push([id])
      length = PRICE_API.length + 1 + id.length
    } else {
      last.push(id)
      length += id.length + 1
    }
  })
  return groups
}

// The prices of the given tokens. A token without a price is missing from
// the result. Never throws.
export const fetchTokenPrices = async (
  tokens: TokenRef[],
): Promise<Map<string, number>> => {
  const now = Date.now()
  const ids = [
    ...new Set(tokens.map(coinId).filter((id): id is string => !!id)),
  ]
  const missing = ids.filter((id) => (cache.get(id)?.until ?? 0) <= now)

  await Promise.all(
    splitIntoRequests(missing).map(async (group) => {
      try {
        const coins = await requestWithRetry(group)
        group.forEach((id) => {
          const coin = coins[id]
          const isUsable =
            coin !== undefined &&
            typeof coin.price === 'number' &&
            coin.price > 0 &&
            // A price without a confidence value is not one to rely on.
            (coin.confidence ?? 0) >= MIN_CONFIDENCE
          cache.set(id, {
            price: isUsable ? coin.price : undefined,
            until: Date.now() + CACHE_MS,
          })
        })
      } catch {
        group.forEach((id) =>
          cache.set(id, {
            price: undefined,
            until: Date.now() + FAILURE_CACHE_MS,
          }),
        )
      }
    }),
  )

  const prices = new Map<string, number>()
  tokens.forEach((ref) => {
    const id = coinId(ref)
    const price = id ? cache.get(id)?.price : undefined
    if (price !== undefined) prices.set(priceKey(ref), price)
  })
  return prices
}

export const priceKey = ({ chainId, token }: TokenRef): string =>
  `${chainId}:${token.toLowerCase()}`

export const clearPriceCache = (): void => cache.clear()
