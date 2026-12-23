import React, { useMemo, useState } from 'react'

import { Dictionary, sortBy } from 'lodash'

import List from '~/components/List'
import { ChildSegment } from '~/components/Segment'
import SelectAll from '~/components/SelectAll'
import { SelectableListItem } from '~/components/SelectableList'
import SplitsAvatar from '~/components/SplitsAvatar'
import {
  AccountDialogContent,
  AccountDialogState,
  AccountListItem,
} from '~/components/wallet/AccountDialog'
import WithdrawBalancesDialog from '~/components/wallet/WithdrawBalancesDialog'
import { WithdrawProtectionStatus } from '~/components/wallet/WithdrawProtection'
import { MIN_TOKEN_BALANCE } from '~/constants/splits'
import { useAppSelector } from '~/hooks/redux'
import { useDisplayName, useDisplayNames } from '~/hooks/useENS'
import useParseTokens from '~/hooks/useParseTokens'
import { useAreTokensDisplayed } from '~/hooks/useTokens'
import { useUpstreamSplitSettings } from '~/hooks/useUpstreamSplitSettings'
import { useUpstreamBalances } from '~/hooks/utils'
import { selectWeb3ConnectedAddress } from '~/store/splitsSlice'
import {
  BalanceType,
  DistributeDirection,
  IAccountType,
  IUser,
  UserBalance,
} from '~/types'
import { checkForBalance } from '~/utils/account'
import { displayPercentage } from '~/utils/display'
import { addTokenValues, displayUsdTotal } from '~/utils/pricing'
import { isSplitV2Type } from '~/utils/splits'
import { cn } from '~/utils/tailwind-utils'
import { getUpstreamAccounts } from '~/utils/users'

// Lists the connected wallet. The hosted Explorer also listed wallets a
// signed-in user chose to watch; that needed the Splits backend.
const ConnectedWalletList = (): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  const [isDialogOpen, setIsDialogOpen] = useState(false)
  const [dialogState, setDialogState] = useState<AccountDialogState>()

  return (
    <List
      emptyListText="No wallet connected"
      items={
        connectedAddress
          ? [
              {
                content: (
                  <AccountListItem isConnected address={connectedAddress} />
                ),
                image: (
                  <SplitsAvatar
                    size={20}
                    address={connectedAddress}
                    className="flex-shrink-0"
                  />
                ),
                onClick: () => setIsDialogOpen(true),
                dialog: {
                  content: (
                    <AccountDialogContent
                      state={dialogState}
                      setState={setDialogState}
                      address={connectedAddress}
                    />
                  ),
                  open: isDialogOpen,
                  onOpenChange: (open: boolean) => {
                    setIsDialogOpen(open)
                    setDialogState(undefined)
                  },
                },
              },
            ]
          : []
      }
    />
  )
}

const WalletBalances = ({ isLoading }: { isLoading: boolean }): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  return (
    <div
      className={cn(
        'flex flex-col space-y-4 rounded-xl border border-gray-100 bg-white p-6 shadow-md shadow-gray-400/5 md:sticky md:top-8 dark:border-gray-900 dark:bg-black',
      )}
    >
      {connectedAddress && <WithdrawBalancesDialog isLoading={isLoading} />}
      {connectedAddress && (
        <WithdrawProtectionStatus address={connectedAddress} />
      )}
      <ConnectedWalletList />
    </div>
  )
}

