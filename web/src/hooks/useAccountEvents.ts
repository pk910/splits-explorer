import { useCallback, useEffect, useState } from 'react'

import { SupportedChainId } from '~/constants/chains'
import { loadAccountEventsMultichain } from '~/subgraph'
import { IAccount, IAccountEvent, IAccountType } from '~/types'
import { captureException } from '~/utils/errors'

const PAGE_SIZE = 40

export type AccountEventFilters = {
  accountFilters?: IAccount[]
  chainIdFilters?: SupportedChainId[]
  accountTypeFilters?: IAccountType['type'][]
  upstreamAccountFilters?: IAccount[]
  skip?: boolean
}

const useAccountEvents = ({
  accountFilters = [],
  chainIdFilters = [],
  accountTypeFilters = [],
  upstreamAccountFilters = [],
  skip = false,
}: AccountEventFilters): {
  events: IAccountEvent[]
  hasMore: boolean
  isInitialLoading: boolean
  fetchNextPage: () => Promise<IAccountEvent[] | undefined>
} => {
  const [{ events, hasMore, latestTimestamp, latestLogIndex }, setEvents] =
    useState<{
      events: IAccountEvent[]
      hasMore: boolean
      latestTimestamp?: number
      latestLogIndex?: number
    }>({
      events: [],
      hasMore: true,
    })

  const [isLoading, setIsLoading] = useState(false)
  const [isNoMoreEvents, setIsNoMoreEvents] = useState(false)

  const fetchNextPage = useCallback(async () => {
    if (isLoading || isNoMoreEvents || skip) return
    setIsLoading(true)

    let page: Awaited<ReturnType<typeof loadAccountEventsMultichain>>
    try {
      page = await loadAccountEventsMultichain(
        accountFilters,
        chainIdFilters,
        accountTypeFilters,
        upstreamAccountFilters,
        PAGE_SIZE,
        latestTimestamp,
        latestLogIndex,
      )
    } catch (error) {
      // An unreachable server shows its own message; see subgraph/status.ts
      captureException(error)
      setIsLoading(false)
      return
    }
    const { events, hasMore } = page

    if (events.length === 0) {
      setIsNoMoreEvents(true)
    } else {
      setEvents((prev) => {
        if (
          prev.latestTimestamp === latestTimestamp &&
          prev.latestLogIndex === latestLogIndex
        ) {
          return {
            hasMore,
            events: [...prev.events, ...events],
            latestTimestamp: events[events.length - 1].timestamp,
            latestLogIndex: events[events.length - 1].logIndex,
          }
        } else {
          return prev
        }
      })
    }

    setIsLoading(false)
    return events
  }, [
    accountFilters,
    accountTypeFilters,
    chainIdFilters,
    isLoading,
    isNoMoreEvents,
    latestLogIndex,
    latestTimestamp,
    skip,
    upstreamAccountFilters,
  ])

  useEffect(() => {
    fetchNextPage()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  return {
    events,
    hasMore,
    isInitialLoading: isLoading && latestTimestamp === undefined,
    fetchNextPage,
  }
}

export default useAccountEvents
