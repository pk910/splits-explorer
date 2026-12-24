import React, { useCallback, useEffect, useRef, useState } from 'react'

import { getSplitMainAddress } from '@0xsplits/splits-sdk/constants'
import {
  diversifierFactoryAbi,
  recoupFactoryAbi,
} from '@0xsplits/splits-sdk/constants/abi'
import {
  useCreateDiversifier as sdkCreateDiversifierHook,
  useCreateRecoup as sdkCreateRecoupHook,
  usePassThroughWalletExecCalls as sdkExecCallsHook,
} from '@0xsplits/splits-sdk-react'
import { round, sumBy } from 'lodash'
import { toast } from 'sonner'
import { decodeEventLog } from 'viem'
import { useWalletClient } from 'wagmi'

import {
  TransactionConfirmedMessage,
  UNTIL_DISMISSED,
  WalletApprovalPendingMessage,
} from '~/components/Toast'
import { WaterfallFormTranche } from '~/components/split-editor/WaterfallSplitAddressEntry'
import { DISTRIBUTOR_FEE_MAX_DECIMALS, ZERO } from '~/constants/splits'
import { useAppSelector } from '~/hooks/redux'
import { useEventHandlers } from '~/hooks/useEventHandler'
import { useTransactionError, useTransactionPending } from '~/hooks/utils'
import { selectWeb3Chain } from '~/store/splitsSlice'
import { IAddress, IRecipient } from '~/types'
import { getAddress } from '~/utils/addresses'
import { lowercaseFirstLetter } from '~/utils/display'
import { getBigNumberFromPercent } from '~/utils/numbers'
import { getTransactionOverrides } from '~/utils/requests'
import { getUpdateSplitBytes } from '~/utils/splits'
import {
  getEditBeneficiaryBytes,
  getEditTokenToBeneficiaryBytes,
} from '~/utils/swapper'

