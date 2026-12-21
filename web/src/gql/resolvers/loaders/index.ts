// The loader functions of the resolvers, reading the object store.
//
// Upstream (github.com/0xSplits/explorer, server/src/graphql/resolvers/
// loaders/index.ts) these functions query Postgres. Names, arguments and the
// shape of what they return are unchanged.

import { CHAIN_ID_TO_NAME, CHAIN_NAME_TO_ID } from '~/gql/constants'
import {
  knownEvent,
  knownFundsBalances,
  knownSwapBalance,
  knownSwapBalances,
  loadByChainName,
  noteAccountType,
} from '~/gql/resolvers/loaders/store'
import { loadCursor, loadManifest } from '~/spx/account'
import { AccountType, Role } from '~/spx/records/spx/v1/records_pb'
import {
  address,
  chainlinkFeedRows,
  chainlinkPairDetailRows,
  holderRows,
  joinedAccountRow,
  relationRow,
  swapBalanceRows,
  swapperPairOverrideRows,
  uniswapPairDetailRows,
  vestingStreamRows,
  walletSwapBalanceOutputRows,
  walletSwapBalanceRows,
  waterfallTrancheRows,
} from '~/spx/rows'
import { blockTimeSeconds } from '~/utils/indexedAge'

import type { DB } from '~/gql/db/types'
import type { Account } from '~/gql/db/types/accounts'
import type { LoadedAccount } from '~/gql/resolvers/loaders/store'
import type { GQWhereClause } from '~/gql/resolvers/types'
import type { State } from '~/spx/account'

// The rows of a contract's own record: the function gets the account that
// holds the record and builds the rows.
const rowsOf = async <Row>(
  chainName: string,
  id: string,
  build: (chain: string, id: string, state: State) => Row[],
): Promise<Row[]> => {
  const account = await loadByChainName(chainName, id)
  return account ? build(account.chain, account.id, account.file.state) : []
}

// Child rows have ids that start with the address of the account whose
// record holds them: "{address}-...".
const ownerOfChildId = (id: string): string => id.slice(0, 42)

export const fetchVestingStreams = (vestingId: string, chainName: string) =>
  rowsOf(chainName, vestingId, vestingStreamRows)

export const fetchWaterfallTranches = (
  waterfallId: string,
  chainName: string,
) => rowsOf(chainName, waterfallId, waterfallTrancheRows)

export const fetchLiquidSplitHolders = (
  liquidSplitId: string,
  chainName: string,
) => rowsOf(chainName, liquidSplitId, holderRows)

export const fetchSwapBalances = (swapperId: string, chainName: string) =>
  rowsOf(chainName, swapperId, swapBalanceRows)

export const fetchSwapperPairOverrides = (
  swapperId: string,
  chainName: string,
) => rowsOf(chainName, swapperId, swapperPairOverrideRows)

export const fetchPassThroughWalletSwapBalances = (
  passThroughWalletId: string,
  chainName: string,
) => rowsOf(chainName, passThroughWalletId, walletSwapBalanceRows)

export const fetchPassThroughWalletSwapBalanceOutputs = (
  passThroughWalletSwapBalanceId: string,
  chainName: string,
) =>
  rowsOf(
    chainName,
    ownerOfChildId(passThroughWalletSwapBalanceId),
    (chain, id, state) =>
      walletSwapBalanceOutputRows(
        chain,
        id,
        state,
        passThroughWalletSwapBalanceId,
      ),
  )

export const fetchUniswapV3TwapPairDetails = (
  oracleId: string,
  chainName: string,
) => rowsOf(chainName, oracleId, uniswapPairDetailRows)

export const fetchChainlinkPairDetailFeeds = (
  chainlinkPairDetailId: string,
  chainName: string,
) =>
  rowsOf(chainName, ownerOfChildId(chainlinkPairDetailId), (chain, id, state) =>
    chainlinkFeedRows(chain, id, state, chainlinkPairDetailId),
  )

export const fetchChainlinkPairDetails = (
  oracleId: string,
  chainName: string,
) => rowsOf(chainName, oracleId, chainlinkPairDetailRows)

// The balance rows and events below are embedded in the events the loaders
// have handed out; see store.ts.
export const fetchSwapDiversifierFundsBalance = async (
  chainName: string,
  id: string,
) => knownSwapBalance(chainName, id)

export const fetchEventById = async (chainName: string, id: string) =>
  knownEvent(chainName, id)

// Upstream this reads any table by any column. The resolvers use it for the
// two tables that hang off events, by the id of their event.
export const fetchListByField = async ({
  tableName,
  chainName,
  fieldName,
  fieldValue,
}: {
  tableName: keyof DB
  chainName: string
  fieldName: string
  fieldValue: string
}): Promise<unknown[]> => {
  if (
    tableName === 'passThroughFundsBalances' &&
    fieldName === 'passThroughFundsEvent'
  ) {
    return knownFundsBalances(chainName, fieldValue)
  }
  if (
    tableName === 'swapDiversifierFundsBalances' &&
    fieldName === 'ownerSwapDiversifierFundsEvent'
  ) {
    return knownSwapBalances(chainName, fieldValue)
  }
  throw new Error(`The store has no lookup of ${tableName} by ${fieldName}`)
}

const SPLIT_TYPES: AccountType[] = [
  AccountType.SPLIT,
  AccountType.SPLIT_V2,
  AccountType.SPLIT_V2O1,
  AccountType.SPLIT_V2O2,
]

