import assert from 'node:assert/strict'
import { test } from 'node:test'

import { PagedSource, Pager, unpaged } from '~/data/paging'

const source = (
  layout: PagedSource<number>['layout'],
  first: number[],
  files: number[][],
  requested: number[] = [],
): PagedSource<number> => ({
  total: 0,
  first,
  pages: files.length,
  layout,
  loadPage: async (n) => {
    requested.push(n)
    return files[n]
  },
})

test('activity: newest rows first, then the files from the highest number down', async () => {
  const requested: number[] = []
  // Events 0 to 9: the file of the address has 9, 8, 7; the files are
  // stored oldest first.
  const pager = new Pager(
    source(
      'older',
      [9, 8, 7],
      [
        [0, 1, 2],
        [3, 4, 5, 6],
      ],
      requested,
    ),
  )
  assert.deepEqual(pager.state.rows, [9, 8, 7])
  assert.equal(pager.state.hasMore, true)
  assert.deepEqual(requested, [])

  assert.deepEqual((await pager.loadMore()).rows, [9, 8, 7, 6, 5, 4, 3])
  assert.deepEqual(requested, [1])
  const end = await pager.loadMore()
  assert.deepEqual(end.rows, [9, 8, 7, 6, 5, 4, 3, 2, 1, 0])
  assert.equal(end.hasMore, false)

  await pager.loadMore()
  assert.deepEqual(requested, [1, 0])
})

test('members: the files hold all rows and replace the first ones', async () => {
  const pager = new Pager(
    source(
      'all',
      [50, 30],
      [
        [50, 30, 10],
        [6, 4],
      ],
    ),
  )
  assert.deepEqual((await pager.loadMore()).rows, [50, 30, 10])
  assert.deepEqual((await pager.loadMore()).rows, [50, 30, 10, 6, 4])
})

test('token totals: the files continue after the first rows', async () => {
  const pager = new Pager(source('rest', [1, 2], [[3, 4], [5]]))
  assert.deepEqual((await pager.loadMore()).rows, [1, 2, 3, 4])
})

test('show all loads every file once; concurrent calls share one load', async () => {
  const requested: number[] = []
  const pager = new Pager(source('rest', [1], [[2], [3], [4]], requested))
  const [a, b] = await Promise.all([pager.loadMore(), pager.loadMore()])
  assert.equal(a, b)
  assert.deepEqual(requested, [0])
  assert.deepEqual((await pager.loadAll()).rows, [1, 2, 3, 4])
  assert.deepEqual(requested, [0, 1, 2])
})

test('a list without further files', async () => {
  const pager = new Pager(unpaged(['a', 'b']))
  assert.equal(pager.state.hasMore, false)
  assert.deepEqual((await pager.loadMore()).rows, ['a', 'b'])
})

test('a failed load can be tried again', async () => {
  let fail = true
  const pager = new Pager<number>({
    total: 2,
    first: [1],
    pages: 1,
    layout: 'rest',
    loadPage: async () => {
      if (fail) throw new Error('offline')
      return [2]
    },
  })
  await assert.rejects(pager.loadMore(), /offline/)
  assert.equal(pager.state.hasMore, true)
  fail = false
  assert.deepEqual((await pager.loadMore()).rows, [1, 2])
})
