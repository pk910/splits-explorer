// Reads the activity of an address between two dates, every line with its
// detail, for a file the visitor saves. A long history is hundreds of
// files, so the reading is planned before it starts, paced while it runs,
// and handed on piece by piece instead of being held as a whole.

import { TokenTable } from '~/data/convert'
import { StoredLine, activityLines, withDetail } from '~/data/events'
import {
  FileError,
  KIND,
  StoreError,
  decodeFile,
  fetchBytes,
  keys,
  readFile,
} from '~/data/file'
import { PagedSource } from '~/data/paging'
import { ActivityLine } from '~/data/types'

// How hard the store is asked: requests at a time, requests begun per
// second, and how often a request that failed is tried before the reading
// stops (waiting twice as long before each further try).
export const EXPORT_PACE = {
  maxInFlight: 6,
  maxPerSecond: 20,
  attempts: 4,
  retryMs: 1000,
} as const

// How many chunks of the activity are read side by side.
const CHUNKS_AT_ONCE = 3

// The chunks begun last say how many files the details of a chunk take:
// the newest details are kept many to a file, older ones one to a file.
const RECENT_CHUNKS = 6

// Seconds since 1970, both ends included.
export type ExportRange = { from: number; to: number }

// Entry n of the index of an address's chunks.
export type ChunkEntry = { firstSeq: number; firstTimestamp: number }

export type ExportPlan = {
  // The lines of the range that the address's own file holds.
  headLines: StoredLine[]
  // The chunks that reach into the range, the newest first.
  chunks: number[]
  // How many lines the range has: exactly, or at most when chunks reach
  // beyond its ends.
  lines: number
  isExact: boolean
  // How many files will be asked for. The details of the lines in chunks
  // are estimated from the newest lines: at least `files`, if they are
  // kept many to a file like the newest ones, and at most `filesAtMost`,
  // if every one is a file of its own.
  files: number
  filesAtMost: number
  detailFilesPerChunk: number
}

export type ExportProgress = {
  filesDone: number
  // Corrected as the chunks say which details there are.
  filesTotal: number
  lines: number
}

const inRange = (line: ActivityLine, { from, to }: ExportRange): boolean =>
  line.event.timestamp >= from && line.event.timestamp <= to

const packKey = (stored: StoredLine): string | undefined => {
  const at = stored.line.detailAt
  return at && keys.detailPack(stored.owner.chainId, at.batch, at.pack)
}

// How many requests the details of the lines take: one per detail in a
// file of its own, one per pack.
const detailRequests = (lines: StoredLine[]): number =>
  lines.filter((stored) => stored.line.detail).length +
  new Set(lines.flatMap((stored) => packKey(stored) ?? [])).size

// The index of the chunks of the activity; empty if there are no chunks.
export const loadChunkIndex = async (
  activity: PagedSource<ActivityLine>,
): Promise<ChunkEntry[]> => {
  const owner = (activity.first[0] as StoredLine | undefined)?.owner
  if (!owner || activity.pages === 0) return []
  const index = await readFile(
    keys.activityIndex(owner.chainId, owner.address),
    KIND.activityIndex,
  )
  return (index?.chunks ?? []).map((entry) => ({
    firstSeq: Number(entry.firstSeq),
    firstTimestamp: Number(entry.firstTimestamp),
  }))
}

// The first and the last moment the address has activity at, if any.
export const activitySpan = (
  activity: PagedSource<ActivityLine>,
  index: ChunkEntry[],
): ExportRange | undefined => {
  const newest = activity.first[0]
  const oldest = activity.first.at(-1)
  if (!newest || !oldest) return undefined
  return {
    from: index[0]?.firstTimestamp ?? oldest.event.timestamp,
    to: newest.event.timestamp,
  }
}

