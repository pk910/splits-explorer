import React, { useCallback, useEffect, useRef, useState } from 'react'

import { CallData } from '@0xsplits/splits-sdk'
import { liquidSplitFactoryAbi } from '@0xsplits/splits-sdk/constants/abi'
import {
  useCreateLiquidSplit as sdkCreateLiquidSplitHook,
  useDistributeLiquidSplitToken,
} from '@0xsplits/splits-sdk-react'
import { toast } from 'sonner'
import { Log, decodeEventLog, getContract } from 'viem'
import { useWalletClient } from 'wagmi'

import {
  TransactionConfirmedMessage,
  UNTIL_DISMISSED,
  TransactionPendingMessage,
  WalletApprovalPendingMessage,
} from '~/components/Toast'
import { ADDRESS_ZERO, CHAOS_LIQUID_SPLIT_ADDRESS } from '~/constants/addresses'
import { useAppSelector } from '~/hooks/redux'
import { useEventHandlers } from '~/hooks/useEventHandler'
import { useTransactionError, useTransactionPending } from '~/hooks/utils'
import {
  selectWeb3Chain,
  selectWeb3PublicClient,
  selectWeb3SplitsClient,
} from '~/store/splitsSlice'
import { IAddress, ILiquidSplit, IRecipient } from '~/types'
import { lowercaseFirstLetter } from '~/utils/display'
import { captureException } from '~/utils/errors'
import { chaosLiquidSplitAbi } from '~/utils/liquidSplit'
import { getTransactionOverrides } from '~/utils/requests'

export const useCreateLiquidSplit = (): {
  createLiquidSplit: (
    holders: IRecipient[],
    splitDistributorFee: number,
  ) => Promise<void>
  isProcessing: boolean
  isCreated: boolean
} => {
  const [isProcessing, setIsProcessing] = useState(false)
  const [isCreated, setIsCreated] = useState(false)
  const { data: walletClient } = useWalletClient()

  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])

  const toastId = useRef<string | number>('')
  const toastMessage = 'Creating Liquid Split'
  const {
    createLiquidSplit: sdkCreateLiquidSplit,
    error,
    txHash,
  } = sdkCreateLiquidSplitHook()
  useTransactionPending({
    txHash,
    toastId: toastId.current,
    toastMessage,
  })
  useTransactionError({
    error,
    toastMessage,
    toastId: toastId.current,
    isProcessing,
  })

  const createLiquidSplit = useCallback(
    async (holders: IRecipient[], splitDistributorFee: number) => {
      if (!walletClient) return

      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const result = await sdkCreateLiquidSplit({
          recipients: holders.map((holder) => {
            return {
              address: holder.address,
              percentAllocation: Number(holder.ownership),
            }
          }),
          distributorFeePercent: splitDistributorFee,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        const decodedLog = event
          ? decodeEventLog({
              abi: liquidSplitFactoryAbi,
              data: event.data,
              topics: event.topics,
            })
          : undefined
        const liquidSplitId = decodedLog?.args?.ls

        if (event?.blockNumber && liquidSplitId) {
          toast.success(
            <TransactionConfirmedMessage
              chainId={walletClient.chain.id}
              message="Liquid Split created"
              transactionId={event.transactionHash}
              address={liquidSplitId}
            />,
            { id: toastId.current, ...UNTIL_DISMISSED },
          )
          setIsCreated(true)
        } else {
          toast.error(`Error ${lowercaseFirstLetter(toastMessage)}`, {
            id: toastId.current,
          })
        }
      } finally {
        if (!isCanceled.current) setIsProcessing(false)
      }
    },
    [walletClient, sdkCreateLiquidSplit],
  )

  return { createLiquidSplit, isProcessing, isCreated }
}

export function useDistributeFundsCallData(): {
  distributeFundsCallData: (address: string, token: string) => Promise<CallData>
} {
  const { data: walletClient } = useWalletClient()
  const splitsClient = useAppSelector(selectWeb3SplitsClient)

  const distributeFundsCallData = useCallback(
    async (address: string, token: string) => {
      let result

      if (address === CHAOS_LIQUID_SPLIT_ADDRESS) {
        toast.error('Can only distribute one token at a time for this Split')
      } else {
        if (splitsClient?.liquidSplits)
          if (walletClient) {
            const distributorAddress = walletClient.account.address
            result = splitsClient.liquidSplits.callData.distributeToken({
              liquidSplitAddress: address,
              token,
              distributorAddress,
            })
          } else {
            toast.error('Wallet not connected')
          }
      }

      return result as unknown as Promise<CallData>
    },
    [walletClient, splitsClient],
  )

  return { distributeFundsCallData }
}

