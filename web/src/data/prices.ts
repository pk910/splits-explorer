// The prices of tokens in US dollars, as the store publishes them: one
// file per chain that is not a testnet, with the tokens that have a price,
// ordered by address. A chain with very many of them spreads them over
// pages by the first bits of the address.

import { TESTNETS } from '~/constants/chains'
import { KIND, keys, readFile } from '~/data/file'
import { Price, PriceSource, Prices } from '~/data/records/splits/v1/files_pb'

// A price read longer ago than this is no price.
export const PRICE_MAX_AGE_SECONDS = 6 * 60 * 60

// The store writes the files after a round of asking for prices; a copy
// is reused for as long as the store lets a browser keep one.
const PRICES_TTL_MS = 5 * 60 * 1000

// The warehouse's own id of a chain's currency; the files list the
// currency under the zero address.
const WAREHOUSE_NATIVE_TOKEN = 'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee'

// Testnets are never priced: there is no file to ask for.
const isTestnet = (chainId: number): boolean =>
  TESTNETS.some((chain) => chain.id === chainId)

const toBytes = (token: string): Uint8Array => {
  const hex = token.toLowerCase().replace(/^0x/, '')
  const address = hex === WAREHOUSE_NATIVE_TOKEN ? '0'.repeat(40) : hex
  return Uint8Array.from(address.match(/../g) ?? [], (byte) =>
    parseInt(byte, 16),
  )
}

const compare = (a: Uint8Array, b: Uint8Array): number => {
  const at = a.findIndex((byte, i) => byte !== b[i])
  return at < 0 ? 0 : a[at] - b[at]
}

// The entry of the token among entries ordered by address.
const find = (prices: Price[], token: Uint8Array): Price | undefined => {
  let low = 0
  let high = prices.length - 1
  while (low <= high) {
    const middle = (low + high) >> 1
    const order = compare(prices[middle].token, token)
    if (order === 0) return prices[middle]
    if (order < 0) low = middle + 1
    else high = middle - 1
  }
  return undefined
}

// The page a token's price is on: the first `bits` bits of its address.
export const pageOf = (token: Uint8Array, bits: number): number =>
  (((token[0] << 24) | (token[1] << 16) | (token[2] << 8) | token[3]) >>>
    (32 - bits)) >>>
  0

const read = (key: string): Promise<Prices | undefined> =>
  readFile(key, KIND.prices, { ttl: PRICES_TTL_MS })

// The price of an entry `now` (seconds), if it is not too old.
const fresh = (
  price: Price | undefined,
  time: bigint,
  now: number,
): number | undefined =>
  price && now - (Number(time) - price.age) <= PRICE_MAX_AGE_SECONDS
    ? price.usd
    : undefined

// The price of one whole token, or undefined if the store has none: the
// token is not listed, its price is too old, or the chain has no prices.
export const loadPrice = async (
  chainId: number,
  token: string,
  now = Date.now() / 1000,
): Promise<number | undefined> => {
  if (isTestnet(chainId)) return undefined
  const file = await read(keys.prices(chainId))
  if (!file) return undefined
  const address = toBytes(token)
  if (file.pageBits === 0)
    return fresh(find(file.prices, address), file.time, now)
  const page = await read(
    keys.pricesPage(chainId, pageOf(address, file.pageBits)),
  )
  return page && fresh(find(page.prices, address), page.time, now)
}

const toHex = (bytes: Uint8Array): `0x${string}` =>
  `0x${[...bytes].map((byte) => byte.toString(16).padStart(2, '0')).join('')}`

// A price as the file of a chain lists it.
export type PriceEntry = {
  // Lower case; the zero address for the chain's own currency.
  token: `0x${string}`
  usd: number
  // When the price was read, in seconds since 1970.
  time: number
  source: PriceSource
}

// Every price of the chain as its file lists them, all pages, and the time
// of the round that wrote them. Undefined if the chain has no prices.
export const loadPriceEntries = async (
  chainId: number,
): Promise<{ time: number; prices: PriceEntry[] } | undefined> => {
  if (isTestnet(chainId)) return undefined
  const file = await read(keys.prices(chainId))
  if (!file) return undefined
  const pages =
    file.pageBits === 0
      ? [file]
      : await Promise.all(
          Array.from({ length: 2 ** file.pageBits }, (_, n) =>
            read(keys.pricesPage(chainId, n)),
          ),
        )
  return {
    time: Number(file.time),
    prices: pages.flatMap((page) =>
      (page?.prices ?? []).map((price) => ({
        token: toHex(price.token),
        usd: price.usd,
        time: Number(page?.time ?? 0n) - price.age,
        source: price.source,
      })),
    ),
  }
}

// A token as the store's list of a chain's tokens names it.
export type ListedToken = {
  // Lower case; the zero address for the chain's own currency.
  address: `0x${string}`
  symbol?: string
  decimals?: number
}

const TOKENS_TTL_MS = PRICES_TTL_MS

// Every token the store knows on the chain, ordered by address: all pages
// of the chain's token list. Empty if the chain has none.
export const loadTokenList = async (
  chainId: number,
): Promise<ListedToken[]> => {
  const options = { ttl: TOKENS_TTL_MS }
  const file = await readFile(keys.tokens(chainId), KIND.tokens, options)
  if (!file) return []
  const pages =
    file.pageBits === 0
      ? [file]
      : await Promise.all(
          Array.from({ length: 2 ** file.pageBits }, (_, n) =>
            readFile(keys.tokensPage(chainId, n), KIND.tokens, options),
          ),
        )
  return pages.flatMap((page) =>
    (page?.tokens ?? []).map((token) => ({
      address: toHex(token.address),
      symbol: token.symbol,
      decimals: token.decimals,
    })),
  )
}
