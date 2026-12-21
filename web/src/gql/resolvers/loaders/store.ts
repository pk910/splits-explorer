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
  accountTypeName,
  address,
  eventId,
  eventRow,
  fundsBalanceRows,
  referencedAccountTypes,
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
  if (!file) return null
  noteAccountTypes(chain, `0x${key}`, file)
  return { file, id: `0x${key}`, chain }
}

// The account types of addresses, as far as the objects read so far say:
// an account's own type, and the types its records give for the addresses
// they name (recipients, holders, controller, owner, beneficiary, ...).
// With these, a reference to an account that is asked only what it is can
// be answered without reading that account. null: the address has no
// account record.
const accountTypes = new Map<string, string | null>()
const notedFiles = new WeakSet<AccountFile>()

const typeKey = (chain: string, id: string) => `${chain}|${id.toLowerCase()}`

export const noteAccountType = (
  chain: string,
  id: string,
  type: string | null,
): void => remember(accountTypes, typeKey(chain, id), type)

const noteAccountTypes = (chain: string, id: string, file: AccountFile) => {
  if (notedFiles.has(file)) return
  notedFiles.add(file)
  referencedAccountTypes(file.state).forEach((reference) =>
    noteAccountType(chain, reference.address, reference.type),
  )
  // What the account says about itself counts for more than a copy.
  noteAccountType(
    chain,
    id,
    file.state.account ? accountTypeName(file.state.account.type) : null,
  )
}

// undefined: not known. null: known to have no account record.
export const knownAccountType = (
  chain: string,
  id: string,
): string | null | undefined => accountTypes.get(typeKey(chain, id))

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
const eventKey = (chain: string, id: string) => `${chain}|${id.toLowerCase()}`
const childKey = (chain: string, type: string, upstreamId: string) =>
  `${chain}|${type}|${upstreamId.toLowerCase()}`

const rememberCopy = (chain: string, row: EventRow, event: Event) => {
  const key = eventKey(chain, row.id)
  // A copy never replaces the event itself.
  if (events.get(key)?.full) return
  remember(events, key, { row, event, full: false })
  // A copy carries the token amounts of a pass-through.
  if (event.balances.length > 0) {
    remember(fundsBalances, key, fundsBalanceRows(chain, event))
  }
}

// Two events derive from one transfer: one for each side. An event names
// the other side as its counterparty, which stands in for the sibling event
// without reading the upstream account, where both are listed.
const SIBLING_TYPE: { [eventType: string]: string } = {
  fromUserControlTransferEvent: 'toUserControlTransferEvent',
  toUserControlTransferEvent: 'fromUserControlTransferEvent',
  nftAddedEvent: 'nftRemovedEvent',
  nftRemovedEvent: 'nftAddedEvent',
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
  if (row.upstreamAccount && event.upstreamAccountType !== 0) {
    noteAccountType(chain, row.upstreamAccount, row.upstreamAccountType)
  }
  const key = eventKey(chain, row.id)
  if (events.get(key)?.full) return events.get(key)!.row
  remember(events, key, { row, event, full: true })

  const upstream = event.upstreamEvent
  const siblingType = SIBLING_TYPE[row.eventType ?? '']
  if (upstream && siblingType && upstreamId) {
    // No counterparty: a mint or a burn, or the other side has no event.
    const sibling: EventRow[] = row.counterparty
      ? [
          {
            ...row,
            id: `${siblingType}-of-${upstreamId}`,
            eventType: siblingType,
            account: row.counterparty,
            counterparty: owner,
          },
        ]
      : []
    const siblingKey = childKey(chain, siblingType, upstreamId)
    if (!children.has(siblingKey)) remember(children, siblingKey, sibling)
    // The upstream event's entry for this event is this event.
    remember(children, childKey(chain, row.eventType ?? '', upstreamId), [row])
  }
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
      // The owner's event is an event of the upstream account in the same
      // transaction. What is asked of it from here is whose it is and in
      // which transaction, and both are known.
      const ownerKey = eventKey(chain, ownerEventId)
      if (!events.has(ownerKey)) {
        remember(events, ownerKey, {
          row: {
            ...row,
            id: ownerEventId,
            eventType: OWNER_SWAP_EVENT,
            account: row.upstreamAccount,
            upstreamAccount: null,
            upstreamAccountType: null,
            upstreamEventId: null,
            counterparty: null,
            data: null,
          },
          event,
          full: false,
        })
      }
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

// An event by id: one the loaders have handed out, or a copy of one.
export const knownEvent = async (
  chain: string,
  id: string,
): Promise<EventRow | undefined> => events.get(eventKey(chain, id))?.row

// The events of one type that derive from the event with this id.
export const childEvents = async (
  chain: string,
  type: string,
  upstreamId: string,
): Promise<EventRow[] | undefined> => {
  // Known from the events themselves: children of a full event, and the
  // sibling of a transfer.
  const known = children.get(childKey(chain, type, upstreamId))
  if (known) return known
  if (!(await completeEvent(chain, upstreamId))) return undefined
  return children.get(childKey(chain, type, upstreamId))
}

export const knownFundsBalances = async (
  chain: string,
  id: string,
): Promise<FundsBalanceRow[]> => {
  const known = fundsBalances.get(eventKey(chain, id))
  if (known) return known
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
