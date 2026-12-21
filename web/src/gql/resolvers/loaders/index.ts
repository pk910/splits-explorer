import {
  ComparisonOperatorExpression,
  ReferenceExpression,
  SelectQueryBuilder,
  SqlBool,
  sql,
} from 'kysely'

import { CHAIN_ID_TO_NAME, CHAIN_NAME_TO_ID } from '../../constants'
import { graphqlDb } from '../../db/database'
import { DB } from '../../db/types'
import { Account } from '../../db/types/accounts'

import type {
  GQWhereClause,
} from '../types'

export type WhereClause = {
  field: ReferenceExpression<DB, keyof DB>
  comparison?: ComparisonOperatorExpression
  value: string | number
}

const SPLIT_ACCOUNT_TYPES = [
  'split',
  'splitV2',
  'splitV2o1',
  'splitV2o2',
] as const

const searchGraphqlDb = async ({
  tableName,
  where,
  chainName,
  orderFields,
}: {
  tableName: keyof DB
  where: WhereClause | WhereClause[]
  chainName: string
  orderFields?: ReferenceExpression<DB, keyof DB>[]
}) => {
  let query = graphqlDb
    .selectFrom(tableName)
    .selectAll()
    .where('_gsChain', '=', chainName)

  if (Array.isArray(where)) {
    where.forEach((clause) => {
      query = query.where(clause.field, clause.comparison ?? '=', clause.value)
    })
  } else {
    query = query.where(where.field, where.comparison ?? '=', where.value)
  }

  if (orderFields) {
    orderFields.forEach((field) => {
      query = query.orderBy(field)
    })
  }

  const result = await query.execute()

  return result
}

export const fetchVestingStreams = async (
  vestingId: string,
  chainName: string,
) => {
  return await searchGraphqlDb({
    tableName: 'vestingStreams',
    where: {
      field: 'account',
      value: vestingId,
    },
    chainName,
    orderFields: ['streamId'],
  })
}

export const fetchWaterfallTranches = async (
  waterfallId: string,
  chainName: string,
) => {
  return await searchGraphqlDb({
    tableName: 'waterfallTranches',
    where: {
      field: 'account',
      value: waterfallId,
    },
    chainName,
    orderFields: ['startAmount'],
  })
}

export const fetchLiquidSplitHolders = async (
  liquidSplitId: string,
  chainName: string,
) => {
  return await searchGraphqlDb({
    tableName: 'holders',
    where: [
      {
        field: 'liquidSplit',
        value: liquidSplitId,
      },
      {
        field: 'blockRange',
        comparison: 'not like',
        value: '[%_,%_%)',
      },
      {
        field: 'ownership',
        comparison: '>',
        value: '0',
      },
    ],
    chainName,
    orderFields: ['ownership'],
  })
}

export const fetchSwapBalances = async (
  swapperId: string,
  chainName: string,
) => {
  return await searchGraphqlDb({
    tableName: 'swapBalances',
    where: {
      field: 'swapper',
      value: swapperId,
    },
    chainName,
  })
}

export const fetchSwapperPairOverrides = async (
  swapperId: string,
  chainName: string,
) => {
  return await searchGraphqlDb({
    tableName: 'swapperPairOverrides',
    where: [
      {
        field: 'swapper',
        value: swapperId,
      },
      {
        field: 'blockRange',
        comparison: 'not like',
        value: '[%_,%_%)',
      },
    ],
    chainName,
  })
}

export const fetchPassThroughWalletSwapBalances = async (
  passThroughWalletId: string,
  chainName: string,
) => {
  return await searchGraphqlDb({
    tableName: 'passThroughWalletSwapBalances',
    where: {
      field: 'passThroughWallet',
      value: passThroughWalletId,
    },
    chainName,
  })
}

export const fetchPassThroughWalletSwapBalanceOutputs = async (
  passThroughWalletSwapBalanceId: string,
  chainName: string,
) => {
  return await searchGraphqlDb({
    tableName: 'passThroughWalletSwapBalanceOutputs',
    where: {
      field: 'passThroughWalletSwapBalance',
      value: passThroughWalletSwapBalanceId,
    },
    chainName,
  })
}

