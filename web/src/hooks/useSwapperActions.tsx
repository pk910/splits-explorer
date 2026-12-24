import React, { useCallback, useEffect, useRef, useState } from 'react'

import { swapperFactoryAbi } from '@0xsplits/splits-sdk/constants/abi'
import {
  useCreateSwapper as sdkCreateSwapperHook,
  useSwapperPause as sdkSwapperPauseHook,
  useSwapperSetBeneficiary as sdkSetBeneficiaryHook,
  useSwapperSetTokenToBeneficiary as sdkSetTokenHook,
  useSwapperSetOracle as sdkSetOracleHook,
  useSwapperSetDefaultScaledOfferFactor as sdkSetDefaultScaledOfferFactorHook,
  useSwapperSetScaledOfferFactorOverrides as sdkSetScaledOfferFactorOverridesHook,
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
import { selectWeb3Chain } from '~/store/splitsSlice'
import { lowercaseFirstLetter } from '~/utils/display'
import { getTransactionOverrides } from '~/utils/requests'

// What a new Swapper is created with. Percentages as the forms hold them:
// 1 for a discount of 1%.
export type NewSwapper = {
  owner: string
  paused: boolean
  beneficiary: string
  tokenToBeneficiary: string
  // The contract that names the prices; an existing one.
  oracle: string
  defaultScaledOfferFactor: number
  pairOverrides: { base: string; quote: string; scaledOfferFactor: number }[]
}

export const useCreateSwapper = (): {
  createSwapper: (swapper: NewSwapper) => Promise<void>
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
  const toastMessage = 'Creating Swapper'
  const {
    createSwapper: sdkCreateSwapper,
    error,
    txHash,
  } = sdkCreateSwapperHook()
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

  const createSwapper = useCallback(
    async (swapper: NewSwapper) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const result = await sdkCreateSwapper({
          owner: swapper.owner,
          paused: swapper.paused,
          beneficiary: swapper.beneficiary,
          tokenToBeneficiary: swapper.tokenToBeneficiary,
          oracleParams: { address: swapper.oracle },
          defaultScaledOfferFactorPercent: swapper.defaultScaledOfferFactor,
          scaledOfferFactorOverrides: swapper.pairOverrides.map(
            (pairOverride) => ({
              baseToken: pairOverride.base,
              quoteToken: pairOverride.quote,
              scaledOfferFactorPercent: pairOverride.scaledOfferFactor,
            }),
          ),
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        const decodedLog = event
          ? decodeEventLog({
              abi: swapperFactoryAbi,
              data: event.data,
              topics: event.topics,
            })
          : undefined
        const swapperId =
          decodedLog?.eventName === 'CreateSwapper'
            ? decodedLog.args.swapper
            : undefined

        if (event?.blockNumber && swapperId) {
          toast.success(
            <TransactionConfirmedMessage
              chainId={walletClient.chain.id}
              message="Swapper created"
              transactionId={event.transactionHash}
              address={swapperId}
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
    [walletClient, sdkCreateSwapper],
  )

  return { createSwapper, isProcessing, isCreated }
}

export const useSetPaused = (
  swapperId: string,
): {
  setPaused: (newPauseState: boolean) => Promise<void>
  isProcessing: boolean
} => {
  const chain = useAppSelector(selectWeb3Chain)
  const [isProcessing, setIsProcessing] = useState(false)
  const { data: walletClient } = useWalletClient()
  const { handleSwapperPause } = useEventHandlers()

  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])

  const toastId = useRef<string | number>('')
  const toastMessage = 'Updating pause'
  const { setPaused: sdkSetPaused, error, txHash } = sdkSwapperPauseHook()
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
          swapperAddress: swapperId,
          paused,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]

        if (event) {
          handleSwapperPause(event)

          toast.success(paused ? 'Swapper paused!' : 'Swapper unpaused!', {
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
    [chain, walletClient, handleSwapperPause, swapperId, sdkSetPaused],
  )

  return {
    setPaused,
    isProcessing,
  }
}

export const useUpdateSwapper = (
  swapperId: string,
): {
  updateSwapperToken: (token: string) => Promise<void>
  updateSwapperBeneficiary: (beneficiary: string) => Promise<void>
  updateSwapperOracle: (oracle: string) => Promise<void>
  updateSwapperDefaultScaledOfferFactor: (
    defaultScaledOfferFactor: number,
  ) => Promise<void>
  updateSwapperPairOverrides: (
    pairOverrides: {
      base: string
      quote: string
      scaledOfferFactor: number
    }[],
  ) => Promise<void>
  isUpdatingToken: boolean
  isUpdatingBeneficiary: boolean
  isUpdatingOracle: boolean
  isUpdatingDefaultScaledOfferFactor: boolean
  isUpdatingPairOverrides: boolean
} => {
  const { data: walletClient } = useWalletClient()
  const [isUpdatingToken, setIsUpdatingToken] = useState(false)
  const [isUpdatingBeneficiary, setIsUpdatingBeneficiary] = useState(false)
  const [isUpdatingOracle, setIsUpdatingOracle] = useState(false)
  const [
    isUpdatingDefaultScaledOfferFactor,
    setIsUpdatingDefaultScaledOfferFactor,
  ] = useState(false)
  const [isUpdatingPairOverrides, setIsUpdatingPairOverrides] = useState(false)
  const {
    handleUpdateSwapperToken,
    handleUpdateSwapperBeneficiary,
    handleUpdateSwapperOracle,
    handleUpdateSwapperDefaultScaledOfferFactor,
    handleUpdateSwapperPairOverrides,
  } = useEventHandlers()

  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])

  const ustToastId = useRef<string | number>('')
  const ustToastMessage = 'Updating token'
  const {
    setTokenToBeneficiary: sdkUpdateToken,
    error: ustError,
    txHash: ustTxHash,
  } = sdkSetTokenHook()
  useTransactionPending({
    txHash: ustTxHash,
    toastId: ustToastId.current,
    toastMessage: ustToastMessage,
  })
  useTransactionError({
    error: ustError,
    toastMessage: ustToastMessage,
    toastId: ustToastId.current,
    isProcessing: isUpdatingToken,
  })

  const updateSwapperToken = useCallback(
    async (token: string) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      ustToastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${ustToastMessage}...`} />,
      )
      setIsUpdatingToken(true)
      try {
        const result = await sdkUpdateToken({
          swapperAddress: swapperId,
          tokenToBeneficiary: token,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleUpdateSwapperToken(event)

          toast.success('Token updated!', {
            id: ustToastId.current,
          })
        } else {
          toast.error(`Error ${lowercaseFirstLetter(ustToastMessage)}`, {
            id: ustToastId.current,
          })
        }
      } finally {
        if (!isCanceled.current) setIsUpdatingToken(false)
      }
    },
    [walletClient, handleUpdateSwapperToken, swapperId, sdkUpdateToken],
  )

  const usbToastId = useRef<string | number>('')
  const usbToastMessage = 'Updating beneficiary'
  const {
    setBeneficiary: sdkUpdateBeneficiary,
    error: usbError,
    txHash: usbTxHash,
  } = sdkSetBeneficiaryHook()
  useTransactionPending({
    txHash: usbTxHash,
    toastId: usbToastId.current,
    toastMessage: usbToastMessage,
  })
  useTransactionError({
    error: usbError,
    toastMessage: usbToastMessage,
    toastId: usbToastId.current,
    isProcessing: isUpdatingBeneficiary,
  })

  const updateSwapperBeneficiary = useCallback(
    async (beneficiary: string) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      usbToastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${usbToastMessage}...`} />,
      )
      setIsUpdatingBeneficiary(true)
      try {
        const result = await sdkUpdateBeneficiary({
          swapperAddress: swapperId,
          beneficiary,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleUpdateSwapperBeneficiary(event)

          toast.success('Beneficiary updated!', {
            id: usbToastId.current,
          })
        } else {
          toast.error(`Error ${lowercaseFirstLetter(usbToastMessage)}`, {
            id: usbToastId.current,
          })
        }
      } finally {
        if (!isCanceled.current) setIsUpdatingBeneficiary(false)
      }
    },
    [
      walletClient,
      handleUpdateSwapperBeneficiary,
      swapperId,
      sdkUpdateBeneficiary,
    ],
  )

  const usoToastId = useRef<string | number>('')
  const usoToastMessage = 'Updating oracle'
  const {
    setOracle: sdkUpdateOracle,
    error: usoError,
    txHash: usoTxHash,
  } = sdkSetOracleHook()
  useTransactionPending({
    txHash: usoTxHash,
    toastId: usoToastId.current,
    toastMessage: usoToastMessage,
  })
  useTransactionError({
    error: usoError,
    toastMessage: usoToastMessage,
    toastId: usoToastId.current,
    isProcessing: isUpdatingOracle,
  })

  const updateSwapperOracle = useCallback(
    async (oracle: string) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      usoToastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${usoToastMessage}...`} />,
      )
      setIsUpdatingOracle(true)
      try {
        const result = await sdkUpdateOracle({
          swapperAddress: swapperId,
          oracle,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleUpdateSwapperOracle(event)

          toast.success('Oracle updated!', {
            id: usoToastId.current,
          })
        } else {
          toast.error(`Error ${lowercaseFirstLetter(usoToastMessage)}`, {
            id: usoToastId.current,
          })
        }
      } finally {
        if (!isCanceled.current) setIsUpdatingOracle(false)
      }
    },
    [walletClient, handleUpdateSwapperOracle, swapperId, sdkUpdateOracle],
  )

  const usdsofToastId = useRef<string | number>('')
  const usdsofToastMessage = 'Updating discount incentive'
  const {
    setDefaultScaledOfferFactor: sdkUpdateDefaultScaledOfferFactor,
    error: usdsofError,
    txHash: usdsofTxHash,
  } = sdkSetDefaultScaledOfferFactorHook()
  useTransactionPending({
    txHash: usdsofTxHash,
    toastId: usdsofToastId.current,
    toastMessage: usdsofToastMessage,
  })
  useTransactionError({
    error: usdsofError,
    toastMessage: usdsofToastMessage,
    toastId: usdsofToastId.current,
    isProcessing: isUpdatingDefaultScaledOfferFactor,
  })

  const updateSwapperDefaultScaledOfferFactor = useCallback(
    async (defaultScaledOfferFactor: number) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      usdsofToastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${usdsofToastMessage}...`} />,
      )
      setIsUpdatingDefaultScaledOfferFactor(true)
      try {
        const result = await sdkUpdateDefaultScaledOfferFactor({
          swapperAddress: swapperId,
          defaultScaledOfferFactorPercent: defaultScaledOfferFactor,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleUpdateSwapperDefaultScaledOfferFactor(event)

          toast.success('Discount incentive updated!', {
            id: usdsofToastId.current,
          })
        } else {
          toast.error(`Error ${lowercaseFirstLetter(usdsofToastMessage)}`, {
            id: usdsofToastId.current,
          })
        }
      } finally {
        if (!isCanceled.current) setIsUpdatingDefaultScaledOfferFactor(false)
      }
    },
    [
      walletClient,
      handleUpdateSwapperDefaultScaledOfferFactor,
      swapperId,
      sdkUpdateDefaultScaledOfferFactor,
    ],
  )

  const uspoToastId = useRef<string | number>('')
  const uspoToastMessage = 'Updating pair overrides'
  const {
    setScaledOfferFactorOverrides: sdkUpdatePairOverrides,
    error: uspoError,
    txHash: uspoTxHash,
  } = sdkSetScaledOfferFactorOverridesHook()
  useTransactionPending({
    txHash: uspoTxHash,
    toastId: uspoToastId.current,
    toastMessage: uspoToastMessage,
  })
  useTransactionError({
    error: uspoError,
    toastMessage: uspoToastMessage,
    toastId: uspoToastId.current,
    isProcessing: isUpdatingPairOverrides,
  })

  const updateSwapperPairOverrides = useCallback(
    async (
      pairOverrides: {
        base: string
        quote: string
        scaledOfferFactor: number
      }[],
    ) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      uspoToastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${uspoToastMessage}...`} />,
      )
      setIsUpdatingPairOverrides(true)
      try {
        const result = await sdkUpdatePairOverrides({
          swapperAddress: swapperId,
          scaledOfferFactorOverrides: pairOverrides.map((overrideData) => {
            return {
              baseToken: overrideData.base,
              quoteToken: overrideData.quote,
              scaledOfferFactorPercent: overrideData.scaledOfferFactor,
            }
          }),
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleUpdateSwapperPairOverrides(event)

          toast.success('Pair overrides updated!', {
            id: uspoToastId.current,
          })
        } else {
          toast.error(`Error ${lowercaseFirstLetter(uspoToastMessage)}`, {
            id: uspoToastId.current,
          })
        }
      } finally {
        if (!isCanceled.current) setIsUpdatingPairOverrides(false)
      }
    },
    [
      walletClient,
      handleUpdateSwapperPairOverrides,
      swapperId,
      sdkUpdatePairOverrides,
    ],
  )

  return {
    updateSwapperToken,
    updateSwapperBeneficiary,
    updateSwapperOracle,
    updateSwapperDefaultScaledOfferFactor,
    updateSwapperPairOverrides,
    isUpdatingToken,
    isUpdatingBeneficiary,
    isUpdatingOracle,
    isUpdatingDefaultScaledOfferFactor,
    isUpdatingPairOverrides,
  }
}
