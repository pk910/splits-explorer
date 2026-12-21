import React, { useCallback, useState } from 'react'

import Button from '~/components/ui/button'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import { fetchAllTotals, selectAccount } from '~/store/splitsSlice'
import { IAccount } from '~/types'

// An account's file holds its sums in the tokens that changed most
// recently. This says so when there are more, and loads the rest on
// request.
const AllTokens = ({ account }: { account: IAccount }): JSX.Element | null => {
  const dispatch = useAppDispatch()
  const totals = useAppSelector(
    (state) =>
      selectAccount(state, account.address, account.chainId)?.lists?.totals,
  )
  const [isLoading, setIsLoading] = useState(false)
  const loadAll = useCallback(async () => {
    setIsLoading(true)
    await dispatch(
      fetchAllTotals({ address: account.address, chainId: account.chainId }),
    )
    setIsLoading(false)
  }, [account.address, account.chainId, dispatch])

  if (!totals || totals.complete) return null

  return (
    <div className="flex items-center gap-3 pt-3 text-xs/5 text-gray-500 dark:text-gray-400">
      <div>
        Totals are shown for the most recently used tokens of{' '}
        {totals.count.toLocaleString()}.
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

export default AllTokens
