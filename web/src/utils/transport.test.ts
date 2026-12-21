import assert from 'node:assert/strict'
import { test } from 'node:test'

import { noteRateLimit, shouldSkip } from '~/utils/transport'

const A = 'https://a.example'
const B = 'https://b.example'
const C = 'https://c.example'

test('an endpoint that answered 429 is skipped while another one is free', () => {
  assert.equal(shouldSkip(A, [A, B]), false)

  noteRateLimit(A, null)
  assert.equal(shouldSkip(A, [A, B]), true)
  assert.equal(shouldSkip(B, [A, B]), false)

  // With every endpoint limited there is nothing to move on to: the request
  // is sent rather than dropped.
  noteRateLimit(B, '5')
  assert.equal(shouldSkip(A, [A, B]), false)
  assert.equal(shouldSkip(B, [A, B]), false)
  assert.equal(shouldSkip(A, [A, B, C]), true)
})
