import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react'

import {
  compact,
  debounce,
  entries,
  groupBy,
  keyBy,
  mergeWith,
  sum,
} from 'lodash'
import { toast } from 'sonner'
import { UserRejectedRequestError } from 'viem'
import { useSwitchChain } from 'wagmi'

import { TransactionPendingMessage } from '~/components/Toast'
import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import { ZERO } from '~/constants/splits'
import { accountLookup } from '~/data'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import { useLookupENS } from '~/hooks/useENS'
import useParseTokens from '~/hooks/useParseTokens'
import { selectTestnetMode } from '~/store/settingsSlice'
import {
  fetchAccountsById,
  selectAccounts,
  selectWeb3Chain,
  selectWeb3ConnectedAddress,
  selectWeb3WalletClient,
} from '~/store/splitsSlice'
import { tokensActions } from '~/store/tokensSlice'
import {
  DistributeDirection,
  IAccount,
  IAccountType,
  IAddress,
  IBalance,
  IUser,
} from '~/types'
import { getAllChainIds, parseChainId } from '~/utils'
import {
  getAccountBalances,
  getAccountOwner,
  getLoadedAccountTokensList,
  isAccountPaused,
} from '~/utils/account'
import { addNetwork } from '~/utils/addNetwork'
import { getAddress } from '~/utils/addresses'
import { captureException } from '~/utils/errors'
import { TokenValue, addTokenValues } from '~/utils/pricing'
import {
  getTokenBalanceOwnership,
  isSplit,
  ownershipOf,
  ownershipOfLiquidSplit,
} from '~/utils/splits'
import { getUpstreamAccounts } from '~/utils/users'

export function useTransactionPending({
  txHash,
  toastId,
  toastMessage,
}: {
  txHash?: string
  toastId: string | number
  toastMessage: string
}): void {
  const chain = useAppSelector(selectWeb3Chain)

  useEffect(() => {
    if (!chain || !txHash) return
    toast.loading(
      <TransactionPendingMessage
        chain={chain}
        message={`${toastMessage}...`}
        transactionId={txHash}
      />,
      {
        id: toastId,
      },
    )
  }, [chain, txHash, toastId, toastMessage])
}

export function useTransactionError({
  error,
  toastMessage,
  toastId,
  isProcessing,
}: {
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  error: any
  toastMessage: string
  toastId: string | number
  isProcessing: boolean
}): void {
  useEffect(() => {
    if (!error || isProcessing) return
    captureException(error)
    if (
      error.cause?.name === 'UserRejectedRequestError' ||
      error.cause?.details === 'User canceled request.'
    ) {
      // JSX instead of string to prevent info icon
      toast.info(
        <div className="text-black dark:text-white">Transaction rejected</div>,
        {
          id: toastId,
        },
      )
    } else if (
      (error.shortMessage as string)?.includes('Return amount is not enough')
    ) {
      toast.error(
        `Trade price impact is too high, please adjust slippage or try again later`,
        {
          id: toastId,
        },
      )
    } else if (
      (error.cause?.reason as string)?.includes('Pop up window failed to open')
    ) {
      toast.error(
        `Pop up window failed to open, please enable pop ups for this website`,
        {
          id: toastId,
        },
      )
    } else {
      // if this breaks, try https://github.com/authereum/eth-revert-reason
      // or e.error?.message ? try testnet, might be hardhat issue
      toast.error(
        `Error ${toastMessage.toLowerCase()}: ${
          error.data?.message ?? error.message
        }`,
        {
          id: toastId,
        },
      )
    }
  }, [error, isProcessing, toastMessage, toastId])
}

