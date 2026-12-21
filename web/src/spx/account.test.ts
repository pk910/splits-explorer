import { create, toBinary } from '@bufbuild/protobuf'
import assert from 'node:assert/strict'
import { beforeEach, test } from 'node:test'

import { loadAccount, loadCursor, loadTokens } from '~/spx/account'
import {
  FormatError,
  KIND_HEAD,
  KIND_REGISTRY,
  KIND_SEALED,
  STREAM_DIR,
  STREAM_EVT,
  STREAM_REL,
  STREAM_STATE,
  STREAM_TOKENS,
  parseContainer,
} from '~/spx/container'
import { clearCache } from '~/spx/fetch'
import {
  AccountEventType,
  AccountType,
  DirectorySchema,
  EventSchema,
  RelationSchema,
  Role,
  StateRecordSchema,
  TokenAmountKind,
  TokenSchema,
} from '~/spx/records/spx/v1/records_pb'
import { encodeContainer, fromHex, serveObjects } from '~/spx/testing'

const A = '00000000000000000000000000000000000000aa'
const addr = (last: number) => {
  const out = new Uint8Array(20)
  out[19] = last
  return out
}

const stateRecord = (
  record: Parameters<typeof create<typeof StateRecordSchema>>[1],
) => toBinary(StateRecordSchema, create(StateRecordSchema, record))
const event = (timestamp: number, logIndex: number) =>
  toBinary(
    EventSchema,
    create(EventSchema, {
      type: AccountEventType.DISTRIBUTION,
      timestamp: BigInt(timestamp),
      logIndex: BigInt(logIndex),
      idPrefix: 'de',
      txHash: new Uint8Array(32).fill(timestamp % 256),
    }),
  )
const relation = (role: Role, contract: number, idx = 0, removed = false) =>
  toBinary(
    RelationSchema,
    create(RelationSchema, { role, contract: addr(contract), idx, removed }),
  )

beforeEach(() => clearCache())

// The worked example of docs/format.md section 5, byte for byte.
const DOC_EXAMPLE = `
53505831 01 01 0000 0000000000000000
15000000 01 00 550fdfc2
  0e 0a0c08011064186420e4e2cfaa06
26000000 02 00 da989173
  1f 0801121400000000000000000000000000000000000000bb186432030f4240
67000000 03 01 cf2aa255
  dac1c8c1249022f1e4d1f9556c4a0a82048006ab117b624a8a6e7171aa95aeae
  41850151203151d7c04b840113ec8e12e1e2cc2fcf4b2d2acec82c10623784a8
  8f92e2e22fc92f49cc71ccc9c94f4e2cc9cccf43c871703167a65408311a0006
  00`

test('decodes the worked example of the format document', async () => {
  serveObjects(new Map([[`100/a/${A}`, fromHex(DOC_EXAMPLE)]]))
  const account = await loadAccount(100, A)
  assert.ok(account)
  assert.equal(account.state.account?.type, AccountType.USER)
  assert.equal(account.state.account?.createdBlock, 100n)
  assert.equal(account.state.account?.latestActivity, 1700000100n)

  const relations = await account.relationsByRole(Role.RECIPIENT, 10)
  assert.equal(relations.length, 1)
  assert.deepEqual(relations[0].contract, addr(0xbb))
  assert.deepEqual(relations[0].ownership, fromHex('0f4240'))

  const events = await account.events(10)
  assert.equal(events.length, 1)
  assert.equal(events[0].type, AccountEventType.RECIPIENT_ADDED)
  assert.equal(events[0].idPrefix, 'add-sse')
  assert.equal(events[0].logIndex, 5n)
  assert.deepEqual(
    events[0].data.map((pair) => [pair.key, pair.value]),
    [
      ['ownership', '1000000'],
      ['totalAllocation', '1000000'],
      ['idx', '0'],
    ],
  )
})

test('a missing head is an empty account, for 404 and for 403', async () => {
  serveObjects(new Map(), 404)
  assert.equal(await loadAccount(1, A), null)
  clearCache()
  serveObjects(new Map(), 403)
  assert.equal(await loadAccount(1, A), null)
  clearCache()
  serveObjects(new Map(), 500)
  await assert.rejects(loadAccount(1, A), /answered 500/)
})

