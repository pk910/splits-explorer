import { gql } from '@urql/core'

import { SupportedChainId } from '~/constants/chains'
import { PERCENTAGE_SCALE } from '~/constants/splits'
import { formatRecipientEarnings } from '~/subgraph/split'
import { formatGqlContractEarnings, formatBalances } from '~/subgraph/token'
import { IBalance, IHolder, ILiquidSplit } from '~/types'
import { GqlHolder, GqlLiquidSplit } from '~/types/gqlTypes'
import { getAddress } from '~/utils/addresses'

const LIQUID_SPLIT_HOLDERS_FRAGMENT = gql`
  fragment LiquidSplitHoldersFragment on Holder {
    id
    ownership
    accountType
  }
`

export const LIQUID_SPLIT_FIELDS_FRAGMENT = gql`
  fragment LiquidSplitFieldsFragment on LiquidSplit {
    holders {
      ...LiquidSplitHoldersFragment
    }
    distributorFee
    split {
      id
    }
    isFactoryGenerated
    splitDistributions {
      token
      amount
    }
    recipientAmounts {
      recipient
      token
      earned
      withdrawn
    }
  }

  ${LIQUID_SPLIT_HOLDERS_FRAGMENT}
`

const formatGqlHolder: (arg0: GqlHolder) => IHolder = (gqlHolder) => {
  const holderId = gqlHolder.id
  const accountId = holderId.split('-')[1]

  return {
    address: getAddress(accountId),
    ownership: parseInt(gqlHolder.ownership),
    type: gqlHolder.accountType,
  }
}

export const formatGqlLiquidSplit: (arg0: GqlLiquidSplit) => ILiquidSplit = (
  gqlLiquidSplit,
) => {
  return {
    type: 'liquidSplit',
    address: getAddress(gqlLiquidSplit.id),
    chainId: parseInt(gqlLiquidSplit.chainId) as SupportedChainId,
    // What the split behind the liquid split has distributed, which the
    // liquid split's own data carries.
    distributions: (gqlLiquidSplit.splitDistributions ?? []).reduce(
      (acc, { token, amount }) => {
        acc[getAddress(token)] = BigInt(amount)
        return acc
      },
      {} as IBalance,
    ),
    balances: {},
    splitmainBalances: formatBalances(gqlLiquidSplit.internalBalances),
    warehouseBalances: formatBalances(gqlLiquidSplit.warehouseBalances),
    distributorFee: parseInt(gqlLiquidSplit.distributorFee),
    splitId: getAddress(gqlLiquidSplit.split.id),
    holders: gqlLiquidSplit.holders.map((gqlHolder) =>
      formatGqlHolder(gqlHolder),
    ),
    totalOwnership: Number(PERCENTAGE_SCALE),
    recipientEarnings: formatRecipientEarnings(gqlLiquidSplit.recipientAmounts),
    latestBlock: gqlLiquidSplit.latestBlock,
    latestActivity: parseInt(gqlLiquidSplit.latestActivity),
    isFactoryGenerated: gqlLiquidSplit.isFactoryGenerated,
    contractEarnings: formatGqlContractEarnings(
      gqlLiquidSplit.contractEarnings,
    ),
  }
}
