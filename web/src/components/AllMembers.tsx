import React, { useCallback, useState } from 'react'

import Button from '~/components/ui/button'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import { fetchAllMembers, selectAccount } from '~/store/splitsSlice'
import { IAccount } from '~/types'

// A contract's file holds its recipients with the largest shares. This
// says so when there are more, and loads all of them on request.
const AllMembers = ({ account }: { account: IAccount }): JSX.Element | null => {
  const dispatch = useAppDispatch()
  const members = useAppSelector(
    (state) =>
      selectAccount(state, account.address, account.chainId)?.lists?.members,
  )
  const [isLoading, setIsLoading] = useState(false)
  const loadAll = useCallback(async () => {
    setIsLoading(true)
    await dispatch(
      fetchAllMembers({ address: account.address, chainId: account.chainId }),
    )
    setIsLoading(false)
  }, [account.address, account.chainId, dispatch])

  if (!members || members.complete) return null

  return (
    <div className="flex items-center gap-3 pt-3 text-xs/5 text-gray-500 dark:text-gray-400">
      <div>
        The recipients with the largest shares are shown, of{' '}
        {members.count.toLocaleString()}.
      </div>
      <Button
        size="xs"
        variant="secondary"
        isLoading={isLoading}
        onClick={loadAll}
      >
        Show all
      </Button>
    </div>
  )
}

export default AllMembers