export function useDistributeFunds(split: ILiquidSplit | undefined): {
  distributeFunds: (token: IAddress) => void
  distributeFundsCallData: (token: IAddress) => Promise<CallData>
  isProcessing: boolean
} {
  const publicClient = useAppSelector(selectWeb3PublicClient)
  const { data: walletClient } = useWalletClient()
  const [isProcessing, setIsProcessing] = useState(false)
  const { handleDistributeToken } = useEventHandlers()

  const chain = useAppSelector(selectWeb3Chain)

  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])

  const toastId = useRef<string | number>('')
  const toastMessage = 'Distributing funds'
  const { distributeToken, error, txHash } = useDistributeLiquidSplitToken()
  useTransactionPending({
    txHash,
    toastId: toastId.current,
    toastMessage,
  })
  useTransactionError({
    error,
    toastMessage,
    toastId: toastId.current,
    isProcessing,
  })

  const accounts = split?.holders.map((h) => h.address)
  const address = split?.address

  const distributeFunds = useCallback(
    async (token: IAddress) => {
      if (!address || !accounts) throw new Error('Address required')

      if (!publicClient || !walletClient) {
        toast.error('Wallet not connected')
        return
      }

      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      // Need to custom handle chaos, it's slightly different from the liquid split abstract contract
      if (address === CHAOS_LIQUID_SPLIT_ADDRESS) {
        try {
          const signerAddress = walletClient.account.address

          const chaosContract = getContract({
            address,
            abi: chaosLiquidSplitAbi,
            client: walletClient,
          })
          const txHash =
            token === ADDRESS_ZERO
              ? await chaosContract.write.distributeETH([
                  accounts,
                  signerAddress,
                ])
              : await chaosContract.write.distributeERC20([
                  accounts,
                  token,
                  signerAddress,
                ])

          toast.loading(
            <TransactionPendingMessage
              chain={chain}
              message={`${toastMessage}...`}
              transactionId={txHash}
            />,
            {
              id: toastId.current,
            },
          )

          const transaction = await publicClient.waitForTransactionReceipt({
            hash: txHash,
          })
          if (transaction.status === 'success') {
            toast.success(
              <TransactionConfirmedMessage
                chainId={walletClient.chain.id}
                message="Balance distributed"
                transactionId={txHash}
              />,
              { id: toastId.current },
            )
          } else {
            toast.error(`Error ${lowercaseFirstLetter(toastMessage)}`, {
              id: toastId.current,
            })
          }
        } catch (e) {
          captureException(e)
          toast.error(
            `Error ${lowercaseFirstLetter(toastMessage)}: ${
              e.data?.message ?? e.message
            }`,
            {
              id: toastId.current,
            },
          )
        } finally {
          if (!isCanceled.current) setIsProcessing(false)
        }

        return
      }

      try {
        const result = await distributeToken({
          liquidSplitAddress: address,
          token,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleDistributeToken(event as unknown as Log)

          toast.success(
            <TransactionConfirmedMessage
              chainId={walletClient.chain.id}
              message="Balance distributed"
              transactionId={event.transactionHash}
            />,
            { id: toastId.current },
          )
        } else {
          toast.error(`Error ${lowercaseFirstLetter(toastMessage)}`, {
            id: toastId.current,
          })
        }
      } finally {
        if (!isCanceled.current) setIsProcessing(false)
      }
    },
    [
      accounts,
      address,
      chain,
      publicClient,
      walletClient,
      handleDistributeToken,
      distributeToken,
    ],
  )

  const { distributeFundsCallData: distributeCallData } =
    useDistributeFundsCallData()

  const distributeFundsCallData = useCallback(
    async (token: string) => {
      if (!address) throw new Error('Address required')

      return await distributeCallData(address, token)
    },
    [address, distributeCallData],
  )

  return { distributeFunds, distributeFundsCallData, isProcessing }
}
