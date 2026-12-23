import assert from 'node:assert/strict'
import { test } from 'node:test'

import { selectAllOf } from '~/utils/selectAll'

const row = (isSelected: boolean, isSelectable = true) => ({
  isSelected,
  isSelectable,
})

test('select all ticks what is not ticked, and unticks when all are', () => {
  assert.deepEqual(selectAllOf([row(false), row(false), row(false)]), {
    isOffered: true,
    state: 'none',
    toToggle: [0, 1, 2],
  })
  assert.deepEqual(selectAllOf([row(true), row(false), row(true)]), {
    isOffered: true,
    state: 'some',
    toToggle: [1],
  })
  assert.deepEqual(selectAllOf([row(true), row(true)]), {
    isOffered: true,
    state: 'all',
    toToggle: [0, 1],
  })
})

test('rows that cannot be ticked are left alone and do not count', () => {
  // The disabled row stays unticked, and all the others ticked is "all".
  assert.deepEqual(selectAllOf([row(true), row(false, false), row(true)]), {
    isOffered: true,
    state: 'all',
    toToggle: [0, 2],
  })
  assert.deepEqual(
    selectAllOf([row(false), row(false, false), row(false)]).toToggle,
    [0, 2],
  )
  // One row to tick is enough for "Select all"; none is not.
  assert.equal(selectAllOf([row(false), row(false, false)]).isOffered, true)
  assert.equal(selectAllOf([row(false, false)]).isOffered, false)
  assert.equal(selectAllOf([]).isOffered, false)
})
