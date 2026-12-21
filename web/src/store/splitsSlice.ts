import { SplitsClient } from '@0xsplits/splits-sdk-react'
import {
  createSlice,
  createSelector,
  PayloadAction,
  createAsyncThunk,
} from '@reduxjs/toolkit'
import {
  Dictionary,
  each,
  isEmpty,
  uniq,
  compact,
  uniqBy,
  groupBy,
} from 'lodash'
import { Chain, PublicClient, WalletClient } from 'viem'
import { getAddress } from 'viem'

import { ADDRESS_ZERO } from '~/constants/addresses'
import { SupportedChain, SupportedChainId } from '~/constants/chains'
import { ONE, ZERO } from '~/constants/splits'
import {
  balancesOf,
  holdersOf,
  loadAccountEvents,
  loadAllMembers,
  loadAllTotals,
  loadFullAccount,
  loadMoreRelated,
  recipientsOf,
} from '~/data'
import { selectTestnetMode } from '~/store/settingsSlice'
import { isTestnet } from '~/utils'
import {
  setAccountsBalancesMultichain,
  validatePassThroughWallet,
  validateSplit,
  validateSwapper,
} from '~/utils/account'
import { getSwapperQuoteAmounts } from '~/utils/clientSwapper'
import { captureException } from '~/utils/errors'
import { fetchEncodedSvgLogo } from '~/utils/liquidSplit'
import { retryConstantBackoff } from '~/utils/requests'
import { isSplit, ownershipOf } from '~/utils/splits'
import { getSwapBalanceId } from '~/utils/swapper'
import { getDiversifierQuoteAmounts } from '~/utils/templates'
import {
  updateWaterfallTrancheBalances,
  updateWaterfallTrancheClaims,
} from '~/utils/waterfall'

import type { RootState } from '~/store/store'
import type {
  IAccount,
  IAccountEvent,
  IAccountType,
  IAddress,
  IBalance,
  IDiversifierSwapBalance,
  ILiquidSplit,
  IPassThroughWallet,
  ISplit,
  ISubgraphAccount,
  ISwapBalance,
  ISwapper,
  IUser,
  IVestingModule,
  IWaterfallModule,
  Multichain,
} from '~/types'

type AccountsByAddress = Dictionary<IAccountType>
type AccountDictByChain = Multichain<AccountsByAddress>
type AccountEventsByAddress = Dictionary<IAccountEvent[]>
type AccountEventDictByChain = Multichain<AccountEventsByAddress>

type ISplitsTransferPendingPayload = {
  address: string
  newPotentialController: ISplit['newPotentialController']
}

type ISplitsTransferPayload = {
  address: string
  controller: ISplit['controller']
}

type IReceiveBalancePayload = {
  address: string
  token: string
  amount: bigint
  isSender: boolean
}

type IDistributeFundsPayload = {
  address: string
  token: string
  amount: bigint
  distributor: string
  chainId: SupportedChainId
}

type IWithdrawalPayload = {
  address: string
  balances: IBalance
  chainId: SupportedChainId
}

type IWarehouseWithdrawalPayload = {
  address: string
  amount: bigint
  token: string
  chainId: SupportedChainId
}

type ICreateVestingStreamPayload = {
  address: string
  streamId: number
  startTime: number
  token: IAddress
  amount: bigint
}

type IReleaseVestingFundsPayload = {
  address: string
  streamId: number
  amount: bigint
}

type IDistributeWaterfallFundsPayload = {
  address: string
  totalPayout: bigint
}

type IRecoverWaterfallFundsPayload = {
  address: string
  token: string
  amount: bigint
}

type ISetPaused = {
  address: string
  paused: boolean
}

type ISetSwapperToken = {
  address: string
  tokenToBeneficiary: IAddress
}

type ISetSwapperBeneficiary = {
  address: string
  beneficiary: IAddress
}

type ISetSwapperOracle = {
  address: string
  oracle: string
}

type ISetSwapperDefaultScaledOfferFactor = {
  address: string
  defaultScaledOfferFactor: number
}

type ISetSwapperScaledOfferFactorOverrides = {
  address: string
  scaledOfferFactorOverrides: readonly {
    quotePair: {
      base: IAddress
      quote: IAddress
    }
    scaledOfferFactor: number
  }[]
}

type IAccountUpdatePayload = {
  connectedAddress: IAddress | undefined
  walletClient: WalletClient | undefined
  splitsClient: SplitsClient
}

type AccountsState = {
  // These are all by chain by address, should not get wiped when switching chains
  loadingByAddress: Multichain<Dictionary<boolean>>
  tooManyBalancesByAddress: Multichain<Dictionary<boolean>>
  accountsByAddress: AccountDictByChain
  accountEventsByAddress: AccountEventDictByChain

  connectedAccount: {
    wallet: IBalance
  }
}

type Web3State = {
  chain?: SupportedChain
  connectedChain?: Chain
  connectedAddress?: IAddress
  publicClient?: PublicClient
  splitsClient?: SplitsClient
  walletClient?: WalletClient
}

// Define a type for the slice state
interface SplitsState {
  accounts: AccountsState
  web3: Web3State
}

// Define the initial state using that type
const initialState: SplitsState = {
  accounts: {
    loadingByAddress: {},
    tooManyBalancesByAddress: {},
    accountsByAddress: {},
    accountEventsByAddress: {},
    connectedAccount: {
      wallet: {},
    },
  },
  web3: {},
}

type FetchAccountEventsData = {
  account: IAccount
  first?: number
}

const fetchAccountEventsById = createAsyncThunk(
  'splits/fetchAccountEventsByIdStatus',
  async (data: FetchAccountEventsData) => {
    const { account } = data

    const accountEvents = await retryConstantBackoff(
      loadAccountEvents,
      [account],
      2,
      3000,
    )

    return accountEvents
  },
)

type FetchAccountsData = {
  accounts: IAccount[]
  allowMissing?: boolean
  excludeEvents?: boolean
  loadEventsCap?: number
}

const fetchAccounts: (
  arg0: IAccount[],
  arg1?: boolean,
) => Promise<ISubgraphAccount[]> = async (backendAccounts, allowMissing) => {
  const accounts = await Promise.all(
    backendAccounts.map(({ address, chainId }) =>
      loadFullAccount(address, chainId),
    ),
  )
  accounts.map((account) => {
    if (!account.account && !allowMissing)
      throw new Error('Load full account not found')
  })

  return accounts
}

