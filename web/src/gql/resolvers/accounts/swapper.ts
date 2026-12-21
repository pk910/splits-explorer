import { CHAIN_NAME_TO_ID } from '../../constants'
import { SwapperPairOverride, SwapBalance } from '../../db/types'
import { Swapper } from '../../db/types/accounts'
import {
  accountResolver,
  baseAccountResolvers,
} from './utils'
import {
  fetchSwapBalances,
  fetchSwapperPairOverrides,
} from '../loaders'
import { getKeyFromChainAndId } from '../loaders/utils'
import { ContextValue, tokenResolver } from '../utils'

export const swapperResolvers = {
  Swapper: {
    ...baseAccountResolvers,
    swapBalances: (parent: Swapper) => {
      return fetchSwapBalances(parent.id, parent._gsChain)
    },
    scaledOfferFactorPairOverrides: (parent: Swapper) => {
      return fetchSwapperPairOverrides(parent.id, parent._gsChain)
    },
    beneficiary: (parent: Swapper, _: never, contextValue: ContextValue) => {
      const accountData = {
        accountId: parent.beneficiary,
        _gsChain: parent._gsChain,
      }
      return accountResolver(accountData, _, contextValue)
    },
    tokenToBeneficiary: (
      parent: Swapper,
      _: never,
      contextValue: ContextValue,
    ) => {
      const tokenData = {
        token: parent.tokenToBeneficiary,
        _gsChain: parent._gsChain,
      }
      return tokenResolver(tokenData, _, contextValue)
    },
    oracle: (parent: Swapper, _: never, contextValue: ContextValue) => {
      const oracleId = parent.oracle
      const chainId = CHAIN_NAME_TO_ID[parent._gsChain]
      const key = getKeyFromChainAndId(chainId, oracleId)

      return contextValue.dataSources.oracles.byChainAndIdLoader.load(key)
    },
    owner: (parent: Swapper, _: never, contextValue: ContextValue) => {
      const accountData = { accountId: parent.owner, _gsChain: parent._gsChain }
      return accountResolver(accountData, _, contextValue)
    },
  },
  SwapBalance: {
    inputToken: (parent: SwapBalance, _: never, contextValue: ContextValue) => {
      const tokenData = { token: parent.inputToken, _gsChain: parent._gsChain }
      return tokenResolver(tokenData, _, contextValue)
    },
    outputToken: (
      parent: SwapBalance,
      _: never,
      contextValue: ContextValue,
    ) => {
      const tokenData = { token: parent.outputToken, _gsChain: parent._gsChain }
      return tokenResolver(tokenData, _, contextValue)
    },
  },
  SwapperPairOverride: {
    base: (
      parent: SwapperPairOverride,
      _: never,
      contextValue: ContextValue,
    ) => {
      const tokenData = { token: parent.base, _gsChain: parent._gsChain }
      return tokenResolver(tokenData, _, contextValue)
    },
    quote: (
      parent: SwapperPairOverride,
      _: never,
      contextValue: ContextValue,
    ) => {
      const tokenData = { token: parent.quote, _gsChain: parent._gsChain }
      return tokenResolver(tokenData, _, contextValue)
    },
  },
}