// The contracts in which an address has a role, as rows of the contract's
// table joined with its `accounts` row. The store keeps only the address of
// each contract with the role (the `rel` stream), so every contract shown
// costs a read of its head. The type of a related account is not kept
// with the relation, because an address can turn from a user into a
// contract and every copy of its type would then be wrong.
//
// Each list is a function, which the GraphQL executor calls only for the
// lists a query asks for.
export const fetchRelatedAccounts = async ({
  chainName,
  accountId,
  limit,
}: {
  chainName: string
  accountId: string
  limit: number
}) => {
  const account = await loadByChainName(chainName, accountId)

  // One row per relation, newest first, as the join over the child table
  // gave one row per recipient or tranche entry.
  const list = (role: Role, types: AccountType[]) => async () => {
    if (!account) return []
    const relations = await account.file.relationsByRole(role, limit)
    const contracts = await Promise.all(
      relations.map((relation) =>
        loadByChainName(chainName, address(relation.contract)),
      ),
    )
    return contracts
      .filter(
        (contract): contract is LoadedAccount =>
          !!contract &&
          types.includes(
            contract.file.state.account?.type ?? AccountType.UNSPECIFIED,
          ),
      )
      .map((contract) =>
        joinedAccountRow(contract.chain, contract.id, contract.file.state),
      )
      .filter((row) => !!row)
  }

  return {
    controllingSplits: list(Role.CONTROLLER, SPLIT_TYPES),
    pendingControlSplits: list(Role.PENDING_CONTROLLER, SPLIT_TYPES),
    ownedSwappers: list(Role.OWNER, [AccountType.SWAPPER]),
    ownedPassThroughWallets: list(Role.OWNER, [
      AccountType.PASS_THROUGH_WALLET,
    ]),
    upstreamSplits: list(Role.RECIPIENT, SPLIT_TYPES),
    upstreamLiquidSplits: list(Role.HOLDER, [AccountType.LIQUID_SPLIT]),
    upstreamWaterfalls: list(Role.TRANCHE_RECIPIENT, [AccountType.WATERFALL]),
    upstreamVesting: list(Role.BENEFICIARY, [AccountType.VESTING]),
    upstreamSwappers: list(Role.BENEFICIARY, [AccountType.SWAPPER]),
    upstreamPassThroughWallets: list(Role.PASS_THROUGH, [
      AccountType.PASS_THROUGH_WALLET,
    ]),
  }
}

// The contracts an address has a role in, newest first, at most `limit` per
// role, with what the relation itself says about each contract. Nothing but
// the address's own object is read. The relations of an oracle to the
// swappers that use it are left out: no page of an account lists them.
export const fetchRelations = async ({
  chainName,
  accountId,
  limit,
}: {
  chainName: string
  accountId: string
  limit: number
}) => {
  const account = await loadByChainName(chainName, accountId)
  if (!account) return []

  const perRole = new Map<Role, number>()
  const relations = await account.file.relations(
    (relation) => {
      if (relation.role === Role.ORACLE) return false
      const count = perRole.get(relation.role) ?? 0
      perRole.set(relation.role, count + 1)
      return count < limit
    },
    () => false,
  )
  return relations.map((relation) => {
    const row = relationRow(account.chain, account.id, relation)
    noteAccountType(account.chain, row.contract, row.contractType)
    return row
  })
}

export type SplitsFilterWhereClause = {
  distributorFeeGt?: number
}

export type FilterPageArgs = {
  first?: number
  after?: string
}

// The store is keyed by address and cannot be listed (its objects are
// readable one by one, the bucket is not),
// so the two paging queries over all accounts of a chain do not exist here.
// The explorer never used them.
const UNSUPPORTED_FILTER =
  'is not supported: the data store is read by address and has no listing of all accounts'

export const fetchSplitsByFilter = async (
  args: {
    chainId: number
    where?: SplitsFilterWhereClause
  } & FilterPageArgs,
): Promise<never> => {
  throw new Error(
    `splits(filter:) on chain ${args.chainId} ${UNSUPPORTED_FILTER}`,
  )
}

export const fetchAccountsByFilter = async (
  args: {
    chainId: number
    where?: GQWhereClause<Account>
  } & FilterPageArgs,
): Promise<never> => {
  throw new Error(
    `accounts(filter:) on chain ${args.chainId} ${UNSUPPORTED_FILTER}`,
  )
}

// How far each chain is indexed: the block of its cursor and the time that
// block was mined. A cursor without a block time gives latestTimestamp 0,
// which means "not known": the time the cursor was written says when the
// indexer ran, not how old the data is. `frozen` marks a chain that is not
// indexed any further.
export const fetchSnapshot = async () => {
  const manifest = await loadManifest()
  const chainIds = manifest
    ? manifest.chains.map((chain) => chain.id)
    : Object.values(CHAIN_NAME_TO_ID)

  const cursors = await Promise.all(
    chainIds
      .filter((chainId) => CHAIN_ID_TO_NAME[chainId] !== undefined)
      .map(async (chainId) => ({ chainId, cursor: await loadCursor(chainId) })),
  )

  return cursors.flatMap(({ chainId, cursor }) =>
    cursor
      ? [
          {
            chainId: chainId.toString(),
            latestBlock: cursor.block,
            latestTimestamp: blockTimeSeconds(cursor.blockTime) ?? 0,
            frozen: cursor.frozen,
          },
        ]
      : [],
  )
}
