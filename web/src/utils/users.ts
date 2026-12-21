import { mergeWith, pick } from 'lodash'

import { MIN_TOKEN_BALANCE, ZERO } from '~/constants/splits'
import { IAccount, IAccountType, IBalance, IUser } from '~/types'

export const getUserEarnings: (arg0: IUser) => IBalance = (user) => {
  return mergeWith(
    {},
    getUserBalances(user),
    user.withdrawn,
    (o, s) => (o ?? ZERO) + s,
  )
}

export const getUserBalances: (arg0: IUser) => IBalance = (user) => {
  return mergeWith(
    {},
    user.splitmainBalances,
    user.warehouseBalances,
    (o, s) =>
      (o > MIN_TOKEN_BALANCE ? o : ZERO) + (s > MIN_TOKEN_BALANCE ? s : ZERO),
  )
}

export const getUpstreamAccounts: (arg0: IAccountType) => IAccount[] = (
  user,
) => {
  const addresses = pick(user, ['upstreamSplits', 'upstreamLiquidSplits'])
  return Object.values(addresses)
    .flat()
    .map((address) => ({ address, chainId: user.chainId }))
}