export const fetchUniswapV3TwapPairDetails = async (
  oracleId: string,
  chainName: string,
) => {
  return await searchGraphqlDb({
    tableName: 'uniswapV3twapPairDetails',
    where: {
      field: 'oracle',
      value: oracleId,
    },
    chainName,
  })
}

export const fetchChainlinkPairDetailFeeds = async (
  chainlinkPairDetailId: string,
  chainName: string,
) => {
  return await searchGraphqlDb({
    tableName: 'chainlinkFeeds',
    where: {
      field: 'chainlinkPairDetail',
      value: chainlinkPairDetailId,
    },
    chainName,
  })
}

export const fetchChainlinkPairDetails = async (
  oracleId: string,
  chainName: string,
) => {
  return await searchGraphqlDb({
    tableName: 'chainlinkPairDetails',
    where: {
      field: 'oracle',
      value: oracleId,
    },
    chainName,
  })
}

export const fetchSwapDiversifierFundsBalance = async (
  chainName: string,
  id: string,
) => {
  const result = await searchGraphqlDb({
    tableName: 'swapDiversifierFundsBalances',
    where: {
      field: 'id',
      value: id,
    },
    chainName,
  })

  if (result.length > 0) return result[0]
}

export const fetchEventById = async (chainName: string, id: string) => {
  const result = await searchGraphqlDb({
    tableName: 'accountEvents',
    where: {
      field: 'id',
      value: id,
    },
    chainName,
  })

  if (result.length > 0) return result[0]
}

export const fetchListByField = async ({
  tableName,
  chainName,
  fieldName,
  fieldValue,
}: {
  tableName: keyof DB
  chainName: string
  fieldName: ReferenceExpression<DB, keyof DB>
  fieldValue: string
}) => {
  return await searchGraphqlDb({
    tableName,
    where: {
      field: fieldName,
      value: fieldValue,
    },
    chainName,
  })
}

