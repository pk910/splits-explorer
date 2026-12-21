// The event queries of the resolvers, reading the object store.
//
// Upstream (github.com/0xSplits/explorer, server/src/graphql/resolvers/
// loaders/events.ts) these query the account_events table.

import { CHAIN_ID_TO_NAME, CHAIN_NAME_TO_ID } from '~/gql/constants'
import { AccountType } from '~/gql/db/types/enums'
import { loadByChainName, registerEvent } from '~/gql/resolvers/loaders/store'
import { feedEventId, loadFeed } from '~/spx/feed'
import { accountTypeName, address, eventId, eventTypeName } from '~/spx/rows'

import type { EventType } from '~/gql/db/types/events'
import type { EventRow } from '~/gql/resolvers/loaders/store'
import type { AccountEventsQueryArgs } from '~/gql/resolvers/types'
import type { Event, FeedEntry } from '~/spx/records/spx/v1/records_pb'

const MAX_PAGE_SIZE = 1000

// NOTE: These event types are excluded from the account events queries.
// The store holds none of them as an event of its own: the original server
// never showed the two warehouse transfer types, and a token withdrawal is
// kept inside its withdrawal event. The filter stays for stores written by
// a later indexer.
const EXCLUDED_EVENT_TYPES: string[] = [
  'warehouseReceivedTransferEvent',
  'warehouseTransferEvent',
  'tokenWithdrawalEvent',
]

const ACCOUNT_TYPE_TO_EVENT_TYPES: {
  [key in AccountType]: EventType[]
} = {
  [AccountType.user]: [
    'withdrawalEvent',
    'warehouseWithdrawEvent',
    'receiveDistributionEvent',
    'distributeDistributionEvent',
    'fromUserControlTransferEvent',
    'toUserControlTransferEvent',
    'recipientAddedEvent',
    'recipientRemovedEvent',
    'waterfallRecipientAddedEvent',
    'receiveWaterfallFundsEvent',
    'receiveNonWaterfallFundsEvent',
    'swapperBeneficiaryAddedEvent',
    'swapperBeneficiaryRemovedEvent',
    'receiveSwappedFundsEvent',
    'receivePassThroughFundsEvent',
    'receiveOwnerSwappedDiversifierFundsEvent',
    'nftAddedEvent',
    'nftRemovedEvent',
    'receiveVestedFundsEvent',
  ],
  [AccountType.split]: [
    'setSplitEvent',
    'distributionEvent',
    'controlTransferEvent',
  ],
  [AccountType.splitV2]: [
    'setSplitEvent',
    'controlTransferEvent',
    'distributionEvent',
    'distributionPausedEvent',
    'distributionFeeUpdatedEvent',
  ],
  [AccountType.splitV2o1]: [
    'setSplitEvent',
    'controlTransferEvent',
    'distributionEvent',
    'distributionPausedEvent',
    'distributionFeeUpdatedEvent',
  ],
  [AccountType.splitV2o2]: [
    'setSplitEvent',
    'controlTransferEvent',
    'distributionEvent',
    'distributionPausedEvent',
    'distributionFeeUpdatedEvent',
  ],
  [AccountType.vesting]: [
    'createVestingModuleEvent',
    'createVestingStreamEvent',
    'releaseVestingFundsEvent',
  ],
  [AccountType.waterfall]: [
    'createWaterfallModuleEvent',
    'waterfallFundsEvent',
    'recoverNonWaterfallFundsEvent',
  ],
  [AccountType.liquidSplit]: ['createLiquidSplitEvent', 'nftTransferEvent'],
  [AccountType.swapper]: [
    'createSwapperEvent',
    'updateSwapperBeneficiaryEvent',
    'updateSwapperTokenEvent',
    'updateSwapperOracleEvent',
    'updateDefaultScaledOfferFactorEvent',
    'updateScaledOfferFactorOverridesEvent',
    'swapFundsEvent',
  ],
  [AccountType.passThroughWallet]: [
    'createPassThroughWalletEvent',
    'updatePassThroughAccountEvent',
    'passThroughFundsEvent',
    'ownerSwapDiversifierFundsEvent',
  ],
}

const isExcluded = (event: Event): boolean =>
  EXCLUDED_EVENT_TYPES.includes(eventTypeName(event.type) ?? '')

// The newest events of one account, newest first.
export const fetchAccountEvents = async (
  accountId: string,
  chainName?: string,
  options?: {
    first?: number
  },
): Promise<EventRow[]> => {
  const first = options?.first ?? MAX_PAGE_SIZE
  if (first > MAX_PAGE_SIZE) {
    throw new Error(`first must be ${MAX_PAGE_SIZE} or less`)
  }
  if (!chainName) {
    // The store is keyed by chain; the resolvers always name one.
    throw new Error('Account events need a chain')
  }

  const account = await loadByChainName(chainName, accountId)
  if (!account) return []

  const rows: EventRow[] = []
  if (first <= 0) return rows
  for await (const event of account.file.eventsNewestFirst()) {
    if (isExcluded(event)) continue
    rows.push(registerEvent(account.chain, account.id, event))
    if (rows.length >= first) break
  }
  return rows
}

