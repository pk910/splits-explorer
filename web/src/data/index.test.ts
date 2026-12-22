import assert from 'node:assert/strict'
import { test } from 'node:test'

import {
  loadAccountView,
  loadAllMembers,
  loadFeed,
  loadFullAccount,
  loadStatus,
} from '~/data'
import { knownToken } from '~/data/convert'
import { KIND, decodeFile } from '~/data/file'
import { Pager } from '~/data/paging'
import {
  AccountType,
  Direction,
  EventKind,
  Role,
  Variant,
} from '~/data/records/splits/v1/files_pb'
import {
  address,
  addressText,
  amount,
  encodeFile,
  serveFiles,
} from '~/data/testing'
import { ISplit, IUser } from '~/types'

const SPLIT = addressText(0xaa)
const USDC = { address: address(0x01), symbol: 'USDC', decimals: 6 }
const DAI = { address: address(0x02), symbol: 'DAI', decimals: 18 }

const line = (seq: number, kind: EventKind, more = {}) => ({
  seq: BigInt(seq),
  kind,
  block: BigInt(100 + seq),
  timestamp: BigInt(1_700_000_000 + seq),
  txHash: new Uint8Array(32).fill(seq),
  logIndex: seq,
  ...more,
})

const splitFiles = () => ({
  [`1/a/${'aa'.repeat(20)}`]: encodeFile(KIND.head, {
    account: { type: AccountType.SPLIT, createdBlock: 100n },
    contract: {
      case: 'split',
      value: {
        controller: address(0xc0),
        distributorFee: amount(10_000n),
        direction: Direction.PUSH,
        totalAllocation: amount(1_000_000n),
      },
    },
    tokens: [USDC],
    totals: {
      count: 2,
      pages: 1,
      rows: [{ token: 0, distributed: amount(900n) }],
    },
    members: {
      count: 3,
      entries: 4,
      pages: 1,
      rows: [
        {
          address: address(0x11),
          type: AccountType.USER,
          share: amount(600_000n),
          index: 1,
          earned: [{ token: 0, amount: amount(540n) }],
        },
        { address: address(0x12), share: amount(300_000n), index: 0 },
      ],
    },
    activity: {
      next: 4n,
      chunks: 1,
      lines: [
        line(3, EventKind.DISTRIBUTION, {
          detail: true,
          party: address(0xd1),
          amounts: [
            { token: 0, amount: amount(1000n) },
            { token: 0, amount: amount(10n) },
          ],
          count: 3,
        }),
        line(2, EventKind.DISTRIBUTOR_FEE_UPDATED),
      ],
    },
  }),
  [`1/a/${'aa'.repeat(20)}/m/0`]: encodeFile(KIND.membersPage, {
    tokens: [DAI, USDC],
    rows: [
      {
        address: address(0x11),
        share: amount(600_000n),
        index: 1,
        earned: [
          { token: 1, amount: amount(540n) },
          { token: 0, amount: amount(7n) },
        ],
      },
      { address: address(0x12), share: amount(300_000n), index: 0 },
      { address: address(0x13), share: amount(100_000n), index: 2 },
      {
        address: address(0x14),
        former: true,
        earned: [{ token: 0, amount: amount(5n) }],
      },
    ],
  }),
  [`1/a/${'aa'.repeat(20)}/t/0`]: encodeFile(KIND.totalsPage, {
    tokens: [USDC, DAI],
    rows: [
      { token: 0, distributed: amount(900n) },
      { token: 1, distributed: amount(12n) },
    ],
  }),
  [`1/a/${'aa'.repeat(20)}/e/0`]: encodeFile(KIND.activityChunk, {
    tokens: [],
    lines: [
      line(1, EventKind.CONTROL_TRANSFER, {
        variant: Variant.TRANSFER,
        oldValue: address(0xc1),
        newValue: address(0xc0),
      }),
      line(0, EventKind.SPLIT_SET, { variant: Variant.CREATED, detail: true }),
    ],
  }),
  [`1/a/${'aa'.repeat(20)}/d/3`]: encodeFile(KIND.detail, {
    tokens: [],
    body: {
      case: 'distribution',
      value: {
        payments: [
          { recipient: address(0x11), amount: amount(594n) },
          { recipient: address(0x12), amount: amount(297n) },
          { recipient: address(0x13), amount: amount(99n) },
        ],
      },
    },
  }),
})

