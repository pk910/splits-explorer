import React, { useCallback, useEffect, useRef, useState } from 'react'

import { CallData } from '@0xsplits/splits-sdk'
import {
  splitMainPolygonAbi,
  vestingAbi,
  waterfallAbi,
  swapperAbi,
  passThroughWalletAbi,
  splitAbi,
  warehouseAbi,
  splitV2FactoryABI,
  splitV2o2FactoryAbi,
} from '@0xsplits/splits-sdk/constants/abi'
import {
  useCreateSplitV2 as sdkCreateSplitV2Hook,
  useCreateSplit as sdkCreateSplitHook,
  useUpdateSplit as sdkUpdateSplitHook,
  useUpdateSplitV2 as sdkUpdateSplitV2Hook,
  useInitiateControlTransfer,
  useAcceptControlTransfer,
  useCancelControlTransfer,
  useMakeSplitImmutable,
  useWithdrawFunds as sdkWithdrawFundsHook,
  useWithdrawWarehouse as sdkWithdrawWarehouseFundsHook,
  useDistributeToken,
  useDistributeTokenV2,
  useTransferOwnership,
} from '@0xsplits/splits-sdk-react'
import { round, isEmpty, sortBy } from 'lodash'
import { toast } from 'sonner'
import {
  decodeEventLog,
  encodeEventTopics,
  encodeFunctionData,
  erc20Abi,
  getAddress,
  zeroAddress,
} from 'viem'
import { useWalletClient } from 'wagmi'

import {
  TransactionConfirmedMessage,
  UNTIL_DISMISSED,
  WalletApprovalPendingMessage,
} from '~/components/Toast'
import { ADDRESS_ZERO } from '~/constants/addresses'
import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import {
  MIN_TOKEN_BALANCE,
  ONE,
  PERCENTAGE_SCALE,
  SPLIT_RECIPIENT_MAX_DECIMALS,
  SplitV2AbiETH,
  ZERO,
} from '~/constants/splits'
import { accountLookup, splitLookup } from '~/data'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import { useEventHandlers } from '~/hooks/useEventHandler'
import { useNavigation } from '~/hooks/useNavigation'
import { useTransactionError, useTransactionPending } from '~/hooks/utils'
import {
  fetchAllMembers,
  selectAccountEvents,
  selectWeb3Chain,
  selectWeb3PublicClient,
  selectWeb3SplitsClient,
} from '~/store/splitsSlice'
import { ITokenMetadata } from '~/store/tokensSlice'
import { IAddress, IRecipient, IAccountType, ISplit } from '~/types'
import { getSplitMainAbi, parseChainId } from '~/utils'
import { displayBigNumber, lowercaseFirstLetter } from '~/utils/display'
import { captureException } from '~/utils/errors'
import { getTransactionOverrides } from '~/utils/requests'
import {
  getImmutableSplitHash,
  hashSplitV1,
  hashSplitV2,
  isMutable,
  isSplitType,
  isSplitV2Type,
  isV2SplitArbitraryTotalAllocation,
  isV2SplitUpdated,
  isValidSplit,
  SplitV2Versions,
} from '~/utils/splits'
import { getReadSplitsClient } from '~/utils/splitsClient'
import { wrapToken } from '~/utils/tokens'

type FormRecipient = {
  address: string
  ownership: number | undefined
  ens?: string
}

export type SplitForm = {
  split: string
  recipients: FormRecipient[]
  distributionFee: number
  controller: string
  sponsorshipPercentage: number
}

