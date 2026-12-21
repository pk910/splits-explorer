import { CHAIN_ID_TO_NAME } from '../../constants'
import { graphqlDb } from '../../db/database'
import { AccountType } from '../../db/types/enums'
import { EventType } from '../../db/types/events'

import type { AccountEventsQueryArgs } from '../types'

const MAX_PAGE_SIZE = 1000

// NOTE: These event types are excluded from the account events queries
const EXCLUDED_EVENT_TYPES: EventType[] = [
  'warehouseReceivedTransferEvent',
  'warehouseTransferEvent',
  'tokenWithdrawalEvent',
]

const ACCOUNT_TYPE_TO_EVENT_TYPES: {
  [key in AccountType]: EventType[]
} = {
  [AccountType.user]: [
    'withdrawalEvent',
    'warehouseWithdrawEvent',
    'receiveDistributionEvent',
    'distributeDistributionEvent',
    'fromUserControlTransferEvent',
    'toUserControlTransferEvent',
    'recipientAddedEvent',
    'recipientRemovedEvent',
    'waterfallRecipientAddedEvent',
    'receiveWaterfallFundsEvent',
    'receiveNonWaterfallFundsEvent',
    'swapperBeneficiaryAddedEvent',
    'swapperBeneficiaryRemovedEvent',
    'receiveSwappedFundsEvent',
    'receivePassThroughFundsEvent',
    'receiveOwnerSwappedDiversifierFundsEvent',
    'nftAddedEvent',
    'nftRemovedEvent',
    'receiveVestedFundsEvent',
  ],
  [AccountType.split]: [
    'setSplitEvent',
    'distributionEvent',
    'controlTransferEvent',
  ],
  [AccountType.splitV2]: [
    'setSplitEvent',
    'controlTransferEvent',
    'distributionEvent',
    'distributionPausedEvent',
    'distributionFeeUpdatedEvent',
  ],
  [AccountType.splitV2o1]: [
    'setSplitEvent',
    'controlTransferEvent',
    'distributionEvent',
    'distributionPausedEvent',
    'distributionFeeUpdatedEvent',
  ],
  [AccountType.splitV2o2]: [
    'setSplitEvent',
    'controlTransferEvent',
    'distributionEvent',
    'distributionPausedEvent',
    'distributionFeeUpdatedEvent',
  ],
  [AccountType.vesting]: [
    'createVestingModuleEvent',
    'createVestingStreamEvent',
    'releaseVestingFundsEvent',
  ],
  [AccountType.waterfall]: [
    'createWaterfallModuleEvent',
    'waterfallFundsEvent',
    'recoverNonWaterfallFundsEvent',
  ],
  [AccountType.liquidSplit]: ['createLiquidSplitEvent', 'nftTransferEvent'],
  [AccountType.swapper]: [
    'createSwapperEvent',
    'updateSwapperBeneficiaryEvent',
    'updateSwapperTokenEvent',
    'updateSwapperOracleEvent',
    'updateDefaultScaledOfferFactorEvent',
    'updateScaledOfferFactorOverridesEvent',
    'swapFundsEvent',
  ],
  [AccountType.passThroughWallet]: [
    'createPassThroughWalletEvent',
    'updatePassThroughAccountEvent',
    'passThroughFundsEvent',
    'ownerSwapDiversifierFundsEvent',
  ],
}

export const fetchAccountEvents = async (
  accountId: string,
  chainName?: string,
  options?: {
    first?: number
  },
) => {
  const first = options?.first ?? MAX_PAGE_SIZE
  if (first > MAX_PAGE_SIZE) {
    throw new Error(`first must be ${MAX_PAGE_SIZE} or less`)
  }

  let query = graphqlDb
    .selectFrom('accountEvents')
    .selectAll()
    .orderBy('timestamp', 'desc')
    .orderBy('_gsGid', 'desc')
    .where('account', '=', accountId.toLowerCase())
    .where('eventType', 'not in', EXCLUDED_EVENT_TYPES)
    .limit(first)

  if (chainName) {
    query = query.where('_gsChain', '=', chainName)
  }

  return await query.execute()
}

export const executeAccountEventsQuery = async ({
  accountFilters,
  chainIdFilters,
  accountTypeFilters,
  upstreamAccountFilters,
  latestTimestamp,
  latestLogIndex,
  first,
}: AccountEventsQueryArgs) => {
  if (first > MAX_PAGE_SIZE) {
    throw new Error(`first must be ${MAX_PAGE_SIZE} or less`)
  }

  let query = graphqlDb
    .selectFrom('accountEvents')
    .selectAll('accountEvents')
    .orderBy('timestamp', 'desc')
    .orderBy('logIndex', 'desc')
    .where('eventType', 'not in', EXCLUDED_EVENT_TYPES)
    .limit(first)

  if (accountTypeFilters && accountTypeFilters.length > 0) {
    const eventTypes = accountTypeFilters.flatMap(
      (accountType) => ACCOUNT_TYPE_TO_EVENT_TYPES[accountType],
    )
    query = query.where((eb) => eb('eventType', 'in', eventTypes))
  }

  if (latestTimestamp !== undefined && latestLogIndex !== undefined) {
    query = query.where((eb) =>
      eb.or([
        eb('timestamp', '<', latestTimestamp),
        eb.and([
          eb('timestamp', '=', latestTimestamp),
          eb('logIndex', '<', latestLogIndex),
        ]),
      ]),
    )
  }

  if (accountFilters && accountFilters.length > 0) {
    query = query.where((eb) =>
      eb.or(
        accountFilters.map(({ id, chainId }) => {
          const chainName = CHAIN_ID_TO_NAME[parseInt(chainId)]
          if (!chainName) {
            throw new Error(`Invalid accountFilter chainId: ${chainId}`)
          }
          return eb.and([
            eb('account', '=', id.toLowerCase()),
            eb('accountEvents._gsChain', '=', chainName),
          ])
        }),
      ),
    )
  }

  if (chainIdFilters && chainIdFilters.length > 0) {
    const chainNames = chainIdFilters.map((chainId) => {
      const chainName = CHAIN_ID_TO_NAME[parseInt(chainId)]
      if (!chainName) {
        throw new Error(`Invalid chainId filter: ${chainId}`)
      }
      return chainName
    })
    if (chainNames.length > 0) {
      query = query.where('accountEvents._gsChain', 'in', chainNames)
    }
  }

  if (upstreamAccountFilters && upstreamAccountFilters.length > 0) {
    query = query
      .innerJoin('accounts', (join) =>
        join
          .onRef('accounts.id', '=', 'accountEvents.upstreamAccount')
          .onRef('accounts._gsChain', '=', 'accountEvents._gsChain'),
      )
      .where((eb) =>
        eb.or(
          upstreamAccountFilters.map((upstreamAccountFilter) => {
            const { chainId, id } = upstreamAccountFilter
            const chainName = CHAIN_ID_TO_NAME[parseInt(chainId)]
            if (!chainName) {
              throw new Error(
                `Invalid upstreamAccountFilter chainId: ${chainId}`,
              )
            }
            return eb.and([
              eb('accounts.id', '=', id),
              eb('accounts._gsChain', '=', chainName),
            ])
          }),
        ),
      )
  }

  const result = await query.execute()
  return result
}