const chainNameOf = (chainId: string, what: string): string => {
  const chainName = CHAIN_ID_TO_NAME[parseInt(chainId)]
  if (!chainName) throw new Error(`Invalid ${what}: ${chainId}`)
  return chainName
}

type Feed = {
  chain: string
  owner: string
  events: AsyncGenerator<Event>
  // The next event of the feed, undefined at its end.
  next?: Event
}

const isNewer = (a: Event, b: Event): boolean =>
  a.timestamp !== b.timestamp
    ? a.timestamp > b.timestamp
    : a.logIndex > b.logIndex

type FeedSource = {
  chain: string
  entries: AsyncGenerator<FeedEntry>
  // The next entry of the feed, undefined at its end.
  next?: FeedEntry
}

const isNewerEntry = (a: FeedEntry, b: FeedEntry): boolean =>
  a.timestamp !== b.timestamp
    ? a.timestamp > b.timestamp
    : a.logIndex > b.logIndex

// The activity feed over all contracts: the per-chain feeds of the store,
// merged newest first by (timestamp, log index). An entry of a feed names
// an event; the event is read from the account object of its contract.
//
// The feed lists every event filed under a contract. Shown are the event
// types the original feed showed for the contract's type, which leaves out,
// for example, what a split received as a recipient of another split.
const executeFeedQuery = async ({
  chainIdFilters,
  accountTypeFilters,
  upstreamAccountFilters,
  latestTimestamp,
  latestLogIndex,
  first,
}: Omit<AccountEventsQueryArgs, 'accountFilters'>): Promise<EventRow[]> => {
  const chains =
    chainIdFilters && chainIdFilters.length > 0
      ? chainIdFilters.map((chainId) => chainNameOf(chainId, 'chainId filter'))
      : Object.values(CHAIN_ID_TO_NAME)
  const accountTypes =
    accountTypeFilters && accountTypeFilters.length > 0
      ? new Set<string>(accountTypeFilters)
      : undefined
  const upstreamAccounts =
    upstreamAccountFilters && upstreamAccountFilters.length > 0
      ? new Set(
          upstreamAccountFilters.map(
            ({ id, chainId }) =>
              `${chainNameOf(chainId, 'upstreamAccountFilter chainId')}|${id.toLowerCase()}`,
          ),
        )
      : undefined

  // What can be told from the entry alone, before its event is read.
  const isCandidate = (entry: FeedEntry): boolean => {
    const accountType = accountTypeName(entry.accountType) ?? ''
    if (accountTypes && !accountTypes.has(accountType)) return false
    if (latestTimestamp != null && latestLogIndex != null) {
      const timestamp = Number(entry.timestamp)
      return (
        timestamp < latestTimestamp ||
        (timestamp === latestTimestamp &&
          Number(entry.logIndex) < latestLogIndex)
      )
    }
    return true
  }

  const advance = async (source: FeedSource): Promise<FeedSource> => {
    for (;;) {
      const { value, done } = await source.entries.next()
      if (done) {
        source.next = undefined
        return source
      }
      if (isCandidate(value)) {
        source.next = value
        return source
      }
    }
  }

  const feeds = await Promise.all(
    [...new Set(chains)].map(async (chain) => ({
      chain,
      feed: await loadFeed(CHAIN_NAME_TO_ID[chain]),
    })),
  )
  const sources = await Promise.all(
    feeds.flatMap(({ chain, feed }) =>
      feed ? [advance({ chain, entries: feed.newestFirst() })] : [],
    ),
  )

  // The next `count` entries over all chains, newest first.
  const take = async (count: number) => {
    const taken: { chain: string; entry: FeedEntry }[] = []
    while (taken.length < count) {
      let newest: FeedSource | undefined
      sources.forEach((source) => {
        if (
          source.next &&
          (!newest?.next || isNewerEntry(source.next, newest.next))
        ) {
          newest = source
        }
      })
      const source = newest as FeedSource | undefined
      if (!source?.next) break
      taken.push({ chain: source.chain, entry: source.next })
      await advance(source)
    }
    return taken
  }

  // The event an entry names, if it is one the feed shows.
  const resolve = async (
    chain: string,
    entry: FeedEntry,
  ): Promise<EventRow | undefined> => {
    const id = feedEventId(entry)
    const account = await loadByChainName(chain, address(entry.contract))
    const event = await account?.file.findEvent(
      entry.timestamp,
      (candidate) => eventId(candidate) === id,
    )
    if (!account || !event || isExcluded(event)) return undefined

    const accountType = accountTypeName(entry.accountType) as AccountType
    const shown: string[] = ACCOUNT_TYPE_TO_EVENT_TYPES[accountType] ?? []
    if (!shown.includes(eventTypeName(event.type) ?? '')) return undefined

    const row = registerEvent(account.chain, account.id, event)
    if (
      upstreamAccounts &&
      !(
        row.upstreamAccount &&
        upstreamAccounts.has(`${chain}|${row.upstreamAccount}`)
      )
    ) {
      return undefined
    }
    return row
  }

  // Entries are taken in the order of the feed and their events read
  // together, as many at a time as the page still lacks.
  const rows: EventRow[] = []
  while (rows.length < first) {
    const batch = await take(first - rows.length)
    if (batch.length === 0) break
    const resolved = await Promise.all(
      batch.map(({ chain, entry }) => resolve(chain, entry)),
    )
    resolved.forEach((row) => {
      if (row) rows.push(row)
    })
  }

  return rows
}

