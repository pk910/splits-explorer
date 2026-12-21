import { gql } from '@urql/core'
import { sumBy } from 'lodash'

import { ADDRESS_ZERO } from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import { PERCENTAGE_SCALE } from '~/constants/splits'
import {
  formatGqlContractEarnings,
  formatBalances,
  formatTokenBalances,
} from '~/subgraph/token'
import { DistributeDirection, IBalance, IRecipient, ISplit } from '~/types'
import { GqlRecipient, GqlRecipientAmount, GqlSplit } from '~/types/gqlTypes'
import { getAddress } from '~/utils/addresses'
import { getBigNumberFromPercent } from '~/utils/numbers'
import {
  getAccountsAndPercentAllocations,
  hashSplitV1,
  hashSplitV2,
  isSplitV2Type,
} from '~/utils/splits'

export const RECIPIENT_FIELDS_FRAGMENT = gql`
  fragment RecipientFieldsFragment on SplitRecipient {
    id
    ownership
    idx
    accountType
  }
`

const TOKEN_BALANCE_FIELDS_FRAGMENT = gql`
  fragment TokenBalanceFieldsFragment on TokenBalance {
    id
    amount
  }
`

const WAREHOUSE_WITHDRAW_CONFIG_FRAGMENT = gql`
  fragment WarehouseWithdrawConfigFragment on WarehouseWithdrawConfig {
    incentive
    paused
  }
`

export const SPLIT_FIELDS_FRAGMENT = gql`
  fragment SplitFieldsFragment on Split {
    controller {
      id
    }
    distributorFee
    distributeDirection
    distributionsPaused
    newPotentialController {
      id
    }
    recipients {
      ...RecipientFieldsFragment
    }
    liquidSplit {
      id
    }
    recipientsUnknown
    recipientAmounts {
      recipient
      token
      earned
      withdrawn
    }
  }

  ${RECIPIENT_FIELDS_FRAGMENT}
`

export const ACCOUNT_FIELDS_FRAGMENT = gql`
  fragment AccountFieldsFragment on Account {
    __typename
    id
    type
    chainId
    latestBlock
    latestActivity
    internalBalances {
      ...TokenBalanceFieldsFragment
    }
    warehouseBalances {
      ...TokenBalanceFieldsFragment
    }
    distributions {
      ...TokenBalanceFieldsFragment
    }
    contractEarnings {
      contract {
        id
      }
      internalBalances {
        id
        amount
      }
      withdrawals {
        id
        amount
      }
    }
    parentEntityType
    warehouseWithdrawConfig {
      ...WarehouseWithdrawConfigFragment
    }
  }

  ${TOKEN_BALANCE_FIELDS_FRAGMENT}
  ${WAREHOUSE_WITHDRAW_CONFIG_FRAGMENT}
`

const formatGqlRecipient: (arg0: GqlRecipient) => IRecipient = (
  gqlRecipient,
) => {
  const recipientId = gqlRecipient.id
  const accountId = recipientId.split('-')[1]

  return {
    address: getAddress(accountId),
    ownership: parseInt(gqlRecipient.ownership),
    type: gqlRecipient.accountType,
  }
}

// What each recipient earned, per token, from the amounts a split carries
// about its recipients.
export const formatRecipientEarnings = (
  amounts: GqlRecipientAmount[] | null | undefined,
): { [recipient: string]: IBalance } =>
  (amounts ?? []).reduce(
    (earnings, amount) => {
      const recipient = getAddress(amount.recipient)
      const earned = BigInt(amount.earned)
      if (earned > 0n) {
        earnings[recipient] = {
          ...earnings[recipient],
          [getAddress(amount.token)]: earned,
        }
      }
      return earnings
    },
    {} as { [recipient: string]: IBalance },
  )

export const formatGqlSplit: (arg0: GqlSplit) => ISplit = (gqlSplit) => {
  const recipients = gqlSplit.recipients
    .sort(
      (gqlRecipientA, gqlRecipientB) =>
        parseInt(gqlRecipientA.idx.toString()) -
        parseInt(gqlRecipientB.idx.toString()),
    )
    .map((gqlRecipient) => formatGqlRecipient(gqlRecipient))

  const totalOwnership = isSplitV2Type(gqlSplit.type)
    ? sumBy(recipients, 'ownership')
    : Number(PERCENTAGE_SCALE)

  const [accounts, percentAllocations] =
    getAccountsAndPercentAllocations(recipients)

  const allocations = percentAllocations.map((val) =>
    getBigNumberFromPercent(val, totalOwnership),
  )

  return {
    type: gqlSplit.type,
    address: getAddress(gqlSplit.id),
    chainId: parseInt(gqlSplit.chainId) as SupportedChainId,
    distributions: formatTokenBalances(gqlSplit.distributions),
    distributorFee: parseInt(gqlSplit.distributorFee),
    distributeDirection:
      gqlSplit.distributeDirection === 'pull'
        ? DistributeDirection.Pull
        : DistributeDirection.Push,
    distributionsPaused: gqlSplit.distributionsPaused,
    latestBlock: gqlSplit.latestBlock,
    latestActivity: parseInt(gqlSplit.latestActivity),
    recipients,
    totalOwnership,
    controller: gqlSplit.controller
      ? getAddress(gqlSplit.controller.id)
      : ADDRESS_ZERO,
    newPotentialController: gqlSplit.newPotentialController
      ? getAddress(gqlSplit.newPotentialController.id)
      : ADDRESS_ZERO,
    hash:
      gqlSplit.type === 'split'
        ? hashSplitV1(
            accounts,
            percentAllocations.map((a) => Number(a)),
            parseInt(gqlSplit.distributorFee),
          )
        : hashSplitV2(
            accounts,
            allocations,
            allocations.reduce((a, b) => a + b),
            parseInt(gqlSplit.distributorFee),
          ),
    balances: {},
    splitmainBalances: formatBalances(gqlSplit.internalBalances),
    warehouseBalances: formatBalances(gqlSplit.warehouseBalances),
    ...(gqlSplit.liquidSplit && {
      liquidSplitId: getAddress(gqlSplit.liquidSplit.id),
    }),
    parentEntityType: gqlSplit.parentEntityType,
    contractEarnings: formatGqlContractEarnings(gqlSplit.contractEarnings),
    warehouseWithdrawConfig: gqlSplit.warehouseWithdrawConfig,
    ...(gqlSplit.recipientsUnknown && { recipientsUnknown: true }),
    recipientEarnings: formatRecipientEarnings(gqlSplit.recipientAmounts),
  }
}