export const fetchRelatedAccounts = async ({
  chainName,
  accountId,
  limit,
}: {
  chainName: string
  accountId: string
  limit: number
}) => {
  const controllingSplitsQuery = graphqlDb
    .selectFrom('splits')
    .innerJoin('accounts', 'splits.id', 'accounts.id')
    .where('splits.controller', '=', accountId.toLowerCase())
    .where('splits._gsChain', '=', chainName)
    .where('accounts._gsChain', '=', chainName)
    .selectAll()
    .select(['splits.id'])

  const pendingControlSplitsQuery = graphqlDb
    .selectFrom('splits')
    .innerJoin('accounts', 'splits.id', 'accounts.id')
    .where('splits.newPotentialController', '=', accountId.toLowerCase())
    .where('splits._gsChain', '=', chainName)
    .where('accounts._gsChain', '=', chainName)
    .selectAll()
    .select(['splits.id'])

  const ownedSwappersQuery = graphqlDb
    .selectFrom('swappers')
    .innerJoin('accounts', 'swappers.id', 'accounts.id')
    .where('swappers.owner', '=', accountId.toLowerCase())
    .where('swappers._gsChain', '=', chainName)
    .where('accounts._gsChain', '=', chainName)
    .selectAll()
    .select(['swappers.id'])

  const ownedPassThroughWalletsQuery = graphqlDb
    .selectFrom('passThroughWallets')
    .innerJoin('accounts', 'passThroughWallets.id', 'accounts.id')
    .where('passThroughWallets.owner', '=', accountId.toLowerCase())
    .where('passThroughWallets._gsChain', '=', chainName)
    .where('accounts._gsChain', '=', chainName)
    .selectAll()
    .select(['passThroughWallets.id'])

  const upstreamSplitsQuery = graphqlDb
    .selectFrom('splits')
    .innerJoin('splitRecipients', 'splitRecipients.split', 'splits.id')
    .innerJoin('accounts', 'splits.id', 'accounts.id')
    .where('splitRecipients.account', '=', accountId.toLowerCase())
    .where('splits._gsChain', '=', chainName)
    .where('splitRecipients._gsChain', '=', chainName)
    .where(sql<SqlBool>`split_recipients.block_range ~ ',\\)$'`)
    .where('accounts._gsChain', '=', chainName)
    .where('splitRecipients.blockRange', 'not like', '[%_,%_%)')
    .selectAll(['splits', 'accounts'])
    .select('splits.id')

  const upstreamLiquidSplitsQuery = graphqlDb
    .selectFrom('liquidSplits')
    .innerJoin('holders', 'holders.liquidSplit', 'liquidSplits.id')
    .innerJoin('accounts', 'liquidSplits.id', 'accounts.id')
    .where('holders.account', '=', accountId.toLowerCase())
    .where('liquidSplits._gsChain', '=', chainName)
    .where('holders._gsChain', '=', chainName)
    .where('accounts._gsChain', '=', chainName)
    .selectAll(['liquidSplits', 'accounts'])
    .select('liquidSplits.id')

  const upstreamWaterfallsQuery = graphqlDb
    .selectFrom('waterfallModules')
    .innerJoin(
      'waterfallTranches',
      'waterfallTranches.account',
      'waterfallModules.id',
    )
    .innerJoin('accounts', 'accounts.id', 'waterfallModules.id')
    .where('waterfallTranches.recipient', '=', accountId.toLowerCase())
    .where('waterfallModules._gsChain', '=', chainName)
    .where('waterfallTranches._gsChain', '=', chainName)
    .where('accounts._gsChain', '=', chainName)
    .selectAll(['waterfallModules', 'accounts'])
    .select('waterfallModules.id')

  const upstreamVestingQuery = graphqlDb
    .selectFrom('vestingModules')
    .innerJoin('accounts', 'accounts.id', 'vestingModules.id')
    .where('vestingModules.beneficiary', '=', accountId.toLowerCase())
    .where('vestingModules._gsChain', '=', chainName)
    .where('accounts._gsChain', '=', chainName)
    .selectAll()
    .select('vestingModules.id')

  const upstreamSwappersQuery = graphqlDb
    .selectFrom('swappers')
    .innerJoin('accounts', 'accounts.id', 'swappers.id')
    .where('swappers.beneficiary', '=', accountId.toLowerCase())
    .where('swappers._gsChain', '=', chainName)
    .where('accounts._gsChain', '=', chainName)
    .selectAll()
    .select('swappers.id')

  const upstreamPassThroughWalletsQuery = graphqlDb
    .selectFrom('passThroughWallets')
    .innerJoin('accounts', 'accounts.id', 'passThroughWallets.id')
    .where(
      'passThroughWallets.passThroughAccount',
      '=',
      accountId.toLowerCase(),
    )
    .where('passThroughWallets._gsChain', '=', chainName)
    .where('accounts._gsChain', '=', chainName)
    .selectAll()
    .select('passThroughWallets.id')

  const execute = async <DB, TB extends keyof DB, O>(
    query: SelectQueryBuilder<DB, TB, O>,
  ) => {
    query = query.limit(limit)
    return query.execute()
  }

  const [
    controllingSplits,
    pendingControlSplits,
    ownedSwappers,
    ownedPassThroughWallets,
    upstreamSplits,
    upstreamLiquidSplits,
    upstreamWaterfalls,
    upstreamVesting,
    upstreamSwappers,
    upstreamPassThroughWallets,
  ] = await Promise.all([
    execute(controllingSplitsQuery),
    execute(pendingControlSplitsQuery),
    execute(ownedSwappersQuery),
    execute(ownedPassThroughWalletsQuery),
    execute(upstreamSplitsQuery),
    execute(upstreamLiquidSplitsQuery),
    execute(upstreamWaterfallsQuery),
    execute(upstreamVestingQuery),
    execute(upstreamSwappersQuery),
    execute(upstreamPassThroughWalletsQuery),
  ])

  return {
    controllingSplits,
    pendingControlSplits,
    ownedSwappers,
    ownedPassThroughWallets,
    upstreamSplits,
    upstreamLiquidSplits,
    upstreamWaterfalls,
    upstreamVesting,
    upstreamSwappers,
    upstreamPassThroughWallets,
  }
}