test('a file of another kind or version is refused', async () => {
  const file = encodeFile(KIND.detail, { tokens: [] })
  await assert.rejects(decodeFile(file, KIND.head), /kind 4, expected 1/)
  const other = Uint8Array.from(file)
  other[3] = 2
  await assert.rejects(decodeFile(other, KIND.detail), /version 2/)
  await assert.rejects(
    decodeFile(new TextEncoder().encode('<html>'), KIND.head),
    /not a file of the store/,
  )
})

test('a split is read with all its recipients and all its totals', async () => {
  const requested = serveFiles(splitFiles())
  const view = await loadAccountView(1, SPLIT)
  assert.deepEqual(requested.sort(), [
    `1/a/${'aa'.repeat(20)}`,
    `1/a/${'aa'.repeat(20)}/m/0`,
    `1/a/${'aa'.repeat(20)}/t/0`,
  ])
  assert.ok(view)

  const split = view.account as ISplit
  assert.equal(split.type, 'split')
  assert.equal(split.address.toLowerCase(), SPLIT)
  assert.equal(split.controller.toLowerCase(), addressText(0xc0))
  assert.equal(split.distributorFee, 10_000)
  assert.equal(split.totalOwnership, 1_000_000)
  assert.deepEqual(
    split.recipients.map((r) => [r.ownership, r.index]),
    [
      [600_000, 1],
      [300_000, 0],
      [100_000, 2],
    ],
  )
  assert.deepEqual(Object.values(split.distributions).sort(), [12n, 900n])
  // What recipients earned, in every token; a former recipient included.
  assert.deepEqual(
    Object.values(split.recipientEarnings ?? {}).map((earned) =>
      Object.values(earned),
    ),
    [[540n, 7n], [5n]],
  )
  // The newest line's block and time.
  assert.equal(split.latestBlock, 103)
  assert.equal(split.latestActivity, 1_700_000_003)
  // The file named its token.
  assert.deepEqual(knownToken(1, addressText(0x01)), {
    symbol: 'USDC',
    decimals: 6,
  })
})

test('the lists of a view hold every member and total', async () => {
  serveFiles(splitFiles())
  const view = await loadAccountView(1, SPLIT, true)
  assert.ok(view)

  const members = (await new Pager(view.members).loadAll()).rows
  assert.deepEqual(
    members.map((m) => [Number(m.allocation), m.former]),
    [
      [600_000, false],
      [300_000, false],
      [100_000, false],
      [0, true],
    ],
  )
  // Each page has its own token table.
  assert.deepEqual(
    Object.entries(members[0].earned).map(([token, earned]) => [
      token.toLowerCase(),
      earned,
    ]),
    [
      [addressText(0x01), 540n],
      [addressText(0x02), 7n],
    ],
  )
  assert.equal((await loadAllMembers({ address: SPLIT, chainId: 1 })).length, 4)

  const totals = (await new Pager(view.totals).loadAll()).rows
  assert.deepEqual(
    totals.map((t) => t.distributed),
    [900n, 12n],
  )
})