export function useSearchAddress(): {
  searchAddress: (
    searchText: string,
    chainId?: SupportedChainId,
  ) => Promise<{
    address: IAddress | undefined
  }>
  isLoading: boolean
} {
  const [isLoading, setIsLoading] = useState(false)
  const lookupENS = useLookupENS()

  const searchAddress = useCallback(
    async (searchText: string, chainId?: SupportedChainId) => {
      let address

      try {
        address = getAddress(searchText)
      } catch {
        if (!address) {
          setIsLoading(true)
          address = await lookupENS(searchText, chainId)
          setIsLoading(false)
        }
      }

      return {
        address,
      }
    },
    [lookupENS],
  )

  return {
    searchAddress,
    isLoading,
  }
}

export function useAllChainIds(): SupportedChainId[] {
  const testnetMode = useAppSelector(selectTestnetMode)

  return useMemo(() => getAllChainIds(testnetMode ?? false), [testnetMode])
}

export type SearchResult = {
  address: IAddress
  type: IAccountType['type']
  chainId: SupportedChainId
}

const CHECK_EXACT_MATCH_TIMEOUT = 250

export function useInstantSearch(query: string): {
  results: SearchResult[]
  isLoading: boolean
} {
  const { searchAddress } = useSearchAddress()

  // Need to custom handle loading state due to debounce functions
  const [isLoading, setIsLoadingExactMatch] = useState(false)

  // Track latest query to make sure we're only setting latest results (i.e. if
  // a previous request is slow to complete, make sure we ignore it and do not
  // overwrite the correct results)
  const latestQueryRef = useRef(query)
  useEffect(() => {
    latestQueryRef.current = query
  }, [query])

  const [exactMatch, setExactMatch] = useState<SearchResult[]>([])

  const chainIds = useAllChainIds()
  const trimmedQuery = query.trim()

  // eslint-disable-next-line react-hooks/exhaustive-deps
  const checkExactMatch = useCallback(
    debounce(async (query: string) => {
      if (!query) {
        setIsLoadingExactMatch(false)
        setExactMatch([])
        return
      }

      const result = await searchAddress(query)
      if (result.address) {
        const accountData = await accountLookup(result.address, chainIds)
        if (accountData) {
          if (query === latestQueryRef.current) {
            const results = accountData.chainIds.map((chainId) => ({
              address: accountData.address,
              type: accountData.type,
              chainId: parseChainId(chainId),
            }))
            setIsLoadingExactMatch(false)
            setExactMatch(results)
            return
          }
        }
      }

      if (query === latestQueryRef.current) {
        // If no match and it's still the latest query, clear out results
        setExactMatch([])
        setIsLoadingExactMatch(false)
      }
    }, CHECK_EXACT_MATCH_TIMEOUT),
    [searchAddress, setExactMatch, accountLookup],
  )

  useEffect(() => {
    if (trimmedQuery !== '') setIsLoadingExactMatch(true)
    checkExactMatch(trimmedQuery)
  }, [trimmedQuery, checkExactMatch])

  return {
    results: exactMatch,
    isLoading,
  }
}

export function useSwitchConnectedNetwork(): (
  chainId: SupportedChainId | undefined,
  onSuccess?: () => void,
) => Promise<void> {
  const { switchChainAsync } = useSwitchChain()
  const walletClient = useAppSelector(selectWeb3WalletClient)

  const switchNetwork = useCallback(
    async (value: SupportedChainId | undefined, onSuccess?: () => void) => {
      if (!value) return

      if (walletClient && switchChainAsync) {
        try {
          await switchChainAsync({ chainId: value })
        } catch (error) {
          // 4902 is the error code for attempting to switch to an unrecognized chainId
          if (error.code === 4902 && value !== undefined) {
            const info = CHAIN_INFO[value]

            // metamask (only known implementer) automatically switches after a network is added
            // the second call is done here because that behavior is not a part of the spec and cannot be relied upon in the future
            // metamask's behavior when switching to the current network is just to return null (a no-op)
            await addNetwork({ walletClient, chainId: value, info })
            await switchNetwork(value)
          } else {
            toast.error(`Error switching network: ${error.message}`)
            if (error instanceof UserRejectedRequestError) {
              return
            }
            throw error
          }
        }

        if (onSuccess) onSuccess()
      }
    },
    [walletClient, switchChainAsync],
  )

  return switchNetwork
}

