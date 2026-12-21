
import { AccountEvent } from '../../db/types/events'
import { baseEventResolvers } from './utils'
import {
  accountEventTokenResolver,
  ContextValue,
  getChildEventsResolver,
  tokenResolver,
  transactionResolver,
  upstreamEventResolver,
} from '../utils'

export const swapperEventResolvers = {
  CreateSwapperEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    token: accountEventTokenResolver,
    beneficiaryAddedEvent: getChildEventsResolver(
      'swapperBeneficiaryAddedEvent',
      false,
    ),
  },
  UpdateSwapperBeneficiaryEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    beneficiaryAddedEvent: getChildEventsResolver(
      'swapperBeneficiaryAddedEvent',
      false,
    ),
    beneficiaryRemovedEvent: getChildEventsResolver(
      'swapperBeneficiaryRemovedEvent',
      false,
    ),
  },
  SwapperBeneficiaryAddedEvent: {
    ...baseEventResolvers,
    createSwapperEvent: upstreamEventResolver,
    updateSwapperEvent: upstreamEventResolver,
  },
  SwapperBeneficiaryRemovedEvent: {
    ...baseEventResolvers,
    updateSwapperEvent: upstreamEventResolver,
  },
  UpdateSwapperTokenEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    oldToken: (parent: AccountEvent, _: never, contextValue: ContextValue) => {
      const oldToken = JSON.parse(parent.data)['oldToken']
      const tokenData = { token: oldToken, _gsChain: parent._gsChain }
      return tokenResolver(tokenData, _, contextValue)
    },
    newToken: (parent: AccountEvent, _: never, contextValue: ContextValue) => {
      const newToken = JSON.parse(parent.data)['newToken']
      const tokenData = { token: newToken, _gsChain: parent._gsChain }
      return tokenResolver(tokenData, _, contextValue)
    },
  },
  UpdateSwapperOracleEvent: {
    ...baseEventResolvers,
  },
  UpdateSwapperDefaultScaledOfferFactorEvent: {
    ...baseEventResolvers,
  },
  UpdateSwapperScaledOfferFactorOverridesEvent: {
    ...baseEventResolvers,
  },
  SwapFundsEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    inputAmount: (parent: AccountEvent) => {
      return JSON.parse(parent.data)['inputAmount']
    },
    inputToken: (
      parent: AccountEvent,
      _: never,
      contextValue: ContextValue,
    ) => {
      const inputToken = JSON.parse(parent.data)['inputToken']
      const tokenData = { token: inputToken, _gsChain: parent._gsChain }
      return tokenResolver(tokenData, _, contextValue)
    },
    outputAmount: (parent: AccountEvent) => {
      return JSON.parse(parent.data)['outputAmount']
    },
    outputToken: (
      parent: AccountEvent,
      _: never,
      contextValue: ContextValue,
    ) => {
      const outputToken = JSON.parse(parent.data)['outputToken']
      const tokenData = { token: outputToken, _gsChain: parent._gsChain }
      return tokenResolver(tokenData, _, contextValue)
    },
    recipient: getChildEventsResolver('receiveSwappedFundsEvent', false),
  },
  ReceiveSwappedFundsEvent: {
    ...baseEventResolvers,
    swapFundsEvent: upstreamEventResolver,
  },
}
