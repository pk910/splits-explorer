import assert from 'node:assert/strict'
import { test } from 'node:test'

import { ChainStatus } from '~/data/types'
import { indexerStateOf, serviceLinesOf } from '~/utils/indexerState'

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

test('the status says only what the indexer that wrote it has', () => {
  assert.deepEqual(serviceLinesOf({}, NOW), [])
  // Zero failures and zero oversized files are not shown.
  assert.deepEqual(
    serviceLinesOf({ cache: { writeFailures: 0 }, oversized: 0 }, NOW),
    [],
  )
  const lines = serviceLinesOf(
    {
      indexer: { version: 'abc1234', started: NOW - 7200, time: NOW - 20 },
      prices: { time: NOW - 4 * MINUTE, defiLlama: NOW - 30 },
      hints: { pulled: NOW - 40, checked: 0, pending: 1, waiting: 2 },
    },
    NOW,
  )
  assert.deepEqual(lines, [
    {
      name: 'Indexer',
      facts: [
        'Build abc1234',
        'started 2 hours ago',
        'status written less than a minute ago',
      ],
    },
    {
      name: 'Prices',
      facts: [
        'Last written 4 minutes ago',
        'DefiLlama: last answer less than a minute ago',
      ],
    },
    {
      name: 'Token reports',
      facts: [
        'Last fetched less than a minute ago',
        'none checked since the indexer started',
        '1 report waits to be checked',
        '2 wait for the next batch of the chain',
      ],
    },
  ])
})

test('the status warns about work that has stopped', () => {
  const warnings = serviceLinesOf(
    {
      indexer: {
        version: 'abc1234',
        started: NOW - 7200,
        time: NOW - 6 * MINUTE,
      },
      prices: { time: NOW - 16 * MINUTE },
      hints: { pulled: 0, checked: 0, pending: 0, waiting: 0 },
      cache: { writeFailures: 3 },
      oversized: 1,
    },
    NOW,
  ).map(({ name, warning }) => [name, warning])
  assert.deepEqual(warnings, [
    ['Indexer', 'Not writing'],
    ['Prices', 'Not refreshed'],
    ['Token reports', 'Not fetched'],
    ['Local cache', 'Write failures'],
    ['Oversized files', 'Above the limit'],
  ])
  // Within the limits nothing warns.
  const fine = serviceLinesOf(
    {
      indexer: {
        version: 'abc1234',
        started: NOW - 7200,
        time: NOW - 4 * MINUTE,
      },
      prices: { time: NOW - 14 * MINUTE },
      hints: { pulled: NOW - 4 * MINUTE, checked: 0, pending: 0, waiting: 0 },
    },
    NOW,
  )
  assert.ok(fine.every(({ warning }) => warning === undefined))
})
