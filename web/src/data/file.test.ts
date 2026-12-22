import assert from 'node:assert/strict'
import { afterEach, test } from 'node:test'

import { FileError, readRange, setFetcher } from '~/data/file'
import { serveFiles } from '~/data/testing'

const PACK = Uint8Array.from({ length: 64 }, (_, i) => i)

const realFetch = globalThis.fetch
afterEach(() => {
  globalThis.fetch = realFetch
  setFetcher(undefined)
})

test('a part of a file is asked for once per part', async () => {
  const requested = serveFiles({ '1/pack': PACK })
  const part = await readRange('1/pack', { offset: 8, length: 4 })
  assert.deepEqual([...(part ?? [])], [8, 9, 10, 11])
  await readRange('1/pack', { offset: 8, length: 4 })
  await readRange('1/pack', { offset: 12, length: 2 })
  assert.deepEqual(requested, ['1/pack@8+4', '1/pack@12+2'])
  assert.equal(await readRange('1/none', { offset: 0, length: 1 }), undefined)
})

// The store as HTTP answers it: `respond` gets the Range header.
const answer = (respond: (range: string | null) => Response): string[] => {
  const ranges: string[] = []
  setFetcher(undefined)
  globalThis.fetch = (async (_url: string, init?: RequestInit) => {
    const range = new Headers(init?.headers).get('Range')
    ranges.push(range ?? '')
    return respond(range)
  }) as typeof fetch
  return ranges
}

test('a part is asked for by its bytes and taken from either answer', async () => {
  const ranges = answer(
    () => new Response(PACK.subarray(8, 12), { status: 206 }),
  )
  assert.deepEqual(
    [...((await readRange('1/pack', { offset: 8, length: 4 })) ?? [])],
    [8, 9, 10, 11],
  )
  assert.deepEqual(ranges, ['bytes=8-11'])

  // A server that does not know ranges sends the whole file.
  answer(() => new Response(PACK, { status: 200 }))
  assert.deepEqual(
    [...((await readRange('1/pack', { offset: 60, length: 4 })) ?? [])],
    [60, 61, 62, 63],
  )

  // Fewer bytes than asked for is not the part.
  answer(() => new Response(PACK.subarray(0, 2), { status: 206 }))
  await assert.rejects(readRange('1/pack', { offset: 0, length: 4 }), FileError)

  answer(() => new Response(null, { status: 404 }))
  assert.equal(await readRange('1/gone', { offset: 0, length: 4 }), undefined)
})
