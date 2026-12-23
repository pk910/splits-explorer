import React, { useCallback, useEffect, useState } from 'react'

import { CallData } from '@0xsplits/splits-sdk'
import { Dialog } from '@headlessui/react'
import { pick } from 'lodash'
import { AnimatePresence, motion } from 'motion/react'
import { formatEther } from 'viem'

import Modal from '~/components/Modal'
import CustomSplitIcon from '~/components/custom-icons/CustomSplitIcon'
import Button from '~/components/ui/button'
import { ADDRESS_ZERO, CHAOS_LIQUID_SPLIT_ADDRESS } from '~/constants/addresses'
import { CHAIN_INFO } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import { useEventHandlers } from '~/hooks/useEventHandler'
import { useGasPrice } from '~/hooks/useGasPrice'
import {
  useDistributeAndWithdrawforAll,
  useMulticall,
} from '~/hooks/useMulticall'
import useParseTokens from '~/hooks/useParseTokens'
import {
  useDistributeFunds,
  useDistributeV2Funds,
  useWarehouseWithdrawFunds,
  useWithdrawFunds,
} from '~/hooks/useSplitAction'
import { useTokenMetadata } from '~/hooks/useTokens'
import { selectWeb3ConnectedAddress } from '~/store/splitsSlice'
import styles from '~/styles/components/contract-detail/BalanceCard.module.scss'
import { DistributeDirection, ISplit } from '~/types'
import { getAddress } from '~/utils/addresses'
import { SHOW_USD_VALUES, displayUsd, displayUsdTotal } from '~/utils/pricing'
import { isDistributeAndWithdrawForAllChain } from '~/utils/splits'

type WithdrawOption = 'one' | 'all'
const WITHDRAW_OPTION_CONSTANT = 'all' // Currently only allowing withdraw for all