export function useCreateSplit(): {
  createSplit: (
    splitRecipients: IRecipient[],
    splitDistributorFee: number,
    splitController: string,
  ) => Promise<void>
  isProcessing: boolean
  isCreated: boolean
} {
  const [isProcessing, setIsProcessing] = useState(false)
  const [isCreated, setIsCreated] = useState(false)
  const { createSplit: sdkCreateSplit, error, txHash } = sdkCreateSplitHook()
  const chain = useAppSelector(selectWeb3Chain)

  const toastMessage = 'Creating Split'

  const toastId = useRef<string | number>('')
  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])
  useTransactionPending({ txHash, toastId: toastId.current, toastMessage })
  useTransactionError({
    error,
    toastMessage,
    toastId: toastId.current,
    isProcessing,
  })

  const createSplit = useCallback(
    async (
      splitRecipients: IRecipient[],
      splitDistributorFee: number,
      splitController: string,
    ) => {
      if (!chain) return
      const controller = isEmpty(splitController)
        ? ADDRESS_ZERO
        : splitController
      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const result = await sdkCreateSplit({
          recipients: splitRecipients.map((splitRecipient) => {
            return {
              address: splitRecipient.address,
              percentAllocation: splitRecipient.ownership,
            }
          }),
          distributorFeePercent: splitDistributorFee,
          controller,
          transactionOverrides: getTransactionOverrides(),
        })

        const event = result?.[0]
        const decodedLog = event
          ? decodeEventLog({
              abi: getSplitMainAbi(chain.id),
              data: event.data,
              topics: event.topics,
            })
          : undefined
        const splitId =
          decodedLog?.eventName === 'CreateSplit'
            ? decodedLog.args.split
            : undefined

        if (event && splitId) {
          toast.success(
            <TransactionConfirmedMessage
              chainId={chain.id}
              message="Split created"
              transactionId={event.transactionHash}
              address={splitId}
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
    [chain, sdkCreateSplit],
  )

  return { createSplit, isProcessing, isCreated }
}

export function useCreateSplitV2(version: SplitV2Versions): {
  createSplit: (
    splitRecipients: IRecipient[],
    splitDistributorFee: number,
    splitController: string,
  ) => Promise<void>
  isProcessing: boolean
  isCreated: boolean
} {
  const [isProcessing, setIsProcessing] = useState(false)
  const [isCreated, setIsCreated] = useState(false)
  const { createSplit: sdkCreateSplit, error, txHash } = sdkCreateSplitV2Hook()
  const chain = useAppSelector(selectWeb3Chain)

  const toastMessage = 'Creating Split'

  const toastId = useRef<string | number>('')
  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])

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

  const createSplit = useCallback(
    async (
      splitRecipients: IRecipient[],
      splitDistributorFee: number,
      splitController: string,
    ) => {
      if (!chain) return
      const controllerAddress = isEmpty(splitController)
        ? ADDRESS_ZERO
        : splitController
      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const args = {
          recipients: splitRecipients.map((splitRecipient) => {
            return {
              address: splitRecipient.address,
              percentAllocation: splitRecipient.ownership,
            }
          }),
          distributorFeePercent: splitDistributorFee,
          ownerAddress: getAddress(controllerAddress),
          transactionOverrides: getTransactionOverrides(),
        }
        const result = await sdkCreateSplit({
          ...args,
          version,
        })

        const event = result?.[0]
        const decodedLog = event
          ? decodeEventLog({
              abi:
                version === 'splitV2o2'
                  ? splitV2o2FactoryAbi
                  : splitV2FactoryABI,
              data: event.data,
              topics: event.topics,
            })
          : undefined
        const splitId =
          decodedLog?.eventName === 'SplitCreated'
            ? decodedLog.args.split
            : undefined

        if (event && splitId) {
          toast.success(
            <TransactionConfirmedMessage
              chainId={chain.id}
              message="Split created"
              transactionId={event.transactionHash}
              address={splitId}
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
    [chain, sdkCreateSplit, version],
  )

  return { createSplit, isProcessing, isCreated }
}

export function useUpdateSplit(): {
  updateSplit: (
    splitId: string,
    splitRecipients: IRecipient[],
    splitDistributorFee: number,
  ) => Promise<void>
  isProcessing: boolean
} {
  const [isProcessing, setIsProcessing] = useState(false)
  const { data: walletClient } = useWalletClient()
  const { handleUpdateSplit } = useEventHandlers()
  const { updateSplit: sdkUpdateSplit, error, txHash } = sdkUpdateSplitHook()

  const toastMessage = 'Updating Split'

  const toastId = useRef<string | number>('')
  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])
  useTransactionPending({ txHash, toastMessage, toastId: toastId.current })
  useTransactionError({
    error,
    toastMessage,
    toastId: toastId.current,
    isProcessing,
  })

  const updateSplit = useCallback(
    async (
      splitId: string,
      splitRecipients: IRecipient[],
      splitDistributorFee: number,
    ) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }
      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const result = await sdkUpdateSplit({
          splitAddress: splitId,
          recipients: splitRecipients.map((splitRecipient) => {
            return {
              address: splitRecipient.address,
              percentAllocation: splitRecipient.ownership,
            }
          }),
          distributorFeePercent: splitDistributorFee,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleUpdateSplit(event)

          toast.success(
            <TransactionConfirmedMessage
              chainId={walletClient.chain.id}
              message="Split updated"
              transactionId={event.transactionHash}
              note="The Explorer shows the new recipients once the transaction's block is final."
            />,
            { id: toastId.current, ...UNTIL_DISMISSED },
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
    [walletClient, sdkUpdateSplit, handleUpdateSplit],
  )

  return { updateSplit, isProcessing }
}

export function useUpdateSplitV2(): {
  updateSplitV2: (
    splitId: string,
    splitRecipients: IRecipient[],
    splitDistributorFee: number,
  ) => Promise<void>
  isProcessing: boolean
} {
  const [isProcessing, setIsProcessing] = useState(false)
  const { data: walletClient } = useWalletClient()
  const { handleUpdateSplit } = useEventHandlers()
  const {
    updateSplit: sdkUpdateSplitV2,
    error,
    txHash,
  } = sdkUpdateSplitV2Hook()

  const toastMessage = 'Updating Split'

  const toastId = useRef<string | number>('')
  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])
  useTransactionPending({ txHash, toastMessage, toastId: toastId.current })
  useTransactionError({
    error,
    toastMessage,
    toastId: toastId.current,
    isProcessing,
  })

  const updateSplitV2 = useCallback(
    async (
      splitId: string,
      splitRecipients: IRecipient[],
      splitDistributorFee: number,
    ) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }
      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const result = await sdkUpdateSplitV2({
          splitAddress: getAddress(splitId),
          recipients: splitRecipients.map((splitRecipient) => {
            return {
              address: splitRecipient.address,
              percentAllocation: splitRecipient.ownership,
            }
          }),
          distributorFeePercent: splitDistributorFee,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleUpdateSplit(event)

          toast.success(
            <TransactionConfirmedMessage
              chainId={walletClient.chain.id}
              message="Split updated"
              transactionId={event.transactionHash}
              note="The Explorer shows the new recipients once the transaction's block is final."
            />,
            { id: toastId.current, ...UNTIL_DISMISSED },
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
    [walletClient, sdkUpdateSplitV2, handleUpdateSplit],
  )

  return { updateSplitV2, isProcessing }
}

export type TransferSplitForm = {
  split: string
  controller: string
}

export function useTransferSplit(): {
  transferSplit: (data: TransferSplitForm) => Promise<void>
  cancelTransferSplit: (id: string) => Promise<void>
  acceptTransferSplit: (id: string) => Promise<void>
  makeSplitImmutable: (id: string) => Promise<void>
  isTransferring: boolean
  isCancelingTransfer: boolean
  isAcceptingTransfer: boolean
  isMakingImmutable: boolean
} {
  const navigate = useNavigation()
  const [isTransferring, setIsTransferring] = useState(false)
  const [isCancelingTransfer, setIsCancelingTransfer] = useState(false)
  const [isAcceptingTransfer, setIsAcceptingTransfer] = useState(false)
  const [isMakingImmutable, setIsMakingImmutable] = useState(false)
  const { data: walletClient } = useWalletClient()
  const {
    handleInitiateSplitTransfer,
    handleCancelSplitTransfer,
    handleControlSplitTransfer,
  } = useEventHandlers()

  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])

  const ictToastId = useRef<string | number>('')
  const ictToastMessage = 'Transferring control'
  const {
    initiateControlTransfer,
    error: ictError,
    txHash: ictTxHash,
  } = useInitiateControlTransfer()
  useTransactionPending({
    txHash: ictTxHash,
    toastId: ictToastId.current,
    toastMessage: ictToastMessage,
  })
  useTransactionError({
    error: ictError,
    toastMessage: ictToastMessage,
    toastId: ictToastId.current,
    isProcessing: isTransferring,
  })

  const transferSplit = useCallback(
    async (data: TransferSplitForm) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      ictToastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${ictToastMessage}...`} />,
      )
      setIsTransferring(true)
      try {
        const result = await initiateControlTransfer({
          splitAddress: data.split,
          newController: data.controller,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleInitiateSplitTransfer(event)

          toast.success('Split transferred!', {
            id: ictToastId.current,
          })
          navigate(`/accounts/${data.split}`)
        } else {
          toast.error(`Error ${lowercaseFirstLetter(ictToastMessage)}`, {
            id: ictToastId.current,
          })
        }
      } finally {
        if (!isCanceled.current) setIsTransferring(false)
      }
    },
    [
      walletClient,
      initiateControlTransfer,
      handleInitiateSplitTransfer,
      navigate,
    ],
  )

  const cctToastId = useRef<string | number>('')
  const cctToastMessage = 'Canceling Split transfer'
  const {
    cancelControlTransfer,
    error: cctError,
    txHash: cctTxHash,
  } = useCancelControlTransfer()
  useTransactionPending({
    txHash: cctTxHash,
    toastId: cctToastId.current,
    toastMessage: cctToastMessage,
  })
  useTransactionError({
    error: cctError,
    toastMessage: cctToastMessage,
    toastId: cctToastId.current,
    isProcessing: isCancelingTransfer,
  })

  const cancelTransferSplit = useCallback(
    async (id: string) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      cctToastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${cctToastMessage}...`} />,
      )
      setIsCancelingTransfer(true)
      try {
        const result = await cancelControlTransfer({
          splitAddress: id,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleCancelSplitTransfer(event)

          toast.success('Transfer canceled!', {
            id: cctToastId.current,
          })
        } else {
          toast.error(`Error ${lowercaseFirstLetter(cctToastMessage)}`, {
            id: cctToastId.current,
          })
        }
      } finally {
        if (!isCanceled.current) setIsCancelingTransfer(false)
      }
    },
    [walletClient, handleCancelSplitTransfer, cancelControlTransfer],
  )

  const actToastId = useRef<string | number>('')
  const actToastMessage = 'Accepting Split transfer'
  const {
    acceptControlTransfer,
    error: actError,
    txHash: actTxHash,
  } = useAcceptControlTransfer()
  useTransactionPending({
    txHash: actTxHash,
    toastId: actToastId.current,
    toastMessage: actToastMessage,
  })
  useTransactionError({
    error: actError,
    toastMessage: actToastMessage,
    toastId: actToastId.current,
    isProcessing: isAcceptingTransfer,
  })

  const acceptTransferSplit = useCallback(
    async (id: string) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      actToastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${actToastMessage}...`} />,
      )
      setIsAcceptingTransfer(true)
      try {
        const result = await acceptControlTransfer({
          splitAddress: id,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleControlSplitTransfer(event)

          toast.success('Transfer accepted!', {
            id: actToastId.current,
          })
        } else {
          toast.error(`Error ${lowercaseFirstLetter(actToastMessage)}`, {
            id: actToastId.current,
          })
        }
      } finally {
        if (!isCanceled.current) setIsAcceptingTransfer(false)
      }
    },
    [walletClient, handleControlSplitTransfer, acceptControlTransfer],
  )

  const msiToastId = useRef<string | number>('')
  const msiToastMessage = 'Making Split immutable'
  const {
    makeSplitImmutable: sdkMakeSplitImmutable,
    error: msiError,
    txHash: msiTxHash,
  } = useMakeSplitImmutable()
  useTransactionPending({
    txHash: msiTxHash,
    toastId: msiToastId.current,
    toastMessage: msiToastMessage,
  })
  useTransactionError({
    error: msiError,
    toastMessage: msiToastMessage,
    toastId: msiToastId.current,
    isProcessing: isMakingImmutable,
  })

  const makeSplitImmutable = useCallback(
    async (id: string) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      msiToastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${msiToastMessage}...`} />,
      )
      setIsMakingImmutable(true)
      try {
        const result = await sdkMakeSplitImmutable({
          splitAddress: id,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleControlSplitTransfer(event)

          toast.success('Split made immutable!', {
            id: msiToastId.current,
          })
          navigate(`/accounts/${id}`)
        } else {
          toast.error(`Error ${lowercaseFirstLetter(msiToastMessage)}`, {
            id: msiToastId.current,
          })
        }
      } finally {
        if (!isCanceled.current) setIsMakingImmutable(false)
      }
    },
    [walletClient, sdkMakeSplitImmutable, handleControlSplitTransfer, navigate],
  )

  return {
    transferSplit,
    isTransferring,
    cancelTransferSplit,
    isCancelingTransfer,
    acceptTransferSplit,
    isAcceptingTransfer,
    makeSplitImmutable,
    isMakingImmutable,
  }
}