export const fetchAccountsById = createAsyncThunk(
  'splits/fetchAccountsByIdStatus',
  async (data: FetchAccountsData, { dispatch, getState }) => {
    const accountsWithTooManyBalances: IAccount[] = []

    const { accounts, allowMissing, excludeEvents } = data

    if (!excludeEvents) {
      accounts.forEach((account) => {
        // Trigger a load account events for each address
        dispatch(fetchAccountEventsById({ account, first: data.loadEventsCap }))
      })
    }
    const gqlAccounts = await retryConstantBackoff(
      fetchAccounts,
      [accounts, allowMissing],
      2,
      3000,
    )

    const allSplits: ISplit[] = []
    const allWaterfalls: IWaterfallModule[] = []
    const allSwappers: ISwapper[] = []
    const allVesting: IVestingModule[] = []
    const allLiquidSplits: ILiquidSplit[] = []
    const allPassThroughWallets: IPassThroughWallet[] = []
    const allUsers: IUser[] = []

    gqlAccounts.map((gqlAccount) => {
      if (allowMissing) {
        if (!gqlAccount) return
      }

      const module = gqlAccount.account

      allSplits.push(
        ...(gqlAccount.upstreamSplits?.filter((s) => !isEmpty(s)) ?? [])
          .concat(
            gqlAccount.controllingSplits?.filter((s) => !isEmpty(s)) ?? [],
          )
          .concat(
            gqlAccount.pendingControlSplits?.filter((s) => !isEmpty(s)) ?? [],
          ),
      )
      allWaterfalls.push(
        ...(gqlAccount.upstreamWaterfalls?.filter((w) => !isEmpty(w)) ?? []),
      )
      allVesting.push(
        ...(gqlAccount.upstreamVesting?.filter((v) => !isEmpty(v)) ?? []),
      )
      allLiquidSplits.push(
        ...(gqlAccount.upstreamLiquidSplits?.filter((s) => !isEmpty(s)) ?? []),
      )
      allSwappers.push(
        ...(
          gqlAccount.upstreamSwappers?.filter((s) => !isEmpty(s)) ?? []
        ).concat(gqlAccount.ownedSwappers?.filter((s) => !isEmpty(s)) ?? []),
      )
      allPassThroughWallets.push(
        ...(
          gqlAccount.upstreamPassThroughWallets?.filter((p) => !isEmpty(p)) ??
          []
        ).concat(
          gqlAccount.ownedPassThroughWallets?.filter((s) => !isEmpty(s)) ?? [],
        ),
      )

      if (isSplit(module)) {
        allSplits.push(module)
      } else if (module?.type === 'waterfall') {
        allWaterfalls.push(module)
      } else if (module?.type === 'vesting') {
        allVesting.push(module)
      } else if (module?.type === 'liquidSplit') {
        allLiquidSplits.push(module)
      } else if (module?.type === 'swapper') {
        allSwappers.push(module)
      } else if (module?.type === 'passThroughWallet') {
        allPassThroughWallets.push(module)
      } else if (module?.type === 'user') {
        allUsers.push(module)
      } else {
        if (module) throw new Error('Unknown type')
      }
    })

    const getModuleId = (module: IAccountType | IAccount) =>
      `${module.address}-${module.chainId}`
    // A partial account is what a related contract's entry in another
    // account's object says about it. Its balances are read for the tokens
    // that matter; what needs the contract's own data (tranches, quotes, a
    // logo) is for when it is opened.
    const isFull = (module: IAccountType) => !module.isPartial

    const uniqVesting = uniqBy(allVesting, getModuleId)
    if (!isEmpty(uniqVesting)) {
      const {
        accountsWithTooManyBalances: accountsWithTooManyBalancesVesting,
      } = await setAccountsBalancesMultichain(uniqVesting)

      accountsWithTooManyBalances.push(...accountsWithTooManyBalancesVesting)
    }

    const uniqWaterfalls = uniqBy(allWaterfalls, getModuleId)
    if (!isEmpty(uniqWaterfalls)) {
      const {
        accountsWithTooManyBalances: accountsWithTooManyBalancesWaterfalls,
      } = await setAccountsBalancesMultichain(uniqWaterfalls)

      accountsWithTooManyBalances.push(...accountsWithTooManyBalancesWaterfalls)

      uniqWaterfalls
        .filter(isFull)
        .forEach((waterfallModule) =>
          updateWaterfallTrancheBalances(waterfallModule),
        )
    }

    const uniqSplits = uniqBy(allSplits, getModuleId)
    if (!isEmpty(uniqSplits)) {
      const { accountsWithTooManyBalances: accountsWithTooManyBalancesSplits } =
        await setAccountsBalancesMultichain(uniqSplits)

      accountsWithTooManyBalances.push(...accountsWithTooManyBalancesSplits)
    }

    const uniqLiquidSplits = uniqBy(allLiquidSplits, getModuleId)
    if (!isEmpty(uniqLiquidSplits)) {
      const {
        accountsWithTooManyBalances: accountsWithTooManyBalancesLiquidSplits,
      } = await setAccountsBalancesMultichain(uniqLiquidSplits)

      accountsWithTooManyBalances.push(
        ...accountsWithTooManyBalancesLiquidSplits,
      )

      await Promise.all(
        uniqLiquidSplits.filter(isFull).map(async (liquidSplit) => {
          const encodedSvgLogo = await fetchEncodedSvgLogo(
            liquidSplit.address,
            liquidSplit.chainId,
          )
          liquidSplit.encodedSvgLogo = encodedSvgLogo
        }),
      )
    }

    const uniqSwappers = uniqBy(allSwappers, getModuleId)
    if (!isEmpty(uniqSwappers)) {
      const {
        accountsWithTooManyBalances: accountsWithTooManyBalancesSwappers,
      } = await setAccountsBalancesMultichain(uniqSwappers)

      accountsWithTooManyBalances.push(...accountsWithTooManyBalancesSwappers)

      await Promise.all(
        uniqSwappers.filter(isFull).map(async (swapper) => {
          const balanceQuoteAmounts = await getSwapperQuoteAmounts(
            swapper.chainId,
            swapper,
            swapper.balances,
          )
          swapper.balanceQuoteAmounts = balanceQuoteAmounts
        }),
      )
    }

    // Exclude passthrough wallets if they are already loading (has balanceQuoteAmounts)
    // NOTE: Skips wallets that already have quotes, to save RPC calls in getDiversifierQuoteAmounts
    const passThroughWalletsToProcess = allPassThroughWallets.filter(
      (passThroughWallet) => {
        const state = getState() as RootState
        const account =
          state.splits.accounts.accountsByAddress[passThroughWallet.chainId]?.[
            passThroughWallet.address
          ]
        return (
          isFull(passThroughWallet) &&
          (account as IPassThroughWallet)?.balanceQuoteAmounts === undefined
        )
      },
    )

    const uniqPassThroughWallets = uniqBy(
      passThroughWalletsToProcess,
      getModuleId,
    )
    if (!isEmpty(uniqPassThroughWallets)) {
      const {
        accountsWithTooManyBalances:
          accountsWithTooManyBalancesPassThroughWallets,
      } = await setAccountsBalancesMultichain(uniqPassThroughWallets)
      accountsWithTooManyBalances.push(
        ...accountsWithTooManyBalancesPassThroughWallets,
      )

      await Promise.all(
        uniqPassThroughWallets.map(async (passThroughWallet) => {
          if (passThroughWallet.parentEntityType !== 'diversifier') return
          const split = allSplits.filter(
            (split) => split.address === passThroughWallet.passThroughAccount,
          )[0]
          const recipientAddresses = split.recipients.map(
            (recipient) => recipient.address,
          )
          const swappers = allSwappers.filter((swapper) =>
            recipientAddresses.includes(swapper.address),
          )

          const balanceQuoteAmounts = await getDiversifierQuoteAmounts(
            passThroughWallet.chainId,
            passThroughWallet.balances,
            split,
            swappers,
          )
          passThroughWallet.balanceQuoteAmounts = balanceQuoteAmounts
        }),
      )
    }

    const uniqUsers = uniqBy(allUsers, getModuleId)

    const allLoadedModules = compact([
      ...uniqVesting,
      ...uniqSplits,
      ...uniqWaterfalls,
      ...uniqLiquidSplits,
      ...uniqSwappers,
      ...uniqPassThroughWallets,
      ...uniqUsers,
    ])

    return {
      allLoadedModules,
      accountsWithTooManyBalances,
    }
  },
  {
    condition: (data, { getState }) => {
      const state = getState() as RootState
      // Skip if all requested accounts are already loading (dedup in-flight requests)
      const allLoading = data.accounts.every(
        ({ chainId, address }) =>
          state.splits.accounts.loadingByAddress[chainId]?.[address] === true,
      )
      if (allLoading && data.accounts.length > 0) return false
    },
  },
)

