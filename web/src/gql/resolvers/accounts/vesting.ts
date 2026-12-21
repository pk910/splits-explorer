import { Vesting } from '../../db/types/accounts'
import {
  accountResolver,
  baseAccountResolvers,
} from './utils'
import { fetchVestingStreams } from '../loaders'
import { ContextValue, tokenResolver } from '../utils'

export const vestingResolvers = {
  VestingModule: {
    ...baseAccountResolvers,
    beneficiary: (parent: Vesting, _: never, contextValue: ContextValue) => {
      const accountData = {
        accountId: parent.beneficiary,
        _gsChain: parent._gsChain,
      }
      return accountResolver(accountData, _, contextValue)
    },
    streams: (parent: Vesting) => {
      return fetchVestingStreams(parent.id, parent._gsChain)
    },
  },
  VestingStream: {
    token: tokenResolver,
  },
}
