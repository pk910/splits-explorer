import assert from 'node:assert/strict'
import { test } from 'node:test'

import { MergedPager } from '~/data/merge'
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