// Loads the next file of an account's roles in contracts and the balances
// of the contracts it names.
export const fetchMoreRelated = createAsyncThunk(
  'splits/fetchMoreRelatedStatus',
  async (account: IAccount, { getState }) => {
    const state = getState() as RootState
    const known =
      state.splits.accounts.accountsByAddress[account.chainId]?.[
        account.address
      ]
    const more = await loadMoreRelated(
      account,
      known?.lists?.relations.filesLeft ?? 0,
    )
    if (!more) return undefined
    const modules = uniqBy(
      Object.values(more.related).flat(),
      (module) => `${module.address}-${module.chainId}`,
    )
    if (!isEmpty(modules)) await setAccountsBalancesMultichain(modules)
    return { modules, addresses: more.addresses }
  },
)

// Loads every recipient or holder of a contract.
export const fetchAllMembers = createAsyncThunk(
  'splits/fetchAllMembersStatus',
  (account: IAccount) => loadAllMembers(account),
)

// Loads the totals of an account in every token.
export const fetchAllTotals = createAsyncThunk(
  'splits/fetchAllTotalsStatus',
  (account: IAccount) => loadAllTotals(account),
)

type FetchSwapperBalanceData = {
  address: string
  chainId: SupportedChainId
  connectedAddress?: IAddress
}

export const fetchSwapperBalances = createAsyncThunk<
  {
    balanceQuoteAmounts: ISwapBalance
  },
  FetchSwapperBalanceData,
  {
    state: RootState
  }
>(
  'splits/fetchSwapperBalances',
  async (data: FetchSwapperBalanceData, { getState, rejectWithValue }) => {
    const { address, chainId } = data
    const state = getState()
    const swapper = validateSwapper(
      state.splits.accounts.accountsByAddress[chainId]?.[address],
    )
    if (!swapper) {
      return rejectWithValue('')
    }

    const numAttempts = 2
    const delayMs = 3000
    const balanceQuoteAmounts = await retryConstantBackoff(
      getSwapperQuoteAmounts,
      [chainId, swapper, swapper.balances],
      numAttempts,
      delayMs,
    )

    return {
      balanceQuoteAmounts,
    }
  },
)

type ReceiveSwapperTokensData = {
  address: string
  chainId: SupportedChainId
  token: string
  amount: bigint
  isSender: boolean
  connectedAddress?: IAddress
}

export const receiveSwapperTokens = createAsyncThunk<
  {
    balanceQuoteAmounts: ISwapBalance
  },
  ReceiveSwapperTokensData,
  {
    state: RootState
  }
>(
  'splits/receiveSwapperTokens',
  async (data: ReceiveSwapperTokensData, { getState, rejectWithValue }) => {
    const { address, chainId, token, amount } = data
    const state = getState()
    const swapper = validateSwapper(
      state.splits.accounts.accountsByAddress[chainId]?.[address],
    )
    if (!swapper) {
      return rejectWithValue('')
    }

    const updatedBalances = Object.keys(swapper.balances).reduce(
      (acc, balanceToken) => {
        acc[balanceToken] = swapper.balances[balanceToken]
        return acc
      },
      {} as IBalance,
    )
    updatedBalances[token] = (updatedBalances[token] ?? ZERO) + amount

    const numAttempts = 2
    const delayMs = 3000
    const balanceQuoteAmounts = await retryConstantBackoff(
      getSwapperQuoteAmounts,
      [chainId, swapper, updatedBalances],
      numAttempts,
      delayMs,
    )

    return {
      balanceQuoteAmounts,
    }
  },
)

type SwapFundsData = {
  address: string
  chainId: SupportedChainId
  tokenToBeneficiary: string
  amountsToBeneficiary: readonly bigint[]
  excessToBeneficiary: bigint
  baseQuotes: {
    token: string
    amount: bigint
  }[]
  connectedAddress?: IAddress
}

export const swapFunds = createAsyncThunk<
  {
    balanceQuoteAmounts: ISwapBalance
  },
  SwapFundsData,
  {
    state: RootState
  }
>(
  'splits/swapFunds',
  async (data: SwapFundsData, { getState, rejectWithValue }) => {
    const {
      address,
      chainId,
      tokenToBeneficiary,
      excessToBeneficiary,
      baseQuotes,
    } = data
    const state = getState()
    const swapper = validateSwapper(
      state.splits.accounts.accountsByAddress[chainId]?.[address],
    )
    if (!swapper) {
      return rejectWithValue('')
    }

    const updatedBalances = Object.keys(swapper.balances).reduce(
      (acc, balanceToken) => {
        acc[balanceToken] = swapper.balances[balanceToken]
        return acc
      },
      {} as IBalance,
    )
    baseQuotes.map(({ token, amount }) => {
      updatedBalances[token] = updatedBalances[token] - amount
    })
    if (excessToBeneficiary && excessToBeneficiary > ZERO) {
      updatedBalances[tokenToBeneficiary] =
        updatedBalances[tokenToBeneficiary] - excessToBeneficiary
    }

    const numAttempts = 2
    const delayMs = 3000
    const balanceQuoteAmounts = await retryConstantBackoff(
      getSwapperQuoteAmounts,
      [chainId, swapper, updatedBalances],
      numAttempts,
      delayMs,
    )

    return {
      balanceQuoteAmounts,
    }
  },
)

type FetchPassThroughWalletBalanceData = {
  address: string
  chainId: SupportedChainId
  connectedAddress?: IAddress
}

export const fetchPassThroughWalletBalances = createAsyncThunk<
  {
    balanceQuoteAmounts: IDiversifierSwapBalance | undefined
  },
  FetchPassThroughWalletBalanceData,
  {
    state: RootState
  }
>(
  'splits/fetchPassThroughWalletBalances',
  async (
    data: FetchPassThroughWalletBalanceData,
    { getState, rejectWithValue },
  ) => {
    const { address, chainId } = data
    const state = getState()
    const passThroughWallet =
      state.splits.accounts.accountsByAddress[chainId]?.[address]
    if (!passThroughWallet || passThroughWallet.type !== 'passThroughWallet') {
      return rejectWithValue('')
    }
    if (passThroughWallet.parentEntityType !== 'diversifier')
      return {
        balanceQuoteAmounts: undefined,
      }

    const split =
      state.splits.accounts.accountsByAddress[chainId]?.[
        passThroughWallet.passThroughAccount
      ]
    if (!split || !isSplit(split)) {
      return rejectWithValue('')
    }
    const swappers = split.recipients
      .map((recipient) => {
        return state.splits.accounts.accountsByAddress[chainId]?.[
          recipient.address
        ]
      })
      .filter((s) => s !== undefined && s.type === 'swapper') as ISwapper[]

    const numAttempts = 2
    const delayMs = 3000
    const balanceQuoteAmounts = await retryConstantBackoff(
      getDiversifierQuoteAmounts,
      [chainId, passThroughWallet.balances, split, swappers],
      numAttempts,
      delayMs,
    )

    return {
      balanceQuoteAmounts,
    }
  },
)

type ReceivePassThroughWalletTokensData = {
  address: string
  chainId: SupportedChainId
  token: string
  amount: bigint
  isSender: boolean
  connectedAddress?: IAddress
}

export const receivePassThroughWalletTokens = createAsyncThunk<
  {
    balanceQuoteAmounts: IDiversifierSwapBalance | undefined
  },
  ReceivePassThroughWalletTokensData,
  {
    state: RootState
  }
