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

// The chunks begun last say how many files the details of the chunks still
// to come take.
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
  // How many lines the range has: exactly, or at most when a chunk reaches
  // beyond its ends, for which lines of a chunk are in the range is only
  // known once the chunk is read.
  lines: number
  isExact: boolean
  // How many files will be asked for. Those of the address's own file and
  // the chunks themselves are counted. Which lines of a chunk have a detail
  // and where it is kept is only known once the chunk is read: `files`
  // takes them to be kept like the oldest details of the address's own
  // file, `filesAtMost` takes every line to have a detail in a file of its
  // own, which is the most the reading can ask for.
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

// The details of the lines that are files of their own, and the packs the
// others are in. The reading asks for each of these once, and the plan
// counts them: both go by this.
const detailSources = (
  lines: StoredLine[],
): { single: StoredLine[]; packs: Set<string> } => ({
  single: lines.filter((stored) => stored.line.detail),
  packs: new Set(lines.flatMap((stored) => packKey(stored) ?? [])),
})

const detailRequests = (lines: StoredLine[]): number => {
  const { single, packs } = detailSources(lines)
  return single.length + packs.size
}

// How many requests the detail of a line in a chunk takes, as far as the
// address's own file can tell. The store kept each detail as a file of its
// own before it began to keep them in packs, so a line older than a detail
// in a file of its own never has its detail in a pack: if the oldest
// detail here is a file, every older one is, one request for each line
// but the few that have no detail. Otherwise the older ones are taken to
// share packs as these do.
const requestsPerOlderLine = (first: StoredLine[]): number => {
  if (first.length === 0) return 0
  const oldest = first.filter((stored) => stored.hasDetail).at(-1)
  return oldest?.line.detail ? 1 : detailRequests(first) / first.length
}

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
    if (!entry) return { n, lines: 0, isWhole: false }
    const end =
      next?.firstTimestamp ?? oldest?.event.timestamp ?? Number.MAX_VALUE
    const endSeq = next?.firstSeq ?? oldest?.seq ?? activity.total
    return entry.firstTimestamp <= range.to && end >= range.from
      ? {
          n,
          lines: Math.max(0, endSeq - entry.firstSeq),
          isWhole: entry.firstTimestamp >= range.from && end <= range.to,
        }
      : undefined
  }).flatMap((chunk) => chunk ?? [])

  const chunkLines = reaching.reduce((sum, chunk) => sum + chunk.lines, 0)
  const perLine = requestsPerOlderLine(first)
  const known = detailRequests(headLines) + reaching.length
  return {
    headLines,
    chunks: reaching.map((chunk) => chunk.n).reverse(),
    lines: headLines.length + chunkLines,
    isExact: reaching.every((chunk) => chunk.isWhole),
    files: known + Math.round(chunkLines * perLine),
    filesAtMost: known + chunkLines,
    detailFilesPerChunk:
      reaching.length > 0 ? (chunkLines * perLine) / reaching.length : 0,
  }
}

// How long reading that many files takes at the pace, in seconds: the pace
// is what bounds a reading, the store answers faster than it is asked.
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
    const { single, packs } = detailSources(stored)
    const parts = new Map(
      [...packs].map((key) => {
        const slices = stored.flatMap((line) =>
          packKey(line) === key && line.line.detailAt
            ? [line.line.detailAt]
            : [],
        )
        const offset = Math.min(...slices.map((at) => at.offset))
        const end = Math.max(...slices.map((at) => at.offset + at.length))
        return [
          key,
          { offset, bytes: request(key, { offset, length: end - offset }) },
        ]
      }),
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
      files: single.length + packs.size,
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
