import assert from 'node:assert/strict'
import { afterEach, test } from 'node:test'

import { HINT_MAX_TOKENS, reportTokens } from '~/data/hint'
import {
  SCAN_FEWEST_PER_CALL,
  SCAN_TOKENS_PER_CALL,
  ScanClient,
  lookUpToken,
  scanBalances,
} from '~/data/tokenScan'
import { IAddress } from '~/types'

const HOLDER = `0x${'aa'.repeat(20)}` as IAddress
const token = (n: number): IAddress =>
  `0x${n.toString(16).padStart(40, '0')}` as IAddress
const tokens = (count: number): IAddress[] =>
  Array.from({ length: count }, (_, i) => token(i + 1))

// A node where the holder has `held` and a call fails if `refuse` says so.
const node = (
  held: { [token: string]: bigint },
  refuse: (asked: IAddress[]) => boolean = () => false,
) => {
  const calls: number[] = []
  const client: ScanClient = {
    getBalance: async () => 0n,
    multicall: async ({ contracts }) => {
      const asked = contracts.map((contract) => contract.address)
      calls.push(asked.length)
      if (refuse(asked)) throw new Error('out of gas')
      return contracts.map((contract) =>
        contract.address === token(7)
          ? { status: 'failure' as const }
          : {
              status: 'success' as const,
              result: held[contract.address] ?? 0n,
            },
      )
    },
  }
  return { client, calls }
}

test('balances above zero are found, many tokens to a call', async () => {
  const { client, calls } = node({ [token(3)]: 5n, [token(450)]: 9n })
  const progress: number[] = []
  const result = await scanBalances(client, HOLDER, tokens(450), {
    onProgress: ({ checked }) => progress.push(checked),
  })
  assert.deepEqual(result.found, { [token(3)]: 5n, [token(450)]: 9n })
  assert.deepEqual(
    [result.checked, result.total, result.failed, result.wasCancelled],
    [450, 450, 0, false],
  )
  // A token that does not answer is passed over, not a failure.
  assert.deepEqual(calls, [SCAN_TOKENS_PER_CALL, SCAN_TOKENS_PER_CALL, 50])
  assert.deepEqual(progress, [0, 200, 400, 450])
})

test('a refused call is asked again in halves, down to a few tokens', async () => {
  // Any call that includes token 150 is refused.
  const { client, calls } = node(
    { [token(120)]: 1n, [token(199)]: 2n },
    (asked) => asked.includes(token(150)),
  )
  const result = await scanBalances(client, HOLDER, tokens(200))
  assert.deepEqual(result.found, { [token(120)]: 1n, [token(199)]: 2n })
  assert.equal(result.checked, 200)
  // Only the last small group around the token is lost.
  assert.ok(result.failed > 0 && result.failed <= SCAN_FEWEST_PER_CALL)
  assert.ok(result.unread.includes(token(150)))
  assert.equal(result.unread.length, result.failed)
  assert.equal(calls[0], 200)
  assert.ok(calls.length > 5)
})

test('a scan that is called off stops asking', async () => {
  const controller = new AbortController()
  const { client, calls } = node({})
  const result = await scanBalances(client, HOLDER, tokens(1000), {
    signal: controller.signal,
    onProgress: ({ checked }) => {
      if (checked >= 200) controller.abort()
    },
  })
  assert.equal(calls.length, 1)
  assert.deepEqual([result.checked, result.wasCancelled], [200, true])
})

test('a token named by address: held, not held, not a token', async () => {
  const answer = (results: unknown[]): ScanClient =>
    ({
      getBalance: async () => 0n,
      multicall: async () =>
        results.map((result) =>
          result === undefined
            ? { status: 'failure' as const }
            : { status: 'success' as const, result },
        ),
    }) as ScanClient
  assert.deepEqual(
    await lookUpToken(answer(['ARB', 18, 7n]), HOLDER, token(1)),
    {
      kind: 'held',
      symbol: 'ARB',
      decimals: 18,
      balance: 7n,
    },
  )
  assert.deepEqual(
    await lookUpToken(answer(['ARB', 18, 0n]), HOLDER, token(1)),
    {
      kind: 'none',
      symbol: 'ARB',
    },
  )
  assert.deepEqual(
    await lookUpToken(
      answer([undefined, undefined, undefined]),
      HOLDER,
      token(1),
    ),
    { kind: 'notToken' },
  )
})

const realFetch = globalThis.fetch
afterEach(() => {
  globalThis.fetch = realFetch
})

test('found tokens are reported once, to the site itself', async () => {
  const sent: { url: string; method?: string; body: unknown }[] = []
  let status = 204
  globalThis.fetch = (async (url: string, init?: RequestInit) => {
    sent.push({
      url,
      method: init?.method,
      body: JSON.parse(String(init?.body)),
    })
    return new Response(null, { status })
  }) as typeof fetch

  await reportTokens(1, HOLDER, [token(1), token(2)])
  assert.deepEqual(sent, [
    {
      url: '/api/hint',
      method: 'POST',
      body: { chain: 1, contract: HOLDER, tokens: [token(1), token(2)] },
    },
  ])

  // No more tokens than a report may name; nothing for a testnet or for
  // an empty list.
  sent.length = 0
  await reportTokens(1, HOLDER, tokens(HINT_MAX_TOKENS + 5))
  assert.equal(
    (sent[0].body as { tokens: string[] }).tokens.length,
    HINT_MAX_TOKENS,
  )
  sent.length = 0
  await reportTokens(11155111, HOLDER, [token(1)])
  await reportTokens(1, HOLDER, [])
  assert.equal(sent.length, 0)

  // Refused for now: not sent again. A failing receiver: once more.
  status = 429
  await reportTokens(1, HOLDER, [token(1)])
  assert.equal(sent.length, 1)
  sent.length = 0
  status = 502
  await reportTokens(1, HOLDER, [token(1)])
  assert.equal(sent.length, 2)

  // No answer at all, twice: still no error.
  globalThis.fetch = (async () => {
    throw new TypeError('fetch failed')
  }) as typeof fetch
  await reportTokens(1, HOLDER, [token(1)])
})

test("the chain's own currency under a token address is not a find", async () => {
  // Token 5 reports exactly what the holder has of the currency.
  const { client } = node({ [token(5)]: 777n, [token(6)]: 778n })
  const result = await scanBalances(client, HOLDER, tokens(10), {
    nativeBalance: 777n,
  })
  assert.deepEqual(result.found, { [token(6)]: 778n })

  const answer = {
    getBalance: async () => 777n,
    multicall: async () =>
      ['ETH', 18, 777n].map((value) => ({
        status: 'success' as const,
        result: value,
      })),
  } as ScanClient
  assert.deepEqual(await lookUpToken(answer, HOLDER, token(5), 777n), {
    kind: 'native',
  })
  // Without knowing the holder's currency balance it is taken as a token.
  assert.equal((await lookUpToken(answer, HOLDER, token(5))).kind, 'held')
})
