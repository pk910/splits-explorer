import { AccountEvent } from '../../db/types/events'
import { SwapDiversifierFundsBalance } from '../../db/types/events/pass_through_wallet'
import { accountResolver } from '../accounts/utils'
import { baseEventResolvers } from './utils'
import {
  fetchEventById,
  fetchListByField,
  fetchSwapDiversifierFundsBalance,
} from '../loaders'
import {
  ContextValue,
  getChildEventsResolver,
  tokenResolver,
  transactionResolver,
  upstreamEventResolver,
} from '../utils'

export const passThroughWalletEventResolvers = {
  CreatePassThroughWalletEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    passThroughAccount: (
      parent: AccountEvent,
      _: never,
      contextValue: ContextValue,
    ) => {
      const passThroughAccount = JSON.parse(parent.data)['passThroughAccount']
      const accountData = {
        accountId: passThroughAccount,
        _gsChain: parent._gsChain,
      }
      return accountResolver(accountData, _, contextValue)
    },
  },
  UpdatePassThroughAccountEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    oldPassThroughAccount: (
      parent: AccountEvent,
      _: never,
      contextValue: ContextValue,
    ) => {
      const oldPassThroughAccount = JSON.parse(parent.data)[
        'oldPassThroughAccount'
      ]
      const accountData = {
        accountId: oldPassThroughAccount,
        _gsChain: parent._gsChain,
      }
      return accountResolver(accountData, _, contextValue)
    },
    newPassThroughAccount: (
      parent: AccountEvent,
      _: never,
      contextValue: ContextValue,
    ) => {
      const newPassThroughAccount = JSON.parse(parent.data)[
        'newPassThroughAccount'
      ]
      const accountData = {
        accountId: newPassThroughAccount,
        _gsChain: parent._gsChain,
      }
      return accountResolver(accountData, _, contextValue)
    },
  },
  PassThroughFundsBalance: {
    token: tokenResolver,
  },
  PassThroughFundsEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    passThroughBalances: (parent: AccountEvent) => {
      return fetchListByField({
        tableName: 'passThroughFundsBalances',
        chainName: parent._gsChain,
        fieldName: 'passThroughFundsEvent',
        fieldValue: parent.id,
      })
    },
    recipient: getChildEventsResolver('receivePassThroughFundsEvent', false),
  },
  ReceivePassThroughFundsEvent: {
    ...baseEventResolvers,
    passThroughFundsEvent: upstreamEventResolver,
  },
  ReceiveOwnerSwappedDiversifierFundsEvent: {
    ...baseEventResolvers,
    swapDiversifierFundsBalance: async (parent: AccountEvent) => {
      const swapDiversifierFundsBalance = JSON.parse(parent.data)[
        'swapDiversifierFundsBalance'
      ]
      return fetchSwapDiversifierFundsBalance(
        parent._gsChain,
        swapDiversifierFundsBalance,
      )
    },
  },
  SwapDiversifierFundsBalance: {
    inputToken: (
      parent: SwapDiversifierFundsBalance,
      _: never,
      contextValue: ContextValue,
    ) => {
      const tokenData = { token: parent.inputToken, _gsChain: parent._gsChain }
      return tokenResolver(tokenData, _, contextValue)
    },
    outputToken: (
      parent: SwapDiversifierFundsBalance,
      _: never,
      contextValue: ContextValue,
    ) => {
      const tokenData = { token: parent.outputToken, _gsChain: parent._gsChain }
      return tokenResolver(tokenData, _, contextValue)
    },
    ownerSwapDiversifierFundsEvent: (parent: SwapDiversifierFundsBalance) => {
      // NOT fetching upstream event
      return fetchEventById(
        parent._gsChain,
        parent.ownerSwapDiversifierFundsEvent,
      )
    },
  },
  OwnerSwapDiversifierFundsEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    swapDiversifierFundsBalances: (parent: AccountEvent) => {
      return fetchListByField({
        tableName: 'swapDiversifierFundsBalances',
        chainName: parent._gsChain,
        fieldName: 'ownerSwapDiversifierFundsEvent',
        fieldValue: parent.id,
      })
    },
  },
}
