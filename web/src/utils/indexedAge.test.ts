import assert from 'node:assert/strict'
import { test } from 'node:test'

import { blockTimeSeconds, describeAge } from '~/utils/indexedAge'

test('data of the last hour is not called old', () => {
  assert.equal(describeAge(0), undefined)
  assert.equal(describeAge(3600), undefined)
})

test('older data is described in hours, then in days', () => {
  assert.equal(describeAge(3601), '1 hour old')
  assert.equal(describeAge(5 * 3600 + 10), '5 hours old')
  assert.equal(describeAge(47 * 3600), '47 hours old')
  assert.equal(describeAge(48 * 3600), '2 days old')
  assert.equal(describeAge(6 * 86400 + 3600), '6 days old')
})

test('reads the block time of a cursor in any of its forms', () => {
  assert.equal(blockTimeSeconds(1797363155), 1797363155)
  assert.equal(blockTimeSeconds('1797363155'), 1797363155)
  assert.equal(blockTimeSeconds('2026-12-15T19:32:35Z'), 1797363155)
  assert.equal(blockTimeSeconds(undefined), undefined)
  assert.equal(blockTimeSeconds(''), undefined)
  assert.equal(blockTimeSeconds('soon'), undefined)
  assert.equal(blockTimeSeconds(0), undefined)
})
