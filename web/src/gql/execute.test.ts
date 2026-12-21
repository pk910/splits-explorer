import { create, toBinary } from '@bufbuild/protobuf'
import { parse } from 'graphql'
import assert from 'node:assert/strict'
import { readFileSync, readdirSync } from 'node:fs'
import { beforeEach, test } from 'node:test'

import { run } from '~/gql/execute'
import {
  KIND_HEAD,
  KIND_SEALED,
  STREAM_DIR,
  STREAM_EVT,
  STREAM_REL,
  STREAM_STATE,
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
} from '~/spx/records/spx/v1/records_pb'
import { encodeContainer, serveObjects } from '~/spx/testing'

import type { MessageInitShape } from '@bufbuild/protobuf'

// A small store on Gnosis (chain 100, "xdai"): a v1 split with two
// recipients, one of which is a user with a balance and earnings, and events
// that derive from one another.
const bytes = (last: number, length = 20) => {
  const out = new Uint8Array(length)
  out[length - 1] = last
  return out
}
const hex = (last: number) =>
  `${'0'.repeat(38)}${last.toString(16).padStart(2, '0')}`
const SPLIT = 0xb1
const USER = 0xa1
const OTHER = 0xa2
const SPLIT_MAIN = Uint8Array.from(
  '2ed6c4B5dA6378c7897AC67Ba9e43102Feb694EE'
    .match(/../g)!
    .map((pair) => parseInt(pair, 16)),
)

const state = (record: MessageInitShape<typeof StateRecordSchema>['record']) =>
  toBinary(StateRecordSchema, create(StateRecordSchema, { record }))
const event = (init: MessageInitShape<typeof EventSchema>) =>
  toBinary(EventSchema, create(EventSchema, init))
const tx = bytes(7, 32)

const distribution: MessageInitShape<typeof EventSchema> = {
  type: AccountEventType.DISTRIBUTION,
  block: 10n,
  timestamp: 1000n,
  txHash: tx,
  logIndex: 3n,
  idPrefix: 'de',
  data: [
    { key: 'token', value: `0x${hex(0)}` },
    { key: 'amount', value: '500' },
  ],
}
const receive = (account: number, amount: string) => ({
  type: AccountEventType.RECEIVE_DISTRIBUTION,
  block: 10n,
  timestamp: 1000n,
  txHash: tx,
  logIndex: 3n,
  idPrefix: 'rec-de',
  idSuffix: `-0x${hex(account)}`,
  upstreamAccount: bytes(SPLIT),
  data: [
    { key: 'token', value: `0x${hex(0)}` },
    { key: 'amount', value: amount },
  ],
})

