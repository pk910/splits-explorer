// The activity feed of a chain: the newest events of all its contract
// accounts, for pages that show activity across accounts. docs/format.md
// section 3.5.
//
// An entry is a reference: the contract, its account type, and the event's
// id, time and log index. The event itself is read from the contract's
// account object.

import { fromBinary } from '@bufbuild/protobuf'

import {
  FormatError,
  KIND_HEAD,
  KIND_SEALED,
  STREAM_DIR,
  STREAM_FEED,
  parseContainer,
  streamRecords,
} from '~/spx/container'
import { loadObject } from '~/spx/fetch'
import { feedChunkKey, feedKey } from '~/spx/keys'
import {
  DirectorySchema,
  FeedEntrySchema,
} from '~/spx/records/spx/v1/records_pb'

import type { FeedEntry } from '~/spx/records/spx/v1/records_pb'

const decodeEntry = (record: Uint8Array) => fromBinary(FeedEntrySchema, record)

const hex = (bytes: Uint8Array): string => {
  let out = ''
  for (let i = 0; i < bytes.length; i++) {
    out += bytes[i].toString(16).padStart(2, '0')
  }
  return out
}

// The id of the event an entry refers to, built as an event's own id is.
export const feedEventId = (entry: FeedEntry): string => {
  if (
    entry.rawId !== '' ||
    (entry.idPrefix === '' && entry.txHash.length === 0)
  ) {
    return entry.rawId
  }
  return `${entry.idPrefix}-0x${hex(entry.txHash)}-${entry.logIndex}${entry.idSuffix}`
}

export class Feed {
  readonly chainId: number
  // Entries of the head, oldest first.
  private headEntries: FeedEntry[]
  private sealedChunks: number
  private sealedEntries: number

  constructor(
    chainId: number,
    headEntries: FeedEntry[],
    sealedChunks: number,
    sealedEntries: number,
  ) {
    this.chainId = chainId
    this.headEntries = headEntries
    this.sealedChunks = sealedChunks
    this.sealedEntries = sealedEntries
  }

  get entryCount(): number {
    return this.sealedEntries + this.headEntries.length
  }

  get chunkCount(): number {
    return this.sealedChunks
  }

  // Entries newest first: the head backwards, then the sealed chunks from
  // the highest number down. A chunk is fetched when the consumer gets
  // that far.
  async *newestFirst(): AsyncGenerator<FeedEntry> {
    for (let i = this.headEntries.length - 1; i >= 0; i--) {
      yield this.headEntries[i]
    }
    for (let n = this.sealedChunks - 1; n >= 0; n--) {
      const key = feedChunkKey(this.chainId, n)
      const chunk = await loadObject(key, true, async (bytes) => {
        // The head's directory names this chunk, so it has to exist.
        if (!bytes) throw new FormatError(`${key} is missing`)
        const container = parseContainer(bytes)
        if (container.kind !== KIND_SEALED) {
          throw new FormatError(`${key} has kind ${container.kind}`)
        }
        return streamRecords(container, STREAM_FEED, decodeEntry)
      })
      for (let i = chunk.length - 1; i >= 0; i--) yield chunk[i]
    }
  }
}

// Loads the feed of a chain. Null if the store has none for it.
export const loadFeed = (chainId: number): Promise<Feed | null> => {
  const key = feedKey(chainId)
  return loadObject(key, false, async (bytes) => {
    if (!bytes) return null
    const head = parseContainer(bytes)
    if (head.kind !== KIND_HEAD) {
      throw new FormatError(`${key} has kind ${head.kind}`)
    }

    const directories = await streamRecords(head, STREAM_DIR, (record) =>
      fromBinary(DirectorySchema, record),
    )
    // The last directory record wins; without one there are no chunks.
    const sealed = directories
      .at(-1)
      ?.streams.find((info) => info.stream === STREAM_FEED)

    return new Feed(
      chainId,
      await streamRecords(head, STREAM_FEED, decodeEntry),
      sealed?.sealedChunks ?? 0,
      Number(sealed?.sealedRecords ?? 0),
    )
  })
}
