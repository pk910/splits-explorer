import { useQuery } from '@tanstack/react-query'

import { loadAccountView } from '~/data'
import { AccountView } from '~/data/types'
import { useAppSelector } from '~/hooks/redux'
import { selectAccountEvents } from '~/store/splitsSlice'
import { IAccount } from '~/types'

// The lists of the account on screen: the rows its file came with, how to
// get the further ones, and how to get what a line of activity reveals
// when it is opened. The file is the one the page was built from, so this
// reads nothing again.
export const useAccountView = (
  { address, chainId }: IAccount,
  version = '',
): AccountView | undefined => {
  const { data } = useQuery({
    queryKey: ['account-view', chainId, address, version],
    queryFn: async () => (await loadAccountView(chainId, address)) ?? null,
    staleTime: Infinity,
  })
  return data ?? undefined
}

export const useAccountActivity = (
  account: IAccount,
): Pick<AccountView, 'activity' | 'loadDetail'> | undefined => {
  // The page reads the account's file again after a transaction of the
  // visitor; the list then starts over from the newer file.
  const newest = useAppSelector(
    (state) =>
      selectAccountEvents(state, account.address, account.chainId)?.[0],
  )
  return useAccountView(account, `${newest?.transaction}-${newest?.logIndex}`)
}
