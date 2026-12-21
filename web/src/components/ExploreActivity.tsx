import React, { useMemo } from 'react'

import { useLocalStorage } from 'react-use'

import AccountEventsFeed from '~/components/AccountEventsFeed'
import {
  AccountEventsFilter,
  AccountEventsFilterDialog,
  AccountEventsFilterPill,
  getChainFilter,
} from '~/components/AccountEventsFilter'
import SplitsAvatar from '~/components/SplitsAvatar'
import { FeedItem } from '~/components/wallet/ActivityFeed'
import { ADDRESS_ZERO } from '~/constants/addresses'
import { useAllChainIds } from '~/hooks/utils'
import { IAccountType } from '~/types'
import { customStringify } from '~/utils'

// One page of the feed, as on the original Explore page.
const PAGE_SIZE = 25

// The contract types of the filter. "Split" stands for every version of the
// split contract.
const CONTRACT_TYPES: {
  name: string
  accountType: IAccountType['type']
  accountTypes: IAccountType['type'][]
}[] = [
  {
    name: 'Split',
    accountType: 'split',
    accountTypes: ['split', 'splitV2', 'splitV2o1', 'splitV2o2'],
  },
  { name: 'Waterfall', accountType: 'waterfall', accountTypes: ['waterfall'] },
  { name: 'Vesting', accountType: 'vesting', accountTypes: ['vesting'] },
  {
    name: 'Liquid Split',
    accountType: 'liquidSplit',
    accountTypes: ['liquidSplit'],
  },
  { name: 'Swapper', accountType: 'swapper', accountTypes: ['swapper'] },
  {
    name: 'Pass-Through Wallet',
    accountType: 'passThroughWallet',
    accountTypes: ['passThroughWallet'],
  },
]

const typeFilters: AccountEventsFilter[] = CONTRACT_TYPES.map(
  ({ name, accountType }) => ({
    id: `type-${accountType}`,
    type: 'accountType',
    accountType,
    name,
    icon: (
      <SplitsAvatar
        address={ADDRESS_ZERO}
        fallbackType={accountType}
        size={18}
        className="shrink-0"
      />
    ),
  }),
)

// "Recent activity": the newest events of all contracts, newest first.
// Without a chain filter it is the data store's feed over all chains, which
// holds the newest lines only; with chains selected it is the feeds of
// those chains, which continue as the visitor scrolls. A contract type
// filter shows the lines of that type among them.
const ExploreActivity = (): JSX.Element => {
  const chainIds = useAllChainIds()
  const allFilters = useMemo(
    () => [...typeFilters, ...chainIds.map(getChainFilter)],
    [chainIds],
  )

  const [storedFilters, setStoredFilters] = useLocalStorage<
    AccountEventsFilter['id'][]
  >('splits.explore.filters', [])
  const selectedFilters = allFilters.filter((filter) =>
    storedFilters?.includes(filter.id),
  )

  const feedFilters = useMemo(() => {
    const selected = allFilters.filter((filter) =>
      storedFilters?.includes(filter.id),
    )
    const chains = selected.flatMap((filter) =>
      filter.type === 'chain' ? [filter.chainId] : [],
    )
    const types = selected.flatMap((filter) =>
      filter.type === 'accountType'
        ? (CONTRACT_TYPES.find(
            ({ accountType }) => accountType === filter.accountType,
          )?.accountTypes ?? [])
        : [],
    )
    return {
      // No account filters: the feed over all contracts.
      accountFilters: [],
      chainIdFilters: chains,
      accountTypeFilters: types,
      pageSize: PAGE_SIZE,
    }
  }, [allFilters, storedFilters])

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-4">
        <div className="flex items-center justify-between">
          <h2 className="text-xl font-medium lg:text-3xl">Recent activity</h2>
          <AccountEventsFilterDialog
            allFilters={allFilters}
            selectedFilters={selectedFilters.map((filter) => filter.id)}
            setSelectedFilters={setStoredFilters}
          />
        </div>
        {selectedFilters.length > 0 && (
          <div className="flex flex-wrap gap-2">
            {selectedFilters.map((filter) => (
              <AccountEventsFilterPill
                key={filter.id}
                filter={filter}
                removeFilter={(filterId) =>
                  setStoredFilters(
                    storedFilters?.filter((id) => id !== filterId) ?? [],
                  )
                }
              />
            ))}
          </div>
        )}
      </div>
      <AccountEventsFeed
        filters={feedFilters}
        renderEvent={(event) => <FeedItem event={event} />}
        key={customStringify(feedFilters)}
      />
    </div>
  )
}

export default ExploreActivity
