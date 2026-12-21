import { gql } from '@urql/core'

import { SupportedChainId } from '~/constants/chains'
import {
  formatGqlContractEarnings,
  formatBalances,
  formatTokenBalances,
} from '~/subgraph/token'
import { IVestingModule, IVestingStream } from '~/types'
import { GqlVestingModule, GqlVestingStream } from '~/types/gqlTypes'
import { getAddress } from '~/utils/addresses'

const VESTING_STREAM_FIELDS_FRAGMENT = gql`
  fragment VestingStreamFieldsFragment on VestingStream {
    token {
      id
    }
    streamId
    startTime
    totalAmount
    claimedAmount
  }
`

export const VESTING_MODULE_FIELDS_FRAGMENT = gql`
  fragment VestingModuleFieldsFragment on VestingModule {
    beneficiary {
      id
    }
    vestingPeriod
    streams {
      ...VestingStreamFieldsFragment
    }
  }

  ${VESTING_STREAM_FIELDS_FRAGMENT}
`

const formatGqlVestingStream: (arg0: GqlVestingStream) => IVestingStream = (
  gqlVestingStream,
) => {
  return {
    streamId: parseInt(gqlVestingStream.streamId),
    startTime: parseInt(gqlVestingStream.startTime),
    totalAmount: BigInt(gqlVestingStream.totalAmount),
    claimedAmount: BigInt(gqlVestingStream.claimedAmount),
    token: getAddress(gqlVestingStream.token.id),
  }
}

export const formatGqlVestingModule: (
  arg0: GqlVestingModule,
) => IVestingModule = (gqlVestingModule) => {
  return {
    type: 'vesting',
    address: getAddress(gqlVestingModule.id),
    chainId: parseInt(gqlVestingModule.chainId) as SupportedChainId,
    distributions: formatTokenBalances(gqlVestingModule.distributions),
    balances: {},
    splitmainBalances: formatBalances(gqlVestingModule.internalBalances),
    warehouseBalances: formatBalances(gqlVestingModule.warehouseBalances),
    beneficiary: getAddress(gqlVestingModule.beneficiary.id),
    vestingPeriod: parseInt(gqlVestingModule.vestingPeriod),
    latestBlock: gqlVestingModule.latestBlock,
    latestActivity: parseInt(gqlVestingModule.latestActivity),
    ...(gqlVestingModule.streams && {
      streams: gqlVestingModule.streams.map((gqlVestingStream) =>
        formatGqlVestingStream(gqlVestingStream),
      ),
    }),
    contractEarnings: formatGqlContractEarnings(
      gqlVestingModule.contractEarnings,
    ),
  }
}
