import React, { useCallback, useMemo, useState } from 'react'

import { compact, entries, keyBy, map, sortBy, uniq, zipObject } from 'lodash'
import { Check, Minus } from 'lucide-react'

import ChainLogo from '~/components/ChainLogo'
import List from '~/components/List'
import SnapshotNotice from '~/components/SnapshotNotice'
import { TokenWithoutMetadata } from '~/components/TokenLogo'
import {
  Dialog,
  DialogTrigger,
  SplitsDialogContent,
} from '~/components/ui/dialog'
import { WithdrawProtectionStatus } from '~/components/wallet/WithdrawProtection'
import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import { MIN_TOKEN_BALANCE } from '~/constants/splits'
import { useAppSelector } from '~/hooks/redux'
import { useDisplayName, useDisplayNames } from '~/hooks/useENS'
import useParseTokens from '~/hooks/useParseTokens'
import { useMultiTokenMetadata, useTokenMetadata } from '~/hooks/useTokens'
import { useUpstreamSplitSettings } from '~/hooks/useUpstreamSplitSettings'
import { useWithdrawBalances } from '~/hooks/useWithdrawBalances'
import {
  CONTRACT_WALLET_LIMIT,
  useIsContractWalletLimited,
} from '~/hooks/useWithdrawConfig'
import {
  useDashboardAccounts,
  useUpstreamBalances,
  useWatchedBalances,
  useWatchedEarnings,
} from '~/hooks/utils'
import {
  selectAccounts,
  selectWeb3ConnectedAddress,
  selectWeb3ConnectedChain,
} from '~/store/splitsSlice'
import {
  BalanceType,
  DistributeDirection,
  IAccountType,
  IBalance,
  IUser,
  UserBalance,
} from '~/types'
import { customStringify, parseChainId } from '~/utils'
import { checkForBalance } from '~/utils/account'
import { displayBigNumber } from '~/utils/display'
import { NO_PRICE, displayUsdTotal, unpricedNote } from '~/utils/pricing'
import { SelectAllRow, selectAllOf } from '~/utils/selectAll'
import { isSplitV2Type } from '~/utils/splits'
import { cn } from '~/utils/tailwind-utils'
import { shouldDisplayTokenInBalances } from '~/utils/tokens'
import { getUpstreamAccounts } from '~/utils/users'

const WithdrawBalancesDialog = ({ isLoading }: { isLoading: boolean }) => {
  const [selectedChainId, setSelectedChainId] =
    useState<WithdrawBalancesDialogContentState>()

  const {
    splitmainEarningsDict,
    upstreamBalances,
    warehouseEarningsDict,
    protocolBalance,
  } = useWatchedEarnings()

  const hasUpstreamBalance = upstreamBalances.some(({ accountBalances }) =>
    accountBalances.some(({ balance }) => checkForBalance(balance)),
  )

  const hasBalance =
    checkForBalance(splitmainEarningsDict) ||
    checkForBalance(warehouseEarningsDict)

  return (
    <Dialog onOpenChange={() => setSelectedChainId(undefined)}>
      <DialogTrigger
        disabled={isLoading}
        className={cn('text-left', { 'cursor-wait': isLoading })}
      >
        <div className="flex flex-col space-y-3 rounded-xl border border-gray-200 bg-white p-4 transition hover:bg-gray-50 dark:border-gray-800 dark:bg-white/5 dark:hover:bg-white/10">
          <div className="text-sm font-medium">Protocol Balance</div>
          {isLoading ? (
            <div className="h-10 w-32 animate-pulse rounded-md bg-black/5 dark:bg-white/5" />
          ) : (
            <>
              {/* The USD value where tokens have a price; otherwise, and
                  without a price feed, the number of tokens. Never empty. */}
              <div className="text-4xl font-semibold">
                {protocolBalance.priced > 0
                  ? displayUsdTotal({ ...protocolBalance, unpriced: 0 })
                  : `${protocolBalance.unpriced} ${
                      protocolBalance.unpriced === 1 ? 'token' : 'tokens'
                    }`}
              </div>
              {protocolBalance.priced > 0 && protocolBalance.unpriced > 0 && (
                <div className="text-sm text-gray-500 dark:text-gray-400">
                  {unpricedNote(protocolBalance)}
                </div>
              )}
            </>
          )}
          <div className="text-sm text-gray-500 dark:text-gray-400">
            {hasBalance || hasUpstreamBalance
              ? 'Available to withdraw →'
              : 'No balances to withdraw'}
          </div>
        </div>
      </DialogTrigger>
      <WithdrawBalancesDialogContent
        chainId={selectedChainId}
        setChainId={setSelectedChainId}
      />
    </Dialog>
  )
}

