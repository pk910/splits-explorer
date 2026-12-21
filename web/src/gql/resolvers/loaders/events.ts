// The event queries of the resolvers, reading the object store.
//
// Upstream (github.com/0xSplits/explorer, server/src/graphql/resolvers/
// loaders/events.ts) these query the account_events table.

import { CHAIN_ID_TO_NAME } from '~/gql/constants'
import { AccountType } from '~/gql/db/types/enums'
import { loadByChainName, registerEvent } from '~/gql/resolvers/loaders/store'
import { eventTypeName } from '~/spx/rows'

import type { EventType } from '~/gql/db/types/events'
import type { EventRow } from '~/gql/resolvers/loaders/store'
import type { AccountEventsQueryArgs } from '~/gql/resolvers/types'
import type { Event } from '~/spx/records/spx/v1/records_pb'

const MAX_PAGE_SIZE = 1000

// NOTE: These event types are excluded from the account events queries.
// The store holds none of them as an event of its own (architecture.md D14);
// the filter stays for stores written by a later indexer.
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
    throw new Error(
      'accountEvents needs accountFilters: the data store is read by address and has no feed over all accounts',
    )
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
