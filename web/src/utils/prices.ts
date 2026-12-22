// Token prices in USD, from DefiLlama's public price API, asked from the
// browser. No key, and the API allows requests from any origin.
//
//   GET https://coins.llama.fi/prices/current/<chain>:<address>,<chain>:<address>,...
//
// A token DefiLlama returns nothing for is looked up at CoinGecko's public
// API, which also needs no key and allows any origin:
//
//   GET https://api.coingecko.com/api/v3/simple/token_price/<platform>
//         ?contract_addresses=<address>&vs_currencies=usd
//
// Without a key that API takes one address per request (checked
// 2026-12-22; two addresses are refused) and only a few requests a minute,
// so these lookups are few: see SECOND_SOURCE_*.
//
// A token neither knows, or whose price DefiLlama is not confident of, has
// no price. So has every token while the APIs cannot be reached: the app
// then shows token amounts, as it does without prices.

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

const SECOND_SOURCE_API = 'https://api.coingecko.com/api/v3/simple/token_price'

// CoinGecko's names of the chains.
const SECOND_SOURCE_PLATFORMS: { [chainId: number]: string } = {
  1: 'ethereum',
  10: 'optimistic-ethereum',
  56: 'binance-smart-chain',
  100: 'xdai',
  137: 'polygon-pos',
  8453: 'base',
  42161: 'arbitrum-one',
  7777777: 'zora-network',
}

// Lookups at the second source: this many for one set of tokens (one page
// asks for its tokens together), and this many within a minute over all.
const SECOND_SOURCE_PER_CALL = 5
const SECOND_SOURCE_PER_MINUTE = 8
// A token the second source does not know either is not asked about again
// for this long; neither is anything after it refused a request.
const SECOND_SOURCE_UNKNOWN_MS = 30 * 60 * 1000
const SECOND_SOURCE_PAUSE_MS = 60 * 1000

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
// What the second source said, by the same ids.
const secondCache = new Map<string, Cached>()
let secondSourceTimes: number[] = []
let secondSourcePausedUntil = 0

// The tokens the first source returned nothing for.
const unknownToFirst = new Set<string>()

// Asks the second source about one token. Resolves to undefined if it has
// no price; throws if it could not be asked.
const requestSecondSource = async (id: string): Promise<number | undefined> => {
  const [chain, address] = id.split(':')
  const chainId = Object.keys(PRICE_CHAIN_NAMES).find(
    (key) => PRICE_CHAIN_NAMES[Number(key)] === chain,
  )
  const platform = SECOND_SOURCE_PLATFORMS[Number(chainId)]
  if (!platform) return undefined
  const response = await fetch(
    `${SECOND_SOURCE_API}/${platform}?contract_addresses=${address}&vs_currencies=usd`,
    { signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS) },
  )
  if (!response.ok) throw new Error(`Price API answered ${response.status}`)
  const body = (await response.json()) as {
    [address: string]: { usd?: number } | undefined
  }
  const price = body[address]?.usd
  return typeof price === 'number' && price > 0 ? price : undefined
}

// Looks up, within the limits, the tokens the first source returned
// nothing for. Never throws.
const askSecondSource = async (ids: string[]): Promise<void> => {
  let asked = 0
  for (const id of ids) {
    const now = Date.now()
    if ((secondCache.get(id)?.until ?? 0) > now) continue
    // The native token is always known to the first source.
    if (id.endsWith(`:${ZERO_ADDRESS}`)) continue
    secondSourceTimes = secondSourceTimes.filter((time) => time > now - 60_000)
    if (
      asked >= SECOND_SOURCE_PER_CALL ||
      secondSourceTimes.length >= SECOND_SOURCE_PER_MINUTE ||
      now < secondSourcePausedUntil
    )
      return
    asked++
    secondSourceTimes.push(now)
    try {
      const price = await requestSecondSource(id)
      secondCache.set(id, {
        price,
        until:
          Date.now() +
          (price === undefined ? SECOND_SOURCE_UNKNOWN_MS : CACHE_MS),
      })
    } catch {
      // Refused or unreachable: the token stays without a price, and the
      // source is left alone for a while.
      secondSourcePausedUntil = Date.now() + SECOND_SOURCE_PAUSE_MS
      return
    }
  }
}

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
  // Tokens the first source has nothing about, as opposed to a price it
  // doubts.
  const unknown = new Set<string>()

  await Promise.all(
    splitIntoRequests(missing).map(async (group) => {
      try {
        const coins = await requestWithRetry(group)
        group.forEach((id) => {
          const coin = coins[id]
          if (coin === undefined) unknown.add(id)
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

  // Also the tokens an earlier call left for later.
  ids.forEach((id) => {
    if (!unknown.has(id) && unknownToFirst.has(id)) unknown.add(id)
  })
  unknown.forEach((id) => unknownToFirst.add(id))
  await askSecondSource(ids.filter((id) => unknown.has(id)))

  const prices = new Map<string, number>()
  tokens.forEach((ref) => {
    const id = coinId(ref)
    const price = id
      ? (cache.get(id)?.price ?? secondCache.get(id)?.price)
      : undefined
    if (price !== undefined) prices.set(priceKey(ref), price)
  })
  return prices
}

export const priceKey = ({ chainId, token }: TokenRef): string =>
  `${chainId}:${token.toLowerCase()}`

export const clearPriceCache = (): void => {
  cache.clear()
  secondCache.clear()
  unknownToFirst.clear()
  secondSourceTimes = []
  secondSourcePausedUntil = 0
}
