import { createClient, cacheExchange, fetchExchange, gql } from '@urql/core'
import { requestPolicyExchange } from '@urql/exchange-request-policy'
import { DocumentNode } from 'graphql'
import { compact, isNil } from 'lodash'

import { GRAPHQL_URL } from '~/config'
import { SupportedChainId } from '~/constants/chains'
import { MAX_RELATED_ACCOUNTS } from '~/constants/splits'
import { ACCOUNT_EVENT_FRAGMENT, formatAccountEvents } from '~/subgraph/events'
import {
  formatGqlLiquidSplit,
  LIQUID_SPLIT_FIELDS_FRAGMENT,
} from '~/subgraph/liquid'
import {
  PASS_THROUGH_WALLET_FIELDS_FRAGMENT,
  formatGqlPassThroughWallet,
} from '~/subgraph/pass-through-wallet'
import {
  ACCOUNT_FIELDS_FRAGMENT,
  formatGqlSplit,
  SPLIT_FIELDS_FRAGMENT,
} from '~/subgraph/split'
import { setGraphqlUnreachable } from '~/subgraph/status'
import { formatGqlSwapper, SWAPPER_FIELDS_FRAGMENT } from '~/subgraph/swapper'
import { USER_FIELDS_FRAGMENT, formatGqlUser } from '~/subgraph/user'
import {
  formatGqlVestingModule,
  VESTING_MODULE_FIELDS_FRAGMENT,
} from '~/subgraph/vesting'
import {
  formatGqlWaterfallModule,
  WATERFALL_MODULE_FIELDS_FRAGMENT,
} from '~/subgraph/waterfall'
import {
  IAccount,
  IAccountEvent,
  IAccountType,
  IAddress,
  ILiquidSplit,
  IPassThroughWallet,
  ISplit,
  ISubgraphAccount,
  ISwapper,
  IVestingModule,
  IWaterfallModule,
} from '~/types'
import {
  GqlAccount,
  GqlAccountEvent,
  GqlLiquidSplit,
  GqlPassThroughWallet,
  GqlSplit,
  GqlSwapper,
  GqlVestingModule,
  GqlWaterfallModule,
} from '~/types/gqlTypes'
import { getAddress } from '~/utils/addresses'

// Ask for application/json so a compressing proxy in front of the server can
// compress responses. These defaults must be re-applied in any per-request
// fetchOptions override because urql's Client merges fetchOptions by shallow
// spread, which would drop them entirely.
const DEFAULT_GQL_HEADERS = {
  Accept: 'application/json',
} as const

// Cached responses are reused for 5s. The database is a snapshot that doesn't
// change, so this only saves repeat requests.
const GQL_CACHE_TTL_MS = 5_000

const splitsGraphqlClient = createClient({
  url: GRAPHQL_URL,
  requestPolicy: 'cache-first',
  // urql v6 defaults to GET for short queries, which Apollo's default CSRF
  // prevention rejects. Force POST to restore v4 behavior.
  preferGetMethod: false,
  exchanges: [
    requestPolicyExchange({ ttl: GQL_CACHE_TTL_MS }),
    cacheExchange,
    fetchExchange,
  ],
  fetchOptions: {
    headers: DEFAULT_GQL_HEADERS,
  },
})

type GqlVariables = {
  [key: string]: string | number | boolean | undefined | string[] | object
}

const ACCOUNT_FRAGMENT = gql`
  fragment AccountFragment on Account {
    __typename
    ...AccountFieldsFragment
    ... on User {
      ...UserFieldsFragment
    }
    ... on Split {
      ...SplitFieldsFragment
    }
    ... on VestingModule {
      ...VestingModuleFieldsFragment
    }
    ... on WaterfallModule {
      ...WaterfallModuleFieldsFragment
    }
    ... on LiquidSplit {
      ...LiquidSplitFieldsFragment
    }
    ... on Swapper {
      ...SwapperFieldsFragment
    }
    ... on PassThroughWallet {
      ...PassThroughWalletFieldsFragment
    }
  }

  ${ACCOUNT_FIELDS_FRAGMENT}
  ${USER_FIELDS_FRAGMENT}
  ${SPLIT_FIELDS_FRAGMENT}
  ${VESTING_MODULE_FIELDS_FRAGMENT}
  ${WATERFALL_MODULE_FIELDS_FRAGMENT}
  ${LIQUID_SPLIT_FIELDS_FRAGMENT}
  ${SWAPPER_FIELDS_FRAGMENT}
  ${PASS_THROUGH_WALLET_FIELDS_FRAGMENT}
`

