// Loads and folds one account of the store. docs/format.md section 3; the Go
// package `account` is the reference.

import { fromBinary } from '@bufbuild/protobuf'

import {
  FormatError,
  KIND_HEAD,
  KIND_REGISTRY,
  KIND_SEALED,
  STREAM_DIR,
  STREAM_EVT,
  STREAM_REL,
  STREAM_STATE,
  STREAM_TOKENS,
  parseContainer,
  streamRecords,
} from '~/spx/container'
import { loadObject } from '~/spx/fetch'
import {
  cursorKey,
  eventChunkKey,
  headKey,
  largeStateKey,
  manifestKey,
  registryChunkKey,
  relationChunkKey,
  tokensKey,
} from '~/spx/keys'
import {
  DirectorySchema,
  EventSchema,
  RelationSchema,
  StateRecordSchema,
  TokenSchema,
} from '~/spx/records/spx/v1/records_pb'

import type { Container } from '~/spx/container'
import type {
  Account,
  BasicContract,
  ChainlinkOracle,
  Directory,
  Event,
  LiquidSplit,
  PassThroughWallet,
  RecipientAmount,
  Relation,
  Role,
  Split,
  StateRecord,
  Swapper,
  Token,
  TokenAmount,
  UniV3Oracle,
  UnknownOracle,
  Vesting,
  Waterfall,
  WithdrawConfig,
} from '~/spx/records/spx/v1/records_pb'

const toHex = (bytes: Uint8Array): string => {
  let out = ''
  for (let i = 0; i < bytes.length; i++) {
    out += bytes[i].toString(16).padStart(2, '0')
  }
  return out
}

// Field number of StateRecord's token_amount. A Delete names the key it
// removes by field number.
const RECORD_TOKEN_AMOUNT = 11
// Field number of recipient_amount, keyed by (recipient, token).
const RECORD_RECIPIENT_AMOUNT = 15

const FIELD_OF_CASE: { [recordCase: string]: number } = {
  account: 1,
  split: 2,
  waterfall: 3,
  vesting: 4,
  liquidSplit: 5,
  swapper: 6,
  passThroughWallet: 7,
  univ3Oracle: 8,
  chainlinkOracle: 9,
  unknownOracle: 10,
  tokenAmount: RECORD_TOKEN_AMOUNT,
  withdrawConfig: 12,
  basicContract: 13,
}

const amountKey = (
  kind: number,
  contract: Uint8Array,
  token: Uint8Array,
): string => `${RECORD_TOKEN_AMOUNT}:${kind}:${toHex(contract)}:${toHex(token)}`

const recipientAmountKey = (recipient: Uint8Array, token: Uint8Array): string =>
  `${RECORD_RECIPIENT_AMOUNT}:${toHex(recipient)}:${toHex(token)}`

// The folded state stream: the last record per key.
export type State = {
  account?: Account
  split?: Split
  waterfall?: Waterfall
  vesting?: Vesting
  liquidSplit?: LiquidSplit
  swapper?: Swapper
  passThroughWallet?: PassThroughWallet
  univ3Oracle?: UniV3Oracle
  chainlinkOracle?: ChainlinkOracle
  unknownOracle?: UnknownOracle
  withdrawConfig?: WithdrawConfig
  basicContract?: BasicContract
  // In key order: (kind, contract, token).
  amounts: TokenAmount[]
  // What each recipient of this split (or of the split behind this liquid
  // split) earned from it and withdrew, per token: copies of the recipients'
  // own amounts, so that the list of recipients needs no other object.
  recipientAmounts: RecipientAmount[]
}

export const foldState = (records: StateRecord[]): State => {
  const folded = new Map<string, StateRecord>()

  records.forEach((record) => {
    const { case: recordCase, value } = record.record
    if (recordCase === 'delete') {
      const key = value.key
      if (!key) return
      folded.delete(
        key.record === RECORD_TOKEN_AMOUNT
          ? amountKey(key.kind, key.contract, key.token)
          : key.record === RECORD_RECIPIENT_AMOUNT
            ? recipientAmountKey(key.recipient, key.token)
            : `${key.record}`,
      )
    } else if (recordCase === 'tokenAmount') {
      folded.set(amountKey(value.kind, value.contract, value.token), record)
    } else if (recordCase === 'recipientAmount') {
      folded.set(recipientAmountKey(value.recipient, value.token), record)
    } else if (recordCase !== undefined) {
      // A kind this version does not know has no case and is skipped.
      folded.set(`${FIELD_OF_CASE[recordCase]}`, record)
    }
  })

  const state: State = { amounts: [], recipientAmounts: [] }
  const keys = [...folded.keys()].sort()
  keys.forEach((key) => {
    const record = folded.get(key)!.record
    if (record.case === 'tokenAmount') state.amounts.push(record.value)
    else if (record.case === 'recipientAmount') {
      state.recipientAmounts.push(record.value)
    } else if (record.case !== undefined && record.case !== 'delete') {
      // Each case name is the State field of the same name and type.
      ;(state as { [field: string]: unknown })[record.case] = record.value
    }
  })

  return state
}

