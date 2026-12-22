import { useCallback, useEffect, useRef, useState } from 'react'

import { SupportedChainId } from '~/constants/chains'
import { loadAccountView, loadFeed, loadLineDetail } from '~/data'
import { summaryNeedsDetail } from '~/data/events'
import { MergedPager } from '~/data/merge'
import { PagedSource } from '~/data/paging'
import { ActivityLine, FeedLine } from '~/data/types'
import { IAccount, IAccountEvent, IAccountType } from '~/types'
import { captureException } from '~/utils/errors'

const PAGE_SIZE = 40

export type AccountEventFilters = {
  // The addresses whose activity is shown. None: the activity of all
  // contracts.
  accountFilters?: IAccount[]
  // The chains to show. For the activity of all contracts, none means the
  // newest activity over all chains.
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

// The lists the filters ask for: the activity of each address on each of
// its chains, or the feed of each chain, or the feed over all chains.
const sourcesOf = async ({
  accountFilters = [],
  chainIdFilters = [],
  accountTypeFilters = [],
}: AccountEventFilters): Promise<PagedSource<ActivityLine>[]> => {
  if (accountFilters.length > 0) {
    const views = await Promise.all(
      accountFilters
        .filter(
          ({ chainId }) =>
            chainIdFilters.length === 0 || chainIdFilters.includes(chainId),
        )
        .map(({ chainId, address }) => loadAccountView(chainId, address)),
    )
    return views.flatMap((view) => (view ? [view.activity] : []))
  }

  const feeds: PagedSource<FeedLine>[] =
    chainIdFilters.length === 0
      ? [await loadFeed()]
      : await Promise.all(chainIdFilters.map((chainId) => loadFeed(chainId)))
  return accountTypeFilters.length === 0
    ? feeds
    : feeds.map((feed) =>
        only(feed, (line) => accountTypeFilters.includes(line.contractType)),
      )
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
  const merged = useRef<Promise<MergedPager<ActivityLine>>>()
  const pending = useRef<Promise<IAccountEvent[] | undefined>>()

  const fetchNextPage = useCallback(() => {
    if (skip) return Promise.resolve(undefined)
    if (pending.current) return pending.current

    merged.current ??= sourcesOf(initialFilters.current).then(
      (sources) => new MergedPager(sources, newerFirst),
    )
    pending.current = merged.current
      .then((pager) => pager.next(pageSize))
      .then(async (page) => {
        // Some items show sums over what only their detail lists.
        const lines = await Promise.all(
          page.rows.map((line) =>
            summaryNeedsDetail(line, true)
              ? loadLineDetail(line).catch(() => line)
              : line,
          ),
        )
        const added = lines.map((line) => line.event)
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

  return { events, hasMore, isInitialLoading, fetchNextPage }
}

export default useAccountEvents
