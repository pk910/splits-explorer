import { ADDRESS_ZERO } from '../../../lib/constants'
import { CHAIN_NAME_TO_ID } from '../../constants'
import { SplitRecipient } from '../../db/types'
import { Split } from '../../db/types/accounts'
import {
  accountResolver,
  baseAccountResolvers,
} from './utils'
import { getKeyFromChainAndId } from '../loaders/utils'
import { ContextValue } from '../utils'

export const splitResolvers = {
  Split: {
    ...baseAccountResolvers,
    recipients: async (parent: Split, _: never, contextValue: ContextValue) => {
      const splitId = parent.id
      const chainId = CHAIN_NAME_TO_ID[parent._gsChain]
      const key = getKeyFromChainAndId(chainId, splitId)

      const result =
        await contextValue.dataSources.split.splitRecipients.byChainAndSplitLoader.load(
          key,
        )

      if (!result) return [] // Missing recipients should be returned as an array
      return result
    },
    controller: (parent: Split, _: never, contextValue: ContextValue) => {
      const controllerId = parent.controller
      if (controllerId === ADDRESS_ZERO) return

      const accountData = {
        accountId: controllerId,
        _gsChain: parent._gsChain,
      }
      return accountResolver(accountData, _, contextValue)
    },
    newPotentialController: (
      parent: Split,
      _: never,
      contextValue: ContextValue,
    ) => {
      const newPotentialControllerId = parent.newPotentialController
      if (newPotentialControllerId === ADDRESS_ZERO) return
      const accountData = {
        accountId: newPotentialControllerId,
        _gsChain: parent._gsChain,
      }
      return accountResolver(accountData, _, contextValue)
    },
    liquidSplit: (parent: Split, _: never, contextValue: ContextValue) => {
      const splitId = parent.id
      const chainId = CHAIN_NAME_TO_ID[parent._gsChain]
      const key = getKeyFromChainAndId(chainId, splitId)

      return contextValue.dataSources.split.liquidSplit.byChainAndSplitLoader.load(
        key,
      )
    },
  },
  SplitRecipient: {
    account: (parent: SplitRecipient, _: never, contextValue: ContextValue) => {
      const accountData = {
        accountId: parent.account,
        _gsChain: parent._gsChain,
      }
      return accountResolver(accountData, _, contextValue)
    },
  },
}
