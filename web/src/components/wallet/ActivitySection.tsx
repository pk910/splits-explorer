import React, { useMemo } from 'react'

import { useLocalStorage } from 'react-use'
import { mainnet } from 'viem/chains'

import {
  AccountEventsFilter,
  AccountEventsFilterDialog,
  AccountEventsFilterPill,
  getChainFilter,
} from '~/components/AccountEventsFilter'
import { BasicSegment } from '~/components/Segment'
import SplitsAvatar from '~/components/SplitsAvatar'
import ActivityFeed from '~/components/wallet/ActivityFeed'
import { useDisplayNames } from '~/hooks/useENS'
import { useAllChainIds } from '~/hooks/utils'
import { IAddress } from '~/types'

const ActivitySection = ({
  addresses,
  title,
}: {
  addresses: IAddress[]
  title?: string
}): JSX.Element => {
  const chainIds = useAllChainIds()

  const memoizedAddresses = useMemo(
    () =>
      addresses.map((address) => ({
        address,
        chainId: mainnet.id,
      })),
    [addresses],
  )
  const displayNames = useDisplayNames(memoizedAddresses)

  const newWalletFilters: AccountEventsFilter[] = displayNames.map(
    (displayName, index) => ({
      id: `wallet-${addresses[index]}`,
      type: 'wallet',
      name: displayName,
      address: addresses[index],
      icon: (
        <SplitsAvatar
          address={addresses[index]}
          size={18}
          className="flex-shrink-0"
        />
      ),
    }),
  )

  const chainFilters = chainIds.map(getChainFilter)

  const allFilters = [...chainFilters, ...newWalletFilters]

  const [localStorageFilters, setLocalStorageFilters] = useLocalStorage<
    AccountEventsFilter['id'][]
  >('splits.dashboard.filters', [])

  const selectedFilters = allFilters.filter((f) =>
    localStorageFilters?.includes(f.id),
  )

  return (
    <BasicSegment
      title={title}
      body={
        <div className="flex flex-col space-y-6">
          <div className="space-y-4">
            <div className="flex items-center justify-between">
              <div className="text-xl font-medium lg:text-3xl">Activity</div>
              <div className="hidden items-center lg:flex">
                <AccountEventsFilterDialog
                  allFilters={allFilters}
                  selectedFilters={selectedFilters.map((f) => f.id)}
                  setSelectedFilters={setLocalStorageFilters}
                />
              </div>
            </div>
            <div className="hidden flex-wrap gap-2 lg:flex">
              {selectedFilters.map((filter, index) => (
                <AccountEventsFilterPill
                  key={index}
                  filter={filter}
                  removeFilter={(filterId) => {
                    setLocalStorageFilters(
                      localStorageFilters?.filter((f) => f !== filterId) || [],
                    )
                  }}
                />
              ))}
            </div>
          </div>
          <ActivityFeed filters={selectedFilters} />
        </div>
      }
    />
  )
}

export default ActivitySection