test('folds the state: last record wins, delete removes', async () => {
  const amount = (value: number) =>
    stateRecord({
      record: {
        case: 'tokenAmount',
        value: {
          kind: TokenAmountKind.BALANCE,
          contract: addr(1),
          token: addr(2),
          amount: new Uint8Array([value]),
        },
      },
    })
  const head = await encodeContainer(KIND_HEAD, [
    {
      stream: STREAM_STATE,
      records: [
        stateRecord({
          record: { case: 'account', value: { type: AccountType.SPLIT } },
        }),
        stateRecord({
          record: { case: 'withdrawConfig', value: { paused: true } },
        }),
        amount(1),
      ],
    },
    // A stream and a codec this reader does not know: skipped unread.
    { stream: 99, codec: 7, records: [new Uint8Array([1, 2, 3])] },
    {
      stream: STREAM_STATE,
      deflate: true,
      records: [
        stateRecord({
          record: { case: 'account', value: { type: AccountType.SPLIT_V2 } },
        }),
        amount(5),
        stateRecord({
          record: { case: 'delete', value: { key: { record: 12 } } },
        }),
      ],
    },
  ])
  serveObjects(new Map([[`1/a/${A}`, head]]))

  const account = await loadAccount(1, A)
  assert.equal(account?.state.account?.type, AccountType.SPLIT_V2)
  assert.equal(account?.state.withdrawConfig, undefined)
  assert.equal(account?.state.amounts.length, 1)
  assert.deepEqual(account?.state.amounts[0].amount, new Uint8Array([5]))
})

test('reads the large state object before the head', async () => {
  const split = (paused: boolean) =>
    stateRecord({ record: { case: 'split', value: { paused } } })
  const head = await encodeContainer(KIND_HEAD, [
    {
      stream: STREAM_DIR,
      records: [
        toBinary(DirectorySchema, create(DirectorySchema, { largeState: 3 })),
      ],
    },
    {
      stream: STREAM_STATE,
      records: [
        stateRecord({
          record: { case: 'delete', value: { key: { record: 13 } } },
        }),
      ],
    },
  ])
  const large = await encodeContainer(KIND_SEALED, [
    {
      stream: STREAM_STATE,
      deflate: true,
      records: [
        split(true),
        stateRecord({ record: { case: 'basicContract', value: {} } }),
      ],
    },
  ])
  const requested = serveObjects(
    new Map([
      [`1/a/${A}`, head],
      [`1/a/${A}/s/000002`, large],
    ]),
  )
  const account = await loadAccount(1, A)
  assert.equal(account?.state.split?.paused, true)
  assert.equal(account?.state.basicContract, undefined)
  assert.deepEqual(requested, [`1/a/${A}`, `1/a/${A}/s/000002`])
})

test('pages events newest first and fetches chunks only when needed', async () => {
  const directory = toBinary(
    DirectorySchema,
    create(DirectorySchema, {
      streams: [{ stream: STREAM_EVT, sealedChunks: 2, sealedRecords: 4n }],
    }),
  )
  const chunk = (events: Uint8Array[]) =>
    encodeContainer(KIND_SEALED, [
      { stream: STREAM_EVT, deflate: true, records: events },
    ])
  const requested = serveObjects(
    new Map([
      [
        `1/a/${A}`,
        await encodeContainer(KIND_HEAD, [
          { stream: STREAM_DIR, records: [directory] },
          { stream: STREAM_EVT, records: [event(50, 0)] },
          { stream: STREAM_EVT, records: [event(60, 0), event(60, 1)] },
        ]),
      ],
      [`1/a/${A}/e/000000`, await chunk([event(10, 0), event(20, 0)])],
      [`1/a/${A}/e/000001`, await chunk([event(30, 0), event(40, 0)])],
    ]),
  )

  const account = await loadAccount(1, A)
  assert.ok(account)
  assert.equal(account.eventCount, 7)

  const stamp = (events: { timestamp: bigint; logIndex: bigint }[]) =>
    events.map((e) => `${e.timestamp}.${e.logIndex}`)

  assert.deepEqual(stamp(await account.events(3)), ['60.1', '60.0', '50.0'])
  assert.deepEqual(requested, [`1/a/${A}`])

  assert.deepEqual(stamp(await account.events(4)), [
    '60.1',
    '60.0',
    '50.0',
    '40.0',
  ])
  assert.deepEqual(requested, [`1/a/${A}`, `1/a/${A}/e/000001`])

  assert.equal((await account.events(100)).length, 7)
  // Sealed chunks are cached: the second chunk was not fetched again.
  assert.deepEqual(requested.slice(2), [`1/a/${A}/e/000000`])

  const found = await account.findEvent(20n, (e) => e.timestamp === 20n)
  assert.equal(found?.timestamp, 20n)
  assert.equal(
    await account.findEvent(25n, (e) => e.timestamp === 25n),
    undefined,
  )
})

