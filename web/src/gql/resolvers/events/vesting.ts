import { AccountEvent } from '../../db/types/events'
import { baseEventResolvers } from './utils'
import {
  accountEventTokenResolver,
  transactionResolver,
  upstreamEventResolver,
} from '../utils'

export const vestingEventResolvers = {
  CreateVestingModuleEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
  },
  CreateVestingStreamEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    token: accountEventTokenResolver,
    amount: (parent: AccountEvent) => {
      return JSON.parse(parent.data)['amount']
    },
  },
  ReleaseVestingFundsEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    token: accountEventTokenResolver,
    amount: (parent: AccountEvent) => {
      return JSON.parse(parent.data)['amount']
    },
  },
  ReceiveVestedFundsEvent: {
    ...baseEventResolvers,
    releaseVestingFundsEvent: upstreamEventResolver,
  },
}