const store = async () => {
  const accountRecord = (type: AccountType) =>
    state({
      case: 'account',
      value: {
        type,
        createdBlock: 5n,
        latestBlock: 10n,
        latestActivity: 1000n,
      },
    })

  const split = await encodeContainer(KIND_HEAD, [
    {
      stream: STREAM_STATE,
      deflate: true,
      records: [
        accountRecord(AccountType.SPLIT),
        state({
          case: 'split',
          value: {
            controller: bytes(OTHER),
            pendingController: bytes(0),
            distributorFee: new Uint8Array([100]),
            direction: 2,
            creator: bytes(OTHER),
            recipients: [
              {
                account: bytes(USER),
                idx: 0,
                ownership: new Uint8Array([0x0c, 0x35, 0x00]),
              },
              {
                account: bytes(OTHER),
                idx: 1,
                ownership: new Uint8Array([0x03, 0x0d, 0x40]),
              },
            ],
          },
        }),
      ],
    },
    {
      stream: STREAM_EVT,
      records: [
        event({
          ...distribution,
          children: [
            { ...receive(USER, '400'), account: bytes(USER) },
            { ...receive(OTHER, '100'), account: bytes(OTHER) },
          ],
        }),
      ],
    },
  ])

  const user = await encodeContainer(KIND_HEAD, [
    {
      stream: STREAM_DIR,
      records: [
        toBinary(
          DirectorySchema,
          create(DirectorySchema, {
            streams: [
              { stream: STREAM_EVT, sealedChunks: 1, sealedRecords: 1n },
            ],
          }),
        ),
      ],
    },
    {
      stream: STREAM_STATE,
      records: [
        accountRecord(AccountType.USER),
        state({
          case: 'tokenAmount',
          value: {
            kind: TokenAmountKind.BALANCE,
            contract: SPLIT_MAIN,
            token: bytes(0),
            amount: new Uint8Array([1, 144]),
          },
        }),
        state({
          case: 'tokenAmount',
          value: {
            kind: TokenAmountKind.WITHDRAWN,
            contract: bytes(SPLIT),
            token: bytes(0),
            amount: new Uint8Array([7]),
            negative: true,
          },
        }),
      ],
    },
    {
      stream: STREAM_REL,
      records: [
        toBinary(
          RelationSchema,
          create(RelationSchema, {
            role: Role.RECIPIENT,
            contract: bytes(SPLIT),
          }),
        ),
      ],
    },
    {
      stream: STREAM_EVT,
      records: [
        event({
          ...receive(USER, '400'),
          upstreamEvent: { ...distribution, account: bytes(SPLIT) },
        }),
      ],
    },
  ])

  const oldEvent = await encodeContainer(KIND_SEALED, [
    {
      stream: STREAM_EVT,
      records: [
        event({
          type: AccountEventType.RECIPIENT_ADDED,
          timestamp: 900n,
          txHash: bytes(6, 32),
          logIndex: 1n,
          idPrefix: 'add-sse',
          idSuffix: `-0x${hex(USER)}-0`,
          upstreamAccount: bytes(SPLIT),
          data: [
            { key: 'ownership', value: '800000' },
            { key: 'totalAllocation', value: '1000000' },
          ],
        }),
      ],
    },
  ])

  return new Map([
    [`100/a/${hex(SPLIT)}`, split],
    [`100/a/${hex(USER)}`, user],
    [`100/a/${hex(USER)}/e/000000`, oldEvent],
    [
      'manifest',
      new TextEncoder().encode(
        '{"formatVersion":1,"chains":[{"id":100,"name":"xdai","frozen":false}]}',
      ),
    ],
    [
      '100/cursor',
      new TextEncoder().encode(
        '{"block":77,"batch":3,"time":"2026-12-21T17:25:00Z","blockTime":"2026-12-15T19:32:35Z","frozen":true}',
      ),
    ],
  ])
}

let requested: string[] = []

beforeEach(async () => {
  clearCache()
  requested = serveObjects(await store(), 403)
})

const ask = async (query: string, variables = {}) => {
  const result = await run(parse(query), variables)
  assert.equal(result.errors, undefined, JSON.stringify(result.errors))
  return JSON.parse(JSON.stringify(result.data))
}

test('a split with its recipients, read from one object', async () => {
  const data = await ask(
    `{ account(id: "0x${hex(SPLIT)}", chainId: "100") {
         __typename id type chainId latestBlock
         ... on Split {
           distributorFee distributeDirection distributionsPaused recipientsUnknown
           controller { id } newPotentialController { id }
           recipients { id ownership idx }
         }
       } }`,
  )
  assert.deepEqual(data.account, {
    __typename: 'Split',
    id: `0x${hex(SPLIT)}`,
    type: 'split',
    chainId: '100',
    latestBlock: 10,
    distributorFee: '100',
    distributeDirection: 'pull',
    distributionsPaused: false,
    recipientsUnknown: false,
    controller: { id: `0x${hex(OTHER)}` },
    newPotentialController: null,
    recipients: [
      { id: `0x${hex(SPLIT)}-0x${hex(USER)}-0`, ownership: '800000', idx: '0' },
      {
        id: `0x${hex(SPLIT)}-0x${hex(OTHER)}-1`,
        ownership: '200000',
        idx: '1',
      },
    ],
  })
  // `controller { id }` did not cost a read of the controller's account.
  assert.deepEqual(requested, [`100/a/${hex(SPLIT)}`])
})

test('a user: balances by kind, negative amounts, related splits', async () => {
  const data = await ask(
    `{ account(id: "0x${hex(USER)}", chainId: "100") {
         __typename
         internalBalances { id amount }
         ... on User { withdrawals { id amount } }
       }
       relatedAccounts(id: "0x${hex(USER)}", chainId: "100") {
         upstreamSplits { id type } controllingSplits { id } upstreamWaterfalls { id }
       } }`,
  )
  assert.equal(data.account.__typename, 'User')
  assert.deepEqual(data.account.internalBalances, [
    { id: `ib-0x${hex(USER)}-0x${hex(0)}`, amount: '400' },
  ])
  assert.deepEqual(data.account.withdrawals, [
    { id: `w-0x${hex(USER)}-0x${hex(0)}`, amount: '-7' },
  ])
  assert.deepEqual(data.relatedAccounts, {
    upstreamSplits: [{ id: `0x${hex(SPLIT)}`, type: 'split' }],
    controllingSplits: [],
    upstreamWaterfalls: [],
  })
})