test('relations: newest record of a key wins, removed deletes the key', async () => {
  const directory = toBinary(
    DirectorySchema,
    create(DirectorySchema, {
      streams: [{ stream: STREAM_REL, sealedChunks: 1, sealedRecords: 3n }],
    }),
  )
  const requested = serveObjects(
    new Map([
      [
        `1/a/${A}`,
        await encodeContainer(KIND_HEAD, [
          { stream: STREAM_DIR, records: [directory] },
          {
            stream: STREAM_REL,
            records: [
              relation(Role.RECIPIENT, 2, 0, true),
              relation(Role.RECIPIENT, 4),
              relation(Role.CONTROLLER, 4),
            ],
          },
        ]),
      ],
      [
        `1/a/${A}/r/000000`,
        await encodeContainer(KIND_SEALED, [
          {
            stream: STREAM_REL,
            records: [
              relation(Role.RECIPIENT, 1),
              relation(Role.RECIPIENT, 2),
              relation(Role.RECIPIENT, 3, 1),
            ],
          },
        ]),
      ],
    ]),
  )

  const account = await loadAccount(1, A)
  assert.ok(account)

  // Satisfied from the head: no chunk is fetched.
  const one = await account.relationsByRole(Role.RECIPIENT, 1)
  assert.deepEqual(
    one.map((r) => r.contract[19]),
    [4],
  )
  assert.deepEqual(requested, [`1/a/${A}`])

  const all = await account.relationsByRole(Role.RECIPIENT, 1000)
  assert.deepEqual(
    all.map((r) => r.contract[19]),
    [4, 3, 1],
  )
  const controllers = await account.relationsByRole(Role.CONTROLLER, 1000)
  assert.deepEqual(
    controllers.map((r) => r.contract[19]),
    [4],
  )
})

test('rejects damaged objects', async () => {
  const good = await encodeContainer(KIND_HEAD, [
    {
      stream: STREAM_STATE,
      records: [stateRecord({ record: { case: 'account', value: {} } })],
    },
  ])
  assert.equal(parseContainer(good).frames.length, 1)

  const flipped = good.slice()
  flipped[flipped.length - 1] ^= 1
  assert.throws(() => parseContainer(flipped), FormatError)
  assert.throws(
    () => parseContainer(good.subarray(0, good.length - 1)),
    /truncated/,
  )
  assert.throws(() => parseContainer(new Uint8Array(16)), /bad magic/)

  serveObjects(
    new Map([
      [
        `1/a/${A}`,
        await encodeContainer(KIND_HEAD, [
          { stream: STREAM_STATE, codec: 2, records: [new Uint8Array(1)] },
        ]),
      ],
    ]),
  )
  await assert.rejects(loadAccount(1, A), /unknown codec 2/)
})

test('reads the token registry and the cursor', async () => {
  const token = (last: number, symbol: string) =>
    toBinary(
      TokenSchema,
      create(TokenSchema, { address: addr(last), symbol, decimals: 18 }),
    )
  const directory = toBinary(
    DirectorySchema,
    create(DirectorySchema, {
      streams: [{ stream: STREAM_TOKENS, sealedChunks: 1, sealedRecords: 1n }],
    }),
  )
  serveObjects(
    new Map([
      [
        '1/reg/tokens',
        await encodeContainer(KIND_REGISTRY, [
          { stream: STREAM_DIR, records: [directory] },
          { stream: STREAM_TOKENS, records: [token(2, 'BBB')] },
        ]),
      ],
      [
        '1/reg/tokens/000000',
        await encodeContainer(KIND_SEALED, [
          { stream: STREAM_TOKENS, records: [token(1, 'AAA')] },
        ]),
      ],
      [
        '1/cursor',
        new TextEncoder().encode(
          '{"block":7,"batch":0,"time":"2026-12-21T17:25:00Z","frozen":true}',
        ),
      ],
    ]),
  )
  const tokens = await loadTokens(1)
  assert.equal(tokens.size, 2)
  assert.equal(
    tokens.get('0000000000000000000000000000000000000001')?.symbol,
    'AAA',
  )
  assert.deepEqual(await loadCursor(1), {
    block: 7,
    batch: 0,
    time: '2026-12-21T17:25:00Z',
    frozen: true,
  })
  assert.equal(await loadCursor(5), null)
})