// What reading the range takes, from the address's own file and the index
// of its chunks alone: chunk n holds the events from its first one to the
// first one of the chunk after it, or of the address's own file.
export const planExport = (
  activity: PagedSource<ActivityLine>,
  index: ChunkEntry[],
  range: ExportRange,
): ExportPlan => {
  const first = activity.first as StoredLine[]
  const headLines = first.filter((line) => inRange(line, range))
  const oldest = first.at(-1)

  const reaching = Array.from({ length: activity.pages }, (_, n) => {
    const entry = index[n]
    const next = index[n + 1]
    // A chunk the index does not describe may hold anything.
    if (!entry) return { n, lines: 0, isKnown: false }
    const end =
      next?.firstTimestamp ?? oldest?.event.timestamp ?? Number.MAX_VALUE
    const endSeq = next?.firstSeq ?? oldest?.seq ?? activity.total
    return entry.firstTimestamp <= range.to && end >= range.from
      ? { n, lines: Math.max(0, endSeq - entry.firstSeq), isKnown: true }
      : undefined
  }).flatMap((chunk) => chunk ?? [])

  const chunkLines = reaching.reduce((sum, chunk) => sum + chunk.lines, 0)
  // The newest lines tell how many requests the details of a line take,
  // and how many lines have a detail at all.
  const perLine = first.length > 0 ? detailRequests(first) / first.length : 0
  const detailShare =
    first.length > 0
      ? first.filter((line) => line.hasDetail).length / first.length
      : 0
  const known = detailRequests(headLines) + reaching.length
  return {
    headLines,
    chunks: reaching.map((chunk) => chunk.n).reverse(),
    lines: headLines.length + chunkLines,
    isExact: reaching.length === 0,
    files: known + Math.round(chunkLines * perLine),
    filesAtMost: known + Math.round(chunkLines * detailShare),
    detailFilesPerChunk:
      reaching.length > 0 ? (chunkLines * perLine) / reaching.length : 0,
  }
}

// How long reading that many files takes at the pace, in seconds.
export const exportSeconds = (files: number): number =>
  Math.ceil(files / EXPORT_PACE.maxPerSecond)

const sleep = (ms: number, signal: AbortSignal): Promise<void> =>
  new Promise((resolve, reject) => {
    if (signal.aborted) return reject(signal.reason)
    const timer = setTimeout(() => {
      signal.removeEventListener('abort', onAbort)
      resolve()
    }, ms)
    const onAbort = () => {
      clearTimeout(timer)
      reject(signal.reason)
    }
    signal.addEventListener('abort', onAbort, { once: true })
  })

const isWorthRetrying = (error: unknown): boolean =>
  error instanceof StoreError &&
  (error.unreachable ||
    error.status === 429 ||
    (error.status !== undefined && error.status >= 500))

// One gate for every request of a reading: a limited number at a time and
// a limited number begun per second. A request the store refuses for now,
// or that does not get through, is tried again after a growing wait.
const paced = (signal: AbortSignal, onDone: () => void) => {
  let active = 0
  let nextStart = 0
  const waiting: (() => void)[] = []

  const begin = async () => {
    const now = Date.now()
    const at = Math.max(now, nextStart)
    nextStart = at + 1000 / EXPORT_PACE.maxPerSecond
    if (at > now) await sleep(at - now, signal)
  }

  const attempt = async (
    key: string,
    range: Parameters<typeof fetchBytes>[1],
    tries: number,
  ): Promise<Uint8Array> => {
    await begin()
    try {
      const bytes = await fetchBytes(key, range, signal)
      if (bytes === null) throw new FileError(`${key} is missing`)
      return bytes
    } catch (error) {
      if (signal.aborted) throw signal.reason
      if (!isWorthRetrying(error) || tries + 1 >= EXPORT_PACE.attempts)
        throw error
      await sleep(EXPORT_PACE.retryMs * 2 ** tries, signal)
      return attempt(key, range, tries + 1)
    }
  }

  return async (
    key: string,
    range?: Parameters<typeof fetchBytes>[1],
  ): Promise<Uint8Array> => {
    if (active >= EXPORT_PACE.maxInFlight)
      await new Promise<void>((resolve) => waiting.push(resolve))
    else active++
    try {
      if (signal.aborted) throw signal.reason
      const bytes = await attempt(key, range, 0)
      onDone()
      return bytes
    } finally {
      const next = waiting.shift()
      if (next) next()
      else active--
    }
  }
}

