import { Account } from '../../db/types/accounts'
import { ContractEarningsGQ } from '../../db/types/balances'
import { liquidSplitResolvers } from './liquid_split'
import { oracleResolvers } from './oracle'
import { passThroughWalletResolvers } from './pass_through_wallet'
import { splitResolvers } from './split'
import { swapperResolvers } from './swapper'
import { userResolvers } from './user'
import { accountResolver } from './utils'
import { vestingResolvers } from './vesting'
import { waterfallResolvers } from './waterfall'
import { ContextValue, tokenResolver } from '../utils'

const accountBalanceResolvers = {
  TokenInternalBalance: {
    token: tokenResolver,
  },
  TokenWithdrawal: {
    token: tokenResolver,
  },
  TokenDistribution: {
    token: tokenResolver,
  },
}

const contractEarningsResolvers = {
  ContractEarnings: {
    contract: (
      parent: ContractEarningsGQ,
      _: never,
      contextValue: ContextValue,
    ) => {
      const accountData = {
        accountId: parent.contract,
        _gsChain: parent._gsChain,
      }
      return accountResolver(accountData, _, contextValue)
    },
  },
  ContractEarningsInternalBalance: {
    token: tokenResolver,
  },
  ContractEarningsWithdrawal: {
    token: tokenResolver,
  },
}

export const accountResolvers = {
  ...accountBalanceResolvers,
  ...contractEarningsResolvers,
  Account: {
    __resolveType(obj: Account) {
      if (obj.type === 'split') return 'Split'
      if (obj.type === 'splitV2') return 'Split'
      if (obj.type === 'splitV2o1') return 'Split'
      if (obj.type === 'splitV2o2') return 'Split'
      if (obj.type === 'user') return 'User'
      if (obj.type === 'vesting') return 'VestingModule'
      if (obj.type === 'waterfall') return 'WaterfallModule'
      if (obj.type === 'liquidSplit') return 'LiquidSplit'
      if (obj.type === 'swapper') return 'Swapper'
      if (obj.type === 'passThroughWallet') return 'PassThroughWallet'
    },
  },
  ...splitResolvers,
  ...userResolvers,
  ...vestingResolvers,
  ...waterfallResolvers,
  ...liquidSplitResolvers,
  ...swapperResolvers,
  ...passThroughWalletResolvers,
  ...oracleResolvers,
}