export type SplitsFilterWhereClause = {
  distributorFeeGt?: number
}

// Hard cap on the filter queries (`splits(filter:)` and `accounts(filter:)`).
// Without it one request could read every split or account on a chain.
// Results are ordered by id; pass the last id back as `after` for the next
// page.
const MAX_FILTER_PAGE_SIZE = 1000

export type FilterPageArgs = {
  first?: number
  after?: string
}

const getFilterPageSize = (first?: number) => {
  if (first === undefined || first === null) return MAX_FILTER_PAGE_SIZE
  if (!Number.isInteger(first) || first < 1 || first > MAX_FILTER_PAGE_SIZE) {
    throw new Error(`first must be between 1 and ${MAX_FILTER_PAGE_SIZE}`)
  }
  return first
}

const getFilterChainName = (chainId: number) => {
  const chainName = CHAIN_ID_TO_NAME[chainId]
  if (!chainName) throw new Error(`Unsupported chainId: ${chainId}`)
  return chainName
}

export const fetchSplitsByFilter = async ({
  chainId,
  where,
  first,
  after,
}: {
  chainId: number
  where?: SplitsFilterWhereClause
} & FilterPageArgs) => {
  const chainName = getFilterChainName(chainId)

  let query = graphqlDb
    .selectFrom('accounts')
    .innerJoin('splits', (join) =>
      join
        .onRef('accounts.id', '=', 'splits.id')
        .onRef('accounts._gsChain', '=', 'splits._gsChain'),
    )
    .selectAll()
    .where('accounts._gsChain', '=', chainName)
    .where('accounts.type', 'in', SPLIT_ACCOUNT_TYPES)
    .orderBy('accounts.id')
    .limit(getFilterPageSize(first))

  if (where?.distributorFeeGt !== undefined && where?.distributorFeeGt !== null) {
    query = query.where('splits.distributorFee', '>', where.distributorFeeGt)
  }

  if (after) {
    query = query.where('accounts.id', '>', after.toLowerCase())
  }

  return query.execute()
}

export const fetchAccountsByFilter = async ({
  chainId,
  where,
  first,
  after,
}: {
  chainId: number
  where?: GQWhereClause<Account>
} & FilterPageArgs) => {
  const chainName = getFilterChainName(chainId)

  let query = graphqlDb
    .selectFrom('accounts')
    .selectAll()
    .where('_gsChain', '=', chainName)
    .orderBy('id')
    .limit(getFilterPageSize(first))

  if (where?.type) {
    query = query.where('type', '=', where.type)
  }

  if (after) {
    query = query.where('id', '>', after.toLowerCase())
  }

  return query.execute()
}

// The last block, and its time, in which the indexer changed an account on
// each chain. The indexer may have gone further with nothing to record, so
// this is a lower bound. snapshot/gen.py's indexed_through_block scans eleven
// tables for the same thing; this reads one table instead, so it can run per
// request. The client reads it once per page load.
export const fetchSnapshot = async () => {
  const rows = await graphqlDb
    .selectFrom('accounts')
    .select((eb) => [
      '_gsChain',
      eb.fn.max('latestBlock').as('latestBlock'),
      eb.fn.max('latestActivity').as('latestTimestamp'),
    ])
    .groupBy('_gsChain')
    .execute()

  return rows
    .filter((row) => CHAIN_NAME_TO_ID[row._gsChain] !== undefined)
    .map((row) => ({
      chainId: CHAIN_NAME_TO_ID[row._gsChain].toString(),
      latestBlock: Number(row.latestBlock),
      latestTimestamp: Number(row.latestTimestamp),
    }))
}
