import { useMemo } from 'react'

import { unpaged } from '~/data/paging'
import { AccountView } from '~/data/types'
import { useAppSelector } from '~/hooks/redux'
import { selectAccountEvents } from '~/store/splitsSlice'
import { IAccount } from '~/types'

// The activity of the account on screen: its newest lines, how to get the
// older ones, and how to get what a line reveals when it is opened.
export const useAccountActivity = ({
  address,
  chainId,
}: IAccount): Pick<AccountView, 'activity' | 'loadDetail'> | undefined => {
  const events = useAppSelector((state) =>
    selectAccountEvents(state, address, chainId),
  )
  return useMemo(
    () =>
      events && {
        activity: unpaged(
          events.map((event, index) => ({
            seq: events.length - 1 - index,
            event,
            hasDetail: false,
          })),
        ),
        loadDetail: async (line) => line,
      },
    [events],
  )
}