const relationKey = (relation: Relation): string =>
  `${relation.role}:${toHex(relation.contract)}:${relation.idx}`

type SealedInfo = { chunks: number; records: number }

const sealedInfo = (
  directory: Directory | undefined,
  stream: number,
): SealedInfo => {
  const info = directory?.streams.find((entry) => entry.stream === stream)
  return {
    chunks: info?.sealedChunks ?? 0,
    records: Number(info?.sealedRecords ?? 0),
  }
}

const expectKind = (container: Container, kind: number, key: string) => {
  if (container.kind !== kind) {
    throw new FormatError(`${key} has kind ${container.kind}, expected ${kind}`)
  }
}

const loadChunk = <T>(
  key: string,
  stream: number,
  decode: (record: Uint8Array) => T,
): Promise<T[]> =>
  loadObject(key, true, async (bytes) => {
    // The directory of a head names this object, so it has to exist.
    if (!bytes) throw new FormatError(`${key} is missing`)
    const container = parseContainer(bytes)
    expectKind(container, KIND_SEALED, key)
    return streamRecords(container, stream, decode)
  })

const decodeEvent = (record: Uint8Array) => fromBinary(EventSchema, record)
const decodeRelation = (record: Uint8Array) =>
  fromBinary(RelationSchema, record)
const decodeState = (record: Uint8Array) =>
  fromBinary(StateRecordSchema, record)
const decodeDirectory = (record: Uint8Array) =>
  fromBinary(DirectorySchema, record)

export class AccountFile {
  readonly chainId: number
  // 40 hex digits, lower case, no 0x.
  readonly address: string
  readonly state: State
  // Events of the head, oldest first.
  private headEvents: Event[]
  // Relation records of the head, in the order they were written.
  private headRelations: Relation[]
  private sealedEvents: SealedInfo
  private sealedRelations: SealedInfo

  constructor(
    chainId: number,
    address: string,
    state: State,
    directory: Directory | undefined,
    headEvents: Event[],
    headRelations: Relation[],
  ) {
    this.chainId = chainId
    this.address = address
    this.state = state
    this.headEvents = headEvents
    this.headRelations = headRelations
    this.sealedEvents = sealedInfo(directory, STREAM_EVT)
    this.sealedRelations = sealedInfo(directory, STREAM_REL)
  }

  get eventCount(): number {
    return this.sealedEvents.records + this.headEvents.length
  }

  get eventChunkCount(): number {
    return this.sealedEvents.chunks
  }

  // Events of one sealed chunk, oldest first.
  eventChunk(n: number): Promise<Event[]> {
    return loadChunk(
      eventChunkKey(this.chainId, this.address, n),
      STREAM_EVT,
      decodeEvent,
    )
  }

  // Events newest first: the head backwards, then the sealed chunks from the
  // highest number down. A chunk is only fetched when the consumer gets
  // that far.
  async *eventsNewestFirst(): AsyncGenerator<Event> {
    for (let i = this.headEvents.length - 1; i >= 0; i--) {
      yield this.headEvents[i]
    }
    for (let n = this.sealedEvents.chunks - 1; n >= 0; n--) {
      const chunk = await this.eventChunk(n)
      for (let i = chunk.length - 1; i >= 0; i--) yield chunk[i]
    }
  }

  // The newest `limit` events, newest first.
  async events(limit: number): Promise<Event[]> {
    const out: Event[] = []
    if (limit <= 0) return out
    for await (const event of this.eventsNewestFirst()) {
      out.push(event)
      if (out.length >= limit) break
    }
    return out
  }

  // Finds one event of this account. Events are ordered by (timestamp, log
  // index, id), so the sealed chunks can be searched by bisection.
  async findEvent(
    timestamp: bigint,
    matches: (event: Event) => boolean,
  ): Promise<Event | undefined> {
    const inHead = this.headEvents.find(matches)
    if (inHead) return inHead

    let low = 0
    let high = this.sealedEvents.chunks - 1
    while (low <= high) {
      const mid = (low + high) >> 1
      const chunk = await this.eventChunk(mid)
      if (chunk.length === 0) return undefined
      if (timestamp < chunk[0].timestamp) high = mid - 1
      else if (timestamp > chunk[chunk.length - 1].timestamp) low = mid + 1
      else {
        // Events of one second can spill into the neighbouring chunks.
        const found = chunk.find(matches)
        if (found) return found
        const before =
          mid > low && chunk[0].timestamp === timestamp
            ? (await this.eventChunk(mid - 1)).find(matches)
            : undefined
        if (before) return before
        return mid < high && chunk[chunk.length - 1].timestamp === timestamp
          ? (await this.eventChunk(mid + 1)).find(matches)
          : undefined
      }
    }
    return undefined
  }