const DistributionModal = ({
  split,
  tokenIds,
  onClose,
}: {
  split: ISplit
  tokenIds: string[]
  onClose: () => void
}) => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const [isLoadingGasEstimation, setLoadingGasEstimation] =
    useState<boolean>(true)
  const {
    distributeFunds,
    distributeFundsCallData,
    isProcessing: isProcessingSplit,
  } = useDistributeFunds()

  const {
    distributeFunds: distributeV2Funds,
    distributeFundsCallData: distributeV2FundsCallData,
    isProcessing: isProcessingSplitV2,
  } = useDistributeV2Funds()

  const { warehouseWithdrawFundsCallData } = useWarehouseWithdrawFunds()
  const { withdrawFundsCallData } = useWithdrawFunds()

  const {
    runMulticall,
    runMulticallGasEstimate,
    isProcessing: isProcessingMulticall,
  } = useMulticall()

  const getDistributeCallData = useCallback(async (): Promise<CallData[]> => {
    return Promise.all(
      tokenIds.map((token) => {
        if (split.type === 'split')
          return distributeFundsCallData(split.address, token)
        else return distributeV2FundsCallData(split.address, token)
      }),
    )
  }, [distributeFundsCallData, split, tokenIds, distributeV2FundsCallData])

  // If a v1 split has funds in the warehouse, need to withdraw before distributing.
  // Same for a v2 split with funds in splitmain
  const getSplitWithdrawCallData = useCallback(async () => {
    if (split.type === 'split') {
      const tokensToWithdraw = tokenIds.filter((token) => {
        return (
          split.warehouseBalances[token] &&
          split.warehouseBalances[token] > BigInt(1)
        )
      })

      if (tokensToWithdraw.length > 0) {
        const withdraws = await Promise.all(
          tokensToWithdraw.map(async (token) => {
            return warehouseWithdrawFundsCallData(split.address, token)
          }),
        )

        return withdraws
      }
    } else {
      const tokensToWithdraw = tokenIds.filter((token) => {
        return (
          split.splitmainBalances[token] &&
          split.splitmainBalances[token] > BigInt(1)
        )
      })

      if (tokensToWithdraw.length > 0) {
        const withdraw = await withdrawFundsCallData(
          split.address,
          tokensToWithdraw,
        )

        return [withdraw]
      }
    }

    return []
  }, [split, tokenIds, warehouseWithdrawFundsCallData, withdrawFundsCallData])

  const getRecipientWithdrawCallData = useCallback(
    async (withdrawOption: WithdrawOption): Promise<CallData[]> => {
      if (withdrawOption === 'one') {
        if (!connectedAddress) return []
        if (split.type === 'split') {
          const withdraw = await withdrawFundsCallData(
            connectedAddress,
            tokenIds,
          )
          return [withdraw]
        } else {
          const withdraws = await Promise.all(
            tokenIds.map(async (token) => {
              return warehouseWithdrawFundsCallData(connectedAddress, token)
            }),
          )
          return withdraws
        }
      }

      // Withdraw for all
      if (split.type === 'split') {
        return Promise.all(
          split?.recipients.map(async (recipient) => {
            return await withdrawFundsCallData(recipient.address, tokenIds)
          }) ?? [],
        )
      } else {
        return (
          await Promise.all(
            split?.recipients.map(async (recipient) => {
              return Promise.all(
                tokenIds.map(async (tokenId) => {
                  return warehouseWithdrawFundsCallData(
                    recipient.address,
                    tokenId,
                  )
                }),
              )
            }) ?? [[]],
          )
        ).flat()
      }
    },
    [
      connectedAddress,
      withdrawFundsCallData,
      tokenIds,
      warehouseWithdrawFundsCallData,
      split,
    ],
  )

  const { address, chainId } = split
  const [gasEstimates, setGasEstimates] = useState<bigint[]>([0n, 0n])

  // NOTE: move this to parent component, if there is only 1 option modal is not
  // necessary
  //
  // Disable chaos multicall for now so we don't have to custom handle it on FE
  // Also disable for push direction splits
  const canDistributeAndWithdraw =
    address !== CHAOS_LIQUID_SPLIT_ADDRESS &&
    split.distributeDirection !== DistributeDirection.Push

  const { parseTokenToCurrency, parseTokensToCurrency } = useParseTokens()
  // The fee is shown in dollars: that needs the price of the chain's own
  // currency, which is asked for like any token's.
  useTokenMetadata(ADDRESS_ZERO, chainId)

  const selectedBalances: { [address: string]: bigint } = pick(
    split.balances,
    tokenIds,
  )

  const totalBalancesSummary = parseTokensToCurrency.summary(
    selectedBalances,
    chainId,
  )
  const nativeTokenPrice = parseTokenToCurrency(
    ADDRESS_ZERO,
    1n * 10n ** 18n,
    chainId,
  )
  // Without prices, show the fee in the chain's native token
  const displayGasFee = (gasEstimate: bigint) =>
    SHOW_USD_VALUES
      ? `~${displayUsd(nativeTokenPrice * parseFloat(formatEther(gasEstimate)))}`
      : `~${parseFloat(formatEther(gasEstimate)).toPrecision(2)} ${
          CHAIN_INFO[chainId].nativeCurrency.symbol
        }`

  const { runDistributeAndWithdrawForAll } = useDistributeAndWithdrawforAll(
    address,
    chainId,
  )
  const {
    handleWithdrawal,
    handleDistributeToken,
    handleDistributeTokenV2,
    handleWarehouseWithdrawal,
  } = useEventHandlers()

  const isProcessing =
    isProcessingSplit || isProcessingMulticall || isProcessingSplitV2

  const splitDistribute = useCallback(
    async (tokenIds: string[], withdrawOption?: WithdrawOption) => {
      if (!split?.address || !connectedAddress) return

      const splitWithdrawCallData = await getSplitWithdrawCallData()

      if (
        splitWithdrawCallData.length > 0 ||
        withdrawOption ||
        tokenIds.length > 1
      ) {
        // Doing a multicall
        const multicallActions = []
        multicallActions.push(...splitWithdrawCallData)
        const splitDistributes = await Promise.all(
          tokenIds.map(async (token) => {
            let distributeCall
            if (split.type === 'split') {
              distributeCall = await distributeFundsCallData(
                split.address,
                token,
              )
            } else {
              distributeCall = await distributeV2FundsCallData(
                split.address,
                getAddress(token),
              )
            }
            return distributeCall
          }),
        )
        multicallActions.push(...splitDistributes)

        let multicallAction = 'Distribution'
        if (withdrawOption) {
          const withdraws = await getRecipientWithdrawCallData(withdrawOption)
          multicallActions.push(...withdraws)
          multicallAction = 'Distribution & withdrawal'
        }
        runMulticall(multicallActions, multicallAction, (events) => {
          handleDistributeToken(events ?? [])
          handleWithdrawal(events ?? [])
          handleDistributeTokenV2(events ?? [])
          handleWarehouseWithdrawal(events ?? [])
        })
      } else {
        // Doing a single transaction
        if (split.type === 'split') distributeFunds(split.address, tokenIds[0])
        else distributeV2Funds(split.address, getAddress(tokenIds[0]))
      }
    },
    [
      connectedAddress,
      split?.address,
      distributeFunds,
      distributeFundsCallData,
      getRecipientWithdrawCallData,
      handleDistributeToken,
      handleWithdrawal,
      handleWarehouseWithdrawal,
      runMulticall,
      distributeV2Funds,
      distributeV2FundsCallData,
      split?.type,
      handleDistributeTokenV2,
      getSplitWithdrawCallData,
    ],
  )

  const { gasPrice } = useGasPrice(chainId)

  const getEstimates = useCallback(async () => {
    if (!gasPrice) return

    // is this necessary?
    const priorityFee = 0n //await publicClient.estimateMaxPriorityFeePerGas()
    let distributeCallData
    if (tokenIds.length === 1) {
      if (split.type === 'split')
        distributeCallData = [
          await distributeFundsCallData(split.address, tokenIds[0]),
        ]
      else {
        distributeCallData = [
          await distributeV2FundsCallData(split.address, tokenIds[0]),
        ]
      }
    } else {
      distributeCallData = await getDistributeCallData()
    }

    const splitWithdrawCallData = await getSplitWithdrawCallData()

    const distributeGasEstimate = await runMulticallGasEstimate([
      ...splitWithdrawCallData,
      ...distributeCallData,
    ])

    const withdrawCallData = await getRecipientWithdrawCallData(
      WITHDRAW_OPTION_CONSTANT,
    )

    const distributeAndWithdrawGasEstimate = await runMulticallGasEstimate([
      ...splitWithdrawCallData,
      ...distributeCallData,
      ...withdrawCallData,
    ])

    setGasEstimates([
      (distributeGasEstimate ?? 0n) * (gasPrice + priorityFee),
      (distributeAndWithdrawGasEstimate ?? 0n) * (gasPrice + priorityFee),
    ])
    setLoadingGasEstimation(false)
  }, [
    tokenIds,
    getSplitWithdrawCallData,
    runMulticallGasEstimate,
    getRecipientWithdrawCallData,
    gasPrice,
    split.type,
    split.address,
    distributeFundsCallData,
    distributeV2FundsCallData,
    getDistributeCallData,
  ])

  useEffect(() => {
    getEstimates()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const handleDistribute = async (withdrawOption?: WithdrawOption) => {
    if (isProcessing) {
      return
    }
    if (
      withdrawOption === 'all' &&
      isDistributeAndWithdrawForAllChain(chainId) &&
      split.type === 'split'
    ) {
      // TODO: can we incorporate the split withdraw here?
      await runDistributeAndWithdrawForAll(
        tokenIds.map((token) => getAddress(token)),
        (events) => {
          handleDistributeToken(events ?? [])
          handleWithdrawal(events ?? [])
        },
      )
      onClose()
    } else {
      await splitDistribute(tokenIds, withdrawOption)
      onClose()
    }
  }

  return (
    <Modal onClose={onClose}>
      <>
        <Dialog.Overlay className="fixed inset-0 bg-black/40 backdrop-blur-sm backdrop-brightness-50 dark:backdrop-brightness-0" />

        <div className={styles['distribute-funds-modal-outer']}>
          <AnimatePresence>
            <motion.div
              initial={{ opacity: 0 }}
              animate={{ opacity: 1, y: 0 }}
              exit={{ opacity: 0 }}
            >
              <div
                className={
                  canDistributeAndWithdraw
                    ? styles['distribute-funds-modal-wrap']
                    : `${styles['distribute-funds-modal-wrap']} ${styles['distribute-funds-modal-wrap-single']}`
                }
              >
                {canDistributeAndWithdraw && (
                  <div className={styles['divider']}></div>
                )}
                {/* <div className="text-s">Distribution Options</div> */}
                <div
                  className={
                    canDistributeAndWithdraw
                      ? styles['distribution-options-wrap']
                      : styles['distribution-options-wrap-single']
                  }
                >
                  <div className={styles['distribution-option']}>
                    <div>
                      <h1>
                        {canDistributeAndWithdraw
                          ? 'Distribute Only'
                          : 'Distribute'}
                      </h1>
                      <p>
                        {canDistributeAndWithdraw
                          ? 'Balance(s) will be distributed among the recipients. Recipients will need to withdraw their funds separately.'
                          : 'Balance(s) will be distributed and then immediately withdrawn for all the recipients.'}
                      </p>
                    </div>
                    <div>
                      {SHOW_USD_VALUES && (
                        <div
                          className={styles['distribute-funds-modal-line-item']}
                        >
                          <div>Total to distribute</div>
                          <div>{displayUsdTotal(totalBalancesSummary)}</div>
                        </div>
                      )}
                      <div
                        className={styles['distribute-funds-modal-line-item']}
                      >
                        <div>Network fee (gas)</div>
                        <div>
                          {isLoadingGasEstimation
                            ? '...'
                            : displayGasFee(gasEstimates[0])}
                        </div>
                      </div>
                      <Button
                        fullWidth
                        onClick={() => {
                          handleDistribute()
                        }}
                      >
                        <div className="flex w-full flex-row items-center justify-between">
                          <div>Distribute</div>
                          <CustomSplitIcon />
                        </div>
                      </Button>
                    </div>
                  </div>
                  {canDistributeAndWithdraw && (
                    <div className={styles['distribution-option']}>
                      <div>
                        <h1>Distribute and Withdraw</h1>
                        <p>
                          Balance(s) will be distributed and then immediately
                          withdrawn for all the recipients. This costs more
                          since it batches multiple transactions together.
                        </p>
                      </div>
                      <div>
                        {SHOW_USD_VALUES && (
                          <div
                            className={
                              styles['distribute-funds-modal-line-item']
                            }
                          >
                            <div>Total to distribute</div>
                            <div>{displayUsdTotal(totalBalancesSummary)}</div>
                          </div>
                        )}
                        <div
                          className={styles['distribute-funds-modal-line-item']}
                        >
                          <div>Network fee (gas)</div>
                          <div>
                            {isLoadingGasEstimation
                              ? '...'
                              : displayGasFee(gasEstimates[1])}
                          </div>
                        </div>
                        <Button
                          fullWidth
                          onClick={() => {
                            handleDistribute(WITHDRAW_OPTION_CONSTANT)
                          }}
                        >
                          <div className="flex w-full flex-row items-center justify-between">
                            <div>Distribute and Withdraw</div>
                            <CustomSplitIcon />
                          </div>
                        </Button>
                      </div>
                    </div>
                  )}
                </div>
              </div>
            </motion.div>
          </AnimatePresence>
        </div>
      </>
    </Modal>
  )
}

export default DistributionModal
