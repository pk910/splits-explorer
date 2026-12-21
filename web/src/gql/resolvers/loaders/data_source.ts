// The data sources of the GraphQL context, reading the object store.
//
// Upstream (github.com/0xSplits/explorer, server/src/graphql/resolvers/
// loaders/data_source.ts) these classes query Postgres. Class names,
// constructor arguments and loader names are unchanged, so that the context
// (src/gql/index.ts) and the resolvers are used as they are.

import { CHAIN_ID_TO_NAME } from '~/gql/constants'
import {
  KeyLoader,
  childEvents,
  knownEvent,
  loadByChainName,
} from '~/gql/resolvers/loaders/store'
import {
  getChainAndEventTypeAndUpstreamEventIdFromKey,
  getChainAndIdFromKey,
} from '~/gql/resolvers/loaders/utils'
import { loadTokens } from '~/spx/account'
import { addressKey } from '~/spx/keys'
import {
  ParentEntityType,
  TokenAmountKind,
} from '~/spx/records/spx/v1/records_pb'
import {
  address,
  joinedAccountRow,
  oracleRow,
  splitRecipientRows,
  tokenAmountRows,
  tokenRow,
  withdrawConfigRow,
} from '~/spx/rows'

import type { DB } from '~/gql/db/types'
import type { DBBalances, TokenBalance } from '~/gql/db/types/balances'
import type { AccountType } from '~/gql/db/types/enums'
import type { LoadedAccount } from '~/gql/resolvers/loaders/store'

// Keys have the form chainId-id.
const accountOfKey = (key: string): Promise<LoadedAccount | null> => {
  const { chainId, id } = getChainAndIdFromKey(key)
  return loadByChainName(CHAIN_ID_TO_NAME[chainId], id)
}

const ORACLE_TABLES = [
  'uniswapV3twapOracles',
  'chainlinkOracles',
  'unknownOracles',
] as const
type OracleTable = (typeof ORACLE_TABLES)[number]

const isOracleTable = (table: keyof DB): table is OracleTable =>
  (ORACLE_TABLES as readonly string[]).includes(table)

// Rows of one table by id: tokens (the chain's token registry), account
// events (those the loaders have handed out, see store.ts) and the three
// oracle tables (the head of the oracle's address).
export class EntityDataSource {
  private tableName: keyof DB

  constructor(tableName: keyof DB) {
    this.tableName = tableName
  }

  private loadByChainAndId = async (key: string): Promise<unknown> => {
    const { chainId, id } = getChainAndIdFromKey(key)
    const chain = CHAIN_ID_TO_NAME[chainId]
    if (!chain) return undefined

    if (this.tableName === 'tokens') {
      const token = (await loadTokens(chainId)).get(addressKey(id) ?? '')
      return token && tokenRow(chain, token)
    }
    if (this.tableName === 'accountEvents') return knownEvent(chain, id)
    if (isOracleTable(this.tableName)) {
      const account = await loadByChainName(chain, id)
      return (
        account &&
        oracleRow(chain, account.id, account.file.state, this.tableName)
      )
    }
    throw new Error(`The store has no lookup by id for ${this.tableName}`)
  }

  byChainAndIdLoader = new KeyLoader(this.loadByChainAndId)
}

export class InterfaceDataSource {
  private childDataSources: EntityDataSource[]

  constructor(childDataSources: EntityDataSource[]) {
    this.childDataSources = childDataSources
  }

  private loadByChainAndId = async (key: string): Promise<unknown> => {
    const rows = await Promise.all(
      this.childDataSources.map((source) =>
        source.byChainAndIdLoader.load(key),
      ),
    )
    return rows.find((row) => !!row)
  }

  byChainAndIdLoader = new KeyLoader(this.loadByChainAndId)
}

// Accounts of one type: the `accounts` row joined with the row of the type's
// contract table.
export class AccountDataSourceBase {
  private type: AccountType

  constructor(type: AccountType) {
    this.type = type
  }

  private loadByChainAndId = async (key: string): Promise<unknown> => {
    const account = await accountOfKey(key)
    if (!account) return undefined
    const row = joinedAccountRow(account.chain, account.id, account.file.state)
    return row?.type === this.type ? row : undefined
  }

  byChainAndIdLoader = new KeyLoader(this.loadByChainAndId)
}

