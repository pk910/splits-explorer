import { CHAIN_NAME_TO_ID } from '../../constants'
import { LiquidSplit } from '../../db/types/accounts'
import { baseAccountResolvers } from './utils'
import { fetchLiquidSplitHolders } from '../loaders'
import { getKeyFromChainAndId } from '../loaders/utils'
import { ContextValue } from '../utils'

export const liquidSplitResolvers = {
  LiquidSplit: {
    ...baseAccountResolvers,
    holders: (parent: LiquidSplit) => {
      return fetchLiquidSplitHolders(parent.id, parent._gsChain)
    },
    split: (parent: LiquidSplit, _: never, contextValue: ContextValue) => {
      const splitId = parent.split
      const chainId = CHAIN_NAME_TO_ID[parent._gsChain]
      const key = getKeyFromChainAndId(chainId, splitId)

      return contextValue.dataSources.splits.byChainAndIdLoader.load(key)
    },
  },
}
