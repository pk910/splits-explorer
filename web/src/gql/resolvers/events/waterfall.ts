import { AccountEvent } from '../../db/types/events'
import { baseEventResolvers } from './utils'
import {
  ContextValue,
  getChildEventsResolver,
  tokenResolver,
  transactionResolver,
  upstreamEventResolver,
} from '../utils'

export const waterfallEventResolvers = {
  CreateWaterfallModuleEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    recipientAddedEvents: getChildEventsResolver(
      'waterfallRecipientAddedEvent',
      true,
    ),
  },
  WaterfallRecipientAddedEvent: {
    ...baseEventResolvers,
    createWaterfallEvent: upstreamEventResolver,
  },
  WaterfallFundsEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    amount: (parent: AccountEvent) => {
      return JSON.parse(parent.data)['amount']
    },
    receiveFundsEvents: getChildEventsResolver(
      'receiveWaterfallFundsEvent',
      true,
    ),
  },
  ReceiveWaterfallFundsEvent: {
    ...baseEventResolvers,
    amount: (parent: AccountEvent) => {
      return JSON.parse(parent.data)['amount']
    },
    waterfallFundsEvent: upstreamEventResolver,
  },
  RecoverNonWaterfallFundsEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    nonWaterfallToken: (
      parent: AccountEvent,
      _: never,
      contextValue: ContextValue,
    ) => {
      const nonWaterfallToken = JSON.parse(parent.data)['nonWaterfallToken']
      const tokenData = { token: nonWaterfallToken, _gsChain: parent._gsChain }
      return tokenResolver(tokenData, _, contextValue)
    },
    amount: (parent: AccountEvent) => {
      return JSON.parse(parent.data)['amount']
    },
    receiveNonWaterfallFundsEvent: getChildEventsResolver(
      'receiveNonWaterfallFundsEvent',
      false,
    ),
  },
  ReceiveNonWaterfallFundsEvent: {
    ...baseEventResolvers,
    recoverNonWaterfallFundsEvent: upstreamEventResolver,
  },
}
