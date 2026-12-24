'use client'

import React, { useEffect } from 'react'

import { useRouter, useSearchParams } from 'next/navigation'
import { useAccount } from 'wagmi'

import Card from '~/components/Card'
import OneColumnLayout from '~/components/page-layouts/OneColumnLayout'
import ActivitySection from '~/components/wallet/ActivitySection'
import WalletBalances from '~/components/wallet/WalletBalances'
import { useAppSelector } from '~/hooks/redux'
import { useLoadConnectedAccounts } from '~/hooks/utils'
import {
  selectIsLoadingAddress,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import { getNavigationUri } from '~/utils/devices'

// Whether the wallet's reconnection on page load has been seen starting.
// Until it has, "disconnected" only means that nothing was tried yet.
let hasWalletBeenTried = false

// The connected wallet's balances and activity. Without a wallet there is
// nothing to show here, and the visitor is sent on to the Explore page.
export default function Home(): JSX.Element | null {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const isLoadingConnectedUser = useAppSelector((state) =>
    selectIsLoadingAddress(state, connectedAddress),
  )
  // This page is about the wallet on every chain.
  useLoadConnectedAccounts()
  const { status } = useAccount()
  const router = useRouter()
  const searchParams = useSearchParams()

  useEffect(() => {
    if (status === 'connecting' || status === 'reconnecting')
      hasWalletBeenTried = true
    else if (status === 'disconnected' && hasWalletBeenTried)
      router.replace(getNavigationUri(searchParams, '/accounts'))
  }, [status, router, searchParams])

  const waitingForConnectedUser =
    isLoadingConnectedUser ||
    (!!connectedAddress && isLoadingConnectedUser === undefined)

  if (!connectedAddress) return null

  return (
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
  )
}
