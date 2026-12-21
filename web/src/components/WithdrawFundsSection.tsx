import React from 'react'

import Tooltip from '~/components/Tooltip'
import TransactionButton from '~/components/wallet/TransactionButton'
import { WithdrawBalancesAccount } from '~/components/wallet/WalletBalances'
import { useAppSelector } from '~/hooks/redux'
import { useWithdrawBalances } from '~/hooks/useWithdrawBalances'
import {
  selectIsChainMismatch,
  selectWeb3Chain,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import { BalanceType, IUser } from '~/types'

const WithdrawFundsSection = ({
  user,
  showTooltip,
  title,
}: {
  user: IUser
  showTooltip: boolean
  title: string
}): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const isChainMismatch = useAppSelector(selectIsChainMismatch)
  const chain = useAppSelector(selectWeb3Chain)
  const {
    withdrawBalances,
    isProcessing,
    gasEstimate,
    hasWithdraws,
    selectedUpstreamAccountBalances,
    selectedUpstreamAccountBalancesV2Pull,
    selectedUpstreamAccountBalancesV2Push,
    selectedUserBalances,
    selectedWarehouseUserBalances,
    addWithdraw,
    addWarehouseWithdraw,
    addPendingBalance,
  } = useWithdrawBalances(user.chainId)

  const withdrawDisabled =
    !hasWithdraws || isProcessing || !gasEstimate || isChainMismatch

  const onWithdraw = async () => {
    withdrawBalances(() => void 0)
  }

  const titleButtonTooltipText = !connectedAddress
    ? 'Connect a wallet'
    : isChainMismatch
      ? `Update your connected wallet to ${chain?.name}`
      : hasWithdraws
        ? !gasEstimate
          ? 'Cannot estimate gas for selected balances'
          : ''
        : 'Select at least one balance'

  return (
    <WithdrawBalancesAccount
      className="divide-y divide-dotted divide-gray-200 dark:divide-gray-700"
      title={title}
      account={user}
      tooltip={
        showTooltip
          ? 'You can withdraw these balances for this account'
          : undefined
      }
      titleButton={
        <Tooltip
          content={titleButtonTooltipText}
          isDisabled={!withdrawDisabled}
        >
          <TransactionButton
            chainId={user.chainId}
            fullWidth
            isDisabled={withdrawDisabled}
            onClick={onWithdraw}
          >
            Withdraw
          </TransactionButton>
        </Tooltip>
      }
      selectedBalances={selectedUserBalances[user.address] ?? {}}
      selectedWarehouseBalances={
        selectedWarehouseUserBalances[user.address] ?? {}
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
        selectedUpstreamAccountBalances[user.address] ?? {}
      }
      selectedUpstreamAccountBalancesV2Pull={
        selectedUpstreamAccountBalancesV2Pull[user.address] ?? {}
      }
      selectedUpstreamAccountBalancesV2Push={
        selectedUpstreamAccountBalancesV2Push[user.address] ?? {}
      }
      onSelectUpstreamAccountBalance={(
        type,
        upstreamAddress,
        token,
        direction,
      ) => {
        addPendingBalance(user.address, upstreamAddress, type, token, direction)
      }}
    />
  )
}

export default WithdrawFundsSection