const ACCOUNT_QUERY = gql`
  query account($accountId: ID!, $chainId: String!) {
    account(id: $accountId, chainId: $chainId) {
      ...AccountFragment
    }
  }
  ${ACCOUNT_FRAGMENT}
`

const FULL_ACCOUNT_QUERY = gql`
  query account(
    $accountId: ID!
    $chainId: String!
    $relatedAccountsLimit: Int!
  ) {
    account(id: $accountId, chainId: $chainId) {
      ...AccountFragment
    }

    relatedAccounts(
      id: $accountId
      chainId: $chainId
      limit: $relatedAccountsLimit
    ) {
      upstreamSplits {
        ...AccountFieldsFragment
        ...SplitFieldsFragment
      }
      upstreamLiquidSplits {
        ...AccountFieldsFragment
        ...LiquidSplitFieldsFragment
      }
      upstreamWaterfalls {
        ...AccountFieldsFragment
        ...WaterfallModuleFieldsFragment
      }
      upstreamVesting {
        ...AccountFieldsFragment
        ...VestingModuleFieldsFragment
      }
      upstreamSwappers {
        ...AccountFieldsFragment
        ...SwapperFieldsFragment
      }
      upstreamPassThroughWallets {
        ...AccountFieldsFragment
        ...PassThroughWalletFieldsFragment
      }
      controllingSplits {
        ...AccountFieldsFragment
        ...SplitFieldsFragment
      }
      pendingControlSplits {
        ...AccountFieldsFragment
        ...SplitFieldsFragment
      }
      ownedSwappers {
        ...AccountFieldsFragment
        ...SwapperFieldsFragment
      }
      ownedPassThroughWallets {
        ...AccountFieldsFragment
        ...PassThroughWalletFieldsFragment
      }
    }
  }

  ${ACCOUNT_FRAGMENT}
  ${ACCOUNT_FIELDS_FRAGMENT}
  ${SPLIT_FIELDS_FRAGMENT}
  ${WATERFALL_MODULE_FIELDS_FRAGMENT}
  ${LIQUID_SPLIT_FIELDS_FRAGMENT}
  ${VESTING_MODULE_FIELDS_FRAGMENT}
  ${SWAPPER_FIELDS_FRAGMENT}
  ${PASS_THROUGH_WALLET_FIELDS_FRAGMENT}
`

const ACCOUNTS_QUERY = gql`
  query accounts($accounts: [AccountInput!]!) {
    accounts(accounts: $accounts) {
      ...AccountFragment
    }
  }

  ${ACCOUNT_FRAGMENT}
`

const ACCOUNT_EVENTS_QUERY = gql`
  query account($accountId: ID!, $chainId: String!, $first: Int) {
    account(id: $accountId, chainId: $chainId) {
      __typename
      accountEvents(first: $first) {
        ...AccountEventFragment
      }
    }
  }

  ${ACCOUNT_EVENT_FRAGMENT}
`

const SPLIT_LOOKUP_QUERY = gql`
  query splitLookup($splitId: ID!, $chainId: String!) {
    split(id: $splitId, chainId: $chainId) {
      id
    }
  }
`

const ACCOUNT_LOOKUP_QUERY = gql`
  query accountLookup($accounts: [AccountInput!]!) {
    accounts(accounts: $accounts) {
      __typename
      id
      chainId
    }
  }
`

