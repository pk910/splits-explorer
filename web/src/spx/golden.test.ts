// The reader against the golden files of the Go side (indexer/testdata/golden
// in the repository): real objects of the imported snapshot, each with the
// JSON that `splits-indexer inspect` prints for it. What the Go reference
// implementation folds out of an object, this reader must fold out too.
import { create, toJson } from '@bufbuild/protobuf'
import { parse } from 'graphql'
import assert from 'node:assert/strict'
import { existsSync, readFileSync, readdirSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { beforeEach, test } from 'node:test'

import { run } from '~/gql/execute'
import {
  loadAccount,
  loadCursor,
  loadManifest,
  loadTokens,
} from '~/spx/account'
import { feedEventId, loadFeed } from '~/spx/feed'
import { clearCache } from '~/spx/fetch'
import {
  EventSchema,
  RelationSchema,
  StateRecordSchema,
} from '~/spx/records/spx/v1/records_pb'
import { accountTypeName, address } from '~/spx/rows'

import type { JsonValue } from '@bufbuild/protobuf'
import type { State } from '~/spx/account'

const golden = resolve(process.cwd(), '../indexer/testdata/golden/v1')

type Inspect = {
  state: { [recordCase: string]: JsonValue }[]
  relations: JsonValue[]
  eventCount: number
  eventChunks: number
  events: JsonValue[]
}

// Serves the golden directory as a store: the object with key K is the file
// K.spx or K.json. A missing key answers 403, as the real store does.
let requested: string[] = []
const serveGolden = () => {
  requested = []
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const key = String(input).replace(/^\/v1\//, '')
    requested.push(key)
    const file = ['.spx', '.json']
      .map((suffix) => join(golden, key + suffix))
      .find((path) => existsSync(path))
    return file
      ? new Response(readFileSync(file) as BodyInit, { status: 200 })
      : new Response('', { status: 403 })
  }) as typeof fetch
}

const accounts = readdirSync(golden)
  .filter((chain) => /^\d+$/.test(chain))
  .flatMap((chain) =>
    readdirSync(join(golden, chain, 'a'))
      .filter((file) => file.endsWith('.inspect.json'))
      .map((file) => ({
        chainId: Number(chain),
        address: file.replace('.inspect.json', ''),
        inspect: JSON.parse(
          readFileSync(join(golden, chain, 'a', file), 'utf8'),
        ) as Inspect,
      })),
  )

const canonical = (values: JsonValue[]): string[] =>
  values.map((value) => JSON.stringify(value)).sort()

// The folded state as the records `inspect` prints, in no particular order.
const stateRecords = (state: State): JsonValue[] => {
  const { amounts, recipientAmounts, ...single } = state
  const records = [
    ...Object.entries(single).map(([recordCase, value]) => ({
      case: recordCase,
      value,
    })),
    ...amounts.map((value) => ({ case: 'tokenAmount', value })),
    ...recipientAmounts.map((value) => ({ case: 'recipientAmount', value })),
  ]
  return records.map((record) =>
    toJson(
      StateRecordSchema,
      create(StateRecordSchema, { record: record as never }),
    ),
  )
}

beforeEach(() => {
  clearCache()
  serveGolden()
})

// Twelve accounts chosen for what they cover, and the five contracts the
// newest entries of Optimism's feed point to.
test('the golden directory has its seventeen accounts', () => {
  assert.equal(accounts.length, 17)
})

accounts.forEach(({ chainId, address, inspect }) => {
  test(`golden ${chainId}/${address}: state, relations and events as the Go reader`, async () => {
    const account = await loadAccount(chainId, address)
    assert.ok(account)

    assert.deepEqual(
      canonical(stateRecords(account.state)),
      canonical(inspect.state ?? []),
    )

    const relations = await account.relations(
      () => true,
      () => false,
    )
    assert.deepEqual(
      canonical(relations.map((relation) => toJson(RelationSchema, relation))),
      canonical(inspect.relations ?? []),
    )

    assert.equal(account.eventCount, inspect.eventCount ?? 0)
    assert.equal(account.eventChunkCount, inspect.eventChunks ?? 0)

    // Newest first, across the head and as many sealed chunks as it takes.
    const expected = inspect.events ?? []
    const events = await account.events(expected.length)
    assert.equal(events.length, expected.length)
    events.forEach((event, i) =>
      assert.deepEqual(toJson(EventSchema, event), expected[i], `event ${i}`),
    )
  })
})