  // Live relations, newest first, until `done` says it has seen enough.
  // Relations are keyed by (role, contract, idx): reading backwards, the
  // first record of a key is the one that counts, and if it says `removed`
  // the key is gone.
  async relations(
    wanted: (relation: Relation) => boolean,
    done: (found: Relation[]) => boolean,
  ): Promise<Relation[]> {
    const seen = new Set<string>()
    const found: Relation[] = []

    const take = (records: Relation[]): boolean => {
      for (let i = records.length - 1; i >= 0; i--) {
        const relation = records[i]
        const key = relationKey(relation)
        if (seen.has(key)) continue
        seen.add(key)
        if (relation.removed || !wanted(relation)) continue
        found.push(relation)
        if (done(found)) return true
      }
      return false
    }

    if (take(this.headRelations)) return found
    for (let n = this.sealedRelations.chunks - 1; n >= 0; n--) {
      const chunk = await loadChunk(
        relationChunkKey(this.chainId, this.address, n),
        STREAM_REL,
        decodeRelation,
      )
      if (take(chunk)) return found
    }
    return found
  }

  // The newest `limit` live relations of one role.
  relationsByRole(role: Role, limit: number): Promise<Relation[]> {
    return this.relations(
      (relation) => relation.role === role,
      (found) => found.length >= limit,
    )
  }
}

// Loads an account. Returns null for an address the store has no object
// for: an address without Splits activity on that chain.
export const loadAccount = (
  chainId: number,
  address: string,
): Promise<AccountFile | null> => {
  const key = headKey(chainId, address)
  return loadObject(key, false, async (bytes) => {
    if (!bytes) return null
    const head = parseContainer(bytes)
    expectKind(head, KIND_HEAD, key)

    const [directories, headState, headRelations, headEvents] =
      await Promise.all([
        streamRecords(head, STREAM_DIR, decodeDirectory),
        streamRecords(head, STREAM_STATE, decodeState),
        streamRecords(head, STREAM_REL, decodeRelation),
        streamRecords(head, STREAM_EVT, decodeEvent),
      ])
    // The last directory record wins.
    const directory = directories.at(-1)

    // The records of the large state object come first, then the head's.
    const largeState = directory?.largeState
      ? await loadChunk(
          largeStateKey(chainId, address, directory.largeState - 1),
          STREAM_STATE,
          decodeState,
        )
      : []

    return new AccountFile(
      chainId,
      address,
      foldState([...largeState, ...headState]),
      directory,
      headEvents,
      headRelations,
    )
  })
}

// The token registry of a chain, by address (40 hex digits, lower case).
export const loadTokens = (chainId: number): Promise<Map<string, Token>> => {
  const key = tokensKey(chainId)
  const decodeToken = (record: Uint8Array) => fromBinary(TokenSchema, record)

  return loadObject(key, false, async (bytes) => {
    const tokens = new Map<string, Token>()
    if (!bytes) return tokens
    const head = parseContainer(bytes)
    expectKind(head, KIND_REGISTRY, key)

    const directory = (
      await streamRecords(head, STREAM_DIR, decodeDirectory)
    ).at(-1)
    const { chunks } = sealedInfo(directory, STREAM_TOKENS)
    const sealed = await Promise.all(
      Array.from({ length: chunks }, (_, n) =>
        loadChunk(registryChunkKey(key, n), STREAM_TOKENS, decodeToken),
      ),
    )
    const inHead = await streamRecords(head, STREAM_TOKENS, decodeToken)
    // Later records replace earlier ones.
    ;[...sealed.flat(), ...inHead].forEach((token) =>
      tokens.set(toHex(token.address), token),
    )
    return tokens
  })
}

export type Manifest = {
  formatVersion: number
  chains: { id: number; name: string; frozen: boolean }[]
}

export type Cursor = {
  block: number
  batch: number
  // When the cursor was written (RFC 3339). Not the time of the block.
  time: string
  // The time the block was mined. Older stores do not have it.
  blockTime?: number | string
  frozen: boolean
}

const decodeJson =
  <T>(key: string) =>
  (bytes: Uint8Array | null): T | null => {
    if (!bytes) return null
    try {
      return JSON.parse(new TextDecoder().decode(bytes)) as T
    } catch {
      throw new FormatError(`${key} is not JSON`)
    }
  }

export const loadManifest = (): Promise<Manifest | null> =>
  loadObject(manifestKey(), false, decodeJson<Manifest>(manifestKey()))

export const loadCursor = (chainId: number): Promise<Cursor | null> =>
  loadObject(cursorKey(chainId), false, decodeJson<Cursor>(cursorKey(chainId)))
