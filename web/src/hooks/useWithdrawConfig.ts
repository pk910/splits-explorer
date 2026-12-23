import { useCallback, useMemo, useState } from 'react'
import { createElement } from 'react'

import { getWarehouseAddress } from '@0xsplits/splits-sdk/constants'
import { warehouseAbi } from '@0xsplits/splits-sdk/constants/abi'
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { useConfig } from 'wagmi'
import {
  getAccount,
  switchChain,
  waitForTransactionReceipt,
  writeContract,
} from 'wagmi/actions'

import {
  TransactionConfirmedMessage,
  WalletApprovalPendingMessage,
} from '~/components/Toast'
import { SupportedChainId } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import { selectTestnetMode } from '~/store/settingsSlice'
import { selectWeb3ConnectedAddress } from '~/store/splitsSlice'
import { RootState } from '~/store/store'
import { IAddress } from '~/types'
import { getAllChainIds } from '~/utils'
import { captureException } from '~/utils/errors'
import { getReadPublicClient } from '~/utils/requests'
import { isSplitV2Type } from '~/utils/splits'
import {
  WithdrawConfig,
  incentiveToUnits,
  readWithdrawConfig,
} from '~/utils/withdrawConfig'

const queryKey = (chainId: number, address: string) => [
  'withdraw-config',
  chainId,
  address.toLowerCase(),
]

export type WithdrawConfigState = {
  chainId: SupportedChainId
  // Undefined while it is read, and after a read that failed.
  config?: WithdrawConfig
  isLoading: boolean
  hasFailed: boolean
  retry: () => void
}

// What the warehouse holds for the address on each of the chains: one
// read per chain, kept for the visit and read again after a change. A
// read that fails says so; it is never taken for the default.
export const useWithdrawConfigs = (
  address: IAddress | undefined,
  chainIds: SupportedChainId[],
): WithdrawConfigState[] => {
  const results = useQueries({
    queries: chainIds.map((chainId) => ({
      queryKey: queryKey(chainId, address ?? ''),
      queryFn: () => readWithdrawConfig(chainId, address as IAddress),
      enabled: !!address,
      staleTime: Infinity,
      gcTime: Infinity,
      retry: false,
      refetchOnWindowFocus: false,
    })),
  })
  return chainIds.map((chainId, index) => ({
    chainId,
    config: results[index].data,
    isLoading: results[index].isLoading,
    hasFailed: results[index].isError,
    retry: () => void results[index].refetch(),
  }))
}

// The chains on which the setting matters for the address: where the store
// shows it with a balance in the warehouse, or as a recipient of a split
// that pays into the warehouse.
export const useWarehouseChains = (
  address: IAddress | undefined,
): SupportedChainId[] => {
  const testnetMode = useAppSelector(selectTestnetMode)
  const key = useAppSelector((state: RootState) => {
    if (!address) return ''
    const byChain = state.splits.accounts.accountsByAddress
    return getAllChainIds(testnetMode)
      .filter((chainId) => {
        const account = byChain[chainId]?.[address]
        if (!account || account.type !== 'user') return false
        return (
          Object.keys(account.warehouseBalances ?? {}).length > 0 ||
          (account.upstreamSplits ?? []).some((split) =>
            isSplitV2Type(byChain[chainId]?.[split]?.type),
          )
        )
      })
      .join(',')
  })
  return useMemo(
    () => key.split(',').filter(Boolean).map(Number) as SupportedChainId[],
    [key],
  )
}

// A wallet that is a contract and has blocked withdrawals by others can
// take one token out of the warehouse per transaction: several calls go
// out together through another contract, and the warehouse then sees
// neither the wallet as the caller nor as the origin of the transaction.
export const CONTRACT_WALLET_LIMIT =
  'With withdrawals by others blocked, a contract wallet can withdraw one token per transaction.'

// Whether that holds for the connected wallet on the chain. Asked only
// while `isAsked`, when a selection would be sent that way.
export const useIsContractWalletLimited = (
  chainId: SupportedChainId | undefined,
  isAsked: boolean,
): boolean => {
  const address = useAppSelector(selectWeb3ConnectedAddress) as
    IAddress | undefined
  const isEnabled = isAsked && !!address && !!chainId
  const { data: hasCode } = useQuery({
    queryKey: ['has-code', chainId, address?.toLowerCase()],
    queryFn: async () => {
      const code = await getReadPublicClient(
        chainId as SupportedChainId,
      ).getCode({ address: address as IAddress })
      return !!code && code !== '0x'
    },
    enabled: isEnabled,
    staleTime: Infinity,
    retry: false,
  })
  const [protection] = useWithdrawConfigs(
    isEnabled && hasCode ? address : undefined,
    chainId ? [chainId] : [],
  )
  return !!hasCode && !!protection?.config?.isBlockedForOthers
}

// Writes the setting for the connected wallet's own address on a chain:
// asks the wallet to change to that chain first where it is on another,
// and shows the stages like the app's other transactions.
export const useSetWithdrawConfig = (): {
  setWithdrawConfig: (
    chainId: SupportedChainId,
    config: WithdrawConfig,
  ) => Promise<boolean>
  // The chain a change is being made on.
  pendingChainId?: SupportedChainId
} => {
  const wagmiConfig = useConfig()
  const queryClient = useQueryClient()
  const [pendingChainId, setPendingChainId] = useState<SupportedChainId>()

  const setWithdrawConfig = useCallback(
    async (chainId: SupportedChainId, config: WithdrawConfig) => {
      const { address, chainId: walletChainId } = getAccount(wagmiConfig)
      if (!address) {
        toast.error('Wallet not connected')
        return false
      }
      setPendingChainId(chainId)
      const toastId = toast.loading(
        createElement(WalletApprovalPendingMessage, {
          message: 'Changing withdraw settings...',
        }),
      )
      try {
        if (walletChainId !== chainId)
          await switchChain(wagmiConfig, { chainId })
        const hash = await writeContract(wagmiConfig, {
          chainId,
          address: getWarehouseAddress() as IAddress,
          abi: warehouseAbi,
          functionName: 'setWithdrawConfig',
          args: [
            {
              incentive: incentiveToUnits(config.incentivePercent),
              paused: config.isBlockedForOthers,
            },
          ],
        })
        toast.loading('Changing withdraw settings...', { id: toastId })
        const receipt = await waitForTransactionReceipt(wagmiConfig, {
          chainId,
          hash,
        })
        if (receipt.status !== 'success') throw new Error('reverted')
        // The chain says what holds now.
        await queryClient.invalidateQueries({
          queryKey: queryKey(chainId, address),
        })
        toast.success(
          createElement(TransactionConfirmedMessage, {
            chainId,
            message: 'Withdraw settings changed',
            transactionId: hash,
          }),
          { id: toastId },
        )
        return true
      } catch (error) {
        captureException(error)
        toast.error('Withdraw settings not changed', { id: toastId })
        return false
      } finally {
        setPendingChainId(undefined)
      }
    },
    [queryClient, wagmiConfig],
  )

  return { setWithdrawConfig, pendingChainId }
}
