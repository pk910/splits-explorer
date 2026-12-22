import assert from 'node:assert/strict'
import { test } from 'node:test'

import { blockTimeSeconds, describeAge, isStale } from '~/utils/indexedAge'

test('the age in minutes, hours, then days', () => {
  assert.equal(describeAge(0), 'less than a minute')
  assert.equal(describeAge(59), 'less than a minute')
  assert.equal(describeAge(60), '1 minute')
  assert.equal(describeAge(12 * 60 + 5), '12 minutes')
  assert.equal(describeAge(3600), '1 hour')
  assert.equal(describeAge(5 * 3600 + 10), '5 hours')
  assert.equal(describeAge(47 * 3600), '47 hours')
  assert.equal(describeAge(48 * 3600), '2 days')
  assert.equal(describeAge(6 * 86400 + 3600), '6 days')
})

test('data of the last hour needs no notice', () => {
  assert.equal(isStale(3600), false)
  assert.equal(isStale(3601), true)
})

test('reads a block time in any of its forms', () => {
  assert.equal(blockTimeSeconds(1797363155), 1797363155)
  assert.equal(blockTimeSeconds('1797363155'), 1797363155)
  assert.equal(blockTimeSeconds('2026-12-15T19:32:35Z'), 1797363155)
  assert.equal(blockTimeSeconds(undefined), undefined)
  assert.equal(blockTimeSeconds(''), undefined)
  assert.equal(blockTimeSeconds('soon'), undefined)
  assert.equal(blockTimeSeconds(0), undefined)
})
