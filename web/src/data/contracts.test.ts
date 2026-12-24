import { create } from '@bufbuild/protobuf'
import assert from 'node:assert/strict'
import { test } from 'node:test'

import {
  ContractListSource,
  ListedContract,
  contractsOf,
  openContractList,
} from '~/data/contracts'
import {
  AccountType,
  ContractPageSchema,
} from '~/data/records/splits/v1/files_pb'

const address = (n: number) =>
  Uint8Array.from({ length: 20 }, (_, i) => (i === 19 ? n : 0))

test('a contract is dated by where its block stands in its file', () => {
  const page = create(ContractPageSchema, {
    contracts: [
      { address: address(3), type: AccountType.SWAPPER, createdBlock: 200n },
      { address: address(2), type: AccountType.SPLIT_V2O1, createdBlock: 150n },
      // An oracle is no contract of a list.
      { address: address(9), type: AccountType.ORACLE, createdBlock: 120n },
      { address: address(1), type: AccountType.SPLIT, createdBlock: 100n },
    ],
    newestTime: 2_000n,
    oldestTime: 1_000n,
  })
  assert.deepEqual(contractsOf(10, page), [
    {
      chainId: 10,
      address: '0x0000000000000000000000000000000000000003',
      type: 'swapper',
      block: 200,
      created: 2_000,
    },
    {
      chainId: 10,
      address: '0x0000000000000000000000000000000000000002',
      type: 'splitV2o1',
      block: 150,
      created: 1_500,
    },
    {
      chainId: 10,
      address: '0x0000000000000000000000000000000000000001',
      type: 'split',
      block: 100,
      created: 1_000,
    },
  ])

  // One block for the whole file.
  const one = create(ContractPageSchema, {
    contracts: [
      { address: address(1), type: AccountType.SPLIT, createdBlock: 7n },
      { address: address(2), type: AccountType.SPLIT, createdBlock: 7n },
    ],
    newestTime: 500n,
    oldestTime: 500n,
  })
  assert.deepEqual(
    contractsOf(1, one).map(({ created }) => created),
    [500, 500],
  )

  // A chain without times: the block is all there is.
  const undated = create(ContractPageSchema, {
    contracts: [
      { address: address(1), type: AccountType.SPLIT, createdBlock: 7n },
    ],
  })
  assert.deepEqual(
    contractsOf(1, undated).map(({ block, created }) => [block, created]),
    [[7, undefined]],
  )
})

// A list of `count` contracts created `step` seconds apart, the newest at
// `newest`, in files of `pageSize`. Notes the files it is asked for.
const listOf = (
  chainId: number,
  count: number,
  newest: number,
  step: number,
  pageSize: number,
  read: string[],
) => {
  const all: ListedContract[] = Array.from({ length: count }, (_, n) => ({
    chainId,
    address: `0x${n.toString(16).padStart(40, '0')}`,
    type: n % 2 === 0 ? 'split' : 'swapper',
    block: n,
    created: newest - (count - 1 - n) * step,
  }))
  return {
    total: count,
    first: [],
    pages: Math.ceil(count / pageSize),
    layout: 'older' as const,
    loadPage: async (n: number) => {
      read.push(`${chainId}/${n}`)
      return all.slice(n * pageSize, (n + 1) * pageSize).reverse()
    },
  }
}

test('the lists of several chains read as one, newest first', async () => {
  const read: string[] = []
  const source: ContractListSource = async (chainId) =>
    chainId === 1
      ? listOf(1, 250, 10_000, 10, 100, read)
      : chainId === 10
        ? listOf(10, 30, 9_995, 100, 100, read)
        : undefined
  const list = await openContractList(source, [1, 10, 137], ['all'])
  assert.equal(list.total, 280)
  // Nothing but the indexes is read before rows are asked for.
  assert.deepEqual(read, [])

  const { rows, hasMore } = await list.pager.next(50)
  assert.equal(rows.length, 50)
  assert.equal(hasMore, true)
  assert.deepEqual(
    rows.slice(0, 3).map(({ chainId, created }) => [chainId, created]),
    [
      [1, 10_000],
      [10, 9_995],
      [1, 9_990],
    ],
  )
  for (let i = 1; i < rows.length; i++)
    assert.ok((rows[i - 1].created ?? 0) >= (rows[i].created ?? 0))
  // The newest file of each list, and no older one.
  assert.deepEqual(read.sort(), ['1/2', '10/0'])

  let count = rows.length
  for (;;) {
    const more = await list.pager.next(50)
    count += more.rows.length
    if (!more.hasMore) break
  }
  assert.equal(count, 280)
})

test('several lists of one chain read as one', async () => {
  const read: string[] = []
  const source: ContractListSource = async (chainId, series) =>
    series === 'splitV2'
      ? listOf(chainId, 5, 100, 10, 100, read)
      : series === 'splitV2o1'
        ? listOf(chainId, 5, 105, 10, 100, read)
        : undefined
  const list = await openContractList(
    source,
    [1],
    ['splitV2', 'splitV2o1', 'splitV2o2'],
  )
  assert.equal(list.total, 10)
  const { rows, hasMore } = await list.pager.next(50)
  assert.equal(hasMore, false)
  assert.deepEqual(
    rows.map(({ created }) => created),
    [105, 100, 95, 90, 85, 80, 75, 70, 65, 60],
  )
})

test('a chain without a list adds nothing', async () => {
  const list = await openContractList(async () => undefined, [1, 10], ['split'])
  assert.equal(list.total, 0)
  assert.deepEqual(await list.pager.next(50), { rows: [], hasMore: false })
})
