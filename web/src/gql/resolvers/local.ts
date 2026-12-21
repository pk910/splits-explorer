// Resolvers for what this copy adds to the original schema. Everything
// here is answered from the object of the account a query is about.

import { CHAIN_ID_TO_NAME } from '~/gql/constants'
import { fetchRelations } from '~/gql/resolvers/loaders'
import { accountEventTokenResolver } from '~/gql/resolvers/utils'

const MAX_RELATIONS = 1000

export const localResolvers = {
  Query: {
    relations: (
      _parent: never,
      args: { id: string; chainId: string; limit?: number },
    ) => {
      const limit = args.limit ?? MAX_RELATIONS
      if (!Number.isInteger(limit) || limit < 1) {
        throw new Error(`limit must be between 1 and ${MAX_RELATIONS}`)
      }
      return fetchRelations({
        chainName: CHAIN_ID_TO_NAME[parseInt(args.chainId)],
        accountId: args.id,
        limit: Math.min(limit, MAX_RELATIONS),
      })
    },
  },
  ReceiveWaterfallFundsEvent: {
    token: accountEventTokenResolver,
  },
}
