import assert from 'node:assert/strict'
import { test } from 'node:test'

import { loadAccountView } from '~/data'
import {
  EXPORT_PACE,
  loadChunkIndex,
  planExport,
  runExport,
} from '~/data/export'
import { KIND, StoreError, setFetcher } from '~/data/file'
import { AccountType, EventKind } from '~/data/records/splits/v1/files_pb'
import { address, addressText, amount, encodeFile } from '~/data/testing'
import { ActivityLine } from '~/data/types'

const SPLIT = addressText(0xaa)
const BASE = `1/a/${'aa'.repeat(20)}`
const DAY = 86_400
const T0 = 1_700_000_000

// Event `seq` happened on day `seq`.
const line = (seq: number, more = {}) => ({
  seq: BigInt(seq),
  kind: EventKind.DISTRIBUTION,
  block: BigInt(100 + seq),
  timestamp: BigInt(T0 + seq * DAY),
  txHash: new Uint8Array(32).fill(seq),
  logIndex: seq,
  amounts: [{ token: 0, amount: amount(1000n) }],
  ...more,
})

const detail = (paid: bigint) =>
  encodeFile(KIND.detail, {
    tokens: [],
    body: {
      case: 'distribution',
      value: { payments: [{ recipient: address(0x11), amount: amount(paid) }] },
    },
  })

// Events 0..11: 0-3 in chunk 0, 4-7 in chunk 1, 8-11 in the address's own
// file. 4 and 5 keep their details in one pack, 6 alone in another, 2 and
// 9 in files of their own.
const packA = Uint8Array.from([0x53, 0x58, 10, 1, ...detail(4n), ...detail(5n)])
const packB = Uint8Array.from([0x53, 0x58, 10, 1, ...detail(6n)])
const size = detail(4n).length
const files = (): { [key: string]: Uint8Array } => ({
  [BASE]: encodeFile(KIND.head, {
    account: { type: AccountType.SPLIT, createdBlock: 100n },
    contract: { case: 'split', value: {} },
    tokens: [{ address: address(0xd0), symbol: 'DAI', decimals: 18 }],
    activity: {
      next: 12n,
      chunks: 2,
      lines: [11, 10, 9, 8].map((seq) => line(seq, { detail: seq === 9 })),
    },
  }),
  [`${BASE}/ei`]: encodeFile(KIND.activityIndex, {
    chunks: [
      { firstSeq: 0n, firstTimestamp: BigInt(T0) },
      { firstSeq: 4n, firstTimestamp: BigInt(T0 + 4 * DAY) },
    ],
  }),
  [`${BASE}/e/0`]: encodeFile(KIND.activityChunk, {
    tokens: [{ address: address(0xd0), symbol: 'DAI', decimals: 18 }],
    lines: [3, 2, 1, 0].map((seq) => line(seq, { detail: seq === 2 })),
  }),
  [`${BASE}/e/1`]: encodeFile(KIND.activityChunk, {
    tokens: [{ address: address(0xd0), symbol: 'DAI', decimals: 18 }],
    lines: [
      line(7),
      line(6, { detailAt: { batch: 3n, pack: 1, offset: 4, length: size } }),
      line(5, {
        detailAt: { batch: 3n, pack: 0, offset: 4 + size, length: size },
      }),
      line(4, { detailAt: { batch: 3n, pack: 0, offset: 4, length: size } }),
    ],
  }),
  [`${BASE}/d/2`]: detail(2n),
  [`${BASE}/d/9`]: detail(9n),
  '1/p/3/0': packA,
  '1/p/3/1': packB,
})

// The store as a map, recording what is asked for; `fail` may refuse.
const serve = (
  fail?: (key: string, asked: number) => Error | undefined,
  store = files(),
) => {
  const requested: string[] = []
  const asked = new Map<string, number>()
  setFetcher(async (key, range) => {
    const name = range ? `${key}@${range.offset}+${range.length}` : key
    requested.push(name)
    asked.set(name, (asked.get(name) ?? 0) + 1)
    const error = fail?.(name, asked.get(name) ?? 0)
    if (error) throw error
    const file = store[key]
    if (!file) return null
    return range
      ? file.subarray(range.offset, range.offset + range.length)
      : file
  })
  return requested
}

const read = async (from: number, to: number) => {
  const view = await loadAccountView(1, SPLIT, true)
  assert.ok(view)
  const index = await loadChunkIndex(view.activity)
  const range = { from: T0 + from * DAY, to: T0 + to * DAY }
  const plan = planExport(view.activity, index, range)
  const lines: ActivityLine[] = []
  const progress: number[][] = []
  const run = (requested: string[]) => {
    requested.length = 0
    return runExport(view.activity, plan, range, {
      signal: new AbortController().signal,
      onLines: async (piece) => {
        lines.push(...piece)
      },
      onProgress: (p) => progress.push([p.filesDone, p.filesTotal, p.lines]),
    })
  }
  return { plan, lines, progress, run }
}

const paid = (lines: ActivityLine[]) =>
  lines.map((l) => [
    l.seq,
    l.event.type === 'DistributionEvent'
      ? l.event.receiveDistributions.map((r) => Number(r.amount))
      : [],
  ])

test('the plan comes from the index: which chunks, how many lines', async () => {
  serve()
  // Days 5 to 9: chunk 1 and the address's own file, not chunk 0.
  const { plan } = await read(5, 9)
  assert.deepEqual(plan.chunks, [1])
  assert.deepEqual(
    plan.headLines.map((l) => l.seq),
    [9, 8],
  )
  assert.equal(plan.lines, 2 + 4)
  assert.equal(plan.isExact, false)

  // A range no chunk reaches into is counted exactly; one before all
  // activity has nothing.
  const newest = await read(10, 20)
  assert.deepEqual([newest.plan.chunks, newest.plan.lines], [[], 2])
  assert.equal(newest.plan.isExact, true)
  const none = await read(-9, -1)
  assert.deepEqual(
    [none.plan.chunks, none.plan.lines, none.plan.files],
    [[], 0, 0],
  )
})