type WithdrawBalancesDialogContentState = SupportedChainId | undefined

const WithdrawBalancesDialogContent = ({
  chainId,
  setChainId,
}: {
  chainId: WithdrawBalancesDialogContentState
  setChainId: (chainId: WithdrawBalancesDialogContentState) => void
}) => {
  const dashboardAccounts = useDashboardAccounts(chainId)
  const accounts = useAppSelector((state) =>
    selectAccounts(state, dashboardAccounts),
  )

  const connectedChain = useAppSelector(selectWeb3ConnectedChain)
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const isChainMismatch = connectedChain?.id !== chainId

  const {
    withdrawBalances,
    isProcessing,
    gasEstimate,
    hasWithdraws,
    isBatchedWarehouseWithdraw,
    selectedUpstreamAccountBalances,
    selectedUpstreamAccountBalancesV2Pull,
    selectedUpstreamAccountBalancesV2Push,
    selectedUserBalances,
    selectedWarehouseUserBalances,
    addWithdraw,
    addWarehouseWithdraw,
    addPendingBalance,
  } = useWithdrawBalances(chainId)

  const { balances, summaries } = useWatchedBalances()

  const onSubmit = useCallback(async () => {
    withdrawBalances(() => {})
  }, [withdrawBalances])

  const isContractWalletLimited = useIsContractWalletLimited(
    chainId,
    isBatchedWarehouseWithdraw,
  )
  const isWithdrawDisabled =
    isChainMismatch ||
    !hasWithdraws ||
    !gasEstimate ||
    isProcessing ||
    isContractWalletLimited

  if (!chainId) {
    return (
      <SplitsDialogContent id="withdrawBalancesNetworks" title="Withdraw">
        <>
          <div>Select a network to withdraw from</div>
          <List
            header="Networks"
            items={entries(balances).map(([chainId, balance]) => ({
              content: (
                <ChainLogo
                  withLabel
                  chainId={parseChainId(chainId) as SupportedChainId}
                />
              ),
              meta: displayUsdTotal(
                summaries[parseChainId(chainId)] ?? {
                  value: balance,
                  priced: 0,
                  unpriced: 0,
                },
              ),
              onClick: () => setChainId(parseChainId(chainId)),
            }))}
          />
        </>
      </SplitsDialogContent>
    )
  }

  return (
    <SplitsDialogContent
      id="withdrawBalances"
      onBack={() => setChainId(undefined)}
      title={`Withdraw on ${CHAIN_INFO[chainId].label}`}
      transactionButton={{
        text: 'Withdraw',
        onClick: onSubmit,
        size: 'sm',
        isDisabled: isWithdrawDisabled,
        isLoading: isProcessing,
        gasEstimate,
        chainId,
      }}
    >
      <>
        <SnapshotNotice chainId={chainId} compact />
        {connectedAddress && (
          <WithdrawProtectionStatus
            address={connectedAddress}
            chainIds={[chainId]}
          />
        )}
        {isContractWalletLimited && (
          <div className="text-xs/5 text-red-500 dark:text-red-400">
            {CONTRACT_WALLET_LIMIT}
          </div>
        )}
        {compact(accounts).map(
          // TODO: filter out accounts with no balances
          (account, index) => (
            <WithdrawBalancesAccount
              key={`watched-account-${index}`}
              account={account}
              selectedBalances={selectedUserBalances[account.address] ?? {}}
              selectedWarehouseBalances={
                selectedWarehouseUserBalances[account.address] ?? {}
              }
              isActionProcessing={isProcessing}
              onSelectBalance={(address, token, type) => {
                if (type === BalanceType.Main) addWithdraw(address, token)
                else if (type === BalanceType.Warehouse)
                  addWarehouseWithdraw(address, token)
                else {
                  addWithdraw(address, token)
                  addWarehouseWithdraw(address, token)
                }
              }}
              selectedUpstreamAccountBalances={
                selectedUpstreamAccountBalances[account.address] ?? {}
              }
              selectedUpstreamAccountBalancesV2Pull={
                selectedUpstreamAccountBalancesV2Pull[account.address] ?? {}
              }
              selectedUpstreamAccountBalancesV2Push={
                selectedUpstreamAccountBalancesV2Push[account.address] ?? {}
              }
              onSelectUpstreamAccountBalance={(
                type,
                upstreamAddress,
                token,
                distributeDirection,
              ) => {
                addPendingBalance(
                  account.address,
                  upstreamAddress,
                  type,
                  token,
                  distributeDirection,
                )
              }}
            />
          ),
        )}
      </>
    </SplitsDialogContent>
  )
}