export const useCreateRecoup = (): {
  createRecoup: (
    token: string,
    nonWaterfallRecipientAddress: string | undefined,
    nonWaterfallRecipientTrancheIndex: number | undefined,
    tranches: WaterfallFormTranche[],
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
  const toastMessage = 'Creating Waterfall'
  const { createRecoup: sdkCreateRecoup, error, txHash } = sdkCreateRecoupHook()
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

  const createRecoup = useCallback(
    async (
      token: string,
      nonWaterfallRecipientAddress: string | undefined,
      nonWaterfallRecipientTrancheIndex: number | undefined,
      tranches: WaterfallFormTranche[],
    ) => {
      if (!walletClient) return

      if (tranches.length < 2)
        throw new Error('At least two recipients required')

      if (
        nonWaterfallRecipientAddress &&
        nonWaterfallRecipientTrancheIndex !== undefined
      )
        throw new Error('Only one value allowed for non waterfall recipient')
      if (
        !nonWaterfallRecipientAddress &&
        nonWaterfallRecipientTrancheIndex === undefined
      )
        throw new Error(
          'At least one value required for non waterfall recipient',
        )

      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const formattedTranches = tranches.map((tranche, index) => {
          const trancheSize =
            !tranche.size || index === tranches.length - 1
              ? undefined
              : tranche.size

          if (tranche.recipients.length === 1) {
            return {
              recipient: tranche.recipients[0].address,
              size: trancheSize,
            }
          }

          return {
            recipient: {
              recipients: tranche.recipients.map((recipient) => {
                if (recipient.ownership === undefined)
                  throw new Error('Ownership required')
                return {
                  address: recipient.address,
                  percentAllocation: recipient.ownership,
                }
              }),
              controller: tranche.controller,
              distributorFeePercent: round(
                tranche.distributionFee,
                DISTRIBUTOR_FEE_MAX_DECIMALS,
              ),
            },
            size: trancheSize,
          }
        })
        const result = await sdkCreateRecoup({
          token,
          tranches: formattedTranches,
          nonWaterfallRecipientAddress,
          nonWaterfallRecipientTrancheIndex,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        const decodedLog = event
          ? decodeEventLog({
              abi: recoupFactoryAbi,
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
    [walletClient, sdkCreateRecoup],
  )

  return { createRecoup, isProcessing, isCreated }
}

// What a new Diversifier is created with. Percentages as the forms hold
// them: 25 for a quarter of the income, 1 for a discount of 1%.
export type NewDiversifier = {
  owner: string
  paused: boolean
  // The contract that names the prices for the swaps; an existing one.
  oracle: string
  // The discount of every Swapper the Diversifier is created with.
  defaultScaledOfferFactor: number
  // Discounts of single pairs. Each goes to the Swappers whose output
  // token is the pair's quote token.
  pairOverrides: { base: string; quote: string; scaledOfferFactor: number }[]
  recipients: {
    beneficiary: string
    ownership: number
    // The token the share is swapped into; without one the share is
    // passed on as it comes.
    outputToken?: string
  }[]
}

export const useCreateDiversifier = (): {
  createDiversifier: (diversifier: NewDiversifier) => Promise<void>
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
  const toastMessage = 'Creating Diversifier'
  const {
    createDiversifier: sdkCreateDiversifier,
    error,
    txHash,
  } = sdkCreateDiversifierHook()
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

  const createDiversifier = useCallback(
    async (diversifier: NewDiversifier) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const result = await sdkCreateDiversifier({
          owner: diversifier.owner,
          paused: diversifier.paused,
          oracleParams: { address: diversifier.oracle },
          recipients: diversifier.recipients.map((recipient) =>
            recipient.outputToken
              ? {
                  swapperParams: {
                    beneficiary: recipient.beneficiary,
                    tokenToBeneficiary: recipient.outputToken,
                    defaultScaledOfferFactorPercent:
                      diversifier.defaultScaledOfferFactor,
                    scaledOfferFactorOverrides: diversifier.pairOverrides
                      .filter(
                        (pairOverride) =>
                          pairOverride.quote.toLowerCase() ===
                          recipient.outputToken?.toLowerCase(),
                      )
                      .map((pairOverride) => ({
                        baseToken: pairOverride.base,
                        quoteToken: pairOverride.quote,
                        scaledOfferFactorPercent:
                          pairOverride.scaledOfferFactor,
                      })),
                  },
                  percentAllocation: recipient.ownership,
                }
              : {
                  address: recipient.beneficiary,
                  percentAllocation: recipient.ownership,
                },
          ),
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        const decodedLog = event
          ? decodeEventLog({
              abi: diversifierFactoryAbi,
              data: event.data,
              topics: event.topics,
            })
          : undefined
        const diversifierId = decodedLog?.args?.diversifier

        if (event?.blockNumber && diversifierId) {
          toast.success(
            <TransactionConfirmedMessage
              chainId={walletClient.chain.id}
              message="Diversifier created"
              transactionId={event.transactionHash}
              address={diversifierId}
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
    [walletClient, sdkCreateDiversifier],
  )

  return { createDiversifier, isProcessing, isCreated }
}

export type EditDiversifierConfig = {
  swapperEdits?: {
    address: IAddress
    newBeneficiary?: IAddress
    newOutputToken?: IAddress
  }[]
  splitEdits?: {
    address: IAddress
    distributorFeePercent: number
    recipients: IRecipient[]
  }
}

export const useDiversifierEdit = (
  passThroughWalletAddress: string,
): {
  editDiversifier: (edits: EditDiversifierConfig) => Promise<void>
  isProcessing: boolean
} => {
  const [isProcessing, setIsProcessing] = useState(false)
  const chain = useAppSelector(selectWeb3Chain)
  const { handlePassThroughWalletExecCalls } = useEventHandlers()

  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])

  const toastId = useRef<string | number>('')
  const toastMessage = 'Updating Diversifier'
  const { execCalls: sdkExecCalls, error, txHash } = sdkExecCallsHook()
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

  const editDiversifier = useCallback(
    async ({ swapperEdits, splitEdits }: EditDiversifierConfig) => {
      if (!chain) return

      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const editSwapperBeneficiaryCalls = (swapperEdits ?? [])
          .filter((swapperEditData) => swapperEditData.newBeneficiary)
          .map((swapperEditData) => {
            if (!swapperEditData.newBeneficiary) throw new Error()
            return {
              to: swapperEditData.address,
              value: ZERO,
              data: getEditBeneficiaryBytes(swapperEditData.newBeneficiary),
            }
          })

        const editSwapperTokenToBeneficiaryCalls = (swapperEdits ?? [])
          .filter((swapperEditData) => swapperEditData.newOutputToken)
          .map((swapperEditData) => {
            if (!swapperEditData.newOutputToken) throw new Error()
            return {
              to: swapperEditData.address,
              value: ZERO,
              data: getEditTokenToBeneficiaryBytes(
                swapperEditData.newOutputToken,
              ),
            }
          })

        let editSplitCall = undefined
        if (splitEdits) {
          const totalOwnership = sumBy(splitEdits.recipients, 'ownership')

          const [recipientAddresses, recipientPercentAllocations] =
            splitEdits.recipients.reduce(
              (acc, recipient) => {
                acc[0].push(recipient.address)
                acc[1].push(
                  getBigNumberFromPercent(recipient.ownership, totalOwnership),
                )

                return acc
              },
              [[] as string[], [] as bigint[]],
            )

          editSplitCall = {
            to: getSplitMainAddress(chain.id),
            value: ZERO,
            data: getUpdateSplitBytes(
              chain.id,
              splitEdits.address,
              recipientAddresses.map((address) => getAddress(address)),
              recipientPercentAllocations,
              getBigNumberFromPercent(
                splitEdits.distributorFeePercent,
                totalOwnership,
              ),
            ),
          }
        }

        const calls = [
          ...editSwapperBeneficiaryCalls,
          ...editSwapperTokenToBeneficiaryCalls,
        ]
        if (editSplitCall)
          calls.push({
            ...editSplitCall,
            to: getAddress(editSplitCall.to),
          })

        const result = await sdkExecCalls({
          passThroughWalletAddress,
          calls,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]

        if (event) {
          handlePassThroughWalletExecCalls(event)

          toast.success('Diversifier updated!', {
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
      passThroughWalletAddress,
      handlePassThroughWalletExecCalls,
      sdkExecCalls,
    ],
  )

  return {
    editDiversifier,
    isProcessing,
  }
}