test('events carry what derives from them and what they derive from', async () => {
  const splitEvents = await ask(
    `{ account(id: "0x${hex(SPLIT)}", chainId: "100") { accountEvents(first: 10) {
         __typename id timestamp logIndex
         ... on DistributionEvent {
           amount transaction { id }
           receiveDistributionEvents { id amount account { id } }
           distributeDistributionEvent { id }
         }
       } } }`,
  )
  const id = `de-0x${'0'.repeat(62)}07-3`
  assert.deepEqual(splitEvents.account.accountEvents, [
    {
      __typename: 'DistributionEvent',
      id,
      timestamp: 1000,
      logIndex: 3,
      amount: '500',
      transaction: { id: `0x${'0'.repeat(62)}07` },
      receiveDistributionEvents: [
        {
          id: `rec-${id}-0x${hex(USER)}`,
          amount: '400',
          account: { id: `0x${hex(USER)}` },
        },
        {
          id: `rec-${id}-0x${hex(OTHER)}`,
          amount: '100',
          account: { id: `0x${hex(OTHER)}` },
        },
      ],
      distributeDistributionEvent: null,
    },
  ])

  clearCache()
  requested.length = 0
  const userEvents = await ask(
    `{ account(id: "0x${hex(USER)}", chainId: "100") { accountEvents(first: 1) {
         __typename id
         ... on ReceiveDistributionEvent {
           amount distributionEvent { id amount account { id } transaction { id } }
         }
       } } }`,
  )
  assert.deepEqual(userEvents.account.accountEvents, [
    {
      __typename: 'ReceiveDistributionEvent',
      id: `rec-${id}-0x${hex(USER)}`,
      amount: '400',
      distributionEvent: {
        id,
        amount: '500',
        account: { id: `0x${hex(SPLIT)}` },
        transaction: { id: `0x${'0'.repeat(62)}07` },
      },
    },
  ])
  // One event was asked for: the sealed chunk was not read.
  assert.deepEqual(requested, [`100/a/${hex(USER)}`])
})

test('the activity feed merges accounts and pages by time and log index', async () => {
  const feed = (variables: object) =>
    ask(
      `query ($accountFilters: [AccountInput!], $first: Int!, $latestTimestamp: Int, $latestLogIndex: Int, $accountTypeFilters: [AccountType!]) {
         accountEvents(accountFilters: $accountFilters, first: $first, latestTimestamp: $latestTimestamp,
                       latestLogIndex: $latestLogIndex, accountTypeFilters: $accountTypeFilters) { __typename timestamp logIndex }
       }`,
      variables,
    )
  const accountFilters = [SPLIT, USER, 0xee].map((last) => ({
    id: `0x${hex(last)}`,
    chainId: '100',
  }))

  const all = await feed({ accountFilters, first: 10 })
  assert.deepEqual(
    all.accountEvents.map((e: { __typename: string }) => e.__typename).sort(),
    ['DistributionEvent', 'ReceiveDistributionEvent', 'RecipientAddedEvent'],
  )
  assert.equal(all.accountEvents[2].__typename, 'RecipientAddedEvent')

  const older = await feed({
    accountFilters,
    first: 10,
    latestTimestamp: 1000,
    latestLogIndex: 3,
  })
  assert.deepEqual(older.accountEvents, [
    { __typename: 'RecipientAddedEvent', timestamp: 900, logIndex: 1 },
  ])

  const splitsOnly = await feed({
    accountFilters,
    first: 10,
    accountTypeFilters: ['split'],
  })
  assert.deepEqual(
    splitsOnly.accountEvents.map((e: { __typename: string }) => e.__typename),
    ['DistributionEvent'],
  )
})

// The dashboard's hook passes every variable it has a name for, set or not.
// A variable that is present but undefined must mean "not set", as it does
// when the request goes through JSON to a server.
test('variables that are present but undefined count as not set', async () => {
  const result = await run(
    parse(
      `query ($accountFilters: [AccountInput!], $chainIdFilters: [String!], $accountTypeFilters: [AccountType!],
              $upstreamAccountFilters: [AccountInput!], $first: Int!, $latestTimestamp: Int, $latestLogIndex: Int) {
         accountEvents(accountFilters: $accountFilters, chainIdFilters: $chainIdFilters,
                       accountTypeFilters: $accountTypeFilters, upstreamAccountFilters: $upstreamAccountFilters,
                       latestTimestamp: $latestTimestamp, latestLogIndex: $latestLogIndex, first: $first) { id }
       }`,
    ),
    {
      accountFilters: [{ id: `0x${hex(USER)}`, chainId: '100' }],
      chainIdFilters: [],
      accountTypeFilters: [],
      upstreamAccountFilters: [],
      latestTimestamp: undefined,
      latestLogIndex: undefined,
      first: 40,
    },
  )
  assert.equal(result.errors, undefined)
  const events = (result.data as { accountEvents: unknown[] }).accountEvents
  assert.equal(events.length, 2)
})

