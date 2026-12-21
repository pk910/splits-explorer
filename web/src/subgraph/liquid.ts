import { gql } from '@urql/core'

import { SupportedChainId } from '~/constants/chains'
import { PERCENTAGE_SCALE } from '~/constants/splits'
import {
  ACCOUNT_FIELDS_FRAGMENT,
  SPLIT_FIELDS_FRAGMENT,
} from '~/subgraph/split'
import {
  formatGqlContractEarnings,
  formatBalances,
  formatTokenBalances,
} from '~/subgraph/token'
import { IHolder, ILiquidSplit } from '~/types'
import { GqlHolder, GqlLiquidSplit } from '~/types/gqlTypes'
import { getAddress } from '~/utils/addresses'

const LIQUID_SPLIT_HOLDERS_FRAGMENT = gql`
  fragment LiquidSplitHoldersFragment on Holder {
    id
    ownership
  }
`

export const LIQUID_SPLIT_FIELDS_FRAGMENT = gql`
  fragment LiquidSplitFieldsFragment on LiquidSplit {
    holders {
      ...LiquidSplitHoldersFragment
    }
    distributorFee
    split {
      ...AccountFieldsFragment
      ...SplitFieldsFragment
    }
    isFactoryGenerated
  }

  ${LIQUID_SPLIT_HOLDERS_FRAGMENT}
  ${ACCOUNT_FIELDS_FRAGMENT}
  ${SPLIT_FIELDS_FRAGMENT}
`

const formatGqlHolder: (arg0: GqlHolder) => IHolder = (gqlHolder) => {
  const holderId = gqlHolder.id
  const accountId = holderId.split('-')[1]

  return {
    address: getAddress(accountId),
    ownership: parseInt(gqlHolder.ownership),
  }
}

export const formatGqlLiquidSplit: (arg0: GqlLiquidSplit) => ILiquidSplit = (
  gqlLiquidSplit,
) => {
  return {
    type: 'liquidSplit',
    address: getAddress(gqlLiquidSplit.id),
    chainId: parseInt(gqlLiquidSplit.chainId) as SupportedChainId,
    distributions: formatTokenBalances(gqlLiquidSplit.split.distributions),
    balances: {},
    splitmainBalances: formatBalances(gqlLiquidSplit.internalBalances),
    warehouseBalances: formatBalances(gqlLiquidSplit.warehouseBalances),
    distributorFee: parseInt(gqlLiquidSplit.distributorFee),
    splitId: getAddress(gqlLiquidSplit.split.id),
    holders: gqlLiquidSplit.holders.map((gqlHolder) =>
      formatGqlHolder(gqlHolder),
    ),
    totalOwnership: Number(PERCENTAGE_SCALE),
    latestBlock: gqlLiquidSplit.latestBlock,
    latestActivity: parseInt(gqlLiquidSplit.latestActivity),
    isFactoryGenerated: gqlLiquidSplit.isFactoryGenerated,
    contractEarnings: formatGqlContractEarnings(
      gqlLiquidSplit.contractEarnings,
    ),
  }
}
