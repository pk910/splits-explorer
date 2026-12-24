import assert from 'node:assert/strict'
import { test } from 'node:test'

import { relatedOf } from '~/data/relations'

const VIEWER = '0x00000000000000000000000000000000000000aa'
const LIQUID_SPLIT = '0x00000000000000000000000000000000000000bb'

test('a holding in a liquid split stays in whole numbers', () => {
  // 19 of 992: on a scale of a million that would be 19153.2258…, which
  // no amount can be worked out from.
  const { related } = relatedOf(
    [
      {
        address: LIQUID_SPLIT,
        chainId: 1,
        type: 'liquidSplit',
        role: 'holder',
        share: 19n,
        shareTotal: 992n,
        since: 1,
        ended: false,
      },
    ],
    VIEWER,
    [],
  )
  const [liquidSplit] = related.upstreamLiquidSplits
  assert.deepEqual(liquidSplit.holders, [{ address: VIEWER, ownership: 19 }])
  assert.equal(liquidSplit.totalOwnership, 992)
  assert.ok(Number.isInteger(liquidSplit.holders[0].ownership))
  // What the holder gets of a balance, as the app works it out.
  const balance = 1_000_000_000n
  assert.equal(
    (balance * BigInt(liquidSplit.holders[0].ownership)) /
      BigInt(liquidSplit.totalOwnership),
    19_153_225n,
  )
})