test('activity: summary lines, older lines from chunks, detail on demand', async () => {
  const requested = serveFiles(splitFiles())
  const view = await loadAccountView(1, SPLIT, true)
  assert.ok(view)
  requested.length = 0

  // The fee update is a kind the lists do not show.
  const pager = new Pager(view.activity)
  assert.deepEqual(
    pager.state.rows.map((l) => [l.seq, l.event.type, l.hasDetail, l.count]),
    [[3, 'DistributionEvent', true, 3]],
  )
  const distribution = pager.state.rows[0]
  assert.ok(distribution.event.type === 'DistributionEvent')
  assert.equal(distribution.event.amount, 1000n)
  assert.deepEqual(distribution.event.receiveDistributions, [])
  assert.deepEqual(requested, [])

  const all = await pager.loadMore()
  assert.deepEqual(requested, [`1/a/${'aa'.repeat(20)}/e/0`])
  assert.deepEqual(
    all.rows.map((l) => [l.seq, l.event.type]),
    [
      [3, 'DistributionEvent'],
      [1, 'ControlTransferEvent'],
      [0, 'CreateSplitEvent'],
    ],
  )
  assert.equal(all.hasMore, false)

  const detailed = await view.loadDetail(distribution)
  assert.deepEqual(requested.slice(1), [`1/a/${'aa'.repeat(20)}/d/3`])
  assert.ok(detailed.event.type === 'DistributionEvent')
  assert.deepEqual(
    detailed.event.receiveDistributions.map((r) => r.amount),
    [594n, 297n, 99n],
  )
  // The line itself carries the distributor's fee.
  assert.equal(distribution.event.distributeDistribution?.amount, 10n)
  assert.equal(detailed.event.distributeDistribution?.amount, 10n)
  assert.equal(
    detailed.event.distributeDistribution?.address.toLowerCase(),
    addressText(0xd1),
  )
})

test('a user: related contracts come from its own roles, older ones included', async () => {
  const user = addressText(0xbb)
  const requested = serveFiles({
    [`10/a/${'bb'.repeat(20)}`]: encodeFile(KIND.head, {
      account: { type: AccountType.USER },
      tokens: [USDC],
      totals: {
        count: 1,
        rows: [
          { token: 0, withdrawn: amount(5n), warehouseBalance: amount(2n) },
        ],
      },
      relations: {
        count: 3,
        chunks: 1,
        rows: [
          {
            contract: address(0xaa),
            contractType: AccountType.SPLIT_V2,
            role: Role.RECIPIENT,
            share: amount(25n),
            shareTotal: amount(100n),
            sinceBlock: 900n,
          },
          {
            contract: address(0xab),
            contractType: AccountType.SWAPPER,
            role: Role.OWNER,
            sinceBlock: 800n,
            ended: true,
          },
        ],
      },
    }),
    [`10/a/${'bb'.repeat(20)}/r/0`]: encodeFile(KIND.relationsChunk, {
      rows: [
        {
          contract: address(0xac),
          contractType: AccountType.SPLIT,
          role: Role.CONTROLLER,
          sinceBlock: 700n,
        },
      ],
    }),
  })
  const full = await loadFullAccount(user, 10)
  // The older roles are read with the address's file.
  assert.deepEqual(requested, [
    `10/a/${'bb'.repeat(20)}`,
    `10/a/${'bb'.repeat(20)}/r/0`,
  ])
  assert.equal(full.controllingSplits?.length, 1)
  const account = full.account as IUser
  assert.equal(account.type, 'user')
  assert.equal(Object.values(account.withdrawn)[0], 5n)
  // One unit of a held balance stays behind in the contract.
  assert.equal(Object.values(account.warehouseBalances)[0], 1n)

  assert.equal(full.upstreamSplits?.length, 1)
  const split = full.upstreamSplits?.[0]
  assert.equal(split?.type, 'splitV2')
  assert.equal(split?.isPartial, true)
  assert.equal(split?.totalOwnership, 100)
  assert.deepEqual(split?.recipients, [
    { address: account.address, ownership: 25 },
  ])
  assert.equal(split?.latestBlock, 900)
  assert.equal(split?.balanceTokens?.length, 1)
  // A role that ended is not listed.
  assert.deepEqual(full.ownedSwappers, [])
  assert.deepEqual(account.upstreamSplits, [split?.address])
})

test('an address the store has nothing about', async () => {
  serveFiles({})
  assert.equal(await loadAccountView(1, addressText(0x77)), undefined)
  assert.deepEqual(await loadFullAccount(addressText(0x77), 1), {})
})

