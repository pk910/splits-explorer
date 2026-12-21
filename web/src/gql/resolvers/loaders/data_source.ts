import DataLoader from 'dataloader'
import { groupBy } from 'lodash'

import { CHAIN_ID_TO_NAME, CHAIN_NAME_TO_ID } from '../../constants'
import { graphqlDb } from '../../db/database'
import { DB } from '../../db/types'
import { DBContracts } from '../../db/types/accounts'
import { DBBalances } from '../../db/types/balances'
import { AccountType } from '../../db/types/enums'
import {
  getChainAndEventTypeAndUpstreamEventIdFromKey,
  getChainAndIdFromKey,
  getKeyFromChainAndEventTypeAndUpstreamEventId,
  getKeyFromChainAndId,
} from './utils'

function processQueryResults<T extends { _gsChain: string }>(
  keys: readonly string[],
  results: T[],
  keyField: keyof T,
  isList: false,
): (T | undefined)[]

function processQueryResults<T extends { _gsChain: string }>(
  keys: readonly string[],
  results: T[],
  keyField: keyof T,
  isList: true,
): (T[] | undefined)[]

function processQueryResults<T extends { _gsChain: string }>(
  keys: readonly string[],
  results: T[],
  keyField: keyof T,
  isList: boolean,
) {
  const resultMap = results.reduce(
    (acc, result) => {
      const chainId = CHAIN_NAME_TO_ID[result._gsChain]
      const key = getKeyFromChainAndId(chainId, String(result[keyField]))
      if (isList) {
        if (!acc[key]) acc[key] = []
        ;(acc[key] as T[]).push(result)
      } else {
        acc[key] = result
      }

      return acc
    },
    {} as { [key: string]: T | T[] },
  )

  return keys.map((key) => {
    return resultMap[key]
  })
}

export class EntityDataSource {
  private tableName: keyof DB

  constructor(tableName: keyof DB) {
    this.tableName = tableName
  }

  // keys are of the format chainId-id
  private loadByChainAndId = async (keys: readonly string[]) => {
    const query = graphqlDb
      .selectFrom(this.tableName)
      .selectAll()
      .where(({ eb, or, and }) => {
        return or(
          keys.map((key) => {
            const { chainId, id } = getChainAndIdFromKey(key)
            return and([
              eb(`${this.tableName}.id`, '=', id.toLowerCase()),
              eb(`${this.tableName}._gsChain`, '=', CHAIN_ID_TO_NAME[chainId]),
            ])
          }),
        )
      })

    const results = await query.execute()

    return processQueryResults(keys, results, 'id', false)
  }

  byChainAndIdLoader = new DataLoader(this.loadByChainAndId)
}

export class InterfaceDataSource {
  private childDataSources: EntityDataSource[]

  constructor(childDataSources: EntityDataSource[]) {
    this.childDataSources = childDataSources
  }

  private loadByChainAndId = async (keys: readonly string[]) => {
    const entities = (
      await Promise.all(
        this.childDataSources.map((dataSource) => {
          return dataSource.byChainAndIdLoader.loadMany(keys)
        }),
      )
    )
      .flat()
      .filter((entity) => !!entity && !(entity instanceof Error))

    const results = entities.map((entity) => {
      if (!entity || entity instanceof Error)
        throw new Error('Should have filtered this out')
      return entity
    })

    return processQueryResults(keys, results, 'id', false)
  }

  byChainAndIdLoader = new DataLoader(this.loadByChainAndId)
}

const accountTypeToTableName: { [key: string]: keyof DBContracts } = {
  split: 'splits',
  splitV2: 'splits',
  splitV2o1: 'splits',
  splitV2o2: 'splits',
  waterfall: 'waterfallModules',
  vesting: 'vestingModules',
  liquidSplit: 'liquidSplits',
  swapper: 'swappers',
  passThroughWallet: 'passThroughWallets',
}

export class AccountDataSourceBase {
  private type: AccountType

  constructor(type: AccountType) {
    this.type = type
  }

  private loadByChainAndId = async (keys: readonly string[]) => {
    const tableName = accountTypeToTableName[this.type]

    let query = graphqlDb
      .selectFrom('accounts')
      .selectAll()
      .where('accounts.type', '=', this.type)
      .where(({ eb, or, and }) => {
        return or(
          keys.map((key) => {
            const { chainId, id } = getChainAndIdFromKey(key)
            return and([
              eb('accounts.id', '=', id.toLowerCase()),
              eb('accounts._gsChain', '=', CHAIN_ID_TO_NAME[chainId]),
            ])
          }),
        )
      })
    if (tableName) {
      query = query.innerJoin(tableName, (join) =>
        join
          .onRef('accounts.id', '=', `${tableName}.id`)
          .onRef('accounts._gsChain', '=', `${tableName}._gsChain`),
      )
    }

    const results = await query.execute()
    return processQueryResults(keys, results, 'id', false)
  }

  byChainAndIdLoader = new DataLoader(this.loadByChainAndId)
}

// TODO: make this more efficient. Duplicating queries to accounts table
export class InterfaceAccountDataSource {
  private accountSources: AccountDataSourceBase[]

  constructor(accountSources: AccountDataSourceBase[]) {
    this.accountSources = accountSources
  }