>(
  'splits/receivePassThroughWalletTokens',
  async (
    data: ReceivePassThroughWalletTokensData,
    { getState, rejectWithValue },
  ) => {
    const { address, chainId, token, amount } = data
    const state = getState()
    const passThroughWallet =
      state.splits.accounts.accountsByAddress[chainId]?.[address]
    if (!passThroughWallet || passThroughWallet.type !== 'passThroughWallet') {
      return rejectWithValue('')
    }
    if (passThroughWallet.parentEntityType !== 'diversifier')
      return {
        balanceQuoteAmounts: undefined,
      }

    const updatedBalances = Object.keys(passThroughWallet.balances).reduce(
      (acc, balanceToken) => {
        acc[balanceToken] = passThroughWallet.balances[balanceToken]
        return acc
      },
      {} as IBalance,
    )
    updatedBalances[token] = (updatedBalances[token] ?? ZERO) + amount

    const split =
      state.splits.accounts.accountsByAddress[chainId]?.[
        passThroughWallet.passThroughAccount
      ]
    if (!split || !isSplit(split)) {
      return rejectWithValue('')
    }
    const swappers = split.recipients
      .map((recipient) => {
        return state.splits.accounts.accountsByAddress[chainId]?.[
          recipient.address
        ]
      })
      .filter((s) => s !== undefined && s.type === 'swapper') as ISwapper[]

    const numAttempts = 2
    const delayMs = 3000
    const balanceQuoteAmounts = await retryConstantBackoff(
      getDiversifierQuoteAmounts,
      [chainId, updatedBalances, split, swappers],
      numAttempts,
      delayMs,
    )

    return { balanceQuoteAmounts }
  },
)

type PassThroughFundsData = {
  address: string
  chainId: SupportedChainId
  tokens: string[]
  amounts: bigint[]
  connectedAddress: IAddress
}

const passThroughFunds = createAsyncThunk<
  {
    balanceQuoteAmounts: IDiversifierSwapBalance | undefined
  },
  PassThroughFundsData,
  {
    state: RootState
  }
>(
  'splits/passThroughFunds',
  async (data: PassThroughFundsData, { getState, rejectWithValue }) => {
    const { address, chainId, tokens, amounts } = data
    const state = getState()
    const passThroughWallet =
      state.splits.accounts.accountsByAddress[chainId]?.[address]
    if (!passThroughWallet || passThroughWallet.type !== 'passThroughWallet') {
      return rejectWithValue('')
    }
    if (passThroughWallet.parentEntityType !== 'diversifier')
      return {
        balanceQuoteAmounts: undefined,
      }

    const updatedBalances = Object.keys(passThroughWallet.balances).reduce(
      (acc, balanceToken) => {
        acc[balanceToken] = passThroughWallet.balances[balanceToken]
        return acc
      },
      {} as IBalance,
    )
    tokens.map((token, index) => {
      const amount = amounts[index]
      updatedBalances[token] = updatedBalances[token] - amount
    })

    const split =
      state.splits.accounts.accountsByAddress[chainId]?.[
        passThroughWallet.passThroughAccount
      ]
    if (!split || !isSplit(split)) {
      return rejectWithValue('')
    }
    const swappers = split.recipients
      .map((recipient) => {
        return state.splits.accounts.accountsByAddress[chainId]?.[
          recipient.address
        ]
      })
      .filter((s) => s !== undefined && s.type === 'swapper') as ISwapper[]

    const numAttempts = 2
    const delayMs = 3000
    const balanceQuoteAmounts = await retryConstantBackoff(
      getDiversifierQuoteAmounts,
      [chainId, updatedBalances, split, swappers],
      numAttempts,
      delayMs,
    )

    return {
      balanceQuoteAmounts,
    }
  },
)