export function useTransferSplitV2(): {
  transferSplitV2: (data: TransferSplitForm) => Promise<void>
  makeSplitImmutableV2: (id: string) => Promise<void>
  isTransferring: boolean
  isMakingImmutable: boolean
} {
  const navigate = useNavigation()
  const [isTransferring, setIsTransferring] = useState(false)
  const [isMakingImmutable, setIsMakingImmutable] = useState(false)
  const { data: walletClient } = useWalletClient()
  const { handleControlSplitTransferV2 } = useEventHandlers()

  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])

  const ictToastId = useRef<string | number>('')
  const ictToastMessage = 'Transferring control'
  const {
    transferOwnership,
    error: ictError,
    txHash: ictTxHash,
  } = useTransferOwnership()
  useTransactionPending({
    txHash: ictTxHash,
    toastId: ictToastId.current,
    toastMessage: ictToastMessage,
  })
  useTransactionError({
    error: ictError,
    toastMessage: ictToastMessage,
    toastId: ictToastId.current,
    isProcessing: isTransferring,
  })

  const transferSplitV2 = useCallback(
    async (data: TransferSplitForm) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      ictToastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${ictToastMessage}...`} />,
      )
      setIsTransferring(true)
      try {
        const result = await transferOwnership({
          splitAddress: getAddress(data.split),
          newOwner: getAddress(data.controller),
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleControlSplitTransferV2(event)

          toast.success('Split transferred!', {
            id: ictToastId.current,
          })
          navigate(`/accounts/${data.split}`)
        } else {
          toast.error(`Error ${lowercaseFirstLetter(ictToastMessage)}`, {
            id: ictToastId.current,
          })
        }
      } finally {
        if (!isCanceled.current) setIsTransferring(false)
      }
    },
    [walletClient, transferOwnership, handleControlSplitTransferV2, navigate],
  )

  const msiToastId = useRef<string | number>('')
  const msiToastMessage = 'Making Split immutable'
  const {
    transferOwnership: sdkMakeSplitV2Immutable,
    error: msiError,
    txHash: msiTxHash,
  } = useTransferOwnership()
  useTransactionPending({
    txHash: msiTxHash,
    toastId: msiToastId.current,
    toastMessage: msiToastMessage,
  })
  useTransactionError({
    error: msiError,
    toastMessage: msiToastMessage,
    toastId: msiToastId.current,
    isProcessing: isMakingImmutable,
  })

  const makeSplitImmutableV2 = useCallback(
    async (id: string) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      msiToastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${msiToastMessage}...`} />,
      )
      setIsMakingImmutable(true)
      try {
        const result = await sdkMakeSplitV2Immutable({
          splitAddress: getAddress(id),
          newOwner: zeroAddress,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleControlSplitTransferV2(event)

          toast.success('Split made immutable!', {
            id: msiToastId.current,
          })
          navigate(`/accounts/${id}`)
        } else {
          toast.error(`Error ${lowercaseFirstLetter(msiToastMessage)}`, {
            id: msiToastId.current,
          })
        }
      } finally {
        if (!isCanceled.current) setIsMakingImmutable(false)
      }
    },
    [
      walletClient,
      sdkMakeSplitV2Immutable,
      handleControlSplitTransferV2,
      navigate,
    ],
  )

  return {
    transferSplitV2,
    isTransferring,
    makeSplitImmutableV2,
    isMakingImmutable,
  }
}