test('the plan counts the files the reading asks for', async () => {
  // The newest detail in a pack, every older one a file of its own, one
  // line in each chunk without a detail.
  const tokens = [{ address: address(0xd0), symbol: 'DAI', decimals: 18 }]
  const chunk = (seqs: number[], bare: number) =>
    encodeFile(KIND.activityChunk, {
      tokens,
      lines: seqs.map((seq) => line(seq, { detail: seq !== bare })),
    })
  const requested = serve(undefined, {
    ...files(),
    ...Object.fromEntries(
      [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10].map((seq) => [
        `${BASE}/d/${seq}`,
        detail(BigInt(seq)),
      ]),
    ),
    [BASE]: encodeFile(KIND.head, {
      account: { type: AccountType.SPLIT, createdBlock: 100n },
      contract: { case: 'split', value: {} },
      tokens,
      activity: {
        next: 12n,
        chunks: 2,
        lines: [
          line(11, {
            detailAt: { batch: 3n, pack: 1, offset: 4, length: size },
          }),
          ...[10, 9, 8].map((seq) => line(seq, { detail: true })),
        ],
      },
    }),
    [`${BASE}/e/0`]: chunk([3, 2, 1, 0], 1),
    [`${BASE}/e/1`]: chunk([7, 6, 5, 4], 6),
  })

  // Every day: the lines are counted, and no line takes more than the one
  // request the plan allows it.
  const all = await read(0, 20)
  assert.deepEqual([all.plan.lines, all.plan.isExact], [12, true])
  assert.deepEqual([all.plan.files, all.plan.filesAtMost], [14, 14])
  await all.run(requested)
  assert.equal(requested.length, 12)
  assert.deepEqual(all.progress.at(-1), [12, 12, 12])

  // A range that ends inside a chunk: the whole chunk is the most there
  // can be.
  const part = await read(5, 20)
  assert.deepEqual([part.plan.lines, part.plan.isExact], [8, false])
  assert.equal(part.plan.filesAtMost, 9)
  await part.run(requested)
  assert.equal(requested.length, 7)
})

test('the lines of the range, newest first, each pack asked once', async () => {
  const requested = serve()
  const { lines, progress, run } = await read(1, 9)
  await run(requested)
  assert.deepEqual(paid(lines), [
    [9, [9]],
    [8, []],
    [7, []],
    [6, [6]],
    [5, [5]],
    [4, [4]],
    [3, []],
    [2, [2]],
    [1, []],
  ])
  // One detail file, two chunks, of each pack the part from the first to
  // the last line wanted, one more detail file.
  assert.deepEqual(
    requested.slice().sort(),
    [
      `1/p/3/0@4+${2 * size}`,
      `1/p/3/1@4+${size}`,
      `${BASE}/d/2`,
      `${BASE}/d/9`,
      `${BASE}/e/0`,
      `${BASE}/e/1`,
    ].sort(),
  )
  assert.deepEqual(progress.at(-1), [6, 6, 9])
})

test('a refused request is tried again, then the reading stops', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'] })
  const settle = async (promise: Promise<unknown>) => {
    let isDone = false
    const result = promise.then(
      () => undefined,
      (error) => error as Error,
    )
    result.then(() => (isDone = true))
    while (!isDone) {
      t.mock.timers.tick(500)
      await new Promise((resolve) => setImmediate(resolve))
    }
    return result
  }

  // Refused twice, then served.
  let requested = serve((key, asked) =>
    key === `${BASE}/e/1` && asked <= 2
      ? new StoreError('busy', false, 429)
      : undefined,
  )
  const once = await read(5, 9)
  assert.equal(await settle(once.run(requested)), undefined)
  assert.equal(requested.filter((key) => key === `${BASE}/e/1`).length, 3)
  assert.equal(once.lines.length, 5)

  // Never served: as many tries as the pace allows, then the error.
  requested = serve((key) =>
    key === `${BASE}/e/1` ? new StoreError('down', false, 503) : undefined,
  )
  const never = await read(5, 9)
  const error = await settle(never.run(requested))
  assert.ok(error instanceof StoreError)
  assert.equal(
    requested.filter((key) => key === `${BASE}/e/1`).length,
    EXPORT_PACE.attempts,
  )

  // An answer that says the request itself is wrong is not tried again.
  requested = serve((key) =>
    key === `${BASE}/e/1` ? new StoreError('no', false, 400) : undefined,
  )
  const wrong = await read(5, 9)
  assert.ok((await settle(wrong.run(requested))) instanceof StoreError)
  assert.equal(requested.filter((key) => key === `${BASE}/e/1`).length, 1)
})

test('a reading that is called off asks for nothing more', async () => {
  const requested = serve()
  const view = await loadAccountView(1, SPLIT, true)
  assert.ok(view)
  const index = await loadChunkIndex(view.activity)
  const range = { from: T0, to: T0 + 20 * DAY }
  const plan = planExport(view.activity, index, range)
  const controller = new AbortController()
  requested.length = 0
  const run = runExport(view.activity, plan, range, {
    signal: controller.signal,
    // Called off when the first lines arrive.
    onLines: async () => controller.abort(),
    onProgress: () => undefined,
  })
  await assert.rejects(run)
  assert.deepEqual(requested, [`${BASE}/d/9`])
})
