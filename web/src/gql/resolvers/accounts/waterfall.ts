import { WaterfallTranche } from '../../db/types'
import { Waterfall } from '../../db/types/accounts'
import {
  accountResolver,
  baseAccountResolvers,
} from './utils'
import { fetchWaterfallTranches } from '../loaders'
import { ContextValue, tokenResolver } from '../utils'

export const waterfallResolvers = {
  WaterfallModule: {
    ...baseAccountResolvers,
    tranches: (parent: Waterfall) => {
      return fetchWaterfallTranches(parent.id, parent._gsChain)
    },
    token: tokenResolver,
    nonWaterfallRecipient: (
      parent: Waterfall,
      _: never,
      contextValue: ContextValue,
    ) => {
      const accountData = {
        accountId: parent.nonWaterfallRecipient,
        _gsChain: parent._gsChain,
      }
      return accountResolver(accountData, _, contextValue)
    },
  },
  WaterfallTranche: {
    recipient: (
      parent: WaterfallTranche,
      _: never,
      contextValue: ContextValue,
    ) => {
      const accountData = {
        accountId: parent.recipient,
        _gsChain: parent._gsChain,
      }
      return accountResolver(accountData, _, contextValue)
    },
  },
}