export function useDepositFunds(): (
  id: IAddress,
  token: IAddress,
  metadata: ITokenMetadata | undefined,
  amount: bigint,
  type:
    | 'split'
    | 'vest'
    | 'waterfall'
    | 'swapper'
    | 'passThroughWallet'
    | 'splitV2'
    | 'splitV2o1'
    | 'splitV2o2',
) => Promise<void> {
  const publicClient = useAppSelector(selectWeb3PublicClient)
  const { data: walletClient } = useWalletClient()
  const {
    handleSplitReceiveEth,
    handleSplitV2ReceiveEth,
    handleSplitReceiveErc20,
    handleVestingReceiveEth,
    handleVestingReceiveErc20,
    handleWaterfallReceiveEth,
    handleWaterfallReceiveErc20,
    handleSwapperReceiveEth,
    handleSwapperReceiveErc20,
    handlePassThroughWalletReceiveEth,
    handlePassThroughWalletReceiveErc20,
  } = useEventHandlers()

  return useCallback(
    async (id, token, metadata, amount, type) => {
      if (publicClient && walletClient) {
        const displayAmount = displayBigNumber({
          amount,
          tokenDecimals: metadata?.decimals,
        })
        const toastId = toast.loading(
          `Sending ${displayAmount} ${metadata?.symbol}...`,
        )

        try {
          const depositFundsTxHash = await (token === ADDRESS_ZERO
            ? walletClient.sendTransaction({
                to: id,
                value: amount,
              })
            : walletClient.writeContract({
                address: token,
                abi: erc20Abi,
                functionName: 'transfer',
                args: [id, amount],
              }))
          const transaction = await publicClient.waitForTransactionReceipt({
            hash: depositFundsTxHash,
          })
          if (transaction.status === 'success') {
            if (token === ADDRESS_ZERO) {
              const eventTopic =
                type === 'split'
                  ? encodeEventTopics({
                      abi: splitAbi,
                      eventName: 'ReceiveETH',
                    })[0]
                  : isSplitV2Type(type)
                    ? encodeEventTopics({
                        abi: SplitV2AbiETH,
                        eventName: 'ReceiveETH',
                      })[0]
                    : type === 'vest'
                      ? encodeEventTopics({
                          abi: vestingAbi,
                          eventName: 'ReceiveETH',
                        })[0]
                      : type === 'waterfall'
                        ? encodeEventTopics({
                            abi: waterfallAbi,
                            eventName: 'ReceiveETH',
                          })[0]
                        : type === 'swapper'
                          ? encodeEventTopics({
                              abi: swapperAbi,
                              eventName: 'ReceiveETH',
                            })[0]
                          : encodeEventTopics({
                              abi: passThroughWalletAbi,
                              eventName: 'ReceiveETH',
                            })[0]
              const ree = transaction.logs?.filter(
                (e) => e.topics[0] === eventTopic,
              )[0]

              if (ree)
                if (type === 'split') {
                  handleSplitReceiveEth(ree)
                } else if (isSplitV2Type(type)) {
                  handleSplitV2ReceiveEth(ree)
                } else if (type === 'vest') {
                  handleVestingReceiveEth(ree)
                } else if (type === 'waterfall') {
                  handleWaterfallReceiveEth(ree)
                } else if (type === 'swapper') {
                  handleSwapperReceiveEth(ree)
                } else {
                  handlePassThroughWalletReceiveEth(ree)
                }
            } else {
              const eventTopic = encodeEventTopics({
                abi: erc20Abi,
                eventName: 'Transfer',
              })[0]
              const tee = transaction.logs?.filter(
                (e) => e.topics[0] === eventTopic,
              )[0]

              if (tee)
                if (isSplitType(type)) {
                  handleSplitReceiveErc20(tee)
                } else if (type === 'vest') {
                  handleVestingReceiveErc20(tee)
                } else if (type === 'waterfall') {
                  handleWaterfallReceiveErc20(tee)
                } else if (type === 'swapper') {
                  handleSwapperReceiveErc20(tee)
                } else {
                  handlePassThroughWalletReceiveErc20(tee)
                }
            }
            toast.success(`${displayAmount} ${metadata?.symbol} sent!`, {
              id: toastId,
            })
          } else {
            toast.error(`Error sending ${displayAmount} ${metadata?.symbol}`, {
              id: toastId,
            })
          }
        } catch (e) {
          captureException(e)
          toast.error(
            `Error sending ${displayAmount} ${metadata?.symbol}: ${
              e.data?.message ?? e.message
            }`,
            {
              id: toastId,
            },
          )
        }
      } else if (!walletClient) {
        toast.error('Wallet not connected')
      }
    },
    [
      publicClient,
      walletClient,
      handleSplitReceiveEth,
      handleVestingReceiveEth,
      handleSplitReceiveErc20,
      handleVestingReceiveErc20,
      handleWaterfallReceiveErc20,
      handleWaterfallReceiveEth,
      handleSwapperReceiveEth,
      handleSwapperReceiveErc20,
      handlePassThroughWalletReceiveEth,
      handlePassThroughWalletReceiveErc20,
      handleSplitV2ReceiveEth,
    ],
  )
}

export function useContractWithdrawFunds(): {
  withdrawFundsCallData: (
    account: IAccountType,
    tokens: string[],
  ) => Promise<CallData[]>
  withdrawFundsBytes: (
    account: IAccountType,
    tokens: string[],
  ) => {
    splitmain?: string
    warehouse?: string[]
  }
} {
  const {
    withdrawFundsCallData: splitMainWithdrawFundsCallData,
    withdrawFundsBytes: splitMainWithdrawFundsBytes,
  } = useWithdrawFunds()
  const { warehouseWithdrawFundsCallData, warehouseWithdrawFundsBytes } =
    useWarehouseWithdrawFunds()

  const withdrawFundsCallData = useCallback(
    async (account: IAccountType, tokenIds: string[]) => {
      const multicallData = []

      const tokensToSplitMainWithdrawToContract: string[] = []
      const tokensToWarehouseWithdrawToContract: string[] = []
      tokenIds.map((token) => {
        if (
          account.splitmainBalances[token] &&
          account.splitmainBalances[token] > MIN_TOKEN_BALANCE
        ) {
          tokensToSplitMainWithdrawToContract.push(token)
        }
        if (
          account.warehouseBalances[token] &&
          account.warehouseBalances[token] > MIN_TOKEN_BALANCE
        ) {
          tokensToWarehouseWithdrawToContract.push(token)
        }
      })
      if (tokensToSplitMainWithdrawToContract.length > 0) {
        const withdrawCallData = await splitMainWithdrawFundsCallData(
          account.address,
          tokensToSplitMainWithdrawToContract,
        )
        multicallData.push(withdrawCallData)
      }
      if (tokensToWarehouseWithdrawToContract.length > 0) {
        const withdrawCallDatas = await Promise.all(
          tokensToWarehouseWithdrawToContract.map((token) =>
            warehouseWithdrawFundsCallData(account.address, token),
          ),
        )
        multicallData.push(...withdrawCallDatas)
      }

      return multicallData
    },
    [splitMainWithdrawFundsCallData, warehouseWithdrawFundsCallData],
  )

  const withdrawFundsBytes = useCallback(
    (account: IAccountType, tokenIds: string[]) => {
      const returnData: {
        splitmain?: string
        warehouse?: string[]
      } = {
        splitmain: undefined,
        warehouse: undefined,
      }

      const tokensToSplitMainWithdrawToContract: IAddress[] = []
      const tokensToWarehouseWithdrawToContract: IAddress[] = []
      tokenIds.map((token) => {
        if (
          account.splitmainBalances[token] &&
          account.splitmainBalances[token] > MIN_TOKEN_BALANCE
        ) {
          tokensToSplitMainWithdrawToContract.push(getAddress(token))
        }
        if (
          account.warehouseBalances[token] &&
          account.warehouseBalances[token] > MIN_TOKEN_BALANCE
        ) {
          tokensToWarehouseWithdrawToContract.push(getAddress(token))
        }
      })
      if (tokensToSplitMainWithdrawToContract.length > 0) {
        returnData.splitmain = splitMainWithdrawFundsBytes(
          account.address,
          tokensToSplitMainWithdrawToContract,
        )
      }
      if (tokensToWarehouseWithdrawToContract.length > 0) {
        const warehouseBytes = tokensToWarehouseWithdrawToContract.map(
          (token) => warehouseWithdrawFundsBytes(account.address, token),
        )
        returnData.warehouse = warehouseBytes
      }

      return returnData
    },
    [splitMainWithdrawFundsBytes, warehouseWithdrawFundsBytes],
  )

  return { withdrawFundsCallData, withdrawFundsBytes }
}

