import assert from 'node:assert/strict'
import { test } from 'node:test'

import { ChainStatus } from '~/data/types'
import { indexerStateOf } from '~/utils/indexerState'

const NOW = 1_800_000_000
const MINUTE = 60

const chain = (
  chainId: number,
  dataAge: number,
  writtenAgo: number,
  frozen = false,
): ChainStatus => ({
  chainId,
  name: 'chain',
  block: 1,
  blockTime: NOW - dataAge,
  updated: NOW - writtenAgo,
  frozen,
})

test('the state of a chain from the age of its data and of its last writing', () => {
  const state = (...args: Parameters<typeof chain>) =>
    indexerStateOf(chain(...args), NOW)
  // Final blocks are minutes old on a chain that is read without delay.
  assert.equal(state(1, 15 * MINUTE, 2 * MINUTE), 'following')
  // Written a moment ago, but with data from long ago.
  assert.equal(state(560048, 400 * 24 * 60 * MINUTE, MINUTE), 'catchingUp')
  assert.equal(state(1, 50 * MINUTE, 40 * MINUTE), 'stalled')
  // Zora is written in steps up to two hours apart.
  assert.equal(state(7777777, 80 * MINUTE, 55 * MINUTE), 'following')
  assert.equal(state(7777777, 200 * MINUTE, 190 * MINUTE), 'stalled')
  assert.equal(state(17000, 9_999_999, 9_999_999, true), 'frozen')
})
