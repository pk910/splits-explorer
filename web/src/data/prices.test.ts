import assert from 'node:assert/strict'
import { test } from 'node:test'

import { KIND } from '~/data/file'
import {
  PRICE_MAX_AGE_SECONDS,
  loadPriceEntries,
  loadTokenList,
  loadPrice,
  pageOf,
} from '~/data/prices'
import { PriceSource } from '~/data/records/splits/v1/files_pb'
import { encodeFile, serveFiles } from '~/data/testing'

const TIME = 1_800_000_000
const NATIVE = new Uint8Array(20)
// Addresses whose first bytes are 0x12, 0x80, 0xff.
const token = (first: number, second = 0): Uint8Array =>
  Uint8Array.from([first, second, ...new Uint8Array(18).fill(7)])
const hex = (bytes: Uint8Array): string =>
  `0x${[...bytes].map((b) => b.toString(16).padStart(2, '0')).join('')}`

const price = (address: Uint8Array, usd: number, age = 0) => ({
  token: address,
  usd,
  age,
  source: PriceSource.DEFILLAMA,
})

const prices = (entries: ReturnType<typeof price>[], pageBits = 0) =>
  encodeFile(KIND.prices, {
    time: BigInt(TIME),
    pageBits,
    prices: entries,
  })

test('the price of a token from the file of its chain', async () => {
  const requested = serveFiles({
    '1/prices': prices([
      price(NATIVE, 3000),
      price(token(0x12), 1.5),
      price(token(0x80), 0.25, PRICE_MAX_AGE_SECONDS),
      price(token(0xff), 42),
    ]),
  })
  const now = TIME + 60
  assert.equal(await loadPrice(1, hex(token(0x12)), now), 1.5)
  assert.equal(await loadPrice(1, hex(token(0xff)).toUpperCase(), now), 42)
  // The chain's currency, under either of its ids.
  assert.equal(await loadPrice(1, hex(NATIVE), now), 3000)
  assert.equal(await loadPrice(1, `0x${'Ee'.repeat(20)}`, now), 3000)
  // Not listed, and listed with a price that is too old by now.
  assert.equal(await loadPrice(1, hex(token(0x13)), now), undefined)
  assert.equal(await loadPrice(1, hex(token(0x80)), TIME), 0.25)
  assert.equal(await loadPrice(1, hex(token(0x80)), now), undefined)
  // One file for all of that.
  assert.deepEqual(requested, ['1/prices'])

  // A chain without prices, and a testnet, which is not asked about.
  assert.equal(await loadPrice(10, hex(NATIVE), now), undefined)
  assert.equal(await loadPrice(11155111, hex(NATIVE), now), undefined)
  assert.deepEqual(requested, ['1/prices', '10/prices'])
})

test('a chain with pages: the first bits of the address name the page', async () => {
  assert.equal(pageOf(token(0xff), 2), 3)
  assert.equal(pageOf(token(0x80), 2), 2)
  assert.equal(pageOf(token(0x80, 0x80), 9), 257)

  const requested = serveFiles({
    '8453/prices': prices([], 2),
    '8453/prices/0': prices([price(NATIVE, 3000), price(token(0x12), 1.5)]),
    '8453/prices/2': prices([price(token(0x80), 0.25)]),
    '8453/prices/3': prices([
      price(token(0xff), 42, PRICE_MAX_AGE_SECONDS + 1),
    ]),
  })
  const now = TIME
  assert.equal(await loadPrice(8453, hex(token(0x80)), now), 0.25)
  assert.deepEqual(requested, ['8453/prices', '8453/prices/2'])
  assert.equal(await loadPrice(8453, hex(token(0x12)), now), 1.5)
  // A page that does not exist has no prices.
  assert.equal(await loadPrice(8453, hex(token(0x40)), now), undefined)

  // Every price of the chain: all pages.
  const all = await loadPriceEntries(8453)
  assert.equal(all?.time, TIME)
  assert.deepEqual(
    all?.prices.map((entry) => [entry.token, entry.usd, entry.time]),
    [
      [hex(NATIVE), 3000, TIME],
      [hex(token(0x12)), 1.5, TIME],
      [hex(token(0x80)), 0.25, TIME],
      [hex(token(0xff)), 42, TIME - PRICE_MAX_AGE_SECONDS - 1],
    ],
  )
  assert.deepEqual(requested.slice().sort(), [
    '8453/prices',
    '8453/prices/0',
    '8453/prices/1',
    '8453/prices/2',
    '8453/prices/3',
  ])
})

test("the list of a chain's tokens, in one file or in pages", async () => {
  const listed = (first: number, symbol?: string) => ({
    address: token(first),
    symbol,
    decimals: symbol ? 18 : undefined,
  })
  const requested = serveFiles({
    '10/tokens': encodeFile(KIND.tokens, {
      count: 2,
      tokens: [{ address: NATIVE, symbol: 'ETH', decimals: 18 }, listed(0x12)],
    }),
    '8453/tokens': encodeFile(KIND.tokens, { pageBits: 1, count: 2 }),
    '8453/tokens/0': encodeFile(KIND.tokens, {
      count: 2,
      tokens: [listed(0x12, 'AAA')],
    }),
    '8453/tokens/1': encodeFile(KIND.tokens, {
      count: 2,
      tokens: [listed(0xff, 'ZZZ')],
    }),
  })
  assert.deepEqual(await loadTokenList(10), [
    { address: hex(NATIVE), symbol: 'ETH', decimals: 18 },
    { address: hex(token(0x12)), symbol: undefined, decimals: undefined },
  ])
  assert.deepEqual(
    (await loadTokenList(8453)).map((entry) => entry.symbol),
    ['AAA', 'ZZZ'],
  )
  assert.deepEqual(await loadTokenList(56), [])
  assert.deepEqual(requested.slice().sort(), [
    '10/tokens',
    '56/tokens',
    '8453/tokens',
    '8453/tokens/0',
    '8453/tokens/1',
  ])
})
