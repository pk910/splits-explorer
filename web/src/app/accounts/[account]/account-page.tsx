'use client'

import React, { useEffect, useMemo } from 'react'

import dynamic from 'next/dynamic'
import { mainnet } from 'viem/chains'

import LoadingIndicator from '~/components/LoadingIndicator'
import Message from '~/components/Message'
import SnapshotNotice from '~/components/SnapshotNotice'
import OneColumnLayout from '~/components/page-layouts/OneColumnLayout'
import TwoColumnLayout from '~/components/page-layouts/TwoColumnLayout'
import Header from '~/components/wallet/Header'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import {
  fetchAccountsById,
  selectAccountEvents,
  selectIsLoadingAccount,
  selectAccount,
  selectWeb3Chain,
  selectHasTooManyBalances,
} from '~/store/splitsSlice'
import { IAddress } from '~/types'
import { MAX_ALCHEMY_BALANCE_FETCH_ITEMS } from '~/utils/account'
import { getAddress } from '~/utils/addresses'
import { isSplit } from '~/utils/splits'

// NOTE: options for dynamic imports needs to be object literal
const dynamicOptions = {
  loading: () => (
    <div className={'flex h-full w-full items-center'}>
      <LoadingIndicator fullScreen={false} />
    </div>
  ),
  ssr: false,
}

const DynamicSplitDetail = dynamic(
  () => import('~/components/account-detail/SplitDetail'),
  { ...dynamicOptions },
)
const DynamicUserDetail = dynamic(
  () => import('~/components/account-detail/UserDetail'),
  { ...dynamicOptions },
)
const DynamicSwapperDetail = dynamic(
  () => import('~/components/account-detail/SwapperDetail'),
  { ...dynamicOptions },
)
const DynamicWaterfallDetail = dynamic(
  () => import('~/components/account-detail/WaterfallDetail'),
  { ...dynamicOptions },
)
const DynamicVestingModuleDetail = dynamic(
  () => import('~/components/account-detail/VestingModuleDetail'),
  { ...dynamicOptions },
)
const DynamicLiquidSplitDetail = dynamic(
  () => import('~/components/account-detail/LiquidSplitDetail'),
  { ...dynamicOptions },
)
const DynamicPassThroughWalletDetail = dynamic(
  () => import('~/components/account-detail/PassThroughWalletDetail'),
  { ...dynamicOptions },
)
const DynamicDiversifierDetail = dynamic(
  () => import('~/components/account-detail/DiversifierDetail'),
  { ...dynamicOptions },
)
const DynamicAccountNotFound = dynamic(
  () => import('~/components/AccountNotFoundPage'),
  { ...dynamicOptions },
)

function Account({ params }: { params: { account: string } }) {
  const dispatch = useAppDispatch()

  let address: IAddress
  try {
    address = getAddress(params.account)
  } catch {
    // invalid address format
    throw new Error('Invalid address format')
  }

  const chain = useAppSelector(selectWeb3Chain)
  const chainId = chain?.id ?? mainnet.id
  const account = useMemo(() => ({ address, chainId }), [address, chainId])

  const isLoadingAccount = useAppSelector((state) =>
    selectIsLoadingAccount(state, address, chainId),
  )
  const hasTooManyBalances = useAppSelector((state) =>
    selectHasTooManyBalances(state, address, chainId),
  )
  // An account that was read for a preview is not the whole account.
  const fullAccount = useAppSelector((state) => {
    const known = selectAccount(state, address, chainId)
    return known?.isHeadOnly ? undefined : known
  })
  const accountEvents = useAppSelector((state) =>
    selectAccountEvents(state, address, chainId),
  )

  const isAccountFullyLoaded = !!fullAccount && !!accountEvents

  useEffect(() => {
    const shouldFetchAccount =
      !isAccountFullyLoaded && isLoadingAccount === undefined

    if (shouldFetchAccount && account) {
      dispatch(
        fetchAccountsById({
          accounts: [account],
          allowMissing: false,
          // TODO: Paginate account events
          loadEventsCap: 100,
        }),
      )
    }
  }, [isAccountFullyLoaded, isLoadingAccount, dispatch, account, address])

  if (!address || !fullAccount || !accountEvents) {
    const stillLoading =
      address && (isLoadingAccount || isLoadingAccount === undefined)
    if (stillLoading)
      return (
        <TwoColumnLayout
          header={<Header title="Loading..." />}
          leftColumn={
            <div className="h-56 animate-pulse rounded bg-black/5 dark:bg-white/5" />
          }
          rightColumn={
            <div className="h-32 animate-pulse rounded bg-black/5 dark:bg-white/5" />
          }
        />
      )

    return (
      <OneColumnLayout narrow>
        <DynamicAccountNotFound address={address} />
      </OneColumnLayout>
    )
  }

  return (
    <div className={'w-full'}>
      {fullAccount.type === 'user' && <SnapshotNotice chainId={chainId} />}
      {hasTooManyBalances && <TooManyBalancesMessage />}
      {isSplit(fullAccount) ? (
        <DynamicSplitDetail account={fullAccount} />
      ) : fullAccount.type === 'user' ? (
        <DynamicUserDetail account={fullAccount} />
      ) : fullAccount.type === 'vesting' ? (
        <DynamicVestingModuleDetail account={fullAccount} />
      ) : fullAccount.type === 'waterfall' ? (
        <DynamicWaterfallDetail account={fullAccount} />
      ) : fullAccount.type === 'liquidSplit' ? (
        <DynamicLiquidSplitDetail account={fullAccount} />
      ) : fullAccount.type === 'swapper' ? (
        <DynamicSwapperDetail account={fullAccount} />
      ) : fullAccount.parentEntityType === 'diversifier' ? (
        <DynamicDiversifierDetail account={fullAccount} />
      ) : (
        <DynamicPassThroughWalletDetail account={fullAccount} />
      )}
    </div>
  )
}

const TooManyBalancesMessage = () => {
  return (
    <Message variant="warning">
      <p>
        This account has too many token balances. Only displaying{' '}
        {MAX_ALCHEMY_BALANCE_FETCH_ITEMS} tokens.
      </p>
    </Message>
  )
}

export default Account
