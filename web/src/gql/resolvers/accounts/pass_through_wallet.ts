import { PassThroughWalletSwapBalance } from '../../db/types'
import { PassThroughWallet } from '../../db/types/accounts'
import {
  accountResolver,
  baseAccountResolvers,
} from './utils'
import {
  fetchPassThroughWalletSwapBalances,
  fetchPassThroughWalletSwapBalanceOutputs,
} from '../loaders'
import { ContextValue, tokenResolver } from '../utils'

export const passThroughWalletResolvers = {
  PassThroughWallet: {
    ...baseAccountResolvers,
    swapBalances: (parent: PassThroughWallet) => {
      return fetchPassThroughWalletSwapBalances(parent.id, parent._gsChain)
    },
    owner: (
      parent: PassThroughWallet,
      _: never,
      contextValue: ContextValue,
    ) => {
      const accountData = { accountId: parent.owner, _gsChain: parent._gsChain }
      return accountResolver(accountData, _, contextValue)
    },
    passThroughAccount: (
      parent: PassThroughWallet,
      _: never,
      contextValue: ContextValue,
    ) => {
      const accountData = {
        accountId: parent.passThroughAccount,
        _gsChain: parent._gsChain,
      }
      return accountResolver(accountData, _, contextValue)
    },
  },
  PassThroughWalletSwapBalance: {
    outputs: (parent: PassThroughWalletSwapBalance) => {
      return fetchPassThroughWalletSwapBalanceOutputs(
        parent.id,
        parent._gsChain,
      )
    },
    inputToken: (
      parent: PassThroughWalletSwapBalance,
      _: never,
      contextValue: ContextValue,
    ) => {
      const tokenData = { token: parent.inputToken, _gsChain: parent._gsChain }
      return tokenResolver(tokenData, _, contextValue)
    },
  },
  PassThroughWalletSwapBalanceOutput: {
    token: tokenResolver,
  },
}