export const splitsSlice = createSlice({
  name: 'splits',
  // `createSlice` will infer the state type from the `initialState` argument
  initialState,
  reducers: {
    loadWeb3: (state, action: PayloadAction<Web3State>) => {
      const filteredPayload = {
        ...action.payload,
        splitsClient: undefined,
        publicClient: undefined,
        walletClient: undefined,
        chain: undefined,
        connectedChain: undefined,
      }
      state.web3 = filteredPayload

      const publicClient = action.payload.publicClient as PublicClient
      ;(state.web3.publicClient as PublicClient) = publicClient
      const walletClient = action.payload.walletClient as WalletClient
      ;(state.web3.walletClient as WalletClient) = walletClient
      const chain = action.payload.chain as SupportedChain
      ;(state.web3.chain as SupportedChain) = chain
      const connectedChain = action.payload.connectedChain as Chain
      ;(state.web3.connectedChain as Chain) = connectedChain
      const splitsClient = action.payload.splitsClient as SplitsClient
      ;(state.web3.splitsClient as SplitsClient) = splitsClient
    },
    updateAccount: (state, action: PayloadAction<IAccountUpdatePayload>) => {
      const { connectedAddress, walletClient, splitsClient } = action.payload
      state.web3.connectedAddress = connectedAddress

      const formattedWalletClient = walletClient as WalletClient
      ;(state.web3.walletClient as WalletClient) = formattedWalletClient
      const formattedSplitsClient = splitsClient as SplitsClient
      ;(state.web3.splitsClient as SplitsClient) = formattedSplitsClient
    },
    updateConnectedChain: (
      state,
      action: PayloadAction<Web3State['connectedChain']>,
    ) => {
      const connectedChain = action.payload as Chain
      ;(state.web3.connectedChain as Chain) = connectedChain
    },
    loadAccounts: (state, action: PayloadAction<IAccountType[]>) => {
      const accountsByChain = groupBy(action.payload, 'chainId')
      Object.entries(accountsByChain).map(([chainIdString, accounts]) => {
        const chainId = parseInt(chainIdString)
        state.accounts.accountsByAddress[chainId] =
          state.accounts.accountsByAddress[chainId] ?? {}
        accounts.map((account) => {
          state.accounts.accountsByAddress[chainId][account.address] = {
            ...state.accounts.accountsByAddress[chainId][account.address],
            ...account,
          }
        })
      })
    },
    initiateTransfer: (
      state,
      action: PayloadAction<ISplitsTransferPendingPayload>,
    ) => {
      const chainId = state.web3.chain?.id
      if (!chainId) return

      const { address, newPotentialController } = action.payload

      const split = validateSplit(
        state.accounts.accountsByAddress[chainId]?.[address],
      )
      if (!split) return
      split.newPotentialController = newPotentialController
    },
    cancelTransfer: (state, action: PayloadAction<string>) => {
      const chainId = state.web3.chain?.id
      if (!chainId) return

      const split = validateSplit(
        state.accounts.accountsByAddress[chainId]?.[action.payload],
      )
      if (!split) return
      split.newPotentialController = ADDRESS_ZERO
    },
    transfer: (state, action: PayloadAction<ISplitsTransferPayload>) => {
      const chainId = state.web3.chain?.id
      if (!chainId) return

      const { address, controller } = action.payload

      const split = validateSplit(
        state.accounts.accountsByAddress[chainId]?.[address],
      )
      if (!split) return
      split.controller = controller
      split.newPotentialController = ADDRESS_ZERO
    },
    // Note: This should not be used for swapper or PTW, they have custom async thunks
    receiveAccountFunds: (
      state,
      action: PayloadAction<IReceiveBalancePayload>,
    ) => {
      const chainId = state.web3.chain?.id
      if (!chainId) return

      const { address, token, amount, isSender } = action.payload

      const account = state.accounts.accountsByAddress[chainId]?.[address]
      if (!account || account.type === 'user') return // don't need to worry about tracking user's balances

      account.balances[token] = (account.balances[token] ?? ZERO) + amount
      if (isSender) {
        if (state.accounts.connectedAccount.wallet[token])
          state.accounts.connectedAccount.wallet[token] =
            state.accounts.connectedAccount.wallet[token] - amount
      }

      if (account.type === 'waterfall') {
        if (token === account.token) {
          updateWaterfallTrancheBalances(account)
        }
      }
    },
    createVestingStream: (
      state,
      action: PayloadAction<ICreateVestingStreamPayload>,
    ) => {
      const chainId = state.web3.chain?.id
      if (!chainId) return

      const { address, streamId, startTime, token, amount } = action.payload

      const vestingModule = state.accounts.accountsByAddress[chainId]?.[address]
      if (!vestingModule || vestingModule.type !== 'vesting') return

      const existingStreams = vestingModule.streams?.filter(
        (stream) => stream.streamId === streamId,
      )
      if (existingStreams && existingStreams.length > 0) return

      const updatedStreams = vestingModule.streams ?? []
      updatedStreams.push({
        streamId,
        startTime,
        totalAmount: amount,
        claimedAmount: ZERO,
        token,
      })
      vestingModule.streams = updatedStreams
    },
    releaseVestingFunds: (
      state,
      action: PayloadAction<IReleaseVestingFundsPayload>,
    ) => {
      const chainId = state.web3.chain?.id
      if (!chainId) return

      const { address, streamId, amount } = action.payload

      const vestingModule = state.accounts.accountsByAddress[chainId]?.[address]
      if (!vestingModule || vestingModule.type !== 'vesting') return

      const existingStream = vestingModule.streams?.filter(
        (stream) => stream.streamId === streamId,
      )?.[0]
      if (!existingStream) return

      // Remove from balances and update claimedAmount
      vestingModule.balances[existingStream.token] =
        (vestingModule.balances[existingStream.token] ?? ZERO) - amount
      existingStream.claimedAmount = existingStream.claimedAmount + amount
    },
    distributeFunds: (
      state,
      action: PayloadAction<IDistributeFundsPayload>,
    ) => {
      const { address, token, amount, distributor, chainId } = action.payload

      const split =
        state.accounts.accountsByAddress[chainId]?.[getAddress(address)]
      if (!split || !isSplit(split)) return

      // leaves balance of one for gas efficiency
      const grossDistribution = amount
      const netDistribution =
        (grossDistribution *
          (BigInt(split.totalOwnership) - BigInt(split.distributorFee))) /
        BigInt(split.totalOwnership)

      // Update each recipient of split
      each(split.recipients, (recipient) => {
        const recipientModule =
          state.accounts.accountsByAddress[chainId]?.[recipient.address]

        if (recipientModule) {
          const recipientAmount =
            (netDistribution *
              BigInt(ownershipOf(recipientModule.address, split))) /
            BigInt(split.totalOwnership)
          const recipientDistributionFeeAmount =
            recipientModule.address === distributor
              ? (grossDistribution * BigInt(split.distributorFee)) /
                BigInt(split.totalOwnership)
              : ZERO
          const recipientPayout =
            recipientAmount + recipientDistributionFeeAmount

          // Handle users separately
          if (recipientModule.type === 'user') {
            if (split.type === 'split') {
              recipientModule.splitmainBalances[token] =
                (recipientModule.splitmainBalances[token] ?? ZERO) +
                recipientPayout
            } else {
              recipientModule.warehouseBalances[token] =
                (recipientModule.warehouseBalances[token] ?? ZERO) +
                recipientPayout
            }
          } else {
            recipientModule.balances[token] =
              (recipientModule.balances[token] ?? ZERO) + recipientPayout
            if (
              recipientModule.type === 'vesting' ||
              recipientModule.type === 'waterfall' ||
              recipientModule.type === 'liquidSplit' ||
              recipientModule.type === 'swapper' ||
              recipientModule.type === 'passThroughWallet'
            ) {
              if (split.type === 'split')
                recipientModule.splitmainBalances[token] =
                  (recipientModule.splitmainBalances[token] ?? ZERO) +
                  recipientPayout
              else
                recipientModule.warehouseBalances[token] =
                  (recipientModule.warehouseBalances[token] ?? ZERO) +
                  recipientPayout
            }
          }

          // Update recipient's contract earnings
          if (!recipientModule.contractEarnings[getAddress(address)]) {
            recipientModule.contractEarnings[getAddress(address)] = {}
          }
          recipientModule.contractEarnings[getAddress(address)][token] =
            (recipientModule.contractEarnings[getAddress(address)][token] ??
              ZERO) + recipientPayout
        }
      })

      // If the balances aren't set for this token, we probably missed a deposit event
      // earlier on. At the very least, let's not generate an error
      if (split.balances[token])
        split.balances[token] = split.balances[token] - amount

      // Update split distributions
      split.distributions[token] = (split.distributions[token] ?? ZERO) + amount

      // Check for upstream liquid split and update balance/distributions
      if (split.liquidSplitId) {
        const liquidSplit =
          state.accounts.accountsByAddress[chainId]?.[split.liquidSplitId]
        if (liquidSplit && liquidSplit.type === 'liquidSplit') {
          liquidSplit.balances[token] = ZERO
          liquidSplit.distributions[token] =
            (liquidSplit.distributions[token] ?? ZERO) + amount
        }
      }
    },
    distributeWaterfallFunds: (
      state,
      action: PayloadAction<IDistributeWaterfallFundsPayload>,
    ) => {
      const chainId = state.web3.chain?.id
      if (!chainId) return

      const { address, totalPayout } = action.payload
      const waterfallModule =
        state.accounts.accountsByAddress[chainId]?.[address]
      if (!waterfallModule || waterfallModule.type !== 'waterfall') return

      // Update claimed amounts
      updateWaterfallTrancheClaims(waterfallModule, totalPayout)

      waterfallModule.distributions[waterfallModule.token] =
        (waterfallModule.distributions[waterfallModule.token] ?? ZERO) +
        totalPayout
      // Clear balance
      waterfallModule.balances[waterfallModule.token] = ZERO
    },
    recoverNonWaterfallFunds: (
      state,
      action: PayloadAction<IRecoverWaterfallFundsPayload>,
    ) => {
      const chainId = state.web3.chain?.id
      if (!chainId) return

      const { address, token, amount } = action.payload

      const waterfallModule =
        state.accounts.accountsByAddress[chainId]?.[address]
      if (!waterfallModule || waterfallModule.type !== 'waterfall') return

      waterfallModule.distributions[token] =
        (waterfallModule.distributions[token] ?? ZERO) + amount
      // Clear balance
      waterfallModule.balances[token] = ZERO
    },
    swapperPaused: (state, action: PayloadAction<ISetPaused>) => {
      const chainId = state.web3.chain?.id
      if (!chainId) return

      const { address, paused } = action.payload

      const swapper = validateSwapper(
        state.accounts.accountsByAddress[chainId]?.[address],
      )
      if (!swapper) return

      swapper.paused = paused
    },
    swapperUpdateToken: (state, action: PayloadAction<ISetSwapperToken>) => {
      const chainId = state.web3.chain?.id
      if (!chainId) return

      const { address, tokenToBeneficiary } = action.payload

      const swapper = validateSwapper(
        state.accounts.accountsByAddress[chainId]?.[address],
      )
      if (!swapper) return

      swapper.tokenToBeneficiary = tokenToBeneficiary
    },
    swapperUpdateBeneficiary: (
      state,
      action: PayloadAction<ISetSwapperBeneficiary>,
    ) => {
      const chainId = state.web3.chain?.id
      if (!chainId) return

      const { address, beneficiary } = action.payload

      const swapper = validateSwapper(
        state.accounts.accountsByAddress[chainId]?.[address],
      )
      if (!swapper) return

      swapper.beneficiary = beneficiary
    },
    swapperUpdateOracle: (state, action: PayloadAction<ISetSwapperOracle>) => {
      const chainId = state.web3.chain?.id
      if (!chainId) return

      const { address } = action.payload

      const swapper = validateSwapper(
        state.accounts.accountsByAddress[chainId]?.[address],
      )
      if (!swapper) return

      // swapper.oracle = oracle
    },
    swapperUpdateDefaultScaledOfferFactor: (
      state,
      action: PayloadAction<ISetSwapperDefaultScaledOfferFactor>,
    ) => {
      const chainId = state.web3.chain?.id
      if (!chainId) return

      const { address, defaultScaledOfferFactor } = action.payload

      const swapper = validateSwapper(
        state.accounts.accountsByAddress[chainId]?.[address],
      )
      if (!swapper) return

      swapper.defaultScaledOfferFactor = defaultScaledOfferFactor
    },
    swapperUpdateScaledOfferFactorOverrides: (
      state,
      action: PayloadAction<ISetSwapperScaledOfferFactorOverrides>,
    ) => {
      const chainId = state.web3.chain?.id
      if (!chainId) return

      const { address, scaledOfferFactorOverrides } = action.payload

      const swapper = validateSwapper(
        state.accounts.accountsByAddress[chainId]?.[address],
      )
      if (!swapper) return

      scaledOfferFactorOverrides.map((overrideData) => {
        const { base, quote } = overrideData.quotePair
        const pairId = `${base}-${quote}`
        const scaledOfferFactor = overrideData.scaledOfferFactor

        if (scaledOfferFactor === 0) {
          delete swapper.scaledOfferFactorOverrides[pairId]
        } else {
          swapper.scaledOfferFactorOverrides[pairId] = {
            base,
            quote,
            scaledOfferFactor,
          }
        }
      })
    },
    passThroughWalletPaused: (state, action: PayloadAction<ISetPaused>) => {
      const chainId = state.web3.chain?.id
      if (!chainId) return

      const { address, paused } = action.payload

      const passThroughWallet =
        state.accounts.accountsByAddress[chainId]?.[address]
      if (!passThroughWallet || passThroughWallet.type !== 'passThroughWallet')
        return

      passThroughWallet.paused = paused
    },

    // Account reducers, keeping separate in case we want to try separating
    // these into their own slice in the future
    loadWallet: (state, action: PayloadAction<IBalance>) => {
      state.accounts.connectedAccount.wallet = action.payload
    },
    walletReceive: (state, action: PayloadAction<IBalance>) => {
      each(Object.entries(action.payload), ([token, amount]) => {
        state.accounts.connectedAccount.wallet[token] =
          (state.accounts.connectedAccount.wallet[token] ?? ZERO) + amount
      })
    },
    withdrawal: (state, action: PayloadAction<IWithdrawalPayload>) => {
      const { address, balances, chainId } = action.payload
      const account = state.accounts.accountsByAddress[chainId]?.[address]

      if (account) {
        each(Object.entries(balances), ([token, amount]) => {
          if (account.type === 'user') {
            account.withdrawn[token] =
              (account.withdrawn[token] ?? ZERO) + amount
            if (amount > ZERO)
              account.splitmainBalances[token] =
                (account.splitmainBalances[token] ?? ONE) - amount
          } else if (account.type !== 'split') {
            if (amount > ZERO)
              account.splitmainBalances[token] =
                (account.splitmainBalances[token] ?? ONE) - amount
          }
        })
      }
    },
    warehouseWithdrawal: (
      state,
      action: PayloadAction<IWarehouseWithdrawalPayload>,
    ) => {
      const { address, amount, token, chainId } = action.payload

      const account =
        state.accounts.accountsByAddress[chainId]?.[getAddress(address)]

      if (account) {
        if (account.type === 'user') {
          account.withdrawn[token] = (account.withdrawn[token] ?? ZERO) + amount
        }
        if (amount > ZERO)
          account.warehouseBalances[token] =
            (account.warehouseBalances[token] ?? ONE) - amount
      }
    },
  },
  extraReducers: (builder) => {
    builder.addCase(fetchAccountEventsById.fulfilled, (state, action) => {
      const { chainId, address } = action.meta.arg.account

      state.accounts.accountEventsByAddress[chainId] =
        state.accounts.accountEventsByAddress[chainId] ?? {}

      const accountEvents = action.payload

      state.accounts.accountEventsByAddress[chainId][address] = accountEvents
    })
    builder.addCase(fetchAccountEventsById.rejected, (state, action) => {
      if (action.error) captureException(action.error)
      // Set empty events so the UI doesn't show "Not Found" on fetch failure
      const { chainId, address } = action.meta.arg.account
      state.accounts.accountEventsByAddress[chainId] =
        state.accounts.accountEventsByAddress[chainId] ?? {}
      state.accounts.accountEventsByAddress[chainId][address] = []
    })

    builder.addCase(fetchAccountsById.pending, (state, action) => {
      action.meta.arg.accounts.map(({ chainId, address }) => {
        state.accounts.loadingByAddress[chainId] =
          state.accounts.loadingByAddress[chainId] ?? {}

        state.accounts.loadingByAddress[chainId][address] = true
      })
    })
    builder.addCase(fetchAccountsById.fulfilled, (state, action) => {
      const { accountsWithTooManyBalances } = action.payload

      action.meta.arg.accounts.map(({ chainId, address }) => {
        if (
          accountsWithTooManyBalances.some(
            (account) =>
              account.chainId === chainId && account.address === address,
          )
        ) {
          state.accounts.tooManyBalancesByAddress[chainId] =
            state.accounts.tooManyBalancesByAddress[chainId] ?? {}
          state.accounts.tooManyBalancesByAddress[chainId][address] = true
        }

        state.accounts.loadingByAddress[chainId] =
          state.accounts.loadingByAddress[chainId] ?? {}

        state.accounts.loadingByAddress[chainId][address] = false

        state.accounts.accountsByAddress[chainId] =
          state.accounts.accountsByAddress[chainId] ?? {}
      })

      const { allLoadedModules } = action.payload

      allLoadedModules.forEach((account) => {
        state.accounts.accountsByAddress[account.chainId] =
          state.accounts.accountsByAddress[account.chainId] ?? {}
        const known =
          state.accounts.accountsByAddress[account.chainId][account.address]
        // The account itself is loaded: a partial one adds nothing to it.
        if (account.isPartial && known && !known.isPartial) return
        state.accounts.accountsByAddress[account.chainId][account.address] = {
          ...known,
          ...account,
          // A full account replaces a partial one.
          isPartial: account.isPartial ?? false,
        }
      })
    })
    builder.addCase(fetchMoreRelated.fulfilled, (state, action) => {
      const { chainId, address } = action.meta.arg
      const account = state.accounts.accountsByAddress[chainId]?.[address]
      if (!account?.lists || !action.payload) return
      const { modules, addresses } = action.payload

      account.lists.relations.filesLeft = Math.max(
        account.lists.relations.filesLeft - 1,
        0,
      )
      ;(Object.keys(addresses) as (keyof typeof addresses)[]).forEach(
        (list) => {
          account[list] = uniq([...(account[list] ?? []), ...addresses[list]])
        },
      )
      modules.forEach((module) => {
        const known = state.accounts.accountsByAddress[chainId][module.address]
        // The contract itself is loaded: its entry in a list adds nothing.
        if (known && !known.isPartial) return
        state.accounts.accountsByAddress[chainId][module.address] = {
          ...known,
          ...module,
        }
      })
    })
    builder.addCase(fetchMoreRelated.rejected, (_state, action) => {
      if (action.error) captureException(action.error)
    })

    builder.addCase(fetchAllMembers.fulfilled, (state, action) => {
      const { chainId, address } = action.meta.arg
      const account = state.accounts.accountsByAddress[chainId]?.[address]
      if (!account?.lists) return
      if (isSplit(account)) Object.assign(account, recipientsOf(action.payload))
      else if (account.type === 'liquidSplit')
        Object.assign(account, holdersOf(action.payload, true))
      else return
      account.lists.members.complete = true
    })
    builder.addCase(fetchAllMembers.rejected, (_state, action) => {
      if (action.error) captureException(action.error)
    })

    builder.addCase(fetchAllTotals.fulfilled, (state, action) => {
      const { chainId, address } = action.meta.arg
      const account = state.accounts.accountsByAddress[chainId]?.[address]
      if (!account?.lists) return
      const sums = balancesOf(action.payload)
      account.splitmainBalances = sums.splitmainBalances
      account.warehouseBalances = sums.warehouseBalances
      if (account.type === 'user') account.withdrawn = sums.withdrawn
      else account.distributions = sums.distributions
      account.lists.totals.complete = true
    })
    builder.addCase(fetchAllTotals.rejected, (_state, action) => {
      if (action.error) captureException(action.error)
    })

    builder.addCase(fetchAccountsById.rejected, (state, action) => {
      action.meta.arg.accounts.map(({ chainId, address }) => {
        state.accounts.loadingByAddress[chainId] =
          state.accounts.loadingByAddress[chainId] ?? {}

        state.accounts.loadingByAddress[chainId][address] = false
      })

      if (action.error) captureException(action.error)
    })

    builder.addCase(fetchSwapperBalances.fulfilled, (state, action) => {
      const chainId = action.meta.arg.chainId
      state.accounts.accountsByAddress[chainId] =
        state.accounts.accountsByAddress[chainId] ?? {}

      const { address } = action.meta.arg
      const { balanceQuoteAmounts } = action.payload

      // Update balance quote amounts
      const swapper = validateSwapper(
        state.accounts.accountsByAddress[chainId][address],
      )
      if (swapper) swapper.balanceQuoteAmounts = balanceQuoteAmounts
    })
    builder.addCase(fetchSwapperBalances.rejected, (_state, action) => {
      if (action.error) captureException(action.error)
    })

    builder.addCase(receiveSwapperTokens.fulfilled, (state, action) => {
      const chainId = action.meta.arg.chainId
      state.accounts.accountsByAddress[chainId] =
        state.accounts.accountsByAddress[chainId] ?? {}

      const { address, amount, token, isSender } = action.meta.arg
      const { balanceQuoteAmounts } = action.payload

      // Update balances
      const swapper = validateSwapper(
        state.accounts.accountsByAddress[chainId][address],
      )
      if (swapper) {
        swapper.balances[token] = (swapper.balances[token] ?? ZERO) + amount
        swapper.balanceQuoteAmounts = balanceQuoteAmounts
      }

      // Update wallet
      if (isSender)
        state.accounts.connectedAccount.wallet[token] =
          state.accounts.connectedAccount.wallet[token] - amount
    })
    builder.addCase(receiveSwapperTokens.rejected, (_state, action) => {
      if (action.error) captureException(action.error)
    })

    builder.addCase(swapFunds.fulfilled, (state, action) => {
      const chainId = action.meta.arg.chainId
      state.accounts.accountsByAddress[chainId] =
        state.accounts.accountsByAddress[chainId] ?? {}

      const {
        address,
        tokenToBeneficiary,
        amountsToBeneficiary,
        excessToBeneficiary,
        baseQuotes,
      } = action.meta.arg
      const { balanceQuoteAmounts } = action.payload

      const swapper = validateSwapper(
        state.accounts.accountsByAddress[chainId][address],
      )
      if (!swapper) return
      baseQuotes.map(({ token, amount }, index) => {
        // Subtract from balances
        swapper.balances[token] = swapper.balances[token] - amount

        // Update swap balances
        const swapBalanceId = getSwapBalanceId(token, tokenToBeneficiary)
        swapper.swapBalances[swapBalanceId] = swapper.swapBalances[
          swapBalanceId
        ] ?? {
          inputAmount: ZERO,
          outputAmount: ZERO,
        }
        swapper.swapBalances[swapBalanceId].inputAmount =
          swapper.swapBalances[swapBalanceId].inputAmount + amount
        swapper.swapBalances[swapBalanceId].outputAmount =
          swapper.swapBalances[swapBalanceId].outputAmount +
          amountsToBeneficiary[index]
      })

      if (excessToBeneficiary && excessToBeneficiary > ZERO) {
        // Subtract from balances
        swapper.balances[tokenToBeneficiary] =
          swapper.balances[tokenToBeneficiary] - excessToBeneficiary

        // Update swap balances
        const swapBalanceId = getSwapBalanceId(
          tokenToBeneficiary,
          tokenToBeneficiary,
        )
        swapper.swapBalances[swapBalanceId] = swapper.swapBalances[
          swapBalanceId
        ] ?? {
          inputAmount: ZERO,
          outputAmount: ZERO,
        }
        swapper.swapBalances[swapBalanceId].inputAmount =
          swapper.swapBalances[swapBalanceId].inputAmount + excessToBeneficiary
        swapper.swapBalances[swapBalanceId].outputAmount =
          swapper.swapBalances[swapBalanceId].outputAmount + excessToBeneficiary
      }

      // Update balance quote amounts
      swapper.balanceQuoteAmounts = balanceQuoteAmounts
    })
    builder.addCase(swapFunds.rejected, (_state, action) => {
      if (action.error) captureException(action.error)
    })

    builder.addCase(
      receivePassThroughWalletTokens.fulfilled,
      (state, action) => {
        const chainId = action.meta.arg.chainId
        state.accounts.accountsByAddress[chainId] =
          state.accounts.accountsByAddress[chainId] ?? {}

        const { address, amount, token, isSender } = action.meta.arg
        const { balanceQuoteAmounts } = action.payload

        // Update balances
        const passThroughWallet = validatePassThroughWallet(
          state.accounts.accountsByAddress[chainId][address],
        )
        if (!passThroughWallet) return
        passThroughWallet.balances[token] =
          (passThroughWallet.balances[token] ?? ZERO) + amount

        // Update balance quote amounts
        if (balanceQuoteAmounts !== undefined)
          passThroughWallet.balanceQuoteAmounts = balanceQuoteAmounts

        // Update wallet
        if (isSender)
          state.accounts.connectedAccount.wallet[token] =
            state.accounts.connectedAccount.wallet[token] - amount
      },
    )
    builder.addCase(
      receivePassThroughWalletTokens.rejected,
      (_state, action) => {
        if (action.error) captureException(action.error)
      },
    )

    builder.addCase(
      fetchPassThroughWalletBalances.fulfilled,
      (state, action) => {
        const chainId = action.meta.arg.chainId
        state.accounts.accountsByAddress[chainId] =
          state.accounts.accountsByAddress[chainId] ?? {}

        const { address } = action.meta.arg
        const { balanceQuoteAmounts } = action.payload

        // Update balance quote amounts
        if (balanceQuoteAmounts !== undefined) {
          const passThroughWallet = validatePassThroughWallet(
            state.accounts.accountsByAddress[chainId][address],
          )
          if (passThroughWallet)
            passThroughWallet.balanceQuoteAmounts = balanceQuoteAmounts
        }
      },
    )
    builder.addCase(
      fetchPassThroughWalletBalances.rejected,
      (_state, action) => {
        if (action.error) captureException(action.error)
      },
    )

    builder.addCase(passThroughFunds.fulfilled, (state, action) => {
      const chainId = action.meta.arg.chainId
      state.accounts.accountsByAddress[chainId] =
        state.accounts.accountsByAddress[chainId] ?? {}

      const { address, tokens, amounts } = action.meta.arg
      const { balanceQuoteAmounts } = action.payload

      // Update balances
      const passThroughWallet = validatePassThroughWallet(
        state.accounts.accountsByAddress[chainId][address],
      )
      if (!passThroughWallet) return
      tokens.map((token, index) => {
        const amount = amounts[index]
        passThroughWallet.balances[token] =
          (passThroughWallet.balances[token] ?? ZERO) - amount
        passThroughWallet.distributions[token] =
          (passThroughWallet.distributions[token] ?? ZERO) + amount
      })

      // Update balance quote amounts
      if (balanceQuoteAmounts !== undefined)
        passThroughWallet.balanceQuoteAmounts = balanceQuoteAmounts
    })
    builder.addCase(passThroughFunds.rejected, (_state, action) => {
      if (action.error) captureException(action.error)
    })
  },
})