const makeGqlRequest: <ResponseType>(
  arg0: DocumentNode,
  arg1?: GqlVariables,
  arg2?: boolean,
) => Promise<ResponseType> = async (query, variables, disableFetchCache) => {
  if (!splitsGraphqlClient) {
    throw new Error(
      'Must initialize splits graphql client before making a request',
    )
  }
  const context = disableFetchCache
    ? {
        requestPolicy: 'network-only' as const,
        fetchOptions: {
          headers: {
            ...DEFAULT_GQL_HEADERS,
            'cache-control': 'no-store',
          },
        },
      }
    : {}

  const response = await splitsGraphqlClient
    .query(query, variables, context)
    .toPromise()

  // A network error with no HTTP response means fetch itself failed: the
  // server could not be reached at all. An error status from a running
  // server comes with a response and is not counted.
  setGraphqlUnreachable(
    !!response.error?.networkError && !response.error.response,
  )

  if (response.error) {
    throw response.error
  }

  return response.data
}

const formatFullGqlAccount: (
  arg0: GqlAccount,
  arg1?: ISplit[],
  arg2?: IVestingModule[],
  arg3?: IWaterfallModule[],
  arg4?: ILiquidSplit[],
  arg5?: ISwapper[],
  arg6?: IPassThroughWallet[],
  arg7?: GqlSplit[],
  arg8?: GqlSplit[],
  arg9?: GqlSwapper[],
  arg10?: GqlPassThroughWallet[],
) => IAccountType = (
  gqlAccount,
  upstreamSplits,
  upstreamVestingModules,
  upstreamWaterfallModules,
  upstreamLiquidSplits,
  upstreamSwappers,
  upstreamPassThroughWallets,
  gqlControllingSplits,
  gqlPendingControlSplits,
  gqlOwnedSwappers,
  gqlOwnedPassThroughWallets,
) => {
  const pendingControlSplits = gqlPendingControlSplits?.map((split) =>
    getAddress(split.id),
  )
  const upstreamLiquidSplitAddresses = upstreamLiquidSplits?.map(
    (upstreamLiquidSplit) => getAddress(upstreamLiquidSplit.address),
  )
  const upstreamLiquidSplitDownstreamSplitAddresses = upstreamLiquidSplits?.map(
    (upstreamLiquidSplit) => getAddress(upstreamLiquidSplit.splitId),
  )
  const controllingSplits = gqlControllingSplits
    // Don't include the split that the liquid split controls
    ?.filter((gqlSplit) => gqlSplit.liquidSplit?.id !== gqlAccount.id)
    .map((gqlSplit) => getAddress(gqlSplit.id))
  const ownedSwappers = gqlOwnedSwappers?.map((swapper) =>
    getAddress(swapper.id),
  )
  const ownedPassThroughWallets = gqlOwnedPassThroughWallets?.map(
    (passThroughWallet) => getAddress(passThroughWallet.id),
  )

  const relatedData = {
    ...(upstreamSwappers !== undefined && {
      upstreamSwappers: upstreamSwappers?.map((upstreamSwapper) =>
        getAddress(upstreamSwapper.address),
      ),
    }),
    ...(upstreamPassThroughWallets !== undefined && {
      upstreamPassThroughWallets: upstreamPassThroughWallets?.map(
        (upstreamPassThroughWallet) =>
          getAddress(upstreamPassThroughWallet.address),
      ),
    }),
    ...(upstreamVestingModules !== undefined && {
      upstreamVesting: upstreamVestingModules?.map((upstreamVestingModule) =>
        getAddress(upstreamVestingModule.address),
      ),
    }),
    ...(upstreamWaterfallModules !== undefined && {
      upstreamWaterfalls: upstreamWaterfallModules?.map(
        (upstreamWaterfallModule) =>
          getAddress(upstreamWaterfallModule.address),
      ),
    }),
    ...(upstreamLiquidSplits !== undefined && {
      upstreamLiquidSplits: upstreamLiquidSplitAddresses,
    }),
    ...(upstreamSplits !== undefined && {
      upstreamSplits: upstreamSplits
        ?.map((upstreamSplit) => getAddress(upstreamSplit.address))
        .filter(
          (address) =>
            !upstreamLiquidSplitDownstreamSplitAddresses?.includes(address),
        ),
    }),
    ...(gqlControllingSplits !== undefined && {
      controllingSplits,
    }),
    ...(gqlPendingControlSplits !== undefined && {
      pendingControlSplits,
    }),
    ...(gqlOwnedSwappers !== undefined && {
      ownedSwappers,
    }),
    ...(gqlOwnedPassThroughWallets !== undefined && {
      ownedPassThroughWallets,
    }),
  }
  return {
    ...formatGqlAccount(gqlAccount),
    ...relatedData,
  }
}

