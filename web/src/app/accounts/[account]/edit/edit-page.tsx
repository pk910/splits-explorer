'use client'

import React, { useEffect, useMemo } from 'react'

import dynamic from 'next/dynamic'
import { mainnet } from 'viem/chains'

import Card from '~/components/Card'
import AccountHeader from '~/components/account-detail/AccountHeader'
import OneColumnLayout from '~/components/page-layouts/OneColumnLayout'
import Header from '~/components/wallet/Header'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import {
  fetchAccountsById,
  fetchAllMembers,
  selectAccount,
  selectAccountEvents,
  selectIsLoadingAccount,
  selectWeb3Chain,
} from '~/store/splitsSlice'
import { getAddress } from '~/utils/addresses'
import { isSplit } from '~/utils/splits'

const dynamicOptions = { ssr: false }

const DynamicSplitEdit = dynamic(
  () => import('~/components/account-edit/SplitEdit'),
  { ...dynamicOptions },
)
const DynamicSwapperEdit = dynamic(
  () => import('~/components/account-edit/SwapperEdit'),
  { ...dynamicOptions },
)
const DynamicDiversifierEdit = dynamic(
  () => import('~/components/account-edit/DiversifierEdit'),
  { ...dynamicOptions },
)
const DynamicAccountNotFound = dynamic(
  () => import('~/components/AccountNotFoundPage'),
  { ...dynamicOptions },
)

const SUPPORTED_EDIT_TYPES = [
  'split',
  'swapper',
  'passThroughWallet',
  'splitV2',
  'splitV2o1',
  'splitV2o2',
]

function EditPage({ params }: { params: { account: string } }) {
  const dispatch = useAppDispatch()

  const chain = useAppSelector(selectWeb3Chain)
  const chainId = chain?.id ?? mainnet.id

  const address = getAddress(params.account)
  const account = useMemo(() => ({ address, chainId }), [address, chainId])
  const fullAccount = useAppSelector((state) =>
    selectAccount(state, address, chainId),
  )
  const accountEvents = useAppSelector((state) =>
    selectAccountEvents(state, address, chainId),
  )
  const isLoadingAccount = useAppSelector((state) =>
    selectIsLoadingAccount(state, address, chainId),
  )
  // Editing changes the whole list of recipients, so all of them are
  // needed, not only the ones the contract's file starts with.
  const hasAllMembers = fullAccount?.lists?.members.complete ?? true
  const isAccountFullyLoaded = !!fullAccount && !!accountEvents && hasAllMembers

  useEffect(() => {
    if (fullAccount && !hasAllMembers) dispatch(fetchAllMembers(account))
  }, [account, dispatch, fullAccount, hasAllMembers])

  useEffect(() => {
    const shouldFetchAccount =
      !isAccountFullyLoaded && isLoadingAccount === undefined
    if (shouldFetchAccount && account && chain) {
      dispatch(
        fetchAccountsById({
          accounts: [account],
          allowMissing: true,
        }),
      )
    }
  }, [chain, isAccountFullyLoaded, isLoadingAccount, account, dispatch])

  if (!isAccountFullyLoaded) {
    const stillLoading =
      account &&
      (isLoadingAccount ||
        isLoadingAccount === undefined ||
        (!!fullAccount && !hasAllMembers))
    if (stillLoading)
      return (
        <OneColumnLayout header={<Header title="Loading..." />} narrow>
          <div className="h-56 w-full animate-pulse bg-black/5 dark:bg-white/5" />
        </OneColumnLayout>
      )

    if (!fullAccount || !SUPPORTED_EDIT_TYPES.includes(fullAccount.type))
      return <DynamicAccountNotFound address={address} />
  }

  return (
    <OneColumnLayout header={<AccountHeader account={account} />} narrow>
      <Card>
        {isSplit(fullAccount) ? (
          <DynamicSplitEdit account={account} />
        ) : fullAccount.type === 'swapper' ? (
          <DynamicSwapperEdit account={account} />
        ) : (
          <DynamicDiversifierEdit account={account} />
        )}
      </Card>
    </OneColumnLayout>
  )
}

export default EditPage
