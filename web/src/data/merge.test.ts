import assert from 'node:assert/strict'
import { test } from 'node:test'

import { ContinuedPager, MergedPager } from '~/data/merge'
import { PagedSource } from '~/data/paging'

const list = (
  first: number[],
  files: number[][],
  requested: string[],
  name: string,
): PagedSource<number> => ({
  total: 0,
  first,
  pages: files.length,
  layout: 'older',
  loadPage: async (n) => {
    requested.push(`${name}${n}`)
    return files[n]
  },
})

test('lists are merged newest first and files are read only when needed', async () => {
  const requested: string[] = []
  const merged = new MergedPager(
    [
      list([90, 70], [[10], [50, 30]], requested, 'a'),
      list([80, 60, 40], [], requested, 'b'),
    ],
    (a, b) => b - a,
  )
  const first = await merged.next(3)
  assert.deepEqual(first.rows, [90, 80, 70])
  assert.deepEqual(requested, [])
  assert.equal(first.hasMore, true)

  // List a is used up: its next file may hold rows newer than 60.
  const second = await merged.next(3)
  assert.deepEqual(second.rows, [60, 50, 40])
  assert.deepEqual(requested, ['a1'])

  const rest = await merged.next(10)
  assert.deepEqual(rest.rows, [30, 10])
  assert.equal(rest.hasMore, false)
  assert.deepEqual(requested, ['a1', 'a0'])
})

test('older rows are asked for when the rows at hand are used up', async () => {
  const requested: string[] = []
  let asked = 0
  const list_ = new ContinuedPager([90, 80, 70], async () => {
    asked++
    return new MergedPager(
      [list([60, 50], [[40]], requested, 'a')],
      (a, b) => b - a,
    )
  })
  assert.deepEqual(await list_.next(2), { rows: [90, 80], hasMore: true })
  assert.equal(asked, 0)
  // The last row at hand and the first older ones.
  assert.deepEqual((await list_.next(2)).rows, [70, 60])
  assert.deepEqual((await list_.next(5)).rows, [50, 40])
  assert.deepEqual(await list_.next(5), { rows: [], hasMore: false })
  assert.deepEqual([asked, requested], [1, ['a0']])
})
