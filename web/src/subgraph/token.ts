import { ONE, ZERO } from '~/constants/splits'
import { IBalance } from '~/types'
import {
  GqlTokenBalance,
  GqlTokenBalanceSharedData,
  GqlContractEarnings,
} from '~/types/gqlTypes'
import { getAddress } from '~/utils/addresses'
import { mergeBalances } from '~/utils/numbers'
import { unwrapToken } from '~/utils/tokens'

export const formatBalances: (arg0: GqlTokenBalance[]) => IBalance = (
  gqlInternalTokenBalances,
) => {
  return gqlInternalTokenBalances.reduce((acc, tokenBalance) => {
    const idParts = tokenBalance.id.split('-')
    const token = unwrapToken(getAddress(idParts[idParts.length - 1]))

    const amount = BigInt(tokenBalance.amount)

    // Ignore internal balances below the min token balance. This is leftover in split main
    // for gas efficiency
    if (amount > ONE) acc[token] = (acc[token] ?? ZERO) + amount - ONE

    return acc
  }, {} as IBalance)
}

export const formatTokenBalances: (
  arg0: GqlTokenBalanceSharedData[],
) => IBalance = (gqlTokenBalances) => {
  return gqlTokenBalances.reduce((acc, tokenBalance) => {
    const idParts = tokenBalance.id.split('-')
    const token = unwrapToken(getAddress(idParts[idParts.length - 1]))
    const amount = BigInt(tokenBalance.amount)
    if (amount !== ZERO) {
      acc[token] = (acc[token] ?? ZERO) + amount
    }
    return acc
  }, {} as IBalance)
}

export const formatGqlContractEarnings: (arg0: GqlContractEarnings[]) => {
  [address: string]: IBalance
} = (gqlContractEarnings) => {
  return gqlContractEarnings.reduce(
    (acc, gqlContractEarnings) => {
      const contractAddress = getAddress(gqlContractEarnings.contract.id)
      const withdrawals = formatTokenBalances(gqlContractEarnings.withdrawals)
      const internalBalances = formatTokenBalances(
        gqlContractEarnings.internalBalances,
      )
      acc[contractAddress] = mergeBalances([withdrawals, internalBalances])
      return acc
    },
    {} as { [address: string]: IBalance },
  )
}
