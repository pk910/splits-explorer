import assert from 'node:assert/strict'
import { beforeEach, test } from 'node:test'

import {
  clearPriceCache,
  fetchTokenPrices,
  priceKey,
  splitIntoRequests,
} from '~/utils/prices'

const ZERO = '0x0000000000000000000000000000000000000000'
const USDC = '0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48'
const JUNK = '0x00000000000000000000000000000000000000aa'

let urls: string[] = []
const serve = (answer: (url: string) => Response | Promise<Response>) => {
  urls = []
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    urls.push(String(input))
    return answer(String(input))
  }) as typeof fetch
}
const coins = (body: object) =>
  new Response(JSON.stringify({ coins: body }), { status: 200 })

beforeEach(() => clearPriceCache())

test('asks for all tokens of all chains in one request and caches the answer', async () => {
  serve(() =>
    coins({
      [`ethereum:${ZERO}`]: { price: 1500, confidence: 0.99 },
      [`ethereum:${USDC.toLowerCase()}`]: { price: 1, confidence: 0.99 },
      [`base:${ZERO}`]: { price: 1500, confidence: 0.99 },
    }),
  )
  const tokens = [
    { chainId: 1, token: ZERO },
    { chainId: 1, token: USDC },
    { chainId: 8453, token: ZERO },
    // The warehouse's id of the native token.
    { chainId: 1, token: '0xEeeeeEeeeEeEeeEeEeEeeEEEeeeeEeeeeeeeEEeE' },
  ]
  const prices = await fetchTokenPrices(tokens)
  assert.equal(urls.length, 1)
  assert.equal(
    urls[0],
    `https://coins.llama.fi/prices/current/ethereum:${ZERO},ethereum:${USDC.toLowerCase()},base:${ZERO}`,
  )
  assert.equal(prices.get(priceKey({ chainId: 1, token: USDC })), 1)
  assert.equal(prices.get(priceKey(tokens[3])), 1500)

  await fetchTokenPrices(tokens)
  assert.equal(urls.length, 1)
})

test('a doubtful, missing or zero price is no price', async () => {
  serve(() =>
    coins({
      [`ethereum:${USDC.toLowerCase()}`]: { price: 1, confidence: 0.89 },
      [`ethereum:${ZERO}`]: { price: 0, confidence: 0.99 },
    }),
  )
  const prices = await fetchTokenPrices([
    { chainId: 1, token: USDC },
    { chainId: 1, token: ZERO },
    { chainId: 1, token: JUNK },
  ])
  assert.equal(prices.size, 0)
})

test('testnets are never asked about', async () => {
  serve(() => coins({}))
  const prices = await fetchTokenPrices([
    { chainId: 11155111, token: ZERO },
    { chainId: 84532, token: ZERO },
    { chainId: 560048, token: ZERO },
  ])
  assert.equal(prices.size, 0)
  assert.equal(urls.length, 0)
})

test('an unreachable API means no prices, after one retry, without throwing', async () => {
  serve(() => {
    throw new TypeError('fetch failed')
  })
  const prices = await fetchTokenPrices([{ chainId: 1, token: ZERO }])
  assert.equal(prices.size, 0)
  assert.equal(urls.length, 2)

  // Not asked again at once.
  await fetchTokenPrices([{ chainId: 1, token: ZERO }])
  assert.equal(urls.length, 2)

  serve(() => new Response('', { status: 500 }))
  clearPriceCache()
  assert.equal((await fetchTokenPrices([{ chainId: 1, token: ZERO }])).size, 0)
  assert.equal(urls.length, 2)
})

test('long lists are split over as few requests as fit', () => {
  const ids = Array.from(
    { length: 300 },
    (_, i) => `ethereum:0x${i.toString(16).padStart(40, '0')}`,
  )
  const groups = splitIntoRequests(ids)
  assert.equal(groups.length, 3)
  assert.equal(groups.flat().length, 300)
  groups.forEach((group) =>
    assert.ok(
      `https://coins.llama.fi/prices/current/${group.join(',')}`.length <= 6000,
    ),
  )
})

test('a token the first source returns nothing for is looked up at the second, a few at most', async () => {
  const unknown = Array.from(
    { length: 7 },
    (_, i) => `0x00000000000000000000000000000000000000b${i}`,
  )
  serve((url) =>
    url.includes('coingecko')
      ? new Response(
          JSON.stringify(
            url.includes(unknown[0]) ? { [unknown[0]]: { usd: 0.5 } } : {},
          ),
        )
      : coins({
          [`ethereum:${USDC.toLowerCase()}`]: { price: 1, confidence: 0.99 },
        }),
  )
  const tokens = [USDC, ...unknown].map((token) => ({ chainId: 1, token }))
  const prices = await fetchTokenPrices(tokens)
  const second = urls.filter((url) => url.includes('coingecko'))
  // One address per request, and not more than five for one set of tokens.
  assert.equal(second.length, 5)
  assert.ok(second[0].includes('/ethereum?contract_addresses='))
  assert.equal(prices.get(priceKey(tokens[1])), 0.5)
  assert.equal(prices.get(priceKey(tokens[0])), 1)
  assert.equal(prices.has(priceKey(tokens[2])), false)

  // Asked again: the answers are kept, and the two tokens left over are
  // looked up now.
  await fetchTokenPrices(tokens)
  assert.equal(urls.filter((url) => url.includes('coingecko')).length, 7)
})

test('a refusal of the second source leaves it alone for a while', async () => {
  serve((url) =>
    url.includes('coingecko') ? new Response('', { status: 429 }) : coins({}),
  )
  const tokens = [JUNK, USDC].map((token) => ({ chainId: 1, token }))
  assert.equal((await fetchTokenPrices(tokens)).size, 0)
  await fetchTokenPrices(tokens)
  assert.equal(urls.filter((url) => url.includes('coingecko')).length, 1)
})