const TokenBalance = ({
  token,
  amount,
  chainId,
}: {
  token: string
  amount: bigint
  chainId: SupportedChainId
}): JSX.Element => {
  const tokenMetadata = useTokenMetadata(token, chainId)
  return (
    <div className="flex items-center">
      {displayBigNumber({ amount, tokenDecimals: tokenMetadata?.decimals })}{' '}
      {tokenMetadata?.symbol}
    </div>
  )
}

const CheckCircle = ({
  isSelected,
  isPartial = false,
}: {
  isSelected: boolean
  // For the box of "Select all": some of its rows are ticked.
  isPartial?: boolean
}) => {
  return (
    <div className="px-0.5">
      {isPartial ? (
        <Minus
          className="h-4 w-4 rounded bg-blue-500 p-0.5 text-white"
          strokeWidth={3}
        />
      ) : isSelected ? (
        <Check
          className="h-4 w-4 rounded bg-blue-500 p-0.5 text-white"
          strokeWidth={3}
        />
      ) : (
        <div className="h-4 w-4 rounded border-2 border-gray-300 transition group-hover:border-black dark:border-gray-500 group-hover:dark:border-white" />
      )}
    </div>
  )
}

const DisplayBalance = ({
  balance,
  chainId,
}: {
  balance: IBalance
  chainId: SupportedChainId
}): JSX.Element => {
  const { parseTokensToCurrency, hasPrice } = useParseTokens()
  // A row of one token says that the token has no price; a count is for
  // totals.
  const tokens = Object.keys(balance)
  if (tokens.length === 1 && !hasPrice(tokens[0], chainId))
    return <div className="text-gray-500 dark:text-gray-400">{NO_PRICE}</div>
  return (
    <div>
      {displayUsdTotal(parseTokensToCurrency.summary(balance, chainId))}
    </div>
  )
}

