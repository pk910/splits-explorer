import { AccountEvent } from '../../db/types/events'
import { baseEventResolvers } from './utils'
import {
  getChildEventsResolver,
  transactionResolver,
  upstreamEventResolver,
} from '../utils'

export const liquidSplitEventResolvers = {
  CreateLiquidSplitEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
  },
  LiquidSplitNFTTransferEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    amount: (parent: AccountEvent) => {
      return JSON.parse(parent.data)['amount']
    },
    transferType: (parent: AccountEvent) => {
      return JSON.parse(parent.data)['transferType']
    },
    nftAddedEvent: getChildEventsResolver('nftAddedEvent', false),
    nftRemovedEvent: getChildEventsResolver('nftRemovedEvent', false),
  },
  LiquidSplitNFTAddedEvent: {
    ...baseEventResolvers,
    nftTransferEvent: upstreamEventResolver,
  },
  LiquidSplitNFTRemovedEvent: {
    ...baseEventResolvers,
    nftTransferEvent: upstreamEventResolver,
  },
}
