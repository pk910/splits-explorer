// What the rewritten loaders share: access to accounts of the object store
// by the chain names the resolvers use, and the events seen so far.
//
// The old server looked events up by id across all accounts (an event's
// upstream event, the events derived from it, the balance rows that hang off
// it). The store has no such index; instead an event carries copies of its
// upstream event and of its children (docs/format.md 3.4). Every event the
// loaders hand out is therefore remembered here together with what it
// carries, and the by-id lookups of the resolvers are answered from that.

import { CHAIN_NAME_TO_ID } from '~/gql/constants'
import { AccountFile, loadAccount } from '~/spx/account'
import { addressKey } from '~/spx/keys'
import {
  address,
  eventId,
  eventRow,
  fundsBalanceRows,
  swapDiversifierBalanceRows,
  upstreamEventId,
} from '~/spx/rows'

import type { Event } from '~/spx/records/spx/v1/records_pb'

export type EventRow = ReturnType<typeof eventRow>
type FundsBalanceRow = ReturnType<typeof fundsBalanceRows>[number]
type SwapBalanceRow = ReturnType<typeof swapDiversifierBalanceRows>[number]

export type LoadedAccount = {
  file: AccountFile
  // 0x-prefixed lower-case address: the row id.
  id: string
  chain: string
}

// Loads the account of an address by chain name. Null if the chain is not
// one the explorer knows, the id is not an address, or the store has no
// object for it.
export const loadByChainName = async (
  chain: string,
  id: string,
): Promise<LoadedAccount | null> => {
  const chainId = CHAIN_NAME_TO_ID[chain]
  const key = addressKey(id)
  if (chainId === undefined || key === undefined) return null
  const file = await loadAccount(chainId, key)
  return file && { file, id: `0x${key}`, chain }
}

type Known = {
  row: EventRow
  event: Event
  // False for a copy embedded in another event: it lacks its own children
  // and upstream event.
  full: boolean
}

// Remembered entries per map. The oldest are dropped beyond it; an event
// with 1,500 children alone takes 1,500.
const MAX_ENTRIES = 50_000

const remember = <V>(map: Map<string, V>, key: string, value: V) => {
  map.delete(key)
  map.set(key, value)
  if (map.size > MAX_ENTRIES) {
    const oldest = map.keys().next().value
    if (oldest !== undefined) map.delete(oldest)
  }
}

const events = new Map<string, Known>()
const children = new Map<string, EventRow[]>()
const fundsBalances = new Map<string, FundsBalanceRow[]>()
const swapBalancesByEvent = new Map<string, SwapBalanceRow[]>()
const swapBalancesById = new Map<string, SwapBalanceRow>()
// Where an event that is referred to by id, but not carried as a copy, can
// be read: the account it belongs to and its time.
const eventLocations = new Map<string, { account: string; timestamp: bigint }>()

const eventKey = (chain: string, id: string) => `${chain}|${id.toLowerCase()}`
const childKey = (chain: string, type: string, upstreamId: string) =>
  `${chain}|${type}|${upstreamId.toLowerCase()}`

const rememberCopy = (chain: string, row: EventRow, event: Event) => {
  const key = eventKey(chain, row.id)
  // A copy never replaces the event itself.
  if (!events.get(key)?.full) remember(events, key, { row, event, full: false })
}

const OWNER_SWAP_EVENT = 'ownerSwapDiversifierFundsEvent'
const SWAP_BALANCE_DATA_KEY = 'swapDiversifierFundsBalance'

// The id of the owner's event a receiving event's swap balance belongs to:
// the balance row's id without its last three parts.
const ownerEventIdOfBalance = (event: Event): string | null => {
  const balanceId =
    event.swapBalances[0]?.rawId ||
    event.data.find((pair) => pair.key === SWAP_BALANCE_DATA_KEY)?.value
  const parts = balanceId?.split('-') ?? []
  return parts.length > 3 ? parts.slice(0, -3).join('-') : null
}