const formatGqlAccount: (arg0: GqlAccount) => IAccountType = (gqlAccount) => {
  if (gqlAccount.__typename === 'Split')
    return {
      ...formatGqlSplit(gqlAccount),
    }
  if (gqlAccount.__typename === 'LiquidSplit')
    return {
      ...formatGqlLiquidSplit(gqlAccount),
    }
  if (gqlAccount.__typename === 'WaterfallModule')
    return {
      ...formatGqlWaterfallModule(gqlAccount),
    }
  if (gqlAccount.__typename === 'VestingModule')
    return {
      ...formatGqlVestingModule(gqlAccount),
    }
  if (gqlAccount.__typename === 'Swapper')
    return {
      ...formatGqlSwapper(gqlAccount),
    }
  if (gqlAccount.__typename === 'PassThroughWallet')
    return {
      ...formatGqlPassThroughWallet(gqlAccount),
    }
  return {
    ...formatGqlUser(gqlAccount),
  }
}

export const loadAccounts: (
  arg0: IAccount[],
) => Promise<IAccountType[]> = async (accounts) => {
  const result = await makeGqlRequest<{ accounts: GqlAccount[] }>(
    ACCOUNTS_QUERY,
    {
      accounts: accounts.map((account) => ({
        id: account.address.toLowerCase(),
        chainId: account.chainId.toString(),
      })),
    },
  )

  return result.accounts.map((gqlAccount) => formatFullGqlAccount(gqlAccount))
}

export const loadAccount: (
  arg0: string,
  arg1: number,
  arg2?: boolean,
) => Promise<IAccountType | undefined> = async (
  accountId,
  chainId,
  disableFetchCache,
) => {
  const result = await makeGqlRequest<{
    account: GqlAccount
  }>(
    ACCOUNT_QUERY,
    {
      accountId: accountId.toLowerCase(),
      chainId: chainId.toString(),
    },
    disableFetchCache,
  )
  if (!result.account) return
  return formatGqlAccount(result.account)
}

