// Reads objects of the store over HTTP, with one cache per page session:
// objects that can change (heads, registries, cursor) for a short time,
// everything else for as long as the page lives. Concurrent requests for the
// same key share one fetch.

import { DATA_URL } from '~/config'

// The indexer stores heads with Cache-Control max-age=30, so the web
// server's cache and the browser's hold a head that long as well.
export const MUTABLE_TTL_MS = 30_000

const MAX_CONCURRENT_REQUESTS = 16
// Sealed chunks kept decoded. A chunk is at most 1,000 events.
const MAX_IMMUTABLE_ENTRIES = 256

export class StoreError extends Error {
  // True when no response arrived at all, as opposed to an error status.
  unreachable: boolean

  constructor(message: string, unreachable: boolean) {
    super(message)
    this.name = 'StoreError'
    this.unreachable = unreachable
  }
}

let active = 0
const waiting: (() => void)[] = []

const withSlot = async <T>(task: () => Promise<T>): Promise<T> => {
  if (active >= MAX_CONCURRENT_REQUESTS) {
    await new Promise<void>((resolve) => waiting.push(resolve))
  } else {
    active++
  }
  try {
    return await task()
  } finally {
    const next = waiting.shift()
    // A waiting request takes over the slot.
    if (next) next()
    else active--
  }
}

// Returns the bytes of an object, or null if the store has no such object.
// OVH Object Storage answers an anonymous request for a missing key with 403,
// other stores with 404 (docs/format.md section 1).
const getObject = (key: string): Promise<Uint8Array | null> =>
  withSlot(async () => {
    let response: Response
    try {
      response = await fetch(`${DATA_URL}/${key}`, { cache: 'default' })
    } catch (error) {
      throw new StoreError(`cannot reach the data store: ${error}`, true)
    }
    if (response.status === 404 || response.status === 403) return null
    if (!response.ok) {
      throw new StoreError(
        `data store answered ${response.status} for ${key}`,
        false,
      )
    }
    return new Uint8Array(await response.arrayBuffer())
  })

type Entry = { value: Promise<unknown>; expires: number }

const cache = new Map<string, Entry>()

// Loads and decodes an object once. `immutable` objects are kept (the oldest
// are dropped beyond a limit), others for MUTABLE_TTL_MS. A failed load is
// not cached.
export const loadObject = <T>(
  key: string,
  immutable: boolean,
  decode: (bytes: Uint8Array | null) => Promise<T> | T,
): Promise<T> => {
  const now = Date.now()
  const hit = cache.get(key)
  if (hit && hit.expires > now) {
    if (immutable) {
      // Move to the end: the map's order is the eviction order.
      cache.delete(key)
      cache.set(key, hit)
    }
    return hit.value as Promise<T>
  }

  const value = getObject(key).then(decode)
  cache.set(key, {
    value,
    expires: immutable ? Infinity : now + MUTABLE_TTL_MS,
  })
  value.catch(() => {
    if (cache.get(key)?.value === value) cache.delete(key)
  })

  if (cache.size > MAX_IMMUTABLE_ENTRIES) {
    const stale = [...cache.entries()].filter(
      ([, entry]) => entry.expires !== Infinity && entry.expires <= now,
    )
    stale.forEach(([staleKey]) => cache.delete(staleKey))
    const excess = cache.size - MAX_IMMUTABLE_ENTRIES
    if (excess > 0) {
      const oldest = [...cache.entries()]
        .filter(([, entry]) => entry.expires === Infinity)
        .slice(0, excess)
      oldest.forEach(([oldKey]) => cache.delete(oldKey))
    }
  }

  return value
}

// Forgets everything that can change, so that the next read sees what the
// store has now. Used after the visitor sent a transaction.
export const dropMutable = (): void => {
  ;[...cache.entries()].forEach(([key, entry]) => {
    if (entry.expires !== Infinity) cache.delete(key)
  })
}

export const clearCache = (): void => cache.clear()
