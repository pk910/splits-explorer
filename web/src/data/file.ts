// Reads the files of the store.
//
// Every file except the status file is one message, compressed with raw
// deflate, behind four bytes: "SX", the kind of the file, the version of
// the format. A file is read whole, or a part of it by its place in the
// file. Files that can change are kept for a short time, files that never
// change for as long as the page lives; concurrent readers of one file, or
// of one part of it, share one request.

import { DescMessage, MessageShape, fromBinary } from '@bufbuild/protobuf'

import { DATA_URL } from '~/config'
import {
  ActivityChunkSchema,
  ActivityIndexSchema,
  ContractListSchema,
  ContractPageSchema,
  DetailSchema,
  FeedChunkSchema,
  FeedSchema,
  HeadSchema,
  MembersPageSchema,
  PricesSchema,
  TokensSchema,
  RelationsChunkSchema,
  TotalsPageSchema,
} from '~/data/records/splits/v1/files_pb'

export const FORMAT_VERSION = 1

// The kinds of file, with the number that stands in a file's third byte.
export const KIND = {
  head: { id: 1, schema: HeadSchema },
  activityChunk: { id: 2, schema: ActivityChunkSchema },
  activityIndex: { id: 3, schema: ActivityIndexSchema },
  detail: { id: 4, schema: DetailSchema },
  membersPage: { id: 5, schema: MembersPageSchema },
  relationsChunk: { id: 6, schema: RelationsChunkSchema },
  totalsPage: { id: 7, schema: TotalsPageSchema },
  feed: { id: 8, schema: FeedSchema },
  feedChunk: { id: 9, schema: FeedChunkSchema },
  prices: { id: 11, schema: PricesSchema },
  tokens: { id: 12, schema: TokensSchema },
  contractList: { id: 13, schema: ContractListSchema },
  contractPage: { id: 14, schema: ContractPageSchema },
} as const

export type Kind<S extends DescMessage = DescMessage> = {
  id: number
  schema: S
}

// Where the files are. Addresses are lower case without checks; numbers
// are decimal without padding.
const address = (chainId: number, addr: string) =>
  `${chainId}/a/${addr.toLowerCase().replace(/^0x/, '')}`

export const keys = {
  status: () => 'status',
  feed: (chainId?: number) =>
    chainId === undefined ? 'feed' : `${chainId}/feed`,
  feedChunk: (chainId: number, n: number) => `${chainId}/feed/${n}`,
  head: address,
  activityChunk: (chainId: number, addr: string, n: number) =>
    `${address(chainId, addr)}/e/${n}`,
  activityIndex: (chainId: number, addr: string) =>
    `${address(chainId, addr)}/ei`,
  detail: (chainId: number, addr: string, seq: number) =>
    `${address(chainId, addr)}/d/${seq}`,
  // Pack `n` of the details that batch `batch` of the chain produced.
  detailPack: (chainId: number, batch: bigint, n: number) =>
    `${chainId}/p/${batch}/${n}`,
  membersPage: (chainId: number, addr: string, n: number) =>
    `${address(chainId, addr)}/m/${n}`,
  relationsChunk: (chainId: number, addr: string, n: number) =>
    `${address(chainId, addr)}/r/${n}`,
  totalsPage: (chainId: number, addr: string, n: number) =>
    `${address(chainId, addr)}/t/${n}`,
  prices: (chainId: number) => `${chainId}/prices`,
  pricesPage: (chainId: number, n: number) => `${chainId}/prices/${n}`,
  tokens: (chainId: number) => `${chainId}/tokens`,
  tokensPage: (chainId: number, n: number) => `${chainId}/tokens/${n}`,
  // The contracts of a chain in the order of their creation: `series` is
  // "all" or the name of a type.
  contractList: (chainId: number, series: string) => `${chainId}/c/${series}`,
  contractPage: (chainId: number, series: string, n: number) =>
    `${chainId}/c/${series}/${n}`,
}

export class FileError extends Error {
  constructor(message: string) {
    super(message)
    this.name = 'FileError'
  }
}

export class StoreError extends Error {
  // True when no response arrived at all, as opposed to an error status.
  unreachable: boolean
  // The status the store answered with, if it answered.
  status?: number

  constructor(message: string, unreachable: boolean, status?: number) {
    super(message)
    this.name = 'StoreError'
    this.unreachable = unreachable
    this.status = status
  }
}

const inflateRaw = async (payload: Uint8Array): Promise<Uint8Array> => {
  const stream = new Blob([payload as BlobPart])
    .stream()
    .pipeThrough(new DecompressionStream('deflate-raw'))
  try {
    return new Uint8Array(await new Response(stream).arrayBuffer())
  } catch {
    throw new FileError('the file does not inflate')
  }
}

// Decodes the bytes of a file that is expected to be of `kind`.
export const decodeFile = async <S extends DescMessage>(
  bytes: Uint8Array,
  kind: Kind<S>,
): Promise<MessageShape<S>> => {
  if (bytes.length < 4 || bytes[0] !== 0x53 || bytes[1] !== 0x58)
    throw new FileError('not a file of the store')
  if (bytes[3] !== FORMAT_VERSION)
    throw new FileError(`format version ${bytes[3]} is not supported`)
  if (bytes[2] !== kind.id)
    throw new FileError(`file of kind ${bytes[2]}, expected ${kind.id}`)
  return fromBinary(kind.schema, await inflateRaw(bytes.subarray(4)))
}

// Whether the last request in this browser failed to reach the store.
// Pages show one message for it instead of their own empty states.
let isUnreachable = false
const listeners = new Set<() => void>()

const setUnreachable = (value: boolean): void => {
  if (value === isUnreachable) return
  isUnreachable = value
  listeners.forEach((listener) => listener())
}

