import { AccountEvent } from '../../db/types/events'
import { baseEventResolvers } from './utils'
import {
  accountEventTokenResolver,
  getChildEventsResolver,
  transactionResolver,
  upstreamEventResolver,
} from '../utils'

export const splitEventResolvers = {
  SetSplitEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    type: (parent: AccountEvent) => {
      return JSON.parse(parent.data)['type']
    },
    recipientAddedEvents: getChildEventsResolver('recipientAddedEvent', true),
    recipientRemovedEvents: getChildEventsResolver(
      'recipientRemovedEvent',
      true,
    ),
  },
  RecipientAddedEvent: {
    ...baseEventResolvers,
    ownership: (parent: AccountEvent) => {
      return JSON.parse(parent.data)['ownership']
    },
    totalAllocation: (parent: AccountEvent) => {
      return JSON.parse(parent.data)['totalAllocation']
    },
    setSplitEvent: upstreamEventResolver,
  },
  RecipientRemovedEvent: {
    ...baseEventResolvers,
    setSplitEvent: upstreamEventResolver,
  },
  DistributionEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    token: accountEventTokenResolver,
    amount: (parent: AccountEvent) => {
      return JSON.parse(parent.data)['amount']
    },
    receiveDistributionEvents: getChildEventsResolver(
      'receiveDistributionEvent',
      true,
    ),
    distributeDistributionEvent: getChildEventsResolver(
      'distributeDistributionEvent',
      false,
    ),
  },
  ReceiveDistributionEvent: {
    ...baseEventResolvers,
    distributionEvent: upstreamEventResolver,
    amount: (parent: AccountEvent) => {
      return JSON.parse(parent.data)['amount']
    },
    token: accountEventTokenResolver,
  },
  DistributeDistributionEvent: {
    ...baseEventResolvers,
    distributionEvent: upstreamEventResolver,
    amount: (parent: AccountEvent) => {
      return JSON.parse(parent.data)['amount']
    },
    token: accountEventTokenResolver,
  },
  ControlTransferEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    fromUserEvent: getChildEventsResolver(
      'fromUserControlTransferEvent',
      false,
    ),
    toUserEvent: getChildEventsResolver('toUserControlTransferEvent', false),
  },
  FromUserControlTransferEvent: {
    ...baseEventResolvers,
    controlTransferEvent: upstreamEventResolver,
  },
  ToUserControlTransferEvent: {
    ...baseEventResolvers,
    controlTransferEvent: upstreamEventResolver,
  },
  OwnershipTransferredEvent: {
    ...baseEventResolvers,
  },
  DistributionPausedEvent: {
    ...baseEventResolvers,
  },
  DistributionFeeUpdatedEvent: {
    ...baseEventResolvers,
  },
}