export const splitsActions = splitsSlice.actions

export const selectWeb3Chain = (state: RootState): SupportedChain | undefined =>
  state.splits.web3.chain
export const selectWeb3ConnectedChain = (state: RootState): Chain | undefined =>
  state.splits.web3.connectedChain
export const selectIsChainMismatch = (state: RootState): boolean =>
  !!state.splits.web3.chain &&
  !!state.splits.web3.connectedChain &&
  state.splits.web3.chain.id !== state.splits.web3.connectedChain.id
export const selectWeb3ConnectedAddress = (
  state: RootState,
): IAddress | undefined => state.splits.web3.connectedAddress
export const selectWeb3PublicClient = (
  state: RootState,
): PublicClient | undefined => state.splits.web3.publicClient
export const selectWeb3SplitsClient = (
  state: RootState,
): SplitsClient | undefined => state.splits.web3.splitsClient
export const selectWeb3WalletClient = (
  state: RootState,
): WalletClient | undefined => state.splits.web3.walletClient
export const selectIsLoadingAccount = (
  state: RootState,
  address: IAddress,
  chainId: SupportedChainId,
): boolean | undefined => {
  return state.splits.accounts.loadingByAddress[chainId]?.[address]
}
export const selectHasTooManyBalances = (
  state: RootState,
  address: IAddress,
  chainId: SupportedChainId,
) => {
  return (
    state.splits.accounts.tooManyBalancesByAddress[chainId]?.[address] ?? false
  )
}
export const selectIsLoadingAddress = (
  state: RootState,
  address: string | undefined,
): boolean | undefined => {
  if (!address) return

  return Object.values(state.splits.accounts.loadingByAddress).some(
    (chain) => chain[address],
  )
}
const selectAccountsByAddress = (state: RootState): AccountsByAddress => {
  const chainId = state.splits.web3.chain?.id
  if (!chainId) return {}

  return state.splits.accounts.accountsByAddress[chainId] ?? {}
}