export const loadFullAccount: (
  arg0: string,
  arg1: number,
) => Promise<ISubgraphAccount> = async (accountId, chainId) => {
  const result = await makeGqlRequest<{
    account: GqlAccount
    relatedAccounts: {
      controllingSplits: GqlSplit[]
      pendingControlSplits: GqlSplit[]
      ownedSwappers: GqlSwapper[]
      ownedPassThroughWallets: GqlPassThroughWallet[]
      upstreamSplits: GqlSplit[]
      upstreamLiquidSplits: GqlLiquidSplit[]
      upstreamWaterfalls: GqlWaterfallModule[]
      upstreamVesting: GqlVestingModule[]
      upstreamSwappers: GqlSwapper[]
      upstreamPassThroughWallets: GqlPassThroughWallet[]
    }
  }>(FULL_ACCOUNT_QUERY, {
    accountId: accountId.toLowerCase(),
    chainId: chainId.toString(),
    relatedAccountsLimit: MAX_RELATED_ACCOUNTS,
  })

  const response: ISubgraphAccount = {}

  const relatedAccounts = result.relatedAccounts

  if (result.account) {
    // TODO: need to figure out how to ignore liquid split downstream splits
    response.upstreamSplits =
      relatedAccounts.upstreamSplits?.map((gqlSplit) =>
        formatGqlSplit(gqlSplit),
      ) ?? []
    response.upstreamWaterfalls =
      relatedAccounts.upstreamWaterfalls?.map((waterfallModule) =>
        formatGqlWaterfallModule(waterfallModule),
      ) ?? []
    response.upstreamVesting =
      relatedAccounts.upstreamVesting?.map((vestingModule) =>
        formatGqlVestingModule(vestingModule),
      ) ?? []
    response.upstreamSwappers =
      relatedAccounts.upstreamSwappers?.map((swapper) =>
        formatGqlSwapper(swapper),
      ) ?? []
    response.upstreamPassThroughWallets =
      relatedAccounts.upstreamPassThroughWallets?.map((passThroughWallet) =>
        formatGqlPassThroughWallet(passThroughWallet),
      ) ?? []
    response.upstreamLiquidSplits =
      relatedAccounts.upstreamLiquidSplits?.map((gqlLiquidSplit) =>
        formatGqlLiquidSplit(gqlLiquidSplit),
      ) ?? []
    if (response.upstreamLiquidSplits.length > 0) {
      response.upstreamSplits = response.upstreamSplits.concat(
        relatedAccounts.upstreamLiquidSplits.map((gqlLiquidSplit) =>
          formatGqlSplit(gqlLiquidSplit.split),
        ),
      )
    }

    response.controllingSplits =
      relatedAccounts.controllingSplits?.map((split) =>
        formatGqlSplit(split),
      ) ?? []
    response.pendingControlSplits =
      relatedAccounts.pendingControlSplits?.map((split) =>
        formatGqlSplit(split),
      ) ?? []
    response.ownedSwappers =
      relatedAccounts.ownedSwappers?.map((swapper) =>
        formatGqlSwapper(swapper),
      ) ?? []
    response.ownedPassThroughWallets =
      relatedAccounts.ownedPassThroughWallets?.map((passThroughWallet) =>
        formatGqlPassThroughWallet(passThroughWallet),
      ) ?? []

    response.account = formatFullGqlAccount(
      result.account,
      response.upstreamSplits,
      response.upstreamVesting,
      response.upstreamWaterfalls,
      response.upstreamLiquidSplits,
      response.upstreamSwappers,
      response.upstreamPassThroughWallets,
      relatedAccounts.controllingSplits,
      relatedAccounts.pendingControlSplits,
      relatedAccounts.ownedSwappers,
      relatedAccounts.ownedPassThroughWallets,
    )

    const allPassThroughWallets = [...relatedAccounts.ownedPassThroughWallets]
    if (result.account.__typename === 'PassThroughWallet') {
      allPassThroughWallets.push(result.account)
    }

    if (result.account.__typename === 'LiquidSplit') {
      // Not really an upstream split, but it's just used for loading. Should probably update that name. Maybe related splits?
      response.upstreamSplits.push(formatGqlSplit(result.account.split))
    } else if (result.account.__typename === 'WaterfallModule') {
      result.account.tranches.map((gqlWaterfallTranche) => {
        if (gqlWaterfallTranche.recipient.__typename === 'Split') {
          response.upstreamSplits = response.upstreamSplits ?? []
          response.upstreamSplits.push(
            formatGqlSplit(gqlWaterfallTranche.recipient),
          )
        }
      })
    }

    if (allPassThroughWallets.length > 0) {
      allPassThroughWallets.map((gqlPassThroughWallet) => {
        if (gqlPassThroughWallet.passThroughAccount.__typename === 'Split') {
          response.upstreamSplits = response.upstreamSplits ?? []
          response.upstreamSplits.push(
            formatGqlSplit(gqlPassThroughWallet.passThroughAccount),
          )
          gqlPassThroughWallet.passThroughAccount.recipients.map(
            (gqlRecipient) => {
              if (gqlRecipient.account.__typename === 'Swapper') {
                response.upstreamSwappers = response.upstreamSwappers ?? []
                response.upstreamSwappers.push(
                  formatGqlSwapper(gqlRecipient.account),
                )
              }
            },
          )
        }
      })
    }
  }

  return response
}

export const loadAccountEvents = async (
  account: IAccount,
  first: number | undefined,
): Promise<IAccountEvent[]> => {
  const result = await makeGqlRequest<{
    account: {
      __typename: GqlAccount['__typename']
      accountEvents: GqlAccountEvent[]
    }
  }>(ACCOUNT_EVENTS_QUERY, {
    accountId: account.address.toLowerCase(),
    chainId: account.chainId.toString(),
    ...(isNil(first) ? {} : { first }),
  })

  if (!result.account) return []

  return formatAccountEvents(
    result.account.accountEvents,
    result.account.__typename !== 'User',
  )
}

const SNAPSHOT_QUERY = gql`
  query snapshot {
    snapshot {
      chainId
      latestBlock
      latestTimestamp
    }
  }
`

