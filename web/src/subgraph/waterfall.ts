import { gql } from '@urql/core'

import { SupportedChainId } from '~/constants/chains'
import { ZERO } from '~/constants/splits'
import {
  ACCOUNT_FIELDS_FRAGMENT,
  SPLIT_FIELDS_FRAGMENT,
} from '~/subgraph/split'
import {
  formatGqlContractEarnings,
  formatBalances,
  formatTokenBalances,
} from '~/subgraph/token'
import { IWaterfallModule, IWaterfallTranche } from '~/types'
import { GqlWaterfallModule, GqlWaterfallTranche } from '~/types/gqlTypes'
import { getAddress } from '~/utils/addresses'

const WATERFALL_TRANCHE_FIELDS_FRAGMENT = gql`
  fragment WaterfallTrancheFieldsFragment on WaterfallTranche {
    startAmount
    size
    claimedAmount
    recipient {
      __typename
      id
      ... on Split {
        ...AccountFieldsFragment
        ...SplitFieldsFragment
      }
    }

    ${ACCOUNT_FIELDS_FRAGMENT}
    ${SPLIT_FIELDS_FRAGMENT}
  }
`

export const WATERFALL_MODULE_FIELDS_FRAGMENT = gql`
  fragment WaterfallModuleFieldsFragment on WaterfallModule {
    token {
      id
    }
    tranches {
      ...WaterfallTrancheFieldsFragment
    }
    nonWaterfallRecipient {
      id
    }
  }

  ${WATERFALL_TRANCHE_FIELDS_FRAGMENT}
`

const formatGqlWaterfallTranche: (
  arg0: GqlWaterfallTranche,
) => IWaterfallTranche = (gqlWaterfallTranche) => {
  return {
    startAmount: BigInt(gqlWaterfallTranche.startAmount),
    size: gqlWaterfallTranche.size
      ? BigInt(gqlWaterfallTranche.size)
      : undefined,
    claimedAmount: BigInt(gqlWaterfallTranche.claimedAmount),
    fundedAmount: ZERO, // To be filled in later
    recipient: getAddress(gqlWaterfallTranche.recipient.id),
  }
}

export const formatGqlWaterfallModule: (
  arg0: GqlWaterfallModule,
) => IWaterfallModule = (gqlWaterfallModule) => {
  return {
    type: 'waterfall',
    address: getAddress(gqlWaterfallModule.id),
    chainId: parseInt(gqlWaterfallModule.chainId) as SupportedChainId,
    distributions: formatTokenBalances(gqlWaterfallModule.distributions),
    balances: {},
    token: getAddress(gqlWaterfallModule.token.id),
    splitmainBalances: formatBalances(gqlWaterfallModule.internalBalances),
    warehouseBalances: formatBalances(gqlWaterfallModule.warehouseBalances),
    latestBlock: gqlWaterfallModule.latestBlock,
    latestActivity: parseInt(gqlWaterfallModule.latestActivity),
    tranches: gqlWaterfallModule.tranches.map((gqlWaterfallTranche) =>
      formatGqlWaterfallTranche(gqlWaterfallTranche),
    ),
    nonWaterfallRecipient: getAddress(
      gqlWaterfallModule.nonWaterfallRecipient.id,
    ),
    parentEntityType: gqlWaterfallModule.parentEntityType,
    contractEarnings: formatGqlContractEarnings(
      gqlWaterfallModule.contractEarnings,
    ),
  }
}