// todo: consolidate withdraw logic across this and WithdrawBalanceDialog
export const WithdrawBalancesAccount = ({
  title,
  titleButton,
  tooltip,
  className,
  account,
  selectedBalances,
  selectedWarehouseBalances,
  onSelectBalance,
  selectedUpstreamAccountBalances,
  selectedUpstreamAccountBalancesV2Pull,
  selectedUpstreamAccountBalancesV2Push,
  onSelectUpstreamAccountBalance,
  isActionProcessing,
  sortByUsd = true,
}: {
  title?: string
  titleButton?: JSX.Element
  tooltip?: string | JSX.Element
  className?: string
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
    direction: DistributeDirection,
  ) => void
  isActionProcessing: boolean
  sortByUsd?: boolean
}): JSX.Element => {
  const user = account as IUser
  const displayName = useDisplayName(account.address, account.chainId)
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  const { userBalances } = useUpstreamBalances({ users: [user] })
  const upstreamBalances = userBalances[0].accountBalances.filter(
    ({ balance }) => checkForBalance(balance),
  )

  // Whether a split of the second protocol version is paused, and whose it
  // is, is in the split's own file.
  const pausableKey = upstreamBalances
    .filter(({ type }) => isSplitV2Type(type))
    .map(({ address }) => address)
    .join(',')
  const pausable = useMemo(
    () => pausableKey.split(',').filter((address) => address !== ''),
    [pausableKey],
  )
  const knownSplits = useUpstreamSplitSettings(account.chainId, pausable)

  const upstreamAccounts = getUpstreamAccounts(user)
  const upstreamAccountDisplayNames = useDisplayNames(upstreamAccounts)
  const upstreamAccountDisplayNamesDict = upstreamAccounts.reduce(
    (acc, { address }, index) => {
      return { ...acc, [address]: upstreamAccountDisplayNames[index] }
    },
    {} as Dictionary<string>,
  )

  const { parseTokensToCurrency, parseTokenToCurrency } = useParseTokens()
  const balances = useMemo(() => {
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

    return Object.values(balances)
  }, [user.splitmainBalances, account.warehouseBalances])

  const flatUpstreamBalances = upstreamBalances.flatMap(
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
            // A split whose own file has not been read yet may be paused.
            paused:
              (owner !== connectedAddress && paused) ||
              (isSplitV2Type(type) && !knownSplits.has(address)),
            isUpstream: true,
          }
        })
    },
  )

  const allUnsortedBalances = [...balances, ...flatUpstreamBalances]
  const allBalances = sortByUsd
    ? sortBy(allUnsortedBalances, ({ token, amount }) => {
        return -parseTokenToCurrency(token, amount, account.chainId)
      })
    : allUnsortedBalances

  const rowTokensKey = allBalances.map(({ token }) => token).join(',')
  const rowTokens = useMemo(
    () => rowTokensKey.split(',').filter((token) => token !== ''),
    [rowTokensKey],
  )
  const isDisplayed = useAreTokensDisplayed(rowTokens, account.chainId)
  // What "Select all" sees of the rows. A balance of the account itself
  // counts by its own tick, also while a tick on the same token waiting in
  // a split greys its row out.
  const selectAllRows = allBalances.map((balance, index) =>
    'isUpstream' in balance
      ? {
          isSelected: !!(
            selectedUpstreamAccountBalances[balance.address]?.tokens[
              balance.token
            ] ||
            selectedUpstreamAccountBalancesV2Push[balance.address]?.tokens[
              balance.token
            ] ||
            selectedUpstreamAccountBalancesV2Pull[balance.address]?.tokens[
              balance.token
            ]
          ),
          isSelectable: !balance.paused && isDisplayed[index],
        }
      : {
          isSelected: !!(
            selectedBalances[balance.token] ||
            selectedWarehouseBalances[balance.token]
          ),
          isSelectable: isDisplayed[index],
        },
  )
  const toggleRows = (positions: number[]) =>
    positions.forEach((position) => {
      const balance = allBalances[position]
      if ('isUpstream' in balance)
        onSelectUpstreamAccountBalance(
          balance.type,
          balance.address,
          balance.token,
          balance.direction,
        )
      else
        onSelectBalance(
          user.address,
          balance.token,
          balance.type as BalanceType,
        )
    })

  return (
    <ChildSegment
      title={title ?? displayName}
      tooltip={tooltip}
      count={displayUsdTotal(
        addTokenValues(
          parseTokensToCurrency.summary(
            user.splitmainBalances,
            account.chainId,
          ),
          parseTokensToCurrency.summary(
            account.warehouseBalances,
            account.chainId,
          ),
          ...upstreamBalances.map(({ balance }) =>
            parseTokensToCurrency.summary(balance, account.chainId),
          ),
        ),
      )}
      titleButton={titleButton}
      body={
        <div className={className}>
          {checkForBalance(user.splitmainBalances) ||
          checkForBalance(account.warehouseBalances) ||
          upstreamBalances.length > 0 ? (
            <>
              <SelectAll
                rows={selectAllRows}
                isDisabled={isActionProcessing}
                onToggle={toggleRows}
              />
              {allBalances.map((balance, index) => {
                if ('isUpstream' in balance) {
                  const {
                    token,
                    amount,
                    percentEarning,
                    type,
                    address,
                    direction,
                    paused,
                  } = balance

                  return (
                    <SelectableListItem
                      key={`selectable-list-item-${address}-${token}-${index}`}
                      id={index.toString()}
                      subtext={`${upstreamAccountDisplayNamesDict[address]} (${
                        percentEarning &&
                        displayPercentage(percentEarning, 1, 1)
                      })`}
                      token={token}
                      amount={amount}
                      isDisabled={paused}
                      tooltip={paused ? 'Upstream Split is paused' : undefined}
                      isActionable
                      isRequestProcessing={isActionProcessing}
                      isSelected={
                        selectedUpstreamAccountBalances[address]?.tokens[
                          token
                        ] ||
                        selectedUpstreamAccountBalancesV2Push[address]?.tokens[
                          token
                        ] ||
                        selectedUpstreamAccountBalancesV2Pull[address]?.tokens[
                          token
                        ]
                      }
                      onSelect={() =>
                        onSelectUpstreamAccountBalance(
                          type,
                          address,
                          token,
                          direction,
                        )
                      }
                      chainId={account.chainId}
                    />
                  )
                } else {
                  const upstreamSelected = Object.values(
                    selectedUpstreamAccountBalances,
                  )
                    .concat(
                      Object.values(selectedUpstreamAccountBalancesV2Pull),
                    )
                    .some((b) => b.tokens[balance.token])

                  const isSelected =
                    selectedBalances[balance.token] ||
                    selectedWarehouseBalances[balance.token] ||
                    upstreamSelected

                  return (
                    <SelectableListItem
                      key={`selectable-list-item-${index}`}
                      id={index.toString()}
                      token={balance.token}
                      isDisabled={upstreamSelected}
                      tooltip={
                        upstreamSelected ? 'Pending balance selected' : ''
                      }
                      amount={balance.amount}
                      isActionable
                      isRequestProcessing={isActionProcessing}
                      isSelected={isSelected}
                      onSelect={() =>
                        onSelectBalance(
                          user.address,
                          balance.token,
                          balance.type as BalanceType,
                        )
                      }
                      chainId={account.chainId}
                    />
                  )
                }
              })}
            </>
          ) : (
            <p className="my-3 rounded-sm bg-black/5 px-3 py-2.5 text-xs font-normal dark:bg-white/5">
              No balances to withdraw.
            </p>
          )}
        </div>
      }
    />
  )
}

export default WalletBalances