  private loadByChainAndId = async (keys: readonly string[]) => {
    const accounts = (
      await Promise.all(
        this.accountSources.map((dataSource) => {
          return dataSource.byChainAndIdLoader.loadMany(keys)
        }),
      )
    )
      .flat()
      .filter((account) => !!account && !(account instanceof Error))

    const results = accounts.map((account) => {
      if (!account || account instanceof Error)
        throw new Error('Should have filtered this out')
      return account
    })

    return processQueryResults(keys, results, 'id', false)
  }

  byChainAndIdLoader = new DataLoader(this.loadByChainAndId)
}

export class BalanceDataSource {
  private tableName: keyof DBBalances

  constructor(tableName: keyof DBBalances) {
    this.tableName = tableName
  }

  // keys are of the format chainId-accountId
  private loadByChainAndAccount = async (keys: readonly string[]) => {
    const query = graphqlDb
      .selectFrom(this.tableName)
      .selectAll()
      .where(({ eb, or, and }) => {
        return or(
          keys.map((key) => {
            const { chainId, id: accountId } = getChainAndIdFromKey(key)
            return and([
              eb(`${this.tableName}.account`, '=', accountId.toLowerCase()),
              eb(`${this.tableName}._gsChain`, '=', CHAIN_ID_TO_NAME[chainId]),
            ])
          }),
        )
      })

    const results = await query.execute()

    return processQueryResults(keys, results, 'account', true)
  }

  byChainAndAccountLoader = new DataLoader(this.loadByChainAndAccount)
}

export class UpstreamLiquidSplitDataSource {
  // keys are of the format chainId-splitId
  private loadByChainAndSplit = async (keys: readonly string[]) => {
    const query = graphqlDb
      .selectFrom('liquidSplits')
      .selectAll()
      .where(({ eb, or, and }) => {
        return or(
          keys.map((key) => {
            const { chainId, id } = getChainAndIdFromKey(key)
            return and([
              eb('liquidSplits.split', '=', id.toLowerCase()),
              eb('liquidSplits._gsChain', '=', CHAIN_ID_TO_NAME[chainId]),
            ])
          }),
        )
      })

    const results = await query.execute()

    return processQueryResults(keys, results, 'split', false)
  }

  byChainAndSplitLoader = new DataLoader(this.loadByChainAndSplit)
}

export class SplitRecipientsDataSource {
  // keys are of the format chainId-splitId
  private loadByChainAndSplit = async (keys: readonly string[]) => {
    const query = graphqlDb
      .selectFrom('splitRecipients')
      .selectAll()
      .where(({ eb, or, and }) => {
        return or(
          keys.map((key) => {
            const { chainId, id: splitId } = getChainAndIdFromKey(key)
            return and([
              eb('splitRecipients.split', '=', splitId.toLowerCase()),
              eb('splitRecipients._gsChain', '=', CHAIN_ID_TO_NAME[chainId]),
            ])
          }),
        )
      })
      .where('splitRecipients.blockRange', 'not like', '[%_,%_%)')
      .orderBy('ownership', 'desc')

    const results = await query.execute()

    return processQueryResults(keys, results, 'split', true)
  }

  byChainAndSplitLoader = new DataLoader(this.loadByChainAndSplit)
}

export class ChildAccountEventsDataSource {
  private loadByChainAndUpstreamIdAndType = async (keys: readonly string[]) => {
    const query = graphqlDb
      .selectFrom('accountEvents')
      .selectAll()
      .where(({ eb, or, and }) => {
        return or(
          keys.map((key) => {
            const { chainId, upstreamEventId, eventType } =
              getChainAndEventTypeAndUpstreamEventIdFromKey(key)
            return and([
              eb('accountEvents._gsChain', '=', CHAIN_ID_TO_NAME[chainId]),
              eb('accountEvents.eventType', '=', eventType),
              eb('accountEvents.upstreamEventId', '=', upstreamEventId),
            ])
          }),
        )
      })

    const results = await query.execute()

    const resultMap = groupBy(results, (result) => {
      const chainId = CHAIN_NAME_TO_ID[result._gsChain]
      const key = getKeyFromChainAndEventTypeAndUpstreamEventId(
        chainId,
        result.eventType,
        result.upstreamEventId,
      )
      return key
    })

    return keys.map((key) => {
      return resultMap[key]
    })
  }

  byChainAndUpstreamIdAndTypeLoader = new DataLoader(
    this.loadByChainAndUpstreamIdAndType,
  )
}

export class ChildEntityDataSource {
  // TODO: figure out how to generalize this to any table with 'account' field
  private tableName: 'warehouseWithdrawConfigs'

  constructor(tableName: 'warehouseWithdrawConfigs') {
    this.tableName = tableName
  }

  private loadByChainAndAccount = async (keys: readonly string[]) => {
    const query = graphqlDb
      .selectFrom(this.tableName)
      .selectAll()
      .where(({ eb, or, and }) => {
        return or(
          keys.map((key) => {
            const { chainId, id } = getChainAndIdFromKey(key)
            return and([
              eb(`${this.tableName}.account`, '=', id.toLowerCase()),
              eb(`${this.tableName}._gsChain`, '=', CHAIN_ID_TO_NAME[chainId]),
            ])
          }),
        )
      })

    const results = await query.execute()

    return processQueryResults(keys, results, 'account', false)
  }

  byChainAndAccountLoader = new DataLoader(this.loadByChainAndAccount)
}