export const selectSplitAddresses = createSelector(
  selectAccountsByAddress,
  (accountsByAddress) => {
    return Object.values(accountsByAddress)
      .filter((account) => isSplit(account))
      .map((account) => account.address)
  },
)

export const selectVestingModuleAddresses = createSelector(
  selectAccountsByAddress,
  (accountsByAddress) => {
    return Object.values(accountsByAddress)
      .filter((account) => account.type === 'vesting')
      .map((account) => account.address)
  },
)

export const selectWaterfallModuleAddresses = createSelector(
  selectAccountsByAddress,
  (accountsByAddress) => {
    return Object.values(accountsByAddress)
      .filter((account) => account.type === 'waterfall')
      .map((account) => account.address)
  },
)

export const selectLiquidSplitAddresses = createSelector(
  selectAccountsByAddress,
  (accountsByAddress) => {
    return Object.values(accountsByAddress)
      .filter((account) => account.type === 'liquidSplit')
      .map((account) => account.address)
  },
)

export const selectSwapperAddresses = createSelector(
  selectAccountsByAddress,
  (accountsByAddress) => {
    return Object.values(accountsByAddress)
      .filter((account) => account.type === 'swapper')
      .map((account) => account.address)
  },
)

export const selectPassThroughWalletAddresses = createSelector(
  selectAccountsByAddress,
  (accountsByAddress) => {
    return Object.values(accountsByAddress)
      .filter((account) => account.type === 'passThroughWallet')
      .map((account) => account.address)
  },
)