test('an address without an object is no account, also behind a 403', async () => {
  const data = await ask(
    `{ account(id: "0x${hex(0xee)}", chainId: "100") { id }
       split(id: "0x${hex(USER)}", chainId: "100") { id }
       accounts(accounts: [{ id: "0x${hex(0xee)}", chainId: "100" }, { id: "0x${hex(USER)}", chainId: "100" }]) { id } }`,
  )
  assert.deepEqual(data, {
    account: null,
    // A user is not a split: the lookup by id is not answered from the id.
    split: null,
    accounts: [null, { id: `0x${hex(USER)}` }],
  })
})

test('the snapshot query answers from manifest and cursor', async () => {
  const data = await ask(
    '{ snapshot { chainId latestBlock latestTimestamp frozen } }',
  )
  assert.deepEqual(data.snapshot, [
    {
      chainId: '100',
      latestBlock: 77,
      // The time of the block, not the later time the cursor was written.
      latestTimestamp: 1797363155,
      frozen: true,
    },
  ])
})

test('a cursor without a block time gives no time, not the time it was written', async () => {
  const objects = await store()
  objects.set(
    '100/cursor',
    new TextEncoder().encode(
      '{"block":77,"batch":3,"time":"2026-12-21T17:25:00Z","frozen":false}',
    ),
  )
  serveObjects(objects, 403)
  const data = await ask('{ snapshot { latestBlock latestTimestamp } }')
  assert.deepEqual(data.snapshot, [{ latestBlock: 77, latestTimestamp: 0 }])
})

test('queries the store cannot answer say so', async () => {
  const messages = async (query: string) =>
    (await run(parse(query))).errors?.map((error) => error.message)
  assert.match(
    (await messages('{ splits(filter: { chainId: "100" }) { id } }'))![0],
    /not supported/,
  )
  assert.match(
    (await messages('{ accounts(filter: { chainId: "100" }) { id } }'))![0],
    /not supported/,
  )
  // The feed over all contracts is answered from the per-chain feed
  // objects; a store without any gives an empty feed, not an error.
  assert.deepEqual(
    JSON.parse(
      JSON.stringify(
        (await run(parse('{ accountEvents(first: 5) { id } }'))).data,
      ),
    ),
    { accountEvents: [] },
  )
})

// The client's documents must be valid against the schema: a field added
// here with a type that differs from the same-named field of another event
// type makes the whole activity query invalid, and the page shows nothing.
test("the client's documents are valid against the schema", async () => {
  const literals = new Map<string, string>()
  readdirSync('src/subgraph')
    .filter((file) => file.endsWith('.ts'))
    .forEach((file) => {
      const source = readFileSync(`src/subgraph/${file}`, 'utf8')
      for (const match of source.matchAll(/const (\w+) = gql`([\s\S]*?)`/g)) {
        literals.set(match[1], match[2])
      }
    })
  const expand = (name: string): string =>
    literals.get(name)!.replace(/\$\{(\w+)\}/g, (_, inner) => expand(inner))

  const queries = [...literals.keys()].filter(
    (name) => name.endsWith('_QUERY') || name.endsWith('_QUERY_V2'),
  )
  assert.ok(queries.length >= 9)
  for (const name of queries) {
    const document = parse(expand(name))
    const seen = new Set<string>()
    const deduped = {
      ...document,
      definitions: document.definitions.filter((definition) => {
        if (definition.kind !== 'FragmentDefinition') return true
        if (seen.has(definition.name.value)) return false
        seen.add(definition.name.value)
        return true
      }),
    }
    // Missing variables fail later than validation, which is what is tested.
    const result = await run(deduped, {})
    const invalid = (result.errors ?? []).filter(
      (error) => !/Variable "\$\w+" of required type/.test(error.message),
    )
    assert.deepEqual(
      invalid.map((error) => error.message),
      [],
      name,
    )
  }
})