const WithdrawBalancesAccount = ({
  account,
  selectedBalances,
  selectedWarehouseBalances,
  onSelectBalance,
  selectedUpstreamAccountBalances,
  selectedUpstreamAccountBalancesV2Pull,
  selectedUpstreamAccountBalancesV2Push,
  onSelectUpstreamAccountBalance,
  isActionProcessing,
}: {
  account: IAccountType
  selectedBalances: { [token: string]: boolean }
  selectedWarehouseBalances: { [token: string]: boolean }
  onSelectBalance: (address: string, token: string, type: BalanceType) => void
  selectedUpstreamAccountBalances: {
    [address: string]: { tokens: { [token: string]: boolean } }
  }
  selectedUpstreamAccountBalancesV2Pull: {
    [address: string]: { tokens: { [token: string]: boolean } }
  }
  selectedUpstreamAccountBalancesV2Push: {
    [address: string]: { tokens: { [token: string]: boolean } }
  }
  onSelectUpstreamAccountBalance: (
    type: string,
    upstreamAddress: string,
    token: string,
    distributeDirection: DistributeDirection,
  ) => void
  isActionProcessing: boolean
}): JSX.Element => {
  const user = account as IUser
  const chainId = account.chainId
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  const { userBalances } = useUpstreamBalances({ users: [user] })

  // Only a split of the second protocol version can be paused. Whether one
  // is, and whose it is, is read from the split's own file; until then its
  // balance cannot be chosen.
  const pausable = useMemo(
    () =>
      userBalances[0].accountBalances
        .filter(
          ({ balance, type }) =>
            isSplitV2Type(type) && checkForBalance(balance),
        )
        .map(({ address }) => address),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [customStringify(userBalances[0].accountBalances)],
  )
  const knownSplits = useUpstreamSplitSettings(chainId, pausable)

  const upstreamBalances = userBalances[0].accountBalances
    .filter(({ balance }) => checkForBalance(balance))
    .flatMap(
      ({
        balance: upstreamBalance,
        address,
        percentEarning,
        type,
        direction,
        owner,
        paused,
      }) => {
        return Object.entries(upstreamBalance)
          .filter(([, amount]) => amount > MIN_TOKEN_BALANCE)
          .map(([token, amount]) => {
            return {
              amount,
              token,
              percentEarning,
              type,
              address,
              direction,
              paused: owner !== connectedAddress && paused,
              isUnknown: isSplitV2Type(type) && !knownSplits.has(address),
            }
          })
      },
    )

  const upstreamAccounts = getUpstreamAccounts(user)
  const upstreamAccountDisplayNames = useDisplayNames(upstreamAccounts)
  const upstreamAccountDisplayNamesDict = zipObject(
    map(upstreamAccounts, 'address'),
    map(upstreamAccounts, (_, index) => upstreamAccountDisplayNames[index]),
  )

  const { parseTokenToCurrency } = useParseTokens()

  const balances: UserBalance = {}
  Object.keys(user.splitmainBalances)
    .filter((token) => user.splitmainBalances[token] > MIN_TOKEN_BALANCE)
    .reduce((acc: UserBalance, token): UserBalance => {
      acc[token] = {
        token,
        amount: user.splitmainBalances[token],
        type: BalanceType.Main,
      }
      return acc
    }, balances)

  Object.keys(account.warehouseBalances)
    .filter((token) => account.warehouseBalances[token] > MIN_TOKEN_BALANCE)
    .reduce((acc: UserBalance, token): UserBalance => {
      if (token in acc) {
        acc[token].amount += account.warehouseBalances[token]
        acc[token].type = BalanceType.Both
      } else {
        acc[token] = {
          token,
          amount: account.warehouseBalances[token],
          type: BalanceType.Warehouse,
        }
      }
      return acc
    }, balances)

  const allBalanceTokens = uniq(
    map([...Object.values(balances), ...upstreamBalances], 'token'),
  )
  const allTokenMetadata = useMultiTokenMetadata(allBalanceTokens, chainId)
  const tokenMetadata = keyBy(allTokenMetadata, 'address')

  const balanceListItems = sortBy(balances, ({ token, amount }) => {
    return -parseTokenToCurrency(token, amount, chainId)
  })
    .filter(({ token }) =>
      shouldDisplayTokenInBalances(token, chainId, tokenMetadata[token]),
    )
    .map(({ token, amount, type }, index) => {
      const upstreamSelected = Object.values(selectedUpstreamAccountBalances)
        .concat(Object.values(selectedUpstreamAccountBalancesV2Pull))
        .some((b) => b.tokens[token])

      const isSelected =
        selectedBalances[token] ||
        selectedWarehouseBalances[token] ||
        upstreamSelected
      return {
        id: `selectable-list-item-${index}`,
        content: (
          <TokenBalance token={token} amount={amount} chainId={chainId} />
        ),
        image: (
          <TokenWithoutMetadata token={token} size={20} chainId={chainId} />
        ),
        onClick: () => onSelectBalance(user.address, token, type),
        actionIcon: <CheckCircle isSelected={isSelected} />,
        isDisabled: upstreamSelected,
        isProcessing: isActionProcessing,
        meta: (
          <DisplayBalance balance={{ [token]: amount }} chainId={chainId} />
        ),
        tooltip: upstreamSelected ? 'Pending balance selected' : '',
        // For "Select all": the balance counts by its own tick, also while
        // a tick on the same token waiting in a split greys its row out.
        selectAll: {
          isSelected: !!(
            selectedBalances[token] || selectedWarehouseBalances[token]
          ),
          isSelectable: true,
          toggle: () => onSelectBalance(user.address, token, type),
        },
      }
    })

  const upstreamBalanceListItems = sortBy(
    upstreamBalances,
    ({ token, amount }) => {
      return -parseTokenToCurrency(token, amount, chainId)
    },
  )
    .filter(({ token }) =>
      shouldDisplayTokenInBalances(token, chainId, tokenMetadata[token]),
    )
    .map(
      (
        { token, amount, type, address, direction, paused, isUnknown },
        index,
      ) => {
        const upstreamSelected =
          selectedUpstreamAccountBalances[address]?.tokens[token] ||
          selectedUpstreamAccountBalancesV2Push[address]?.tokens[token] ||
          selectedUpstreamAccountBalancesV2Pull[address]?.tokens[token]

        return {
          id: `selectable-list-item-${address}-${token}-${index}`,
          content: (
            <TokenBalance token={token} amount={amount} chainId={chainId} />
          ),
          image: (
            <TokenWithoutMetadata token={token} size={20} chainId={chainId} />
          ),
          onClick: () =>
            onSelectUpstreamAccountBalance(type, address, token, direction),
          actionIcon: <CheckCircle isSelected={upstreamSelected} />,
          subtitle: upstreamAccountDisplayNamesDict[address],
          meta: (
            <DisplayBalance balance={{ [token]: amount }} chainId={chainId} />
          ),
          isProcessing: isActionProcessing,
          isDisabled: paused || isUnknown,
          tooltip: paused ? 'Upstream Split is paused' : undefined,
          selectAll: {
            isSelected: !!upstreamSelected,
            isSelectable: !paused && !isUnknown,
            toggle: () =>
              onSelectUpstreamAccountBalance(type, address, token, direction),
          },
        }
      },
    )

  // The row at the head of a group that ticks all of the group's rows: one
  // for the account's own balances and one for those waiting in splits, so
  // that one click never reaches across the two.
  const selectAllItem = (
    group: string,
    items: { selectAll: SelectAllRow & { toggle: () => void } }[],
    subtitle?: string,
  ) => {
    const { isOffered, state, toToggle } = selectAllOf(
      items.map((item) => item.selectAll),
    )
    if (!isOffered) return []
    const toggle = () =>
      toToggle.forEach((position) => items[position].selectAll.toggle())
    return [
      {
        id: `select-all-${group}`,
        content: (
          <span
            role="checkbox"
            tabIndex={0}
            aria-checked={
              state === 'all' ? true : state === 'some' ? 'mixed' : false
            }
            className="focus:outline-none focus-visible:underline"
            onKeyDown={(event) => {
              if (event.key !== ' ' && event.key !== 'Enter') return
              event.preventDefault()
              if (!isActionProcessing) toggle()
            }}
          >
            Select all
          </span>
        ),
        subtitle,
        onClick: toggle,
        actionIcon: (
          <CheckCircle
            isSelected={state === 'all'}
            isPartial={state === 'some'}
          />
        ),
        isProcessing: isActionProcessing,
      },
    ]
  }

  return (
    <List
      header={useDisplayName(account.address)}
      items={[
        ...selectAllItem('own', balanceListItems),
        ...balanceListItems,
        ...selectAllItem(
          'splits',
          upstreamBalanceListItems,
          'waiting in splits',
        ),
        ...upstreamBalanceListItems,
      ]}
      emptyListText="No balances to withdraw"
    />
  )
}

export default WithdrawBalancesDialog
