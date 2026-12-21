'use client'

import React, { useEffect, useMemo } from 'react'

import { mainnet } from 'viem/chains'

import EmptyState from '~/components/EmptyState'
import LoadingSpinner from '~/components/LoadingSpinner'
import AccountHeader from '~/components/account-detail/AccountHeader'
import SplitTransfer from '~/components/account-edit/SplitTransfer'
import OneColumnLayout from '~/components/page-layouts/OneColumnLayout'
import Header from '~/components/wallet/Header'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import {
  fetchAccountsById,
  selectAccount,
  selectIsLoadingAccount,
  selectWeb3Chain,
} from '~/store/splitsSlice'
import { getAddress } from '~/utils/addresses'

function TransferSplit({ params }: { params: { account: string } }) {
  const dispatch = useAppDispatch()

  const address = getAddress(params.account)
  const chain = useAppSelector(selectWeb3Chain)
  const chainId = chain?.id ?? mainnet.id

  const account = useMemo(() => ({ address, chainId }), [address, chainId])
  const split = useAppSelector((state) =>
    selectAccount(state, address, chainId),
  )

  const isLoadingAccount = useAppSelector((state) =>
    selectIsLoadingAccount(state, address, chainId),
  )

  const isAccountFullyLoaded = !!split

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

  if (isLoadingAccount)
    return (
      <OneColumnLayout header={<Header title="Loading..." />} narrow>
        <LoadingSpinner />
      </OneColumnLayout>
    )

  if (!split)
    return (
      <OneColumnLayout>
        <EmptyState title="Split Not Found">
          Please check the split address and try again.
        </EmptyState>
      </OneColumnLayout>
    )

  return (
    <OneColumnLayout header={<AccountHeader account={account} />} narrow>
      <SplitTransfer account={account} />
    </OneColumnLayout>
  )
}

export default TransferSplit
