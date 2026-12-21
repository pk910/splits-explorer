import { gql } from '@urql/core'
import { DocumentNode } from 'graphql'
import { compact, isNil } from 'lodash'

import { SupportedChainId } from '~/constants/chains'
import { MAX_RELATED_ACCOUNTS } from '~/constants/splits'
import { run } from '~/gql/execute'
import { StoreError, dropMutable } from '~/spx/fetch'
import { ACCOUNT_EVENT_FRAGMENT, formatAccountEvents } from '~/subgraph/events'
import {
  formatGqlLiquidSplit,
  LIQUID_SPLIT_FIELDS_FRAGMENT,
} from '~/subgraph/liquid'
import {
  PASS_THROUGH_WALLET_FIELDS_FRAGMENT,
  PASS_THROUGH_WALLET_PREVIEW_FIELDS_FRAGMENT,
  formatGqlPassThroughWallet,
} from '~/subgraph/pass-through-wallet'
import {
  GqlRelation,
  RELATION_FIELDS_FRAGMENT,
  relatedFromRelations,
} from '~/subgraph/relations'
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
  GqlPassThroughWallet,
  GqlSplit,
  GqlSwapper,
} from '~/types/gqlTypes'
import { getAddress } from '~/utils/addresses'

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

// The account by itself, for the preview shown on hovering an address: like
// AccountFragment, but a pass-through wallet does not bring the split it
// passes funds on to. One object is read.
const ACCOUNT_PREVIEW_QUERY = gql`
  query accountPreview($accountId: ID!, $chainId: String!) {
    account(id: $accountId, chainId: $chainId) {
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
        ...PassThroughWalletPreviewFieldsFragment
      }
    }
  }
  ${ACCOUNT_FIELDS_FRAGMENT}
  ${USER_FIELDS_FRAGMENT}
  ${SPLIT_FIELDS_FRAGMENT}
  ${VESTING_MODULE_FIELDS_FRAGMENT}
  ${WATERFALL_MODULE_FIELDS_FRAGMENT}
  ${LIQUID_SPLIT_FIELDS_FRAGMENT}
  ${SWAPPER_FIELDS_FRAGMENT}
  ${PASS_THROUGH_WALLET_PREVIEW_FIELDS_FRAGMENT}
`
const ACCOUNT_QUERY = gql`
  query account($accountId: ID!, $chainId: String!) {
    account(id: $accountId, chainId: $chainId) {
      ...AccountFragment
    }
  }
  ${ACCOUNT_FRAGMENT}
`

// The account and its relations: the contracts it has a role in, as its
// own object lists them. No related contract is read.
const FULL_ACCOUNT_QUERY = gql`
  query account(
    $accountId: ID!
    $chainId: String!
    $relatedAccountsLimit: Int!
  ) {
    account(id: $accountId, chainId: $chainId) {
      ...AccountFragment
    }
    relations(id: $accountId, chainId: $chainId, limit: $relatedAccountsLimit) {
      ...RelationFieldsFragment
    }
  }
  ${ACCOUNT_FRAGMENT}
  ${RELATION_FIELDS_FRAGMENT}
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
  // The documents are executed in the page, against the object store
  // (~/gql/execute). The store's objects are cached for up to 30 seconds;
  // a caller that must see what the store has now asks for a fresh read.
  if (disableFetchCache) dropMutable()

  const result = await run(query, variables)
  const error = result.errors?.[0]

  // No answer from the data store at all, as opposed to an error status,
  // means it could not be reached.
  const cause = error?.originalError
  setGraphqlUnreachable(cause instanceof StoreError && cause.unreachable)

  if (error) {
    throw error
  }

  return result.data as never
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

export const loadAccountPreview: (
  arg0: string,
  arg1: number,
) => Promise<IAccountType | undefined> = async (accountId, chainId) => {
  const result = await makeGqlRequest<{
    account: GqlAccount
  }>(ACCOUNT_PREVIEW_QUERY, {
    accountId: accountId.toLowerCase(),
    chainId: chainId.toString(),
  })
  if (!result.account) return
  return formatGqlAccount(result.account)
}

export const loadFullAccount: (
  arg0: string,
  arg1: number,
) => Promise<ISubgraphAccount> = async (accountId, chainId) => {
  const result = await makeGqlRequest<{
    account: GqlAccount
    relations: GqlRelation[]
  }>(FULL_ACCOUNT_QUERY, {
    accountId: accountId.toLowerCase(),
    chainId: chainId.toString(),
    relatedAccountsLimit: MAX_RELATED_ACCOUNTS,
  })

  const response: ISubgraphAccount = {}
  if (!result.account) return response

  const account = formatGqlAccount(result.account)

  // What the account can collect from a related contract is its share of
  // that contract's balance in the tokens it has earned from it before.
  const { related, addresses } = relatedFromRelations(
    result.relations,
    account.address,
    account.chainId,
    (contract) => Object.keys(account.contractEarnings[contract] ?? {}),
  )
  Object.assign(response, related)
  response.account = { ...account, ...addresses }

  // A diversifier is a wallet in front of a split whose recipients are
  // swappers. Its page shows all three layers, so the split and the swappers
  // are part of what it loads.
  if (result.account.__typename === 'PassThroughWallet') {
    const passThroughAccount = result.account.passThroughAccount
    if (passThroughAccount.__typename === 'Split') {
      response.upstreamSplits = [
        ...(response.upstreamSplits ?? []),
        formatGqlSplit(passThroughAccount),
      ]
      passThroughAccount.recipients.map((gqlRecipient) => {
        if (gqlRecipient.account.__typename === 'Swapper') {
          response.upstreamSwappers = [
            ...(response.upstreamSwappers ?? []),
            formatGqlSwapper(gqlRecipient.account),
          ]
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
      frozen
    }
  }
`

export type ChainSnapshot = {
  latestBlock: number
  latestTimestamp: number
  frozen?: boolean | null
}

// How far each chain is indexed, by chain id.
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
