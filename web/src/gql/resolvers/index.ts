import { getChain } from '../../lib/chains'
import { CHAIN_ID_TO_NAME, CHAIN_NAME_TO_ID } from '../constants'
import { Account } from '../db/types/accounts'
import { Token } from '../db/types/balances'
import { accountResolvers } from './accounts'
import { accountEventResolvers } from './events'
import {
  fetchAccountsByFilter,
  fetchSplitsByFilter,
  fetchRelatedAccounts,
  fetchSnapshot,
  FilterPageArgs,
  SplitsFilterWhereClause,
} from './loaders'
import { executeAccountEventsQuery } from './loaders/events'
import { getKeyFromChainAndId } from './loaders/utils'
import { ContextValue } from './utils'

import type {
  AccountArgs,
  AccountEventsQueryArgs,
  GQWhereClause,
} from './types'

type AccountQueryArgs = AccountArgs

type AccountsQueryArgs = {
  accounts?: AccountArgs[]
  filter?: FilterPageArgs & {
    where?: GQWhereClause<Account>
    chainId: string
  }
}

type SplitsFilterArgs = FilterPageArgs & {
  chainId: string
  where?: SplitsFilterWhereClause
}

type SplitsQueryArgs = {
  splits?: AccountArgs[]
  filter?: SplitsFilterArgs
}

// Per-list cap for relatedAccounts. A larger `limit` is lowered to this; a
// limit below 1 is an error.
const MAX_RELATED_ACCOUNTS = 1000

type RelatedAccountsQueryArgs = AccountArgs & {
  limit?: number
}

const resolvers = {
  ...accountResolvers,
  ...accountEventResolvers,
  Token: {
    symbol: (parent: Token) => {
      if (parent.symbol) return parent.symbol

      const chainId = CHAIN_NAME_TO_ID[parent._gsChain]
      return getChain(chainId)?.nativeCurrency.symbol
    },
    decimals: (parent: Token) => {
      if (parent.decimals) return parent.decimals

      const chainId = CHAIN_NAME_TO_ID[parent._gsChain]
      return getChain(chainId)?.nativeCurrency.decimals
    },
  },
  Query: {
    split: (
      _parent: never,
      args: AccountQueryArgs,
      contextValue: ContextValue,
    ) => {
      if (args.id && args.chainId) {
        const key = getKeyFromChainAndId(parseInt(args.chainId), args.id)
        return contextValue.dataSources.splits.byChainAndIdLoader.load(key)
      }

      throw new Error('id && chainId required')
    },
    splits: async (
      _parent: never,
      args: SplitsQueryArgs,
      contextValue: ContextValue,
    ) => {
      if (args.splits) {
        const keys = args.splits.map((account) =>
          getKeyFromChainAndId(parseInt(account.chainId), account.id),
        )

        return contextValue.dataSources.splits.byChainAndIdLoader.loadMany(keys)
      }

      if (args.filter) {
        return fetchSplitsByFilter({
          chainId: parseInt(args.filter.chainId),
          where: args.filter.where,
          first: args.filter.first,
          after: args.filter.after,
        })
      }

      throw new Error('Missing required list of splits to load or filter')
    },
    account: async (
      _parent: never,
      args: AccountQueryArgs,
      contextValue: ContextValue,
    ) => {
      if (args.id && args.chainId) {
        const key = getKeyFromChainAndId(parseInt(args.chainId), args.id)

        return contextValue.dataSources.accounts.byChainAndIdLoader.load(key)
      }

      throw new Error('id && chainId required')
    },
    accounts: async (
      _parent: never,
      args: AccountsQueryArgs,
      contextValue: ContextValue,
    ) => {
      if (args.accounts) {
        const keys = args.accounts.map((account) =>
          getKeyFromChainAndId(parseInt(account.chainId), account.id),
        )

        return contextValue.dataSources.accounts.byChainAndIdLoader.loadMany(
          keys,
        )
      } else if (args.filter) {
        return fetchAccountsByFilter({
          chainId: parseInt(args.filter.chainId),
          where: args.filter.where,
          first: args.filter.first,
          after: args.filter.after,
        })
      }
    },
    relatedAccounts: async (_parent: never, args: RelatedAccountsQueryArgs) => {
      if (args.id && args.chainId) {
        const chainName = CHAIN_ID_TO_NAME[parseInt(args.chainId)]
        const limit = args.limit ?? MAX_RELATED_ACCOUNTS
        if (!Number.isInteger(limit) || limit < 1) {
          throw new Error(
            `limit must be between 1 and ${MAX_RELATED_ACCOUNTS}`,
          )
        }
        return fetchRelatedAccounts({
          chainName,
          accountId: args.id,
          limit: Math.min(limit, MAX_RELATED_ACCOUNTS),
        })
      }

      throw new Error('id && chainId required')
    },
    accountEvents: (_parent: never, args: AccountEventsQueryArgs) => {
      if (!args.first) throw new Error('first required')

      if (
        (args.latestTimestamp === undefined) !==
        (args.latestLogIndex === undefined)
      )
        throw new Error(
          'latestTimestamp && latestLogIndex must be used together',
        )

      if (
        args.first &&
        (args.latestTimestamp === undefined) ===
          (args.latestLogIndex === undefined)
      ) {
        return executeAccountEventsQuery(args)
      }
    },
    snapshot: () => fetchSnapshot(),
  },
}

export default resolvers
