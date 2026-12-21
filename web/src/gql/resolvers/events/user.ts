import { AccountEvent } from '../../db/types/events'
import { baseEventResolvers } from './utils'
import {
  accountEventTokenResolver,
  getChildEventsResolver,
  transactionResolver,
} from '../utils'

export const userEventResolvers = {
  WithdrawalEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    tokenWithdrawalEvents: getChildEventsResolver('tokenWithdrawalEvent', true),
  },
  TokenWithdrawalEvent: {
    token: accountEventTokenResolver,
    amount: (parent: AccountEvent) => {
      return JSON.parse(parent.data)['amount']
    },
  },
  WarehouseWithdrawEvent: {
    ...baseEventResolvers,
    transaction: transactionResolver,
    token: accountEventTokenResolver,
    amount: (parent: AccountEvent) => {
      return JSON.parse(parent.data)['amount']
    },
  },
}
