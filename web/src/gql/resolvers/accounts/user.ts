import { Account } from '../../db/types/accounts'
import {
  accountContractBalanceResolver,
  baseAccountResolvers,
} from './utils'
import { ContextValue } from '../utils'

export const userResolvers = {
  User: {
    ...baseAccountResolvers,
    withdrawals: (parent: Account, _: never, contextValue: ContextValue) => {
      return accountContractBalanceResolver(
        contextValue.dataSources.balances.contractWithdrawals,
        parent,
        'w',
      )
    },
  },
}