// Remembers an event of `owner` (a row id) with everything it carries and
// returns its row.
export const registerEvent = (
  chain: string,
  owner: string,
  event: Event,
): EventRow => {
  const upstreamId = upstreamEventId(event)
  const row = eventRow(chain, owner, event, upstreamId)
  const key = eventKey(chain, row.id)
  if (events.get(key)?.full) return events.get(key)!.row
  remember(events, key, { row, event, full: true })

  const upstream = event.upstreamEvent
  if (upstream) {
    rememberCopy(
      chain,
      eventRow(
        chain,
        address(upstream.account),
        upstream,
        upstream.upstreamRawId || null,
      ),
      upstream,
    )
  }

  const byType = new Map<string, EventRow[]>()
  event.children.forEach((child) => {
    const childRow = eventRow(chain, address(child.account), child, row.id)
    rememberCopy(chain, childRow, child)
    const type = childRow.eventType ?? ''
    byType.set(type, [...(byType.get(type) ?? []), childRow])
  })
  byType.forEach((rows, type) =>
    remember(children, childKey(chain, type, row.id), rows),
  )

  if (event.balances.length > 0) {
    remember(fundsBalances, key, fundsBalanceRows(chain, event))
  }

  if (event.swapBalances.length > 0) {
    // On the owner's event these are its rows. On a receiving event it is a
    // copy of the one row the event refers to; that row belongs to the
    // owner's event, which the receiving event names only through the row's
    // id, "{owner event id}-{account}-{input token}-{output token}". The
    // owner's event is an event of the upstream account, in the same block.
    const isOwnerEvent = row.eventType === OWNER_SWAP_EVENT
    const ownerEventId = isOwnerEvent
      ? row.id
      : (upstreamId ?? ownerEventIdOfBalance(event))
    const rows = swapDiversifierBalanceRows(chain, event, ownerEventId)
    if (isOwnerEvent) remember(swapBalancesByEvent, key, rows)
    rows.forEach((balance) =>
      remember(swapBalancesById, eventKey(chain, balance.id), balance),
    )
    if (!isOwnerEvent && ownerEventId && row.upstreamAccount) {
      remember(eventLocations, eventKey(chain, ownerEventId), {
        account: row.upstreamAccount,
        timestamp: event.timestamp,
      })
    }
  }

  return row
}

// Makes sure the event with this id is known in full, not only as a copy:
// reads it from the account it belongs to.
const completeEvent = async (chain: string, id: string): Promise<boolean> => {
  const known = events.get(eventKey(chain, id))
  if (!known) return false
  if (known.full) return true

  const owner = await loadByChainName(chain, known.row.account)
  const event = await owner?.file.findEvent(
    known.event.timestamp,
    (candidate) => eventId(candidate) === known.row.id,
  )
  if (!owner || !event) return false
  registerEvent(chain, owner.id, event)
  return true
}

// An event by id: one the loaders have handed out or seen a copy of, or one
// whose place an event has named.
export const knownEvent = async (
  chain: string,
  id: string,
): Promise<EventRow | undefined> => {
  const key = eventKey(chain, id)
  const known = events.get(key)
  if (known) return known.row

  const location = eventLocations.get(key)
  const owner = location && (await loadByChainName(chain, location.account))
  const event = await owner?.file.findEvent(
    location!.timestamp,
    (candidate) => eventId(candidate).toLowerCase() === id.toLowerCase(),
  )
  return owner && event ? registerEvent(chain, owner.id, event) : undefined
}

// The events of one type that derive from the event with this id.
export const childEvents = async (
  chain: string,
  type: string,
  upstreamId: string,
): Promise<EventRow[] | undefined> => {
  if (!(await completeEvent(chain, upstreamId))) return undefined
  return children.get(childKey(chain, type, upstreamId))
}

export const knownFundsBalances = async (
  chain: string,
  id: string,
): Promise<FundsBalanceRow[]> => {
  await completeEvent(chain, id)
  return fundsBalances.get(eventKey(chain, id)) ?? []
}

export const knownSwapBalances = async (
  chain: string,
  id: string,
): Promise<SwapBalanceRow[]> => {
  await completeEvent(chain, id)
  return swapBalancesByEvent.get(eventKey(chain, id)) ?? []
}

export const knownSwapBalance = (
  chain: string,
  id: string,
): SwapBalanceRow | undefined => swapBalancesById.get(eventKey(chain, id))

// A loader with the interface the resolvers use (`load`, `loadMany`). Within
// one GraphQL request a key is resolved once.
export class KeyLoader<V> {
  private results = new Map<string, Promise<V>>()
  private resolve: (key: string) => Promise<V>

  constructor(resolve: (key: string) => Promise<V>) {
    this.resolve = resolve
  }

  load(key: string): Promise<V> {
    const hit = this.results.get(key)
    if (hit) return hit
    const result = this.resolve(key)
    this.results.set(key, result)
    return result
  }

  // Like DataLoader: a failed key gives its Error instead of rejecting.
  loadMany(keys: readonly string[]): Promise<(V | Error)[]> {
    return Promise.all(
      keys.map((key) =>
        this.load(key).catch((error) =>
          error instanceof Error ? error : new Error(String(error)),
        ),
      ),
    )
  }
}