// Reads the lines of the plan with their details and hands them to
// `onLines` in the order of the list, the newest first, a piece at a time.
// Rejects when a file cannot be read or the signal is aborted; what was
// handed on until then is not the whole range.
export const runExport = async (
  activity: PagedSource<ActivityLine>,
  plan: ExportPlan,
  range: ExportRange,
  {
    signal,
    onLines,
    onProgress,
  }: {
    signal: AbortSignal
    onLines: (lines: ActivityLine[]) => Promise<void>
    onProgress: (progress: ExportProgress) => void
  },
): Promise<void> => {
  let filesDone = 0
  let filesKnown = 0
  let lines = 0
  let chunksBegun = 0
  // The detail files of the chunks begun last.
  const recent: number[] = []

  const report = () => {
    const left = plan.chunks.length - chunksBegun
    const perChunk =
      recent.length > 0
        ? recent.reduce((sum, files) => sum + files, 0) / recent.length
        : plan.detailFilesPerChunk
    onProgress({
      filesDone,
      filesTotal: Math.max(
        filesDone,
        Math.round(filesKnown + left * (1 + perChunk)),
      ),
      lines,
    })
  }
  const request = paced(signal, () => {
    filesDone++
    report()
  })

  // The lines with their details filled in, and how many requests that
  // takes. Details in files of their own are one request each. The details
  // an address has in one pack stand next to each other there, so one
  // request reads from the first to the last of them.
  const detailed = (
    stored: StoredLine[],
  ): { files: number; lines: Promise<ActivityLine[]> } => {
    const spans = new Map<string, { offset: number; end: number }>()
    stored.forEach((line) => {
      const at = line.line.detailAt
      const key = packKey(line)
      if (!at || !key) return
      const span = spans.get(key)
      spans.set(key, {
        offset: Math.min(span?.offset ?? at.offset, at.offset),
        end: Math.max(span?.end ?? 0, at.offset + at.length),
      })
    })
    const parts = new Map(
      [...spans].map(([key, { offset, end }]) => [
        key,
        { offset, bytes: request(key, { offset, length: end - offset }) },
      ]),
    )

    const read = async (line: StoredLine): Promise<Uint8Array | undefined> => {
      const { chainId, address } = line.owner
      if (line.line.detail)
        return request(keys.detail(chainId, address, line.seq))
      const at = line.line.detailAt
      const part = parts.get(packKey(line) ?? '')
      if (!at || !part) return undefined
      const start = at.offset - part.offset
      return (await part.bytes).subarray(start, start + at.length)
    }
    return {
      files: stored.filter((line) => line.line.detail).length + parts.size,
      lines: Promise.all(
        stored.map(async (line) => {
          const bytes = await read(line)
          return bytes
            ? withDetail(line, await decodeFile(bytes, KIND.detail))
            : line
        }),
      ),
    }
  }

  const hand = async (piece: ActivityLine[]) => {
    if (signal.aborted) throw signal.reason
    lines += piece.length
    report()
    if (piece.length > 0) await onLines(piece)
  }

  const head = detailed(plan.headLines)
  filesKnown += head.files
  report()
  await hand(await head.lines)

  const owner =
    plan.headLines[0]?.owner ??
    (activity.first[0] as StoredLine | undefined)?.owner
  if (!owner) return
  const chunk = async (n: number): Promise<ActivityLine[]> => {
    chunksBegun++
    filesKnown++
    const file = await decodeFile(
      await request(keys.activityChunk(owner.chainId, owner.address, n)),
      KIND.activityChunk,
    )
    const wanted = activityLines(
      owner,
      file.lines,
      new TokenTable(owner.chainId, file.tokens),
    ).filter((line) => inRange(line, range))
    const { files, lines: filled } = detailed(wanted)
    filesKnown += files
    recent.push(files)
    if (recent.length > RECENT_CHUNKS) recent.shift()
    report()
    return filled
  }

  const groups = Array.from(
    { length: Math.ceil(plan.chunks.length / CHUNKS_AT_ONCE) },
    (_, i) => plan.chunks.slice(i * CHUNKS_AT_ONCE, (i + 1) * CHUNKS_AT_ONCE),
  )
  await groups.reduce(async (before, group) => {
    await before
    const pieces = await Promise.all(group.map(chunk))
    await pieces.reduce(async (handed, piece) => {
      await handed
      await hand(piece)
    }, Promise.resolve())
  }, Promise.resolve())
}