export function useWithdrawFunds(): {
  withdrawFunds: (account: string, tokens: string[]) => Promise<void>
  withdrawFundsCallData: (
    account: string,
    tokens: string[],
  ) => Promise<CallData>
  withdrawFundsBytes: (account: IAddress, tokens: IAddress[]) => string
  isProcessing: boolean
} {
  const chain = useAppSelector(selectWeb3Chain)
  const [isProcessing, setIsProcessing] = useState(false)
  const { data: walletClient } = useWalletClient()
  const { handleWithdrawal } = useEventHandlers()

  const splitsClient = useAppSelector(selectWeb3SplitsClient)

  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])

  const toastId = useRef<string | number>('')
  const toastMessage = 'Withdrawing funds'
  const {
    withdrawFunds: sdkWithdrawFunds,
    error,
    txHash,
  } = sdkWithdrawFundsHook()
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

  const withdrawFunds = useCallback(
    async (account: string, tokens: string[]) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const result = await sdkWithdrawFunds({
          address: account,
          tokens,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleWithdrawal(event, walletClient.chain.id)

          toast.success(
            <TransactionConfirmedMessage
              chainId={walletClient.chain.id}
              message="Funds withdrawn"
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
    [walletClient, handleWithdrawal, sdkWithdrawFunds],
  )

  const withdrawFundsCallData = async (account: string, tokens: string[]) => {
    let result
    if (splitsClient)
      result = await splitsClient.splitV1!.callData.withdrawFunds({
        address: account,
        tokens,
      })
    return result as unknown as Promise<CallData>
  }

  const withdrawFundsBytes = (account: IAddress, tokens: IAddress[]) => {
    if (!chain) return ''

    const erc20Tokens = tokens.filter((token) => token !== ADDRESS_ZERO)
    const withdrawEth = erc20Tokens.length === tokens.length ? ZERO : ONE

    const calldata = encodeFunctionData({
      abi: splitMainPolygonAbi,
      functionName: 'withdraw',
      args: [account, withdrawEth, erc20Tokens],
    })
    return calldata
  }

  return {
    withdrawFunds,
    withdrawFundsCallData,
    withdrawFundsBytes,
    isProcessing,
  }
}

export function useWarehouseWithdrawFunds(): {
  warehouseWithdrawFunds: (account: string, token: string) => Promise<void>
  warehouseWithdrawFundsCallData: (
    account: string,
    token: string,
  ) => Promise<CallData>
  warehouseWithdrawFundsBytes: (account: IAddress, token: IAddress) => string
  isProcessing: boolean
} {
  const chain = useAppSelector(selectWeb3Chain)
  const [isProcessing, setIsProcessing] = useState(false)
  const { data: walletClient } = useWalletClient()
  const { handleWarehouseWithdrawal } = useEventHandlers()

  const splitsClient = useAppSelector(selectWeb3SplitsClient)

  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])

  const toastId = useRef<string | number>('')
  const toastMessage = 'Withdrawing funds'
  const {
    withdrawWarehouse: sdkWithdrawWarehouseFunds,
    error,
    txHash,
  } = sdkWithdrawWarehouseFundsHook()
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

  const warehouseWithdrawFunds = useCallback(
    async (account: string, token: string) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const result = await sdkWithdrawWarehouseFunds({
          ownerAddress: getAddress(account),
          tokenAddress: wrapToken(getAddress(token)),
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleWarehouseWithdrawal(event, walletClient.chain.id)

          toast.success(
            <TransactionConfirmedMessage
              chainId={walletClient.chain.id}
              message="Funds withdrawn"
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
    [walletClient, handleWarehouseWithdrawal, sdkWithdrawWarehouseFunds],
  )

  const warehouseWithdrawFundsCallData = async (
    account: string,
    token: string,
  ) => {
    let result
    if (splitsClient)
      result = await splitsClient.warehouse!.callData.withdraw({
        ownerAddress: getAddress(account),
        tokenAddress: wrapToken(getAddress(token)),
      })
    return result as unknown as Promise<CallData>
  }

  const warehouseWithdrawFundsBytes = (account: IAddress, token: IAddress) => {
    if (!chain) return ''

    const calldata = encodeFunctionData({
      abi: warehouseAbi,
      functionName: 'withdraw',
      args: [getAddress(account), wrapToken(getAddress(token))],
    })
    return calldata
  }

  return {
    warehouseWithdrawFunds,
    warehouseWithdrawFundsCallData,
    warehouseWithdrawFundsBytes,
    isProcessing,
  }
}

export function useDistributeFundsCallData(): {
  distributeFundsCallData: (splitId: string, token: string) => Promise<CallData>
} {
  const { data: walletClient } = useWalletClient()
  const splitsClient = useAppSelector(selectWeb3SplitsClient)

  const distributeFundsCallData = useCallback(
    async (splitId: string, token: string) => {
      let result
      if (splitsClient)
        if (walletClient) {
          const distributorAddress = walletClient.account.address
          result = splitsClient.splitV1!.callData.distributeToken({
            splitAddress: splitId,
            token,
            distributorAddress,
          })
        } else {
          toast.error('Wallet not connected')
        }

      return result as unknown as Promise<CallData>
    },
    [walletClient, splitsClient],
  )

  return { distributeFundsCallData }
}

export function useDistributeFundsV2CallData(): {
  distributeFundsCallData: (splitId: string, token: string) => Promise<CallData>
} {
  const { data: walletClient } = useWalletClient()
  const splitsClient = useAppSelector(selectWeb3SplitsClient)

  const distributeFundsCallData = useCallback(
    async (splitId: string, token: string) => {
      let result
      if (splitsClient)
        if (walletClient) {
          const distributorAddress = walletClient.account.address
          result = splitsClient.splitV2!.callData.distribute({
            splitAddress: getAddress(splitId),
            tokenAddress: wrapToken(getAddress(token)),
            distributorAddress,
          })
        } else {
          toast.error('Wallet not connected')
        }

      return result as unknown as Promise<CallData>
    },
    [walletClient, splitsClient],
  )

  return { distributeFundsCallData }
}

export function useDistributeFunds(): {
  distributeFunds: (splitAddress: string, token: string) => void
  distributeFundsCallData: (
    splitAddress: string,
    token: string,
  ) => Promise<CallData>
  isProcessing: boolean
} {
  const { data: walletClient } = useWalletClient()
  const [isProcessing, setIsProcessing] = useState(false)
  const { handleDistributeToken } = useEventHandlers()

  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])

  const toastId = useRef<string | number>('')
  const toastMessage = 'Distributing funds'
  const { distributeToken, error, txHash } = useDistributeToken()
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

  const distributeFunds = useCallback(
    async (splitAddress: string, token: string) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const result = await distributeToken({
          splitAddress,
          token,
          distributorAddress: walletClient.account.address,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleDistributeToken(event)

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
    [walletClient, handleDistributeToken, distributeToken],
  )

  const { distributeFundsCallData: distributeCallData } =
    useDistributeFundsCallData()

  const distributeFundsCallData = useCallback(
    async (splitAddress: string, token: string) => {
      return await distributeCallData(splitAddress, token)
    },
    [distributeCallData],
  )

  return { distributeFunds, distributeFundsCallData, isProcessing }
}

export function useDistributeV2Funds(): {
  distributeFunds: (splitAddress: string, token: string) => void
  distributeFundsCallData: (
    splitAddress: string,
    token: string,
  ) => Promise<CallData>
  isProcessing: boolean
} {
  const { data: walletClient } = useWalletClient()
  const [isProcessing, setIsProcessing] = useState(false)
  const { handleDistributeTokenV2 } = useEventHandlers()

  const isCanceled = useRef<boolean>(false)
  useEffect(() => {
    return () => {
      isCanceled.current = true
    }
  }, [])

  const toastId = useRef<string | number>('')
  const toastMessage = 'Distributing funds'
  const { distributeToken, error, txHash } = useDistributeTokenV2()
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

  const distributeFunds = useCallback(
    async (splitAddress: string, token: string) => {
      if (!walletClient) {
        toast.error('Wallet not connected')
        return
      }

      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const result = await distributeToken({
          splitAddress: getAddress(splitAddress),
          tokenAddress: wrapToken(getAddress(token)),
          distributorAddress: walletClient.account.address,
          transactionOverrides: getTransactionOverrides(),
        })
        const event = result?.[0]
        if (event) {
          handleDistributeTokenV2(event, walletClient.chain.id)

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
    [walletClient, handleDistributeTokenV2, distributeToken],
  )

  const { distributeFundsCallData: distributeCallData } =
    useDistributeFundsV2CallData()

  const distributeFundsCallData = useCallback(
    async (splitAddress: string, token: string) => {
      return await distributeCallData(splitAddress, token)
    },
    [distributeCallData],
  )

  return { distributeFunds, distributeFundsCallData, isProcessing }
}

export function useLookupImmutableSplits(
  splitsData: {
    recipients: IRecipient[]
    controller: string
    distributorFee: number
  }[],
): {
  isLoading: boolean[]
  splitHashes: (string | undefined)[]
  splitExists: (boolean | undefined)[]
  splitIds: (string | undefined)[]
} {
  const chain = useAppSelector(selectWeb3Chain)
  const [isLoadingDict, setIsLoadingDict] = useState<{
    [key: string]: boolean
  }>({})
  const [loadedSplitsDict, setLoadedSplitsDict] = useState<{
    [key: string]: {
      splitId: string
      exists: boolean
    }
  }>({})

  const splitHashes = splitsData.map((data) => {
    if (data.controller !== ADDRESS_ZERO) return
    if (!isValidSplit(data.recipients, data.controller, data.distributorFee))
      return
    return getImmutableSplitHash(data.recipients, data.distributorFee)
  })

  const lookupSplit = useCallback(
    async (hash: string, recipients: IRecipient[], distributorFee: number) => {
      if (!chain) return

      const formattedDistributorFee =
        round(Number(PERCENTAGE_SCALE) * distributorFee) / 100
      const sortedRecipients = sortBy(recipients, (r) =>
        r.address.toLowerCase(),
      )
      const addresses = sortedRecipients
        ? sortedRecipients.map((r) => r.address)
        : []
      const percentAllocations = sortedRecipients
        ? sortedRecipients.map((r) => r.ownership)
        : []

      const calcHash = hashSplitV1(
        addresses,
        percentAllocations.map(
          (p) => round(Number(PERCENTAGE_SCALE) * p) / 100,
        ),
        formattedDistributorFee,
      )
      if (calcHash !== hash) return
      if (loadedSplitsDict[hash] !== undefined || isLoadingDict[hash]) return

      try {
        setIsLoadingDict({
          ...isLoadingDict,
          [hash]: true,
        })

        const splitsClient = getReadSplitsClient(chain.id)
        const { splitAddress: splitId } =
          await splitsClient.splitV1!.predictImmutableSplitAddress({
            recipients: addresses.map((address, index) => {
              return {
                address,
                percentAllocation: percentAllocations[index],
              }
            }),
            distributorFeePercent: distributorFee,
          })

        const newLoadedSplitsDict = {
          ...loadedSplitsDict,
        }
        const gqlSplitId = await splitLookup(splitId, chain.id)
        if (gqlSplitId) {
          newLoadedSplitsDict[hash] = {
            splitId,
            exists: true,
          }
        } else {
          newLoadedSplitsDict[hash] = {
            splitId,
            exists: false,
          }
        }

        setLoadedSplitsDict(newLoadedSplitsDict)
      } finally {
        setIsLoadingDict({
          ...isLoadingDict,
          [hash]: false,
        })
      }
    },
    [isLoadingDict, loadedSplitsDict, chain],
  )

  const splitHashesString = JSON.stringify(splitHashes)
  useEffect(() => {
    splitHashes.forEach((splitHash, index) => {
      if (!splitHash) return
      if (isLoadingDict[splitHash]) return
      if (loadedSplitsDict[splitHash] !== undefined) return

      lookupSplit(
        splitHash,
        splitsData[index].recipients,
        splitsData[index].distributorFee,
      )
    })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [splitHashesString, isLoadingDict, loadedSplitsDict, lookupSplit])

  return {
    splitHashes: splitHashes,
    isLoading: splitHashes.map((splitHash) =>
      splitHash ? isLoadingDict[splitHash] : false,
    ),
    splitExists: splitHashes.map((splitHash) =>
      splitHash ? loadedSplitsDict[splitHash]?.exists : undefined,
    ),
    splitIds: splitHashes.map((splitHash) =>
      splitHash ? loadedSplitsDict[splitHash]?.splitId : undefined,
    ),
  }
}

export function useLookupSplit(): {
  isLoading: (hash: string) => boolean
  splitIds: (hash: string) => {
    splitId: string
    exists: boolean
  }
  lookupSplit: (
    hash: string,
    addresses: IAddress[],
    percentAllocations: number[],
    distributorFee: number,
  ) => void
} {
  const chain = useAppSelector(selectWeb3Chain)
  const [isLoadingDict, setIsLoadingDict] = useState<{
    [key: string]: boolean
  }>({})
  const [loadedSplitsDict, setLoadedSplitsDict] = useState<{
    [key: string]: {
      splitId: string
      exists: boolean
    }
  }>({})

  const isLoading = useCallback(
    (hash: string) => {
      return isLoadingDict[hash]
    },
    [isLoadingDict],
  )

  const splitIds = useCallback(
    (hash: string) => {
      return loadedSplitsDict[hash]
    },
    [loadedSplitsDict],
  )

  const lookupSplit = useCallback(
    async (
      hash: string,
      addresses: IAddress[],
      percentAllocations: number[],
      distributorFee: number,
    ) => {
      if (!chain) return

      const formattedDistributorFee =
        round(Number(PERCENTAGE_SCALE) * distributorFee) / 100
      const calcHash = hashSplitV1(
        addresses,
        percentAllocations.map(
          (p) => round(Number(PERCENTAGE_SCALE) * p) / 100,
        ),
        formattedDistributorFee,
      )
      if (calcHash !== hash) return
      if (loadedSplitsDict[hash] !== undefined || isLoadingDict[hash]) return

      try {
        setIsLoadingDict({
          ...isLoadingDict,
          [hash]: true,
        })

        const splitsClient = getReadSplitsClient(chain.id)
        const { splitAddress: splitId } =
          await splitsClient.splitV1!.predictImmutableSplitAddress({
            recipients: addresses.map((address, index) => {
              return {
                address,
                percentAllocation: percentAllocations[index],
              }
            }),
            distributorFeePercent: distributorFee,
          })

        const newLoadedSplitsDict = {
          ...loadedSplitsDict,
        }
        const gqlSplitId = await splitLookup(splitId, chain.id)
        if (gqlSplitId) {
          newLoadedSplitsDict[hash] = {
            splitId,
            exists: true,
          }
        } else {
          newLoadedSplitsDict[hash] = {
            splitId,
            exists: false,
          }
        }

        setLoadedSplitsDict(newLoadedSplitsDict)
      } finally {
        setIsLoadingDict({
          ...isLoadingDict,
          [hash]: false,
        })
      }
    },
    [isLoadingDict, loadedSplitsDict, chain],
  )

  return { isLoading, splitIds, lookupSplit }
}

export function useLookupSplitV2(version: SplitV2Versions): {
  isLoading: (hash: string) => boolean
  splitIds: (hash: string) => {
    splitId: string
    exists: boolean
  }
  lookupSplit: (
    hash: string,
    controllerAddress: IAddress,
    addresses: IAddress[],
    percentAllocations: number[],
    distributorFee: number,
  ) => void
} {
  const chain = useAppSelector(selectWeb3Chain)
  const [isLoadingDict, setIsLoadingDict] = useState<{
    [key: string]: boolean
  }>({})
  const [loadedSplitsDict, setLoadedSplitsDict] = useState<{
    [key: string]: {
      splitId: string
      exists: boolean
    }
  }>({})

  const isLoading = useCallback(
    (hash: string) => {
      return isLoadingDict[hash]
    },
    [isLoadingDict],
  )

  const splitIds = useCallback(
    (hash: string) => {
      return loadedSplitsDict[hash]
    },
    [loadedSplitsDict],
  )

  const lookupSplit = useCallback(
    async (
      hash: string,
      controllerAddress: IAddress,
      addresses: IAddress[],
      percentAllocations: number[],
      distributorFee: number,
    ) => {
      if (!chain) return

      const formattedDistributionFee =
        round(Number(PERCENTAGE_SCALE) * distributorFee) / 100

      const sortedAllocations = percentAllocations.map((p) =>
        BigInt(round(Number(PERCENTAGE_SCALE) * p) / 100),
      )

      const totalAllocations =
        sortedAllocations.length > 0
          ? sortedAllocations.reduce((a, b) => a + b)
          : BigInt(0)
      const calcHash = hashSplitV2(
        addresses,
        sortedAllocations,
        totalAllocations,
        formattedDistributionFee,
      )

      if (calcHash !== hash) return
      if (isLoadingDict[hash]) return

      try {
        setIsLoadingDict({
          ...isLoadingDict,
          [hash]: true,
        })

        const splitsClient = getReadSplitsClient(chain.id)
        const args = {
          recipients: addresses.map((address, index) => {
            return {
              address,
              percentAllocation: percentAllocations[index],
            }
          }),
          distributorFeePercent: distributorFee,
          ownerAddress: controllerAddress,
        }
        const { splitAddress: splitId } =
          await splitsClient.splitV2!.predictDeterministicAddress({
            ...args,
            version,
          })

        const newLoadedSplitsDict = {
          ...loadedSplitsDict,
        }

        newLoadedSplitsDict[hash] = {
          splitId,
          exists: false,
        }

        setLoadedSplitsDict(newLoadedSplitsDict)
      } finally {
        setIsLoadingDict({
          ...isLoadingDict,
          [hash]: false,
        })
      }
    },
    [isLoadingDict, loadedSplitsDict, chain, version],
  )

  return { isLoading, splitIds, lookupSplit }
}

export function useLookupSplitV2Clonable(
  split: ISplit,
  chainIds: SupportedChainId[],
  currentChainId: SupportedChainId,
): {
  isClonable: boolean
  isClonableOutsideApp: boolean
  reason: string | undefined
  deployedChainIds: SupportedChainId[] | undefined
  isLoading: boolean
} {
  const [isLoadingDeployedChains, setIsLoading] = useState(false)
  const [deployedChainIds, setDeployedChainIds] = useState<SupportedChainId[]>()
  const [isDifferentPredictedAddress, setIsDifferentPredictedAddress] =
    useState<boolean>()
  const [isDifferentAddressDeployed, setIsDifferentAddressDeployed] =
    useState<boolean>()

  const accountEvents = useAppSelector((state) =>
    selectAccountEvents(state, split.address, split.chainId),
  )
  const isLoadingAccountEvents = accountEvents === undefined
  const isV2Updated = isV2SplitUpdated(split.type, accountEvents)

  // The address a copy would get follows from every recipient, so all of
  // them are loaded first.
  const dispatch = useAppDispatch()
  const hasAllMembers = split.lists?.members.complete ?? true
  useEffect(() => {
    if (!hasAllMembers)
      dispatch(
        fetchAllMembers({ address: split.address, chainId: split.chainId }),
      )
  }, [dispatch, hasAllMembers, split.address, split.chainId])
  const isArbitraryTotalAllocation = isV2SplitArbitraryTotalAllocation(split)

  const isClonable = isSplitV2Type(split.type)
    ? !isV2Updated &&
      !isDifferentPredictedAddress &&
      !isArbitraryTotalAllocation
    : false

  useEffect(() => {
    setIsLoading(true)
    const fetch = async () => {
      if (chainIds.length === 0 || !hasAllMembers) return

      const accountData = await accountLookup(split.address, chainIds)
      if (accountData) {
        setDeployedChainIds(accountData.chainIds.map(parseChainId))
      }

      if (isArbitraryTotalAllocation) {
        setIsLoading(false)
        return
      }

      if (!isSplitV2Type(split.type)) {
        setIsLoading(false)
        return
      }

      const splitsClient = getReadSplitsClient(chainIds[0])
      const args = {
        recipients: split.recipients.map((recipient) => {
          return {
            address: recipient.address,
            percentAllocation: round(
              (recipient.ownership / split.totalOwnership) * 100,
              SPLIT_RECIPIENT_MAX_DECIMALS,
            ),
          }
        }),
        distributorFeePercent: split.distributorFee / 10000,
        ownerAddress: split.controller,
      }
      const { splitAddress } =
        await splitsClient.splitV2!.predictDeterministicAddress({
          ...args,
          version: split.type as SplitV2Versions,
        })
      if (splitAddress !== split.address) {
        setIsDifferentPredictedAddress(true)
        const accountData = await accountLookup(splitAddress, [currentChainId])
        if (
          accountData &&
          accountData.chainIds.includes(currentChainId.toString())
        ) {
          setIsDifferentAddressDeployed(true)
        }
      }

      setIsLoading(false)
    }
    fetch()

    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [split])

  return {
    isClonable,
    isClonableOutsideApp:
      isClonable &&
      (isSplitV2Type(split.type) ||
        (split.type === 'split' && !isMutable(split))),
    reason: isClonable
      ? undefined
      : isSplitV2Type(split.type)
        ? isArbitraryTotalAllocation
          ? 'it is a V2 Split with an arbitrary total allocation'
          : isV2Updated
            ? 'it is a V2 Split that has been updated'
            : isDifferentAddressDeployed
              ? `there is a V2 Split with the same configuration on ${
                  CHAIN_INFO[split.chainId].label
                }`
              : isDifferentPredictedAddress
                ? 'it is a V2 Split created with a salt'
                : undefined
        : `it is ${isMutable(split) ? 'a mutable' : 'an immutable'} V1 Split`,
    deployedChainIds,
    isLoading:
      isLoadingDeployedChains || isLoadingAccountEvents || !hasAllMembers,
  }
}

// export function useERC20s(): {
//   erc20Transfer: (
//     token: string,
//     metadata: IToken,
//     recipient: string,
//     amount: BigNumber,
//   ) => Promise<boolean | undefined>
// erc20Allowance: (token: string) => Promise<BigNumber | undefined>
// erc20Approval: (
//   token: string,
//   symbol: string,
//   decimals: number,
//   amount: BigNumber,
// ) => Promise<boolean | undefined>
// erc20ApprovalEstimate: (
//   token: string,
//   amount: BigNumber,
// ) => Promise<BigNumber | undefined>
// } {
//   const account = useAppSelector(selectWeb3ConnectedAddress)
//   const provider = useProvider()
//   const splitMain = useAppSelector(selectWeb3SplitMain)
//   const { data: walletClient } = useWalletClient()

// const erc20Transfer = useCallback(
//     async (token: string, metadata: IToken, recipient: string, amount: BigNumber) => {
//     if (walletClient) {
//       const displayAmount = displayBigNumber(
//         amount,
//         undefined,
//         token.decimals,
//       )
//       const toastId = toast.loading(
//         `Transferring ${displayAmount} ${token.symbol}...`,
//       )
//       try {
//         const erc20Contract = new Contract(
//           token.address,
//           ierc20Interface,
//           walletClient,
//         )
//         const erc20TransferTx: ContractTransaction =
//           await erc20Contract.transfer(recipient, amount)
//         const erc20TransferReceipt = await erc20TransferTx.wait()
//         if (erc20TransferReceipt.status == 1) {
//           toast.success('${displayAmount} ${token.symbol} transferred!', {
//             id: toastId,
//           })
//           return true
//         } else {
//           toast.error(`Error transferring ${displayAmount} ${token.symbol}`, {
//             id: toastId,
//           })
//         }
//       } catch (e) {
//         toast.error(
//           `Error transferring ${displayAmount} ${token.symbol}: ${
//             e.data?.message ?? e.message
//           }`,
//           {
//             id: toastId,
//           },
//         )
//       }
//     } else if (!walletClient) {
//       toast.error('Please connect your wallet to transfer erc20s')
//     }
//   },
//   [walletClient],
// )

//   const erc20Allowance = useCallback(
//     async (token) => {
//       if (account && provider && splitMain?.address)
//         try {
//           return (await new Contract(
//             token,
//             ierc20Interface,
//             provider,
//           ).allowance(account, splitMain.address)) as Promise<BigNumber>
//         } catch (e) {
//           console.error(e) // eslint-disable-line no-console
//         }
//     },
//     [provider, splitMain?.address, account],
//   )

//   // token w metadata should probably be a single object arg
//   const erc20Approval = useCallback(
//     async (
//       token: string,
//       symbol: string,
//       decimals: number,
//       amount: BigNumber,
//     ) => {
//       if (walletClient && splitMain?.address) {
//         const displayAmount = displayBigNumber(amount, undefined, decimals)
//         const toastId = toast.loading(
//           `Approving ${symbol} transfer for ${displayAmount}...`,
//         )
//         try {
//           const erc20Contract = new Contract(token, ierc20Interface, walletClient)
//           const erc20ApprovalTx: ContractTransaction =
//             await erc20Contract.approve(splitMain.address, amount)
//           const erc20ApprovalReceipt = await erc20ApprovalTx.wait()
//           if (erc20ApprovalReceipt.status == 1) {
//             toast.success('${symbol} transfer for ${displayAmount} approved!', {
//               id: toastId,
//             })
//             return true
//           } else {
//             toast.error(
//               `Error approving ${symbol} transfer for ${displayAmount}`,
//               {
//                 id: toastId,
//               },
//             )
//           }
//         } catch (e) {
//           toast.error(
//             `Error approving ${symbol} transfer for ${displayAmount}: ${
//               e.data?.message ?? e.message
//             }`,
//             {
//               id: toastId,
//             },
//           )
//         }
//       } else if (!walletClient) {
//         toast.error('Please connect your wallet to approve erc20s')
//       }
//     },
//     [walletClient, splitMain?.address],
//   )

//   const erc20ApprovalEstimate = useCallback(
//     async (token: string, amount: BigNumber) => {
//       if (walletClient && splitMain?.address) {
//         try {
//           const erc20Contract = new Contract(token, ierc20Interface, walletClient)
//           return (
//             await Promise.all([
//               erc20Contract.estimateGas.approve(splitMain.address, amount),
//               walletClient.getGasPrice(),
//             ])
//           ).reduce((acc, val) => acc.mul(val), One)
//         } catch (e) {
//           console.error(e) // eslint-disable-line no-console
//         }
//       }
//     },
//     [walletClient, splitMain?.address],
//   )

// return { erc20Allowance, erc20Approval, erc20ApprovalEstimate }
//   return { erc20Transfer }
// }

// export type IMultiSendRecipient = {
//   address: string
//   amount: number
//   ens?: string
// }

// export function useMultiSend(): {
//   multiSendFunds: (
//     token: string,
//     multiSendRecipients: IMultiSendRecipient[],
//   ) => Promise<boolean | undefined>
//   multiSendFundsEstimate: (
//     token: string,
//     multiSendRecipients: IMultiSendRecipient[],
//   ) => Promise<BigNumber | undefined>
// } {
//   const splitMain = useAppSelector(selectWeb3SplitMain)
//   const { data: walletClient } = useWalletClient()

//   const multiSendFunds = useCallback(
//     async (token: string, multiSendRecipients: IMultiSendRecipient[]) => {
//       if (splitMain && walletClient) {
//         const toastId = toast.loading('Sending funds...')
//         const addresses = multiSendRecipients.map((r) => r.address)
//         const amounts = multiSendRecipients.map((r) =>
//           utils.parseEther(r.amount.toString()),
//         )
//         const totalAmount = amounts.reduce((acc, val) => acc.add(val), Zero)
//         try {
//           const multiSendFundsTx = await (token === AddressZero
//             ? splitMain.connect(walletClient).multiSend(addresses, amounts, {
//                 value: totalAmount,
//               })
//             : splitMain
//                 .connect(walletClient)
//                 .multiSendERC20(token, addresses, amounts))
//           const multiSendFundsReceipt = await multiSendFundsTx.wait()
//           if (multiSendFundsReceipt.status == 1) {
//             const msfe = multiSendFundsReceipt.events?.[0]
//             if (msfe)
//               splitMain.emit(
//                 token === AddressZero
//                   ? splitMain.filters.MultiSend()
//                   : splitMain.filters.MultiSendERC20(),
//                 ...(msfe.args ?? []),
//                 msfe,
//               )
//             toast.success('Funds sent!', {
//               id: toastId,
//             })
//             return true
//           } else {
//             toast.error('Error sending funds', {
//               id: toastId,
//             })
//             return false
//           }
//         } catch (e) {
//           toast.error(`Error sending funds: ${e.data?.message ?? e.message}`, {
//             id: toastId,
//           })
//           return false
//         }
//       } else if (!walletClient) {
//         toast.error('Please connect your wallet to send funds')
//       }
//     },
//     [splitMain, walletClient],
//   )

//   const multiSendFundsEstimate = useCallback(
//     async (token: string, multiSendRecipients: IMultiSendRecipient[]) => {
//       if (splitMain && walletClient) {
//         const addresses = multiSendRecipients.map((r) => r.address)
//         const amounts = multiSendRecipients.map((r) =>
//           utils.parseEther(r.amount.toString()),
//         )
//         const totalAmount = amounts.reduce((acc, val) => acc.add(val), Zero)
//         try {
//           return (
//             await Promise.all([
//               token === AddressZero
//                 ? splitMain
//                     .connect(walletClient)
//                     .estimateGas.multiSend(addresses, amounts, {
//                       value: totalAmount,
//                     })
//                 : splitMain
//                     .connect(walletClient)
//                     .estimateGas.multiSendERC20(token, addresses, amounts, {
//                       value: totalAmount,
//                     }),
//               walletClient.getGasPrice(),
//             ])
//           ).reduce((acc, val) => acc.mul(val), One)
//         } catch (e) {
//           console.error(e) // eslint-disable-line no-console
//         }
//       }
//     },
//     [splitMain, walletClient],
//   )

//   return { multiSendFunds, multiSendFundsEstimate }
// }
