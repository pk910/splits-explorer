import React, { useCallback, useRef, useState } from 'react'

import { CallData } from '@0xsplits/splits-sdk'
import { splitMainPolygonAbi } from '@0xsplits/splits-sdk/constants/abi'
import { useMulticall as sdkMulticallHook } from '@0xsplits/splits-sdk-react'
import { toast } from 'sonner'
import { encodeEventTopics, getContract, Log } from 'viem'
import { useWalletClient } from 'wagmi'

import {
  TransactionConfirmedMessage,
  WalletApprovalPendingMessage,
} from '~/components/Toast'
import {
  ADDRESS_ZERO,
  DISTRIBUTE_AND_WITHDRAW_ADDRESS,
} from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import { useTransactionError, useTransactionPending } from '~/hooks/utils'
import {
  selectAccount,
  selectWeb3Chain,
  selectWeb3PublicClient,
  selectWeb3SplitsClient,
} from '~/store/splitsSlice'
import { IAddress } from '~/types'
import { validateSplit } from '~/utils/account'
import { lowercaseFirstLetter } from '~/utils/display'
import { distributeAndWithdrawAbi } from '~/utils/distributeAndWithdraw'
import { captureException } from '~/utils/errors'
import { getTransactionOverrides } from '~/utils/requests'
import { isDistributeAndWithdrawForAllChain } from '~/utils/splits'