export const getStoreUnreachable = (): boolean => isUnreachable

export const subscribeStoreUnreachable = (
  listener: () => void,
): (() => void) => {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

// A part of a file: `length` bytes from `offset`.
export type ByteRange = { offset: number; length: number }

// The store is told apart from the page it serves: tests replace it.
export type Fetcher = (
  key: string,
  range?: ByteRange,
  // Ends the request when it is aborted.
  signal?: AbortSignal,
) => Promise<Uint8Array | null>

const MAX_CONCURRENT_REQUESTS = 12
let active = 0
const waiting: (() => void)[] = []

const withSlot = async <T>(task: () => Promise<T>): Promise<T> => {
  if (active >= MAX_CONCURRENT_REQUESTS)
    await new Promise<void>((resolve) => waiting.push(resolve))
  else active++
  try {
    return await task()
  } finally {
    const next = waiting.shift()
    // A waiting request takes over the slot.
    if (next) next()
    else active--
  }
}

// The bytes of a file or of a part of it, or null if there is no such
// file. The store answers a request for a file that does not exist with
// 403, others with 404.
const httpFetcher: Fetcher = (key, range, signal) =>
  withSlot(async () => {
    let response: Response
    try {
      response = await fetch(`${DATA_URL}/${key}`, {
        signal,
        ...(range && {
          headers: {
            Range: `bytes=${range.offset}-${range.offset + range.length - 1}`,
          },
        }),
      })
    } catch (error) {
      // A request that was called off says nothing about the store.
      if (signal?.aborted) throw error
      setUnreachable(true)
      throw new StoreError(`cannot reach the data store: ${error}`, true)
    }
    setUnreachable(false)
    if (response.status === 403 || response.status === 404) return null
    if (!response.ok)
      throw new StoreError(
        `data store answered ${response.status} for ${key}`,
        false,
        response.status,
      )
    const bytes = new Uint8Array(await response.arrayBuffer())
    if (!range) return bytes
    // 206 carries the part asked for; a server that does not know ranges
    // answers 200 with the whole file.
    const part =
      response.status === 206
        ? bytes
        : bytes.subarray(range.offset, range.offset + range.length)
    if (part.length !== range.length)
      throw new FileError(
        `${key} has ${part.length} bytes at ${range.offset}, expected ${range.length}`,
      )
    return part
  })

let fetcher: Fetcher = httpFetcher

export const setFetcher = (next: Fetcher | undefined): void => {
  fetcher = next ?? httpFetcher
  cache.clear()
}

// How long a file that can change is reused. The store serves these with
// the same lifetime.
export const CHANGING_TTL_MS = 30_000
const MAX_KEPT = 512

// A reader that wants a fresh copy shares a request that began this
// recently, so that two parts of a page loading at once ask once.
const FRESH_MS = 2_000

type Entry = { value: Promise<unknown>; expires: number; started: number }
const cache = new Map<string, Entry>()

const cached = <T>(
  key: string,
  ttl: number,
  fresh: boolean,
  load: () => Promise<T>,
): Promise<T> => {
  const now = Date.now()
  const hit = cache.get(key)
  if (hit && hit.expires > now && (!fresh || now - hit.started < FRESH_MS))
    return hit.value as Promise<T>

  const value = load()
  cache.delete(key)
  cache.set(key, { value, expires: now + ttl, started: now })
  // A failed load is not kept.
  value.catch(() => {
    if (cache.get(key)?.value === value) cache.delete(key)
  })
  if (cache.size > MAX_KEPT) {
    const oldest = cache.keys().next().value
    if (oldest !== undefined) cache.delete(oldest)
  }
  return value
}

export type ReadOptions = {
  // The file never changes once written.
  immutable?: boolean
  // Do not reuse a copy read earlier.
  fresh?: boolean
  // How long a copy is reused, for a file that changes at its own pace.
  ttl?: number
}

// Reads the file at `key`. Resolves to undefined if there is no such file.
export const readFile = <S extends DescMessage>(
  key: string,
  kind: Kind<S>,
  { immutable = false, fresh = false, ttl = CHANGING_TTL_MS }: ReadOptions = {},
): Promise<MessageShape<S> | undefined> =>
  cached(key, immutable ? Infinity : ttl, fresh, async () => {
    const bytes = await fetcher(key)
    return bytes === null ? undefined : decodeFile(bytes, kind)
  })

// Reads a part of the file at `key`, a file that never changes. Resolves
// to undefined if there is no such file.
export const readRange = (
  key: string,
  range: ByteRange,
): Promise<Uint8Array | undefined> =>
  cached(
    `${key}@${range.offset}+${range.length}`,
    Infinity,
    false,
    async () => {
      const bytes = await fetcher(key, range)
      return bytes ?? undefined
    },
  )

// The bytes of the file at `key`, or of a part of it, asked for now and not
// kept: for a reader that goes through many files once. Null if there is
// no such file.
export const fetchBytes: Fetcher = (key, range, signal) =>
  fetcher(key, range, signal)

// Reads a file that the file naming it says exists.
export const requireFile = async <S extends DescMessage>(
  key: string,
  kind: Kind<S>,
  options?: ReadOptions,
): Promise<MessageShape<S>> => {
  const file = await readFile(key, kind, options)
  if (!file) throw new FileError(`${key} is missing`)
  return file
}

// Reads the status file, which is JSON.
export const readJson = <T>(key: string, ttl: number): Promise<T | undefined> =>
  cached(key, ttl, false, async () => {
    const bytes = await fetcher(key)
    return bytes === null
      ? undefined
      : (JSON.parse(new TextDecoder().decode(bytes)) as T)
  })
