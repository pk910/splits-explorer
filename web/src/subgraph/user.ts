import { gql } from '@urql/core'

import { SupportedChainId } from '~/constants/chains'
import {
  formatGqlContractEarnings,
  formatBalances,
  formatTokenBalances,
} from '~/subgraph/token'
import { IUser } from '~/types'
import { GqlUser } from '~/types/gqlTypes'
import { getAddress } from '~/utils/addresses'

export const USER_FIELDS_FRAGMENT = gql`
  fragment UserFieldsFragment on User {
    withdrawals {
      id
      amount
    }
  }
`

export const formatGqlUser: (arg0: GqlUser) => IUser = (gqlUser) => {
  return {
    type: 'user',
    address: getAddress(gqlUser.id),
    chainId: parseInt(gqlUser.chainId) as SupportedChainId,
    withdrawn: formatTokenBalances(gqlUser.withdrawals),
    splitmainBalances: formatBalances(gqlUser.internalBalances),
    warehouseBalances: formatBalances(gqlUser.warehouseBalances),
    latestBlock: gqlUser.latestBlock,
    latestActivity: parseInt(gqlUser.latestActivity),
    contractEarnings: formatGqlContractEarnings(gqlUser.contractEarnings),
    warehouseWithdrawConfig: gqlUser.warehouseWithdrawConfig,
  }
}