export type ChainSnapshot = {
  latestBlock: number
  latestTimestamp: number
}

// How far the database snapshot goes on each chain, by chain id.
export const loadSnapshot = async (): Promise<{
  [chainId: number]: ChainSnapshot | undefined
}> => {
  const result = await makeGqlRequest<{
    snapshot: (ChainSnapshot & { chainId: string })[]
  }>(SNAPSHOT_QUERY)

  return Object.fromEntries(
    result.snapshot.map(({ chainId, ...snapshot }) => [
      parseInt(chainId),
      snapshot,
    ]),
  )
}

const ACCOUNT_EVENTS_QUERY_V2 = gql`
  query accountEvents(
    $accountFilters: [AccountInput!]
    $chainIdFilters: [String!]
    $accountTypeFilters: [AccountType!]
    $upstreamAccountFilters: [AccountInput!]
    $first: Int!
    $latestTimestamp: Int
    $latestLogIndex: Int
  ) {
    accountEvents(
      accountFilters: $accountFilters
      chainIdFilters: $chainIdFilters
      accountTypeFilters: $accountTypeFilters
      upstreamAccountFilters: $upstreamAccountFilters
      latestTimestamp: $latestTimestamp
      latestLogIndex: $latestLogIndex
      first: $first
    ) {
      ...AccountEventFragment
    }
  }
  ${ACCOUNT_EVENT_FRAGMENT}
`

export const loadAccountEventsMultichain: (
  arg0: IAccount[],
  arg1: SupportedChainId[],
  arg2: IAccountType['type'][],
  arg3: IAccount[],
  arg4: number,
  arg5?: number,
  arg6?: number,
) => Promise<{ events: IAccountEvent[]; hasMore: boolean }> = async (
  accountFilters,
  chainIdFilters,
  accountTypeFilters,
  upstreamAccountFilters,
  first,
  latestTimestamp,
  latestLogIndex,
) => {
  if ((latestTimestamp === undefined) !== (latestLogIndex === undefined)) {
    throw new Error('latestTimestamp and latestLogIndex must be used together')
  }
  const result = await makeGqlRequest<{
    accountEvents: GqlAccountEvent[]
  }>(ACCOUNT_EVENTS_QUERY_V2, {
    accountFilters: accountFilters.map(({ address, chainId }) => ({
      id: address.toLowerCase(),
      chainId: chainId.toString(),
    })),
    accountTypeFilters,
    chainIdFilters: chainIdFilters.map((c) => c.toString()),
    upstreamAccountFilters: upstreamAccountFilters.map(
      ({ address, chainId }) => ({
        id: address.toLowerCase(),
        chainId: chainId.toString(),
      }),
    ),
    latestTimestamp,
    latestLogIndex,
    first,
  })

  return {
    events: formatAccountEvents(result.accountEvents),
    hasMore: result.accountEvents.length === first,
  }
}

export const splitLookup: (
  arg0: string,
  arg1: SupportedChainId,
) => Promise<string | undefined> = async (splitId, chainId) => {
  const result = await makeGqlRequest<{
    split: GqlSplit
  }>(SPLIT_LOOKUP_QUERY, {
    splitId: splitId.toLowerCase(),
    chainId: chainId.toString(),
  })

  if (!result.split) return

  return getAddress(result.split.id)
}

export const accountLookup: (
  arg0: IAddress,
  arg1: SupportedChainId[],
) => Promise<
  | {
      address: IAddress
      type: GqlAccount['__typename']
      chainIds: string[]
    }
  | undefined
> = async (accountId, chainIds) => {
  const result = await makeGqlRequest<{
    accounts: (GqlAccount | undefined)[]
  }>(ACCOUNT_LOOKUP_QUERY, {
    accounts: chainIds.map((chainId) => ({
      id: accountId.toLowerCase(),
      chainId: chainId.toString(),
    })),
  })

  const accounts = compact(result.accounts)

  // NOTE: merging accounts to single address/type for convenience
  if (!accounts || accounts.length === 0) {
    return undefined
  } else {
    return {
      address: getAddress(accounts[0].id),
      type: accounts[0].__typename,
      chainIds: accounts.map((account) => account.chainId),
    }
  }
}