export function useConnectedAccounts(): IAccount[] {
  const allChainIds = useAllChainIds()
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  return connectedAddress
    ? allChainIds.map((chainId) => ({
        chainId,
        address: connectedAddress,
      }))
    : []
}

// Reads the connected wallet's own files on every chain. For what shows
// the wallet across chains: the balances and activity of the home page, the
// withdraw dialog, the state of the wallet's withdraw settings. Every other
// page reads the file of its own chain only.
export function useLoadConnectedAccounts(isAsked = true): void {
  const appDispatch = useAppDispatch()
  const accounts = useConnectedAccounts()
  const key = accounts
    .map(({ chainId, address }) => `${chainId}:${address}`)
    .join(',')
  useEffect(() => {
    if (!isAsked || accounts.length === 0) return
    appDispatch(fetchAccountsById({ accounts, allowMissing: true }))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [isAsked, key, appDispatch])
}

export function useDashboardAccounts(chainId?: SupportedChainId): IAccount[] {
  const allChainIds = useAllChainIds()

  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const connectedAccounts = connectedAddress
    ? allChainIds.map((chainId) => ({
        chainId,
        address: connectedAddress,
      }))
    : []

  return chainId
    ? connectedAccounts.filter((account) => account.chainId === chainId)
    : connectedAccounts
}

export function useWatchedBalances(): {
  balances: { [chainId: number]: number }
  // The same per chain, with how many of the tokens have a price.
  summaries: { [chainId: number]: TokenValue }
} {
  const { parseTokensToCurrency } = useParseTokens()

  const dashboardAccounts = useDashboardAccounts()
  const accounts = useAppSelector((state) =>
    selectAccounts(state, dashboardAccounts),
  )

  const { userBalances } = useUpstreamBalances({
    users: accounts,
  })

  const balances = compact(accounts).reduce(
    (acc, account) => {
      const balanceValue = parseTokensToCurrency(
        getAccountBalances(account),
        account.chainId,
      )

      const upstreamValue = sum(
        userBalances
          .filter(
            (userBalance) =>
              userBalance.account?.address === account.address &&
              userBalance.account?.chainId === account.chainId,
          )
          .map((userBalance) => userBalance.value),
      )

      acc[account.chainId] = acc[account.chainId] ?? 0
      acc[account.chainId] += balanceValue
      acc[account.chainId] += upstreamValue

      return acc
    },
    {} as { [chainId: number]: number },
  )

  const summaries = compact(accounts).reduce(
    (acc, account) => {
      acc[account.chainId] = addTokenValues(
        acc[account.chainId] ?? { value: 0, priced: 0, unpriced: 0 },
        parseTokensToCurrency.summary(
          getAccountBalances(account),
          account.chainId,
        ),
        ...userBalances
          .filter(
            (userBalance) =>
              userBalance.account?.address === account.address &&
              userBalance.account?.chainId === account.chainId,
          )
          .flatMap((userBalance) =>
            userBalance.accountBalances.map(({ balance }) =>
              parseTokensToCurrency.summary(balance, account.chainId),
            ),
          ),
      )
      return acc
    },
    {} as { [chainId: number]: TokenValue },
  )

  return {
    balances,
    summaries,
  }
}

export function useUpstreamBalances({ users }: { users: IAccountType[] }): {
  userBalances: {
    account?: IAccountType
    accountBalances: {
      address: string
      balance: IBalance
      value: number
      percentEarning: number | undefined
      type: string
      direction: DistributeDirection
      owner: string | undefined
      paused: boolean
    }[]
    value: number
  }[]
  totalValue: number
  // The total with how many of its tokens have a price.
  totalSummary: TokenValue
} {
  const { parseTokensToCurrency } = useParseTokens()
  const memoizedUpstreamAccounts = useMemo(
    () => users.flatMap((user) => getUpstreamAccounts(user)),
    [users],
  )
  const upstreamAccounts = useAppSelector((state) =>
    selectAccounts(state, memoizedUpstreamAccounts),
  )
  const upstreamAccountsDict = keyBy(upstreamAccounts, 'address')

  const upstreamBalances = users.map((user) => {
    const accountBalances = getUpstreamAccounts(user).map((upstreamAccount) => {
      const account = upstreamAccountsDict[upstreamAccount.address]
      if (account.type === 'user')
        throw new Error('user cannot be upstream account')

      const isSplitAccount = isSplit(account)
      const isLiquidSplit = account.type === 'liquidSplit'
      const direction = isSplitAccount
        ? account.distributeDirection
        : DistributeDirection.Pull

      const balance = Object.keys(account.balances).reduce((acc, token) => {
        const walletBalance =
          isSplitAccount || isLiquidSplit
            ? getTokenBalanceOwnership(user.address, account, token)
            : ZERO
        acc[token] = walletBalance

        return acc
      }, {} as IBalance)

      const ownership = isSplitAccount
        ? ownershipOf(user.address, account)
        : isLiquidSplit
          ? ownershipOfLiquidSplit(user.address, account)
          : undefined

      const value = parseTokensToCurrency(balance, user.chainId)
      const type = account.type
      return {
        address: account.address,
        balance,
        percentEarning:
          isSplitAccount || isLiquidSplit
            ? ownership! / account.totalOwnership
            : undefined,
        value,
        type,
        direction,
        owner: getAccountOwner(account),
        paused: isAccountPaused(account),
      }
    })

    const value = accountBalances.reduce((acc, { value }) => acc + value, 0)
    return { account: user, accountBalances, value }
  })

  const totalValue = upstreamBalances.reduce((acc, { value }) => acc + value, 0)
  const totalSummary = addTokenValues(
    ...upstreamBalances.flatMap(({ account, accountBalances }) =>
      account
        ? accountBalances.map(({ balance }) =>
            parseTokensToCurrency.summary(balance, account.chainId),
          )
        : [],
    ),
  )
  return { userBalances: upstreamBalances, totalValue, totalSummary }
}

export function useWatchedEarnings(): {
  protocolBalance: TokenValue
  warehouseEarningsDict: IBalance
  warehouseEarningsValue: number
  splitmainEarningsDict: IBalance
  splitmainEarningsValue: number
  upstreamValue: number
  upstreamBalances: {
    account?: IAccountType
    accountBalances: {
      address: string
      balance: IBalance
      value: number
      percentEarning: number | undefined
      type: string
    }[]
    value: number
  }[]
} {
  const { parseTokensToCurrency } = useParseTokens()
  const allAccounts = useDashboardAccounts()
  const watchedAccounts = useAppSelector((state) =>
    selectAccounts(state, allAccounts),
  ) as IUser[]

  // Fetch all tokens for watched accounts
  const appDispatch = useAppDispatch()
  useEffect(() => {
    entries(groupBy(compact(watchedAccounts), 'chainId')).forEach(
      ([chainId, accounts]) => {
        const tokenSet = new Set<string>(
          accounts.flatMap((account) => getLoadedAccountTokensList(account)),
        )
        appDispatch(
          tokensActions.addPricingCall({
            chainId: parseInt(chainId) as SupportedChainId,
            tokens: Array.from(tokenSet),
          }),
        )
      },
    )
  }, [appDispatch, watchedAccounts])

  const { totalValue, userBalances } = useUpstreamBalances({
    users: watchedAccounts,
  })

  const watchedAccountEarnings = compact(
    watchedAccounts.map((account) => {
      const user = account
      if (!user) return

      return {
        chainId: user.chainId,
        splitmainEarnings: user.splitmainBalances,
        warehouseEarnings: user.warehouseBalances,
      }
    }),
  )

  const splitmainEarningsDict = mergeWith(
    {},
    ...watchedAccountEarnings.map(({ splitmainEarnings }) => splitmainEarnings),
    (o: bigint, s: bigint) => (o ?? ZERO) + s,
  )

  const warehouseEarningsDict = mergeWith(
    {},
    ...watchedAccountEarnings.map(({ warehouseEarnings }) => warehouseEarnings),
    (o: bigint, s: bigint) => (o ?? ZERO) + s,
  )

  const warehouseEarningsValue = sum(
    watchedAccountEarnings.map(({ chainId, warehouseEarnings }) =>
      parseTokensToCurrency(warehouseEarnings, chainId),
    ),
  )

  const splitmainEarningsValue = sum(
    watchedAccountEarnings.map(({ chainId, splitmainEarnings }) =>
      parseTokensToCurrency(splitmainEarnings, chainId),
    ),
  )

  // Everything above as one total that knows how many of its tokens have a
  // price: balances held in the protocol, and the shares of upstream
  // balances.
  const protocolBalance = addTokenValues(
    ...watchedAccountEarnings.flatMap(
      ({ chainId, splitmainEarnings, warehouseEarnings }) => [
        parseTokensToCurrency.summary(splitmainEarnings, chainId),
        parseTokensToCurrency.summary(warehouseEarnings, chainId),
      ],
    ),
    ...userBalances.flatMap(({ account, accountBalances }) =>
      account
        ? accountBalances.map(({ balance }) =>
            parseTokensToCurrency.summary(balance, account.chainId),
          )
        : [],
    ),
  )

  return {
    warehouseEarningsDict,
    warehouseEarningsValue,
    splitmainEarningsDict,
    splitmainEarningsValue,
    upstreamValue: totalValue,
    upstreamBalances: userBalances,
    protocolBalance,
  }
}

// Which balances the lists of balances show, kept in the browser for all
// pages: those worth less than a cent, and those of tokens without a
// price. Neither by default.
export const BALANCE_FILTER_ZERO = 'balance-zero'
export const BALANCE_FILTER_UNPRICED = 'balance-unpriced'

// The choice has one home for the whole page, so that every list follows
// a change at once: it is kept here, written to the browser's storage, and
// read from there once.
const BALANCE_FILTERS_KEY = 'splits.balanceFilters'
const NO_FILTERS: string[] = []
let balanceFilters: string[] | undefined
const balanceFilterListeners = new Set<() => void>()

const readBalanceFilters = (): string[] => {
  if (balanceFilters) return balanceFilters
  try {
    const stored = JSON.parse(
      window.localStorage.getItem(BALANCE_FILTERS_KEY) ?? '[]',
    )
    balanceFilters = Array.isArray(stored) ? stored.map(String) : NO_FILTERS
  } catch {
    balanceFilters = NO_FILTERS
  }
  return balanceFilters
}

const writeBalanceFilters = (filters: string[]): void => {
  balanceFilters = filters
  try {
    window.localStorage.setItem(BALANCE_FILTERS_KEY, JSON.stringify(filters))
  } catch {
    // The choice then lasts for this visit.
  }
  balanceFilterListeners.forEach((listener) => listener())
}

const subscribeBalanceFilters = (listener: () => void): (() => void) => {
  balanceFilterListeners.add(listener)
  return () => {
    balanceFilterListeners.delete(listener)
  }
}

export function useBalanceFilters(): {
  selected: string[]
  setSelected: (filters: string[]) => void
  showZero: boolean
  showUnpriced: boolean
} {
  // The stored choice is read once the page is in the browser.
  const [selected, setShown] = useState<string[]>(NO_FILTERS)
  useEffect(() => {
    const follow = () => setShown(readBalanceFilters())
    follow()
    return subscribeBalanceFilters(follow)
  }, [])
  return {
    selected,
    setSelected: writeBalanceFilters,
    showZero: selected.includes(BALANCE_FILTER_ZERO),
    showUnpriced: selected.includes(BALANCE_FILTER_UNPRICED),
  }
}
