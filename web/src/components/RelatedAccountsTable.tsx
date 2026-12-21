import React, { useCallback, useEffect, useMemo, useState } from 'react'

import { keyBy, range } from 'lodash'
import { shallowEqual } from 'react-redux'

import ContractsTable from '~/components/ContractsTable'
import LoadingIndicator from '~/components/LoadingIndicator'
import { BasicSegment } from '~/components/Segment'
import SplitsAvatar from '~/components/SplitsAvatar'
import Button from '~/components/ui/button'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import { useDisplayNames } from '~/hooks/useENS'
import {
  fetchMoreRelated,
  selectAccount,
  selectRelatedAccounts,
  selectWeb3Chain,
} from '~/store/splitsSlice'
import { IAccount, IAccountType, IAddress } from '~/types'
import { customStringify } from '~/utils'

export type Filter = {
  id: string
  name: string
  walletAddress?: string
  icon: JSX.Element
  selected: boolean
}

export type RelatedAccountsTableData = {
  parentAddress?: IAddress
  account: IAccountType
  index: number
}

const RelatedAccountsTable = ({
  accounts,
  title,
  isLoading,
  hideSearch = true,
  hideSort = false,
}: {
  accounts: IAccount[]
  title?: string
  isLoading?: boolean
  hideSort?: boolean
  hideSearch?: boolean
}): JSX.Element => {
  const chain = useAppSelector(selectWeb3Chain)

  const relatedAccounts = useAppSelector((state) =>
    selectRelatedAccounts(state, accounts),
  )

  // An address's file names its newest roles in contracts. The older ones
  // are in further files, loaded one at a time on request.
  const dispatch = useAppDispatch()
  const withMore = useAppSelector(
    (state) =>
      accounts.filter(
        ({ address, chainId }) =>
          (selectAccount(state, address, chainId)?.lists?.relations.filesLeft ??
            0) > 0,
      ),
    shallowEqual,
  )
  const [isLoadingMore, setIsLoadingMore] = useState(false)
  const loadMore = useCallback(async () => {
    setIsLoadingMore(true)
    await Promise.all(
      withMore.map((account) => dispatch(fetchMoreRelated(account))),
    )
    setIsLoadingMore(false)
  }, [dispatch, withMore])

  const displayNames = useDisplayNames(accounts)

  const addressesString = customStringify(
    accounts.map(({ address }) => address),
  )
  const displayNamesString = customStringify(displayNames)

  useEffect(
    () => {
      const newWalletFilters = displayNames.map((displayName, index) => ({
        id: accounts[index].address,
        name: displayName,
        walletAddress: accounts[index].address,
        icon: (
          <SplitsAvatar
            address={accounts[index].address}
            size={20}
            className="flex-shrink-0"
          />
        ),
        selected: false,
      }))
      // replace old filters while keeping selected state
      setWalletFilters((oldFilters) => {
        return newWalletFilters.map((filter) => {
          const oldFilter = oldFilters.find((f) => f.id === filter.id)
          return oldFilter?.selected ? { ...filter, selected: true } : filter
        })
      })
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [addressesString, displayNamesString],
  )
  const [walletFilters, setWalletFilters] = useState<Filter[]>([])

  const relatedContracts: RelatedAccountsTableData[] = useMemo(() => {
    return (
      Object.values(keyBy(relatedAccounts, 'address'))
        .filter(
          (account, index, self) =>
            self.findIndex((a) => a && a.address === account.address) === index,
        )
        // By when the address got its role in the contract, newest first.
        // For a related contract latestBlock is that block.
        .sort((a, b) => b.latestBlock - a.latestBlock)
        .map((account, index) => {
          const parentAddress = accounts[0].address
          return {
            parentAddress,
            account,
            index,
          }
        })
    )
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [accounts])

  if (!chain) return <LoadingIndicator />

  return (
    <BasicSegment
      title={title}
      body={
        <div>
          {isLoading ? (
            <SkeletonLoader />
          ) : (
            <>
              <ContractsTable
                relatedContracts={relatedContracts}
                walletFilters={walletFilters}
                hideSearch={hideSearch}
                hideSort={hideSort}
              />
              {withMore.length > 0 && (
                <div className="pt-3">
                  <Button
                    size="xs"
                    variant="secondary"
                    isLoading={isLoadingMore}
                    onClick={loadMore}
                  >
                    Show more
                  </Button>
                </div>
              )}
            </>
          )}
        </div>
      }
    />
  )
}

const SkeletonLoader = () => {
  const SKELETON_ACCOUNTS = 5
  const skeletonAccounts = range(SKELETON_ACCOUNTS)
  return (
    <div className="divide-y divide-gray-100 dark:divide-white/10">
      {skeletonAccounts.map((i) => (
        <div
          key={i}
          className={
            'flex w-full items-center justify-between py-2.5 text-xs md:text-sm'
          }
        >
          <div className={'flex items-center space-x-1.5'}>
            <div className="h-5 w-5 animate-pulse rounded-full bg-black/5 dark:bg-white/5" />
            <div
              className={
                'h-4 w-24 animate-pulse rounded bg-black/5 dark:bg-white/5'
              }
            />
          </div>
          <div className="flex items-center space-x-3">
            <div
              className={
                'h-5 w-20 animate-pulse rounded bg-black/5 dark:bg-white/5'
              }
            />
          </div>
        </div>
      ))}
    </div>
  )
}

export default RelatedAccountsTable