// The activity feed over a set of accounts: their events merged, newest
// first by (timestamp, log index). Every account is read only as far back
// as the page needs.
export const executeAccountEventsQuery = async ({
  accountFilters,
  chainIdFilters,
  accountTypeFilters,
  upstreamAccountFilters,
  latestTimestamp,
  latestLogIndex,
  first,
}: AccountEventsQueryArgs): Promise<EventRow[]> => {
  if (first > MAX_PAGE_SIZE) {
    throw new Error(`first must be ${MAX_PAGE_SIZE} or less`)
  }
  if (!accountFilters || accountFilters.length === 0) {
    return executeFeedQuery({
      chainIdFilters,
      accountTypeFilters,
      upstreamAccountFilters,
      latestTimestamp,
      latestLogIndex,
      first,
    })
  }

  const chainNames = chainIdFilters?.map((chainId) =>
    chainNameOf(chainId, 'chainId filter'),
  )
  const eventTypes =
    accountTypeFilters && accountTypeFilters.length > 0
      ? new Set<string>(
          accountTypeFilters.flatMap(
            (accountType) => ACCOUNT_TYPE_TO_EVENT_TYPES[accountType],
          ),
        )
      : undefined
  const upstreamAccounts =
    upstreamAccountFilters && upstreamAccountFilters.length > 0
      ? new Set(
          upstreamAccountFilters.map(
            ({ id, chainId }) =>
              `${chainNameOf(chainId, 'upstreamAccountFilter chainId')}|${id.toLowerCase()}`,
          ),
        )
      : undefined

  const wanted = (chain: string, owner: string, event: Event): boolean => {
    const type = eventTypeName(event.type) ?? ''
    if (isExcluded(event)) return false
    if (eventTypes && !eventTypes.has(type)) return false
    if (latestTimestamp !== undefined && latestLogIndex !== undefined) {
      const timestamp = Number(event.timestamp)
      const isOlder =
        timestamp < latestTimestamp ||
        (timestamp === latestTimestamp &&
          Number(event.logIndex) < latestLogIndex)
      if (!isOlder) return false
    }
    if (upstreamAccounts) {
      const upstream = registerEvent(chain, owner, event).upstreamAccount
      if (!upstream || !upstreamAccounts.has(`${chain}|${upstream}`)) {
        return false
      }
    }
    return true
  }

  // The same account can be named twice; its events count once.
  const targets = new Map<string, { chain: string; id: string }>()
  accountFilters.forEach(({ id, chainId }) => {
    const chain = chainNameOf(chainId, 'accountFilter chainId')
    if (chainNames && chainNames.length > 0 && !chainNames.includes(chain)) {
      return
    }
    targets.set(`${chain}|${id.toLowerCase()}`, { chain, id })
  })

  const advance = async (feed: Feed): Promise<Feed> => {
    for (;;) {
      const { value, done } = await feed.events.next()
      if (done) {
        feed.next = undefined
        return feed
      }
      if (wanted(feed.chain, feed.owner, value)) {
        feed.next = value
        return feed
      }
    }
  }

  const loaded = await Promise.all(
    [...targets.values()].map(({ chain, id }) => loadByChainName(chain, id)),
  )
  const feeds = await Promise.all(
    loaded
      .filter((account) => !!account)
      .map((account) =>
        advance({
          chain: account.chain,
          owner: account.id,
          events: account.file.eventsNewestFirst(),
        }),
      ),
  )

  const rows: EventRow[] = []
  while (rows.length < first) {
    let newest: Feed | undefined
    feeds.forEach((feed) => {
      if (feed.next && (!newest?.next || isNewer(feed.next, newest.next))) {
        newest = feed
      }
    })
    const feed = newest as Feed | undefined
    if (!feed?.next) break
    rows.push(registerEvent(feed.chain, feed.owner, feed.next))
    await advance(feed)
  }

  return rows
}
