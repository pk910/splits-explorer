import { CHAIN_NAME_TO_ID } from '../constants'
import { AccountEvent, EventType } from '../db/types/events'
import {
  InterfaceDataSource,
  BalanceDataSource,
  EntityDataSource,
  InterfaceAccountDataSource,
  UpstreamLiquidSplitDataSource,
  SplitRecipientsDataSource,
  ChildAccountEventsDataSource,
  ChildEntityDataSource,
} from './loaders/data_source'
import {
  getKeyFromChainAndEventTypeAndUpstreamEventId,
  getKeyFromChainAndId,
} from './loaders/utils'

export interface ContextValue {
  dataSources: {
    splits: InterfaceAccountDataSource
    accounts: InterfaceAccountDataSource
    oracles: InterfaceDataSource
    balances: {
      distributions: BalanceDataSource
      contractWithdrawals: BalanceDataSource
      contractBalances: BalanceDataSource
      contractEarnings: BalanceDataSource
    }
    tokens: EntityDataSource
    warehouseWithdrawConfigs: ChildEntityDataSource
    split: {
      liquidSplit: UpstreamLiquidSplitDataSource
      splitRecipients: SplitRecipientsDataSource
    }
    events: EntityDataSource
    childEvents: ChildAccountEventsDataSource
  }
}

export const accountEventTokenResolver = (
  parent: AccountEvent,
  _: never,
  contextValue: ContextValue,
) => {
  const token = JSON.parse(parent.data)['token']
  return tokenResolver({ token, _gsChain: parent._gsChain }, _, contextValue)
}

export const tokenResolver = (
  parent: { token: string; _gsChain: string },
  _: never,
  contextValue: ContextValue,
) => {
  const token = parent.token
  const chainId = CHAIN_NAME_TO_ID[parent._gsChain]
  const key = getKeyFromChainAndId(chainId, token)

  return contextValue.dataSources.tokens.byChainAndIdLoader.load(key)
}

// TODO: cleanup all other unused transaction code
export const transactionResolver = (parent: AccountEvent) => {
  return {
    id: parent.transaction,
  }
}

export const upstreamEventResolver = (
  parent: AccountEvent,
  _: never,
  contextValue: ContextValue,
) => {
  const eventId = parent.upstreamEventId
  const chainId = CHAIN_NAME_TO_ID[parent._gsChain]
  const key = getKeyFromChainAndId(chainId, eventId)

  return contextValue.dataSources.events.byChainAndIdLoader.load(key)
}

export const getChildEventsResolver = (
  eventType: EventType,
  isList: boolean,
) => {
  return async (parent: AccountEvent, _: never, contextValue: ContextValue) => {
    const upstreamEventId = parent.id
    const chainId = CHAIN_NAME_TO_ID[parent._gsChain]
    const key = getKeyFromChainAndEventTypeAndUpstreamEventId(
      chainId,
      eventType,
      upstreamEventId,
    )

    const events =
      await contextValue.dataSources.childEvents.byChainAndUpstreamIdAndTypeLoader.load(
        key,
      )

    if (isList) return events ?? []
    return events?.[0]
  }
}