export const selectAccount = (
  state: RootState,
  address: IAddress,
  chainId: SupportedChainId,
): IAccountType | undefined => {
  // An account that is known only as an entry in another account's
  // relations is not loaded: whoever asks for it by address wants the
  // account itself. Lists of related contracts use selectAccounts.
  const account = state.splits.accounts.accountsByAddress[chainId]?.[address]
  return account?.isPartial ? undefined : account
}

const selectAccountsByAddressMultichain = (
  state: RootState,
): AccountDictByChain => {
  return state.splits.accounts.accountsByAddress
}

export const selectAccounts = createSelector(
  selectAccountsByAddressMultichain,
  (_: RootState, accounts: IAccount[]) => accounts,
  (accountsByAddress, accounts) => {
    return accounts.map((account) => {
      return accountsByAddress[account.chainId]?.[account.address]
    })
  },
)
export const selectAccountMultichain = createSelector(
  selectAccountsByAddressMultichain,
  selectTestnetMode,
  (_: RootState, address: IAddress) => address,
  (accountsByChain, testnetMode, address) => {
    return compact(
      Object.values(accountsByChain).flatMap((accounts) => accounts[address]),
    ).filter((account) => isTestnet(account.chainId) === testnetMode)
  },
)

export const selectAccountEvents = (
  state: RootState,
  address: IAddress,
  chainId: SupportedChainId,
): IAccountEvent[] => {
  return state.splits.accounts.accountEventsByAddress[chainId]?.[address]
}
// Account selectors
export const selectWallet = (state: RootState): IBalance =>
  state.splits.accounts.connectedAccount.wallet

export const selectRelatedAccounts = createSelector(
  selectAccountsByAddressMultichain,
  (_: RootState, accounts: IAccount[]) => accounts,
  selectAccounts,
  (accountsByChain, _, accounts) => {
    const relatedAccountAddresses: IAccount[] = []
    accounts.map((account) => {
      if (account) {
        const relatedAddresses = (account.upstreamSplits ?? [])
          .concat(account.upstreamWaterfalls ?? [])
          .concat(account.upstreamVesting ?? [])
          .concat(account.upstreamLiquidSplits ?? [])
          .concat(account.upstreamSwappers ?? [])
          .concat(account.upstreamPassThroughWallets ?? [])
          .concat(account.controllingSplits ?? [])
          .concat(account.pendingControlSplits ?? [])
          .concat(account.ownedSwappers ?? [])
          .concat(account.ownedPassThroughWallets ?? [])

        relatedAccountAddresses.push(
          ...relatedAddresses.map((address) => ({
            address,
            chainId: account.chainId,
          })),
        )
      }
    })

    return uniq(relatedAccountAddresses).map(({ address, chainId }) => {
      return accountsByChain[chainId][address]
    })
  },
)