test('golden: sealed chunks are read only as far as the events asked for', async () => {
  const zero = '0'.repeat(40)
  const account = await loadAccount(1, zero)
  assert.ok(account)
  // The large state object is part of loading the account.
  assert.deepEqual(requested, [`1/a/${zero}`, `1/a/${zero}/s/000000`])

  const inHead = account.eventCount - 8000
  await account.events(inHead)
  assert.equal(requested.length, 2)
  await account.events(inHead + 1)
  assert.deepEqual(requested.slice(2), [`1/a/${zero}/e/000007`])
})

test('golden: manifest, cursors and token registries', async () => {
  const manifest = await loadManifest()
  assert.equal(manifest?.formatVersion, 1)
  assert.ok(manifest?.chains.some((chain) => chain.id === 1))

  const cursor = await loadCursor(10)
  assert.ok(cursor && cursor.block > 0 && typeof cursor.frozen === 'boolean')

  for (const chainId of [1, 10, 100, 8453]) {
    const tokens = await loadTokens(chainId)
    assert.ok(tokens.size > 0, `tokens of chain ${chainId}`)
    tokens.forEach((token, key) => assert.equal(key.length, 40))
  }
})

// The activity feed of Optimism: a head and four sealed chunks, 5,000
// entries, with the newest 1,200 as `inspect` printed them.
type FeedInspect = {
  entries: number
  sealedChunks: number
  newest: {
    contract: string
    accountType: string
    eventId: string
    timestamp: number
    logIndex: number
  }[]
}
const readFeedInspect = (chainId: number): FeedInspect =>
  JSON.parse(
    readFileSync(join(golden, String(chainId), 'feed.inspect.json'), 'utf8'),
  ) as FeedInspect

test('golden: the feed is read newest first, across head and sealed chunks', async () => {
  const inspect = readFeedInspect(10)
  const feed = await loadFeed(10)
  assert.ok(feed)
  assert.equal(feed.entryCount, inspect.entries)
  assert.equal(feed.chunkCount, inspect.sealedChunks)
  assert.deepEqual(requested, ['10/feed'])

  const entries = []
  for await (const entry of feed.newestFirst()) {
    entries.push({
      contract: address(entry.contract),
      accountType: accountTypeName(entry.accountType),
      eventId: feedEventId(entry),
      timestamp: Number(entry.timestamp),
      logIndex: Number(entry.logIndex),
    })
    if (entries.length === inspect.newest.length) break
  }
  assert.deepEqual(entries, inspect.newest)
  // 1,200 entries reach into the newest sealed chunk and no further.
  assert.deepEqual(requested, ['10/feed', '10/feed/000003'])

  let total = 0
  for await (const entry of feed.newestFirst()) total += entry ? 1 : 0
  assert.equal(total, inspect.entries)
})

test('golden: a feed without sealed chunks, and a chain without a feed', async () => {
  const inspect = readFeedInspect(100)
  const feed = await loadFeed(100)
  assert.equal(feed?.chunkCount, 0)
  assert.equal(feed?.entryCount, inspect.entries)
  assert.equal(await loadFeed(424242), null)
})

test('golden: the feed over all contracts resolves entries to their events', async () => {
  const inspect = readFeedInspect(10)
  const result = await run(
    parse(
      `{ accountEvents(chainIdFilters: ["10"], first: 5) {
           __typename id timestamp logIndex account { id type }
         } }`,
    ),
  )
  assert.equal(result.errors, undefined, JSON.stringify(result.errors))
  const events = (
    result.data as {
      accountEvents: {
        id: string
        timestamp: number
        logIndex: number
        account: { id: string; type: string }
      }[]
    }
  ).accountEvents
  assert.deepEqual(
    events.map((event) => ({
      contract: event.account.id,
      accountType: event.account.type,
      eventId: event.id,
      timestamp: event.timestamp,
      logIndex: event.logIndex,
    })),
    inspect.newest.slice(0, 5),
  )

  // The next page starts after the last event of this one.
  const last = events[4]
  const older = await run(
    parse(
      `query ($t: Int, $l: Int) { accountEvents(chainIdFilters: ["10"], first: 1,
           accountTypeFilters: [split], latestTimestamp: $t, latestLogIndex: $l) { id timestamp logIndex } }`,
    ),
    { t: last.timestamp, l: last.logIndex },
  )
  const next = (older.data as { accountEvents: unknown[] } | null)
    ?.accountEvents
  // Its contract's account file is not among the golden files, so the entry
  // cannot be resolved here; what matters is that the cut does not repeat
  // an event of the first page.
  assert.ok(Array.isArray(next))
  assert.ok(
    !(next as { id: string }[]).some((e) => events.some((x) => x.id === e.id)),
  )
})
