'use client'

import React from 'react'

import SearchPage from '~/app/search/search-page'
import Card from '~/components/Card'
import FeaturedAccounts from '~/components/FeaturedAccounts'
import SiteNotice from '~/components/SiteNotice'
import OneColumnLayout from '~/components/page-layouts/OneColumnLayout'
import ActivitySection from '~/components/wallet/ActivitySection'
import WalletBalances from '~/components/wallet/WalletBalances'
import { useAppSelector } from '~/hooks/redux'
import {
  selectIsLoadingAddress,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'

// Search, plus the connected wallet's balances and activity.
export default function Home(): JSX.Element {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const isLoadingConnectedUser = useAppSelector((state) =>
    selectIsLoadingAddress(state, connectedAddress),
  )

  const waitingForConnectedUser =
    isLoadingConnectedUser ||
    (!!connectedAddress && isLoadingConnectedUser === undefined)

  // The notice and the featured accounts line up with the search box above
  // them (OneColumnLayout narrow) and with the dashboard.
  return (
    <>
      <SearchPage />
      <SiteNotice className="mt-4 lg:max-w-xl" />
      {connectedAddress && (
        <OneColumnLayout>
          <div className="flex flex-col-reverse lg:flex-row lg:space-x-8">
            <Card>
              <ActivitySection addresses={[connectedAddress]} />
            </Card>
            <div className="w-full pb-8 lg:w-72 lg:pb-0">
              <WalletBalances isLoading={waitingForConnectedUser} />
            </div>
          </div>
        </OneColumnLayout>
      )}
      <FeaturedAccounts className="mt-12" />
    </>
  )
}
