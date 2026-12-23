import { useCallback, useEffect, useMemo, useRef, useState } from 'react'

import { SupportedChainId } from '~/constants/chains'
import { loadAccountView, loadFeed, loadLineDetail } from '~/data'
import { summaryNeedsDetail } from '~/data/events'
import { ContinuedPager, MergedPager, RowPager } from '~/data/merge'
import { PagedSource } from '~/data/paging'
import { ActivityLine, FeedLine } from '~/data/types'
import { useAppSelector } from '~/hooks/redux'
import { useActivityTail } from '~/hooks/useActivityTail'
import { selectWeb3ConnectedChain } from '~/store/splitsSlice'
import { IAccount, IAccountEvent, IAccountType } from '~/types'
import { getAllChainIds } from '~/utils'
import { captureException } from '~/utils/errors'

const PAGE_SIZE = 40

export type AccountEventFilters = {
  // The addresses whose activity is shown. None: the activity of all
  // contracts.
  accountFilters?: IAccount[]
  // The chains to show. For the activity of all contracts, none means the
  // chains that are not testnets.
  chainIdFilters?: SupportedChainId[]
  // For the activity of all contracts: only contracts of these types.
  accountTypeFilters?: IAccountType['type'][]
  skip?: boolean
  // Events per page. Default: PAGE_SIZE.
  pageSize?: number
}

const newerFirst = (a: ActivityLine, b: ActivityLine): number =>
  b.event.timestamp - a.event.timestamp || b.event.logIndex - a.event.logIndex

const only = <T>(
  source: PagedSource<T>,
  keep: (row: T) => boolean,
): PagedSource<T> => ({
  ...source,
  first: source.first.filter(keep),
  loadPage: async (n) => (await source.loadPage(n)).filter(keep),
})

const sameLine = (line: ActivityLine): string =>
  `${line.event.chainId}-${line.event.transaction}-${line.event.logIndex}-${line.event.type}`

// The activity of all contracts on the chains that are not testnets. The
// newest lines come from the store's feed over all chains, which is one
// file; lines of other chains in it are left out. When they are used up,
// the list goes on with the feeds of the chains themselves, from where
// the first file ends.
const mainnetFeed = async (
  wanted: (line: FeedLine) => boolean,
): Promise<RowPager<ActivityLine>> => {
  const chains = getAllChainIds(false)
  const newest = (await loadFeed()).first.filter(
    (line) => chains.includes(line.event.chainId) && wanted(line),
  )
  return new ContinuedPager<ActivityLine>(newest, async () => {
    const last = newest.at(-1)
    const shown = new Set(newest.map(sameLine))
    const isOlder = (line: ActivityLine): boolean =>
      !last ||
      line.event.timestamp < last.event.timestamp ||
      (line.event.timestamp === last.event.timestamp &&
        !shown.has(sameLine(line)))
    const feeds = await Promise.all(chains.map((chainId) => loadFeed(chainId)))
    return new MergedPager<ActivityLine>(
      feeds.map((feed) => only(feed, (line) => wanted(line) && isOlder(line))),
      newerFirst,
    )
  })
}

// The list the filters ask for: the activity of each address on each of
// its chains, or the feed of each chain, or the activity of all contracts
// on the chains that are not testnets.
const pagerOf = async ({
  accountFilters = [],
  chainIdFilters = [],
  accountTypeFilters = [],
}: AccountEventFilters): Promise<RowPager<ActivityLine>> => {
  if (accountFilters.length > 0) {
    const views = await Promise.all(
      accountFilters
        .filter(
          ({ chainId }) =>
            chainIdFilters.length === 0 || chainIdFilters.includes(chainId),
        )
        .map(({ chainId, address }) => loadAccountView(chainId, address)),
    )
    return new MergedPager(
      views.flatMap((view) => (view ? [view.activity] : [])),
      newerFirst,
    )
  }

  const wanted = (line: FeedLine): boolean =>
    accountTypeFilters.length === 0 ||
    accountTypeFilters.includes(line.contractType)
  if (chainIdFilters.length === 0) return mainnetFeed(wanted)
  const feeds = await Promise.all(
    chainIdFilters.map((chainId) => loadFeed(chainId)),
  )
  return new MergedPager<ActivityLine>(
    accountTypeFilters.length === 0
      ? feeds
      : feeds.map((feed) => only(feed, wanted)),
    newerFirst,
  )
}

// The line an event of a feed came from.
const lineOfEvent = new WeakMap<IAccountEvent, ActivityLine>()

// An event of a feed as its item shows it. Some items show sums over what
// only the detail of their line lists; that is read when the item is
// rendered, which a feed does for the items on screen.
export const useFeedEvent = (event: IAccountEvent): IAccountEvent => {
  const [detailed, setDetailed] = useState<IAccountEvent>()
  useEffect(() => {
    const line = lineOfEvent.get(event)
    if (!line || !summaryNeedsDetail(line, true)) return
    let isCanceled = false
    loadLineDetail(line)
      .then((loaded) => {
        if (!isCanceled) setDetailed(loaded.event)
      })
      .catch(captureException)
    return () => {
      isCanceled = true
    }
  }, [event])
  return detailed ?? event
}

const useAccountEvents = (
  filters: AccountEventFilters,
): {
  events: IAccountEvent[]
  hasMore: boolean
  isInitialLoading: boolean
  fetchNextPage: () => Promise<IAccountEvent[] | undefined>
} => {
  const { skip = false, pageSize = PAGE_SIZE } = filters
  const [events, setEvents] = useState<IAccountEvent[]>([])
  const [hasMore, setHasMore] = useState(true)
  const [isInitialLoading, setIsInitialLoading] = useState(!skip)

  // The filters of a feed do not change: a feed with other filters is
  // another component.
  const initialFilters = useRef(filters)
  const merged = useRef<Promise<RowPager<ActivityLine>>>()
  const pending = useRef<Promise<IAccountEvent[] | undefined>>()

  const fetchNextPage = useCallback(() => {
    if (skip) return Promise.resolve(undefined)
    if (pending.current) return pending.current

    merged.current ??= pagerOf(initialFilters.current)
    pending.current = merged.current
      .then((pager) => pager.next(pageSize))
      .then((page) => {
        const added = page.rows.map((line) => {
          lineOfEvent.set(line.event, line)
          return line.event
        })
        setEvents((shown) => [...shown, ...added])
        setHasMore(page.hasMore)
        return added
      })
      .catch((error) => {
        // An unreachable store shows its own message.
        captureException(error)
        return undefined
      })
      .finally(() => {
        pending.current = undefined
        setIsInitialLoading(false)
      })
    return pending.current
  }, [pageSize, skip])

  useEffect(() => {
    fetchNextPage()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // The activity of the connected wallet also gets what happened on the
  // wallet's chain after the newest block of the stored data.
  const connectedChain = useAppSelector(selectWeb3ConnectedChain)
  const tailAccount = useMemo(
    () =>
      initialFilters.current.accountFilters?.find(
        ({ chainId }) => chainId === connectedChain?.id,
      ),
    [connectedChain],
  )
  const tailEvents = useActivityTail(
    skip ? undefined : tailAccount,
    isInitialLoading ? undefined : events,
  )
  const shown = useMemo(
    () => (tailEvents.length > 0 ? [...tailEvents, ...events] : events),
    [events, tailEvents],
  )

  return { events: shown, hasMore, isInitialLoading, fetchNextPage }
}

export default useAccountEvents
