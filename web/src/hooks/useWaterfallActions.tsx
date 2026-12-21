import React, { useCallback, useEffect, useRef, useState } from 'react'

import { CallData } from '@0xsplits/splits-sdk'
import { waterfallFactoryAbi } from '@0xsplits/splits-sdk/constants/abi'
import {
  useCreateWaterfallModule as sdkCreateWaterfallModuleHook,
  useWaterfallFunds as sdkWaterfallFundsHook,
  useRecoverNonWaterfallFunds as sdkRecoverNonWaterfallFundsHook,
} from '@0xsplits/splits-sdk-react'
import { toast } from 'sonner'
import { decodeEventLog } from 'viem'
import { useWalletClient } from 'wagmi'

import {
  TransactionConfirmedMessage,
  UNTIL_DISMISSED,
  WalletApprovalPendingMessage,
} from '~/components/Toast'
import { useAppSelector } from '~/hooks/redux'
import { useEventHandlers } from '~/hooks/useEventHandler'
import { useTransactionError, useTransactionPending } from '~/hooks/utils'
import { selectWeb3SplitsClient } from '~/store/splitsSlice'
import { lowercaseFirstLetter } from '~/utils/display'
import { getTransactionOverrides } from '~/utils/requests'

export const useCreateWaterfallModule = (): {
  createWaterfallModule: (
    token: string,
    nonWaterfallRecipient: string,
    recipients: string[],
    trancheSizes: number[],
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
  const toastMessage = 'Creating Waterfall Module'
  const {
    createWaterfallModule: sdkCreateWaterfallModule,
    error,
    txHash,
  } = sdkCreateWaterfallModuleHook()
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

  const createWaterfallModule = useCallback(
    async (
      token: string,
      nonWaterfallRecipient: string,
      recipients: string[],
      trancheSizes: number[],
    ) => {
      if (!walletClient) return

      if (recipients.length < 2)
        throw new Error('At least two recipients required')
      if (recipients.length !== trancheSizes.length + 1)
        throw new Error('One more recipient than tranche size required')

      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const result = await sdkCreateWaterfallModule({
          token,
          tranches: recipients.map((recipient, index) => {
            return {
              recipient,
              size:
                index !== recipients.length - 1
                  ? trancheSizes[index]
                  : undefined,
            }
          }),
          nonWaterfallRecipient,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        const decodedLog = event
          ? decodeEventLog({
              abi: waterfallFactoryAbi,
              data: event.data,
              topics: event.topics,
            })
          : undefined
        const waterfallModuleId = decodedLog?.args?.waterfallModule

        if (event?.blockNumber && waterfallModuleId) {
          toast.success(
            <TransactionConfirmedMessage
              chainId={walletClient.chain.id}
              message="Waterfall created"
              transactionId={event.transactionHash}
              address={waterfallModuleId}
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
    [walletClient, sdkCreateWaterfallModule],
  )

  return { createWaterfallModule, isProcessing, isCreated }
}

export const useWaterfallFunds = (
  waterfallModuleId: string,
): {
  waterfallFunds: () => Promise<void>
  waterfallFundsCallData: () => Promise<CallData>
  isProcessing: boolean
} => {
  const [isProcessing, setIsProcessing] = useState(false)
  const { data: walletClient } = useWalletClient()
  const { handleWaterfallFunds } = useEventHandlers()

  const splitsClient = useAppSelector(selectWeb3SplitsClient)

  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])

  const toastId = useRef<string | number>('')
  const toastMessage = 'Distributing funds'
  const {
    waterfallFunds: sdkWaterfallFunds,
    error,
    txHash,
  } = sdkWaterfallFundsHook()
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

  const waterfallFunds = useCallback(async () => {
    if (!walletClient) {
      toast.error('Wallet not connected')
      return
    }

    toastId.current = toast.loading(
      <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
    )
    setIsProcessing(true)
    try {
      const result = await sdkWaterfallFunds({
        waterfallModuleAddress: waterfallModuleId,
        transactionOverrides: getTransactionOverrides(),
      })
      const event = result?.[0]

      if (event) {
        handleWaterfallFunds(event)

        toast.success(
          <TransactionConfirmedMessage
            chainId={walletClient.chain.id}
            message="Funds distributed"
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
  }, [walletClient, waterfallModuleId, handleWaterfallFunds, sdkWaterfallFunds])

  const waterfallFundsCallData = useCallback(async () => {
    let result
    if (splitsClient?.waterfall)
      result = await splitsClient.waterfall.callData.waterfallFunds({
        waterfallModuleAddress: waterfallModuleId,
      })
    return result as unknown as Promise<CallData>
  }, [waterfallModuleId, splitsClient?.waterfall])

  return {
    waterfallFunds,
    waterfallFundsCallData,
    isProcessing,
  }
}

export const useRecoverNonWaterfallFunds = (
  waterfallModuleId: string,
): {
  recoverNonWaterfallFunds: (
    tokenId: string,
    recipientId: string,
  ) => Promise<void>
  recoverNonWaterfallFundsCallData: (
    tokenId: string,
    recipientId: string,
  ) => Promise<CallData>
  isProcessing: boolean
} => {
  const [isProcessing, setIsProcessing] = useState(false)
  const { data: walletClient } = useWalletClient()
  const { handleRecoverNonWaterfallFunds } = useEventHandlers()

  const splitsClient = useAppSelector(selectWeb3SplitsClient)

  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])

  const toastId = useRef<string | number>('')
  const toastMessage = 'Recovering funds'
  const {
    recoverNonWaterfallFunds: sdkRecoverNonWaterfallFunds,
    error,
    txHash,
  } = sdkRecoverNonWaterfallFundsHook()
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

  const recoverNonWaterfallFunds = useCallback(
    async (tokenId: string, recipientId: string) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const result = await sdkRecoverNonWaterfallFunds({
          waterfallModuleAddress: waterfallModuleId,
          token: tokenId,
          recipient: recipientId,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleRecoverNonWaterfallFunds(event)

          toast.success('Funds recovered!', {
            id: toastId.current,
          })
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
      walletClient,
      waterfallModuleId,
      handleRecoverNonWaterfallFunds,
      sdkRecoverNonWaterfallFunds,
    ],
  )

  const recoverNonWaterfallFundsCallData = useCallback(
    async (tokenId: string, recipientId: string) => {
      let result
      if (splitsClient?.waterfall)
        result = splitsClient.waterfall.callData.recoverNonWaterfallFunds({
          waterfallModuleAddress: waterfallModuleId,
          token: tokenId,
          recipient: recipientId,
        })

      return result as unknown as Promise<CallData>
    },
    [waterfallModuleId, splitsClient?.waterfall],
  )

  return {
    recoverNonWaterfallFunds,
    recoverNonWaterfallFundsCallData,
    isProcessing,
  }
}