export const useMulticall = (): {
  runMulticall: (
    calls: CallData[],
    toastString: string,
    onSuccess?: (events: Log[]) => void,
  ) => Promise<void>
  runMulticallGasEstimate: (calls: CallData[]) => Promise<bigint | undefined>
  isProcessing: boolean
} => {
  const [isProcessing, setIsProcessing] = useState(false)
  const { data: walletClient } = useWalletClient()

  const splitsClient = useAppSelector(selectWeb3SplitsClient)

  const toastId = useRef<string | number>('')
  const toastMessage = useRef<string>('Running')
  const { multicall: sdkMulticall, error, txHash } = sdkMulticallHook()
  useTransactionPending({
    txHash,
    toastId: toastId.current,
    toastMessage: toastMessage.current,
  })
  useTransactionError({
    error,
    toastMessage: toastMessage.current,
    toastId: toastId.current,
    isProcessing,
  })

  const runMulticall = useCallback(
    async (
      calls: CallData[],
      toastString: string,
      onSuccess?: (events: Log[]) => void,
    ) => {
      if (!walletClient) return

      if (calls.length < 2)
        throw new Error('Should not be using multicall with a single call')

      toastMessage.current = `Running ${lowercaseFirstLetter(toastString)}`
      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage.current}...`} />,
      )
      setIsProcessing(true)
      try {
        const result = await sdkMulticall({
          calls,
          transactionOverrides: getTransactionOverrides(),
        })
        if (result) {
          if (onSuccess) onSuccess(result)
          toast.success(
            <TransactionConfirmedMessage
              chainId={walletClient.chain.id}
              message={`${toastString} complete`}
              transactionId={result[0]?.transactionHash}
            />,
            { id: toastId.current },
          )
        } else {
          toast.error(`Error running ${lowercaseFirstLetter(toastString)}`, {
            id: toastId.current,
          })
        }
      } catch (e) {
        captureException(e)
        // if this breaks, try https://github.com/authereum/eth-revert-reason
        // or e.error?.message ? try testnet, might be hardhat issue
        toast.error(
          `Error running ${lowercaseFirstLetter(toastString)}: ${
            e.data?.message ?? e.message
          }`,
          {
            id: toastId.current,
          },
        )
      } finally {
        setIsProcessing(false)
      }
    },
    [walletClient, sdkMulticall],
  )

  const runMulticallGasEstimate = useCallback(
    async (calls: CallData[]) => {
      if (!splitsClient) return
      const gasEstimate = await splitsClient.estimateGas.multicall({
        calls,
      })
      return BigInt(gasEstimate.toString())
    },
    [splitsClient],
  )

  return { runMulticall, runMulticallGasEstimate, isProcessing }
}

export const useDistributeAndWithdrawforAll = (
  splitAddress: IAddress,
  chainId: SupportedChainId,
): {
  runDistributeAndWithdrawForAll: (
    tokens: IAddress[],
    onSuccess?: (events: Log[]) => void,
  ) => Promise<void>
  isProcessing: boolean
} => {
  const [isProcessing, setIsProcessing] = useState(false)
  const [txHash, setTxHash] = useState<string | undefined>(undefined)
  const [error, setError] = useState()
  const { data: walletClient } = useWalletClient()
  const publicClient = useAppSelector(selectWeb3PublicClient)
  const chain = useAppSelector(selectWeb3Chain)
  const split = validateSplit(
    useAppSelector((state) => selectAccount(state, splitAddress, chainId)),
  )
  const splitsClient = useAppSelector(selectWeb3SplitsClient)

  const toastId = useRef<string | number>('')
  const toastString = 'Distribute and withdraw'
  const toastMessage = `Running ${lowercaseFirstLetter(
    toastString,
  ).toLowerCase()}`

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

  const runDistributeAndWithdrawForAll = useCallback(
    async (tokens: IAddress[], onSuccess?: (events: Log[]) => void) => {
      if (!publicClient || !walletClient || !chain || !split || !splitsClient)
        return

      if (!isDistributeAndWithdrawForAllChain(chain.id))
        throw new Error(`Use multicall on this chain ${chain.id}`)

      const dawContract = getContract({
        address: DISTRIBUTE_AND_WITHDRAW_ADDRESS,
        abi: distributeAndWithdrawAbi,
        client: walletClient,
      })

      const sortedRecipients = split.recipients.slice().sort((a, b) => {
        if (a.address.toLowerCase() > b.address.toLowerCase()) return 1
        return -1
      })
      const [accounts, percentAllocations] = sortedRecipients.reduce(
        (acc, recipient) => {
          acc[0].push(recipient.address)
          acc[1].push(BigInt(recipient.ownership))

          return acc
        },
        [[] as IAddress[], [] as bigint[]],
      )
      const distributorFee = BigInt(split.distributorFee)

      toastId.current = toast.loading(
        <WalletApprovalPendingMessage message={`${toastMessage}...`} />,
      )
      setIsProcessing(true)
      try {
        const txHash = await dawContract.write.distributeAndWithdrawForAll([
          split.address,
          accounts,
          percentAllocations.map((val) => Number(val)),
          Number(distributorFee),
          walletClient.account.address,
          tokens.includes(ADDRESS_ZERO) ? BigInt(1) : BigInt(0),
          tokens.filter((token) => token !== ADDRESS_ZERO),
        ])
        setTxHash(txHash)

        const events = await splitsClient.getTransactionEvents({
          txHash,
          eventTopics: [
            encodeEventTopics({
              abi: splitMainPolygonAbi,
              eventName: 'DistributeETH',
            })[0],
            encodeEventTopics({
              abi: splitMainPolygonAbi,
              eventName: 'DistributeERC20',
            })[0],
            encodeEventTopics({
              abi: splitMainPolygonAbi,
              eventName: 'Withdrawal',
            })[0],
          ],
        })
        if (events) {
          if (onSuccess) onSuccess(events)
          toast.success(
            <TransactionConfirmedMessage
              chainId={walletClient.chain.id}
              message={`${toastString} complete`}
              transactionId={txHash}
            />,
            { id: toastId.current },
          )
        } else {
          toast.error(
            `Error running ${lowercaseFirstLetter(toastString).toLowerCase()}`,
            {
              id: toastId.current,
            },
          )
        }
      } catch (e) {
        setError(e)
        captureException(e)
        // if this breaks, try https://github.com/authereum/eth-revert-reason
        // or e.error?.message ? try testnet, might be hardhat issue
        toast.error(
          `Error running ${lowercaseFirstLetter(toastString).toLowerCase()}: ${
            e.data?.message ?? e.message
          }`,
          {
            id: toastId.current,
          },
        )
      } finally {
        setIsProcessing(false)
      }
    },
    [chain, publicClient, walletClient, split, splitsClient, toastMessage],
  )

  return { runDistributeAndWithdrawForAll, isProcessing }
}
