import React, { useCallback, useEffect, useRef, useState } from 'react'

import { CallData } from '@0xsplits/splits-sdk'
import {
  usePassThroughTokens as sdkPassThroughTokensHook,
  usePassThroughWalletPause as sdkPassThroughWalletPause,
  usePassThroughWalletExecCalls as sdkPassThroughWalletExecCalls,
} from '@0xsplits/splits-sdk-react'
import { toast } from 'sonner'
import { useWalletClient } from 'wagmi'

import { WalletApprovalPendingMessage } from '~/components/Toast'
import { useAppSelector } from '~/hooks/redux'
import { useEventHandlers } from '~/hooks/useEventHandler'
import { useTransactionError, useTransactionPending } from '~/hooks/utils'
import { selectWeb3Chain, selectWeb3SplitsClient } from '~/store/splitsSlice'
import { Call } from '~/types'
import { lowercaseFirstLetter } from '~/utils/display'
import { getTransactionOverrides } from '~/utils/requests'

export const usePassThroughTokens = (
  passThroughWalletId: string,
): {
  passThroughTokens: (tokens: string[]) => Promise<void>
  passThroughTokensCallData: (tokens: string[]) => Promise<CallData>
  isProcessing: boolean
} => {
  const chain = useAppSelector(selectWeb3Chain)
  const [isProcessing, setIsProcessing] = useState(false)
  const { data: walletClient } = useWalletClient()
  const { handlePassThroughFunds } = useEventHandlers()

  const splitsClient = useAppSelector(selectWeb3SplitsClient)

  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])

  const toastId = useRef<string | number>('')
  const toastMessage = 'Passing through tokens'
  const {
    passThroughTokens: sdkPassThroughTokens,
    error,
    txHash,
  } = sdkPassThroughTokensHook()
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

  const passThroughTokens = useCallback(
    async (tokens: string[]) => {
      if (!chain) return
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const result = await sdkPassThroughTokens({
          passThroughWalletAddress: passThroughWalletId,
          tokens,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]

        if (event) {
          handlePassThroughFunds(event)

          toast.success('Funds passed through!', {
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
      chain,
      walletClient,
      sdkPassThroughTokens,
      passThroughWalletId,
      handlePassThroughFunds,
    ],
  )

  const passThroughTokensCallData = useCallback(
    async (tokens: string[]) => {
      let result
      if (splitsClient && chain)
        if (walletClient) {
          result = splitsClient.passThroughWallet?.callData.passThroughTokens({
            passThroughWalletAddress: passThroughWalletId,
            tokens,
          })
        } else {
          toast.error('Wallet not connected')
        }

      return result as unknown as Promise<CallData>
    },
    [chain, walletClient, splitsClient, passThroughWalletId],
  )

  return {
    passThroughTokens,
    passThroughTokensCallData,
    isProcessing,
  }
}

export const usePassThroughTokensPaused = (
  passThroughWalletId: string,
): {
  passThroughTokens: (calls: Call[]) => Promise<void>
  passThroughTokensCallData: (calls: Call[]) => Promise<CallData>
  isProcessing: boolean
} => {
  const chain = useAppSelector(selectWeb3Chain)
  const [isProcessing, setIsProcessing] = useState(false)
  const { data: walletClient } = useWalletClient()
  const { handlePassThroughWalletExecCalls } = useEventHandlers()

  const splitsClient = useAppSelector(selectWeb3SplitsClient)

  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])

  const toastId = useRef<string | number>('')
  const toastMessage = 'Passing through tokens'
  const {
    execCalls: sdkExecCalls,
    error,
    txHash,
  } = sdkPassThroughWalletExecCalls()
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

  const passThroughTokens = useCallback(
    async (calls: Call[]) => {
      if (!chain) return
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const result = await sdkExecCalls({
          passThroughWalletAddress: passThroughWalletId,
          calls,
          transactionOverrides: getTransactionOverrides(),
        })

        const event = result?.[0]

        if (event) {
          handlePassThroughWalletExecCalls(event)

          toast.success('Funds passed through!', {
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
      chain,
      walletClient,
      sdkExecCalls,
      passThroughWalletId,
      handlePassThroughWalletExecCalls,
    ],
  )

  const passThroughTokensCallData = useCallback(
    async (calls: Call[]) => {
      let result
      if (splitsClient && chain)
        if (walletClient) {
          result = splitsClient.passThroughWallet?.callData.execCalls({
            passThroughWalletAddress: passThroughWalletId,
            calls,
          })
        } else {
          toast.error('Wallet not connected')
        }

      return result as unknown as Promise<CallData>
    },
    [chain, walletClient, splitsClient, passThroughWalletId],
  )

  return {
    passThroughTokens,
    passThroughTokensCallData,
    isProcessing,
  }
}

export const useSetPaused = (
  passThroughWalletId: string,
): {
  setPaused: (newPauseState: boolean) => Promise<void>
  isProcessing: boolean
} => {
  const chain = useAppSelector(selectWeb3Chain)
  const [isProcessing, setIsProcessing] = useState(false)
  const { data: walletClient } = useWalletClient()
  const { handlePassThroughWalletPause } = useEventHandlers()

  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])

  const toastId = useRef<string | number>('')
  const toastMessage = 'Updating pause'
  const { setPaused: sdkSetPaused, error, txHash } = sdkPassThroughWalletPause()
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

  const setPaused = useCallback(
    async (paused: boolean) => {
      if (!chain) return
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const result = await sdkSetPaused({
          passThroughWalletAddress: passThroughWalletId,
          paused,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]

        if (event) {
          handlePassThroughWalletPause(event)

          toast.success(
            paused ? 'Diversifier paused!' : 'Diversifier unpaused!',
            {
              id: toastId.current,
            },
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
      chain,
      walletClient,
      passThroughWalletId,
      handlePassThroughWalletPause,
      sdkSetPaused,
    ],
  )

  return {
    setPaused,
    isProcessing,
  }
}