test('the status file says how far each chain was read', async () => {
  serveFiles({
    status: JSON.stringify({
      version: 1,
      chains: [
        {
          id: 1,
          name: 'mainnet',
          block: 123,
          blockTime: 1_700_000_000,
          commitTime: 1_700_000_050,
          frozen: false,
        },
      ],
    }),
  })
  assert.deepEqual(await loadStatus(), [
    {
      chainId: 1,
      name: 'mainnet',
      block: 123,
      blockTime: 1_700_000_000,
      updated: 1_700_000_050,
      frozen: false,
    },
  ])
})

test('feeds: all chains at once, or one chain with its older lines', async () => {
  const feedLine = (chain: bigint, seq: number) => ({
    chain,
    contract: address(0xaa),
    contractType: AccountType.WATERFALL,
    line: line(seq, EventKind.WATERFALL_FUNDS, {
      amounts: [{ token: 0, amount: amount(9n) }],
    }),
  })
  const requested = serveFiles({
    feed: encodeFile(KIND.feed, {
      tokens: [USDC],
      lines: [feedLine(8453n, 5), feedLine(1n, 4)],
    }),
    '1/feed': encodeFile(KIND.feed, {
      tokens: [USDC],
      chunks: 1,
      lines: [feedLine(0n, 4)],
    }),
    '1/feed/0': encodeFile(KIND.feedChunk, {
      tokens: [USDC],
      lines: [feedLine(0n, 2)],
    }),
  })

  const all = await loadFeed()
  assert.deepEqual(
    all.first.map((l) => [l.event.chainId, l.seq, l.contractType]),
    [
      [8453, 5, 'waterfall'],
      [1, 4, 'waterfall'],
    ],
  )
  assert.equal(all.pages, 0)
  assert.equal(all.first[0].event.account, all.first[0].contract)

  const one = new Pager(await loadFeed(1))
  assert.deepEqual(
    (await one.loadAll()).rows.map((l) => [l.event.chainId, l.seq]),
    [
      [1, 4],
      [1, 2],
    ],
  )
  assert.deepEqual(requested, ['feed', '1/feed', '1/feed/0'])
})

test('a detail kept as a part of a pack of details', async () => {
  // Another event's detail first: the parts stand back to back behind the
  // pack's own four bytes.
  const other = encodeFile(KIND.detail, { tokens: [] })
  const created = encodeFile(KIND.detail, {
    tokens: [],
    body: {
      case: 'splitChange',
      value: {
        added: [
          { address: address(0x11), share: amount(600_000n) },
          { address: address(0x12), share: amount(400_000n) },
        ],
      },
    },
  })
  const pack = Uint8Array.from([0x53, 0x58, 10, 1, ...other, ...created])
  const at = {
    batch: 7n,
    pack: 1,
    offset: 4 + other.length,
    length: created.length,
  }

  const requested = serveFiles({
    ...splitFiles(),
    [`1/a/${'aa'.repeat(20)}/e/0`]: encodeFile(KIND.activityChunk, {
      tokens: [],
      lines: [
        line(0, EventKind.SPLIT_SET, {
          variant: Variant.CREATED,
          detailAt: at,
          count: 2,
        }),
      ],
    }),
    '1/p/7/1': pack,
  })
  const view = await loadAccountView(1, SPLIT, true)
  assert.ok(view)
  const pager = new Pager(view.activity)
  const { rows } = await pager.loadMore()
  const creation = rows[rows.length - 1]
  assert.deepEqual(
    [creation.seq, creation.event.type, creation.hasDetail],
    [0, 'CreateSplitEvent', true],
  )
  requested.length = 0

  const detailed = await view.loadDetail(creation)
  assert.deepEqual(requested, [`1/p/7/1@${at.offset}+${at.length}`])
  assert.ok(detailed.event.type === 'CreateSplitEvent')
  assert.deepEqual(
    detailed.event.addedRecipients.map((a) => a.toLowerCase()),
    [addressText(0x11), addressText(0x12)],
  )
  // A second opening asks for nothing.
  await view.loadDetail(creation)
  assert.equal(requested.length, 1)
})