export class InterfaceAccountDataSource {
  private accountSources: AccountDataSourceBase[]

  constructor(accountSources: AccountDataSourceBase[]) {
    this.accountSources = accountSources
  }

  private loadByChainAndId = async (key: string): Promise<unknown> => {
    const rows = await Promise.all(
      this.accountSources.map((source) => source.byChainAndIdLoader.load(key)),
    )
    return rows.find((row) => !!row)
  }

  byChainAndIdLoader = new KeyLoader(this.loadByChainAndId)
}

const AMOUNT_KIND_OF_TABLE: { [table in keyof DBBalances]: TokenAmountKind } = {
  tokenDistributions: TokenAmountKind.DISTRIBUTED,
  contractAccountWithdrawals: TokenAmountKind.WITHDRAWN,
  contractAccountBalances: TokenAmountKind.BALANCE,
  contractAccountEarnings: TokenAmountKind.EARNINGS,
  contractAccountDeposits: TokenAmountKind.DEPOSITED,
}

type BalanceRow = TokenBalance & { contract: string }

// The rows of one per-token table for an account.
export class BalanceDataSource {
  private tableName: keyof DBBalances

  constructor(tableName: keyof DBBalances) {
    this.tableName = tableName
  }

  // keys are of the format chainId-accountId
  private loadByChainAndAccount = async (
    key: string,
  ): Promise<BalanceRow[] | undefined> => {
    const account = await accountOfKey(key)
    if (!account) return undefined
    const rows = tokenAmountRows(
      account.chain,
      account.id,
      account.file.state,
      AMOUNT_KIND_OF_TABLE[this.tableName],
    )
    // No rows is no result, as upstream.
    return rows.length > 0 ? rows : undefined
  }

  byChainAndAccountLoader = new KeyLoader(this.loadByChainAndAccount)
}

// The liquid split a split belongs to. The store has no relation for it and
// does not need one: a liquid split is the controller of its split, and the
// split's parent entity type says that it has one.
export class UpstreamLiquidSplitDataSource {
  // keys are of the format chainId-splitId
  private loadByChainAndSplit = async (key: string): Promise<unknown> => {
    const split = await accountOfKey(key)
    const record = split?.file.state.split
    if (!split || record?.parent !== ParentEntityType.LIQUID_SPLIT) {
      return undefined
    }

    const liquid = await loadByChainName(
      split.chain,
      address(record.controller),
    )
    const liquidRecord = liquid?.file.state.liquidSplit
    if (!liquid || !liquidRecord) return undefined
    if (address(liquidRecord.split) !== split.id) return undefined
    return joinedAccountRow(liquid.chain, liquid.id, liquid.file.state)
  }

  byChainAndSplitLoader = new KeyLoader(this.loadByChainAndSplit)
}

export class SplitRecipientsDataSource {
  // keys are of the format chainId-splitId
  private loadByChainAndSplit = async (key: string) => {
    const split = await accountOfKey(key)
    if (!split) return undefined
    const rows = splitRecipientRows(split.chain, split.id, split.file.state)
    return rows.length > 0 ? rows : undefined
  }

  byChainAndSplitLoader = new KeyLoader(this.loadByChainAndSplit)
}

// The events of one type that derive from an event.
export class ChildAccountEventsDataSource {
  private loadByChainAndUpstreamIdAndType = (key: string) => {
    const { chainId, upstreamEventId, eventType } =
      getChainAndEventTypeAndUpstreamEventIdFromKey(key)
    return childEvents(CHAIN_ID_TO_NAME[chainId], eventType, upstreamEventId)
  }

  byChainAndUpstreamIdAndTypeLoader = new KeyLoader(
    this.loadByChainAndUpstreamIdAndType,
  )
}

export class ChildEntityDataSource {
  private tableName: 'warehouseWithdrawConfigs'

  constructor(tableName: 'warehouseWithdrawConfigs') {
    this.tableName = tableName
  }

  private loadByChainAndAccount = async (key: string): Promise<unknown> => {
    const account = await accountOfKey(key)
    return (
      account &&
      withdrawConfigRow(account.chain, account.id, account.file.state)
    )
  }

  byChainAndAccountLoader = new KeyLoader(this.loadByChainAndAccount)
}
