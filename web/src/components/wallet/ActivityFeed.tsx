import React, { useMemo } from 'react'

import { isEmpty, some } from 'lodash'

import AccountEventsFeed, {
  EventTime,
  getEventDescription,
} from '~/components/AccountEventsFeed'
import {
  AccountEventsFilter,
  ChainFilter,
  WalletFilter,
} from '~/components/AccountEventsFilter'
import AddressLink from '~/components/AddressLink'
import ChainLogo from '~/components/ChainLogo'
import SplitsAvatar from '~/components/SplitsAvatar'
import { SupportedChainId } from '~/constants/chains'
import useParseTokens from '~/hooks/useParseTokens'
import { useConnectedAccounts } from '~/hooks/utils'
import { IAccountEvent, IWithdrawalEvent } from '~/types'
import { customStringify } from '~/utils'
import { SHOW_USD_VALUES, displayUsd } from '~/utils/pricing'

const ActivityFeed = ({
  filters,
}: {
  filters: AccountEventsFilter[]
}): JSX.Element => {
  const connectedAccounts = useConnectedAccounts()

  const accountEventFilters = useMemo(() => {
    const dashboardAccounts = connectedAccounts

    const walletFilters = filters.filter(
      (f): f is WalletFilter => f.type === 'wallet',
    )
    const chainFilters = filters.filter(
      (f): f is ChainFilter => f.type === 'chain',
    )
    const accountFilters = dashboardAccounts.filter(
      ({ address }) =>
        isEmpty(walletFilters) || some(walletFilters, { address }),
    )

    return {
      accountFilters,
      chainIdFilters: chainFilters.map(({ chainId }) => chainId),
      skip: accountFilters.length === 0,
    }
  }, [connectedAccounts, filters])

  return (
    <AccountEventsFeed
      filters={accountEventFilters}
      renderEvent={(event) => <FeedItem event={event} />}
      key={customStringify(accountEventFilters)}
    />
  )
}

// Also the item of the Explore page's feed (~/components/ExploreActivity).
export const FeedItem = ({ event }: { event: IAccountEvent }) => {
  const { parseTokenToCurrency } = useParseTokens()
  const amount = getEventAmount(event, parseTokenToCurrency)
  return (
    <div className="flex space-x-4 py-3">
      <SplitsAvatar address={event.account} size={40} />
      <div className="flex min-w-0 flex-grow justify-between space-x-4 overflow-hidden text-sm">
        <div className="min-w-0 space-y-1 overflow-hidden">
          {/* Two lines at most: a row has room for them and the time. */}
          <div className="line-clamp-2 space-x-1">
            <AddressLink
              multichain
              address={event.account}
              chainId={event.chainId}
            />
            <div className="inline space-x-1">{getEventDescription(event)}</div>
          </div>
          <div className="flex items-center space-x-2 text-gray-500 dark:text-gray-400">
            <EventTime event={event} />
            <div>•</div>
            <ChainLogo
              chainId={event.chainId}
              size="sm"
              withLabel
              textColor="gray"
            />
          </div>
        </div>
        {/* No USD value for tokens without a price: the description has the
            token amounts. */}
        {amount && amount.value !== 0 && SHOW_USD_VALUES && (
          <div
            className={`flex-shrink-0 font-medium ${
              amount.positive ? `` : `text-gray-500 dark:text-gray-400`
            }`}
          >
            {amount.positive ? '+' : ''}
            {displayUsd(amount.value)}
          </div>
        )}
      </div>
    </div>
  )
}

const getEventAmount = (
  event: IAccountEvent,
  parseTokenToCurrency: (
    arg0: string,
    arg1: bigint,
    arg2: SupportedChainId,
  ) => number,
): { value: number; positive: boolean } | undefined => {
  switch (event.type) {
    case 'WithdrawalEvent': {
      const e = event as IWithdrawalEvent
      const total = Object.entries(e.balances).reduce(
        (acc, [token, amount]) => {
          return acc + parseTokenToCurrency(token, amount, event.chainId)
        },
        0,
      )
      return { value: total, positive: false }
    }
    default: {
      if ('amount' in event && 'token' in event) {
        return {
          value: parseTokenToCurrency(event.token, event.amount, event.chainId),
          positive: true,
        }
      }
    }
  }
}

export default ActivityFeed
