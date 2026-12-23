import assert from 'node:assert/strict'
import { test } from 'node:test'

import {
  describeWithdrawConfig,
  incentiveToPercent,
  incentiveToUnits,
} from '~/utils/withdrawConfig'

test('the share for others in percent and as the warehouse stores it', () => {
  assert.equal(incentiveToPercent(15_000), 1.5)
  assert.equal(incentiveToPercent(0), 0)
  assert.equal(incentiveToUnits(1.5), 15_000)
  assert.equal(incentiveToUnits(0.01), 100)
  // Out of range: brought into it.
  assert.equal(incentiveToUnits(-1), 0)
  assert.equal(incentiveToUnits(99), 65_000)
})

test('what the setting says in words', () => {
  const config = (incentivePercent: number, isBlockedForOthers: boolean) => ({
    incentivePercent,
    isBlockedForOthers,
  })
  assert.equal(describeWithdrawConfig(config(0, false)), 'allowed')
  assert.equal(describeWithdrawConfig(config(0, true)), 'blocked')
  // Blocked says nothing of a share: nobody else can earn it.
  assert.equal(describeWithdrawConfig(config(1.5, true)), 'blocked')
  assert.equal(
    describeWithdrawConfig(config(1.5, false)),
    'allowed, others may keep 1.5 % for withdrawing',
  )
})
