import React, { useCallback } from 'react'

import { round } from 'lodash'

import Message from '~/components/Message'
import { SecondarySegment } from '~/components/Segment'
import SelectableList from '~/components/SelectableList'
import UsdTotal from '~/components/UsdTotal'
import AddMissingTokens, {
  NoBalances,
} from '~/components/account-detail/AddMissingTokens'
import { CHAOS_LIQUID_SPLIT_ADDRESS } from '~/constants/addresses'
import { MIN_TOKEN_BALANCE } from '~/constants/splits'
import { useAppSelector } from '~/hooks/redux'
import { useEventHandlers } from '~/hooks/useEventHandler'
import { useDistributeFunds as useDistributeLiquidSplit } from '~/hooks/useLiquidSplitActions'
import {
  useDistributeAndWithdrawforAll,
  useMulticall,
} from '~/hooks/useMulticall'
import useParseTokens from '~/hooks/useParseTokens'
import {
  useContractWithdrawFunds,
  useDistributeFunds,
  useDistributeV2Funds,
  useWarehouseWithdrawFunds,
  useWithdrawFunds,
} from '~/hooks/useSplitAction'
import {
  selectAccount,
  selectWeb3Chain,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import {
  DistributeDirection,
  IAccount,
  IAddress,
  IBalance,
  ILiquidSplit,
  ISplit,
} from '~/types'
import {
  checkForBalance,
  validateLiquidSplit,
  validateSplit,
} from '~/utils/account'
import { getAddress } from '~/utils/addresses'
import { displayUsdTotal } from '~/utils/pricing'
import {
  getSplitEarnings,
  isDistributeAndWithdrawForAllChain,
} from '~/utils/splits'

export const SplitEarnings = ({
  split,
  render,
}: {
  split: ISplit | ILiquidSplit
  render?: (distributed: IBalance, balances: IBalance) => JSX.Element
}): JSX.Element => {
  const { parseTokensToCurrency } = useParseTokens()

  const earnings = getSplitEarnings(split)

  const totalEarningsSummary = parseTokensToCurrency.summary(
    earnings,
    split.chainId,
  )
  const totalDistributedSummary = parseTokensToCurrency.summary(
    split.distributions,
    split.chainId,
  )

  if (render) return render(split.distributions, split.balances)

  return (
    <SecondarySegment
      title={'Total earned'}
      count={<UsdTotal total={totalEarningsSummary} />}
      body={
        <div className="space-y-6">
          {split.distributorFee > 0 && checkForBalance(split.balances) && (
            <Message variant="info">
              <>
                Earn&nbsp;
                <span className="font-semibold">
                  {round(
                    (split.distributorFee / split.totalOwnership) * 100,
                    6,
                  )}
                  %
                </span>
                &nbsp;of each balance distributed
              </>
            </Message>
          )}
          {!checkForBalance(split.balances) && <NoBalances account={split} />}
          {checkForBalance(split.balances) ||
          checkForBalance(split.distributions) ? (
            <>
              {checkForBalance(split.balances) && (
                <SplitBalances account={split} />
              )}
              {checkForBalance(split.distributions) && (
                <SelectableList
                  title={'Distributed'}
                  tooltip={'These have been distributed to recipients'}
                  count={displayUsdTotal(totalDistributedSummary)}
                  listItems={Object.keys(split.distributions).map((token) => {
                    return {
                      id: token,
                      token,
                      amount: split.distributions[token],
                    }
                  })}
                  chainId={split.chainId}
                />
              )}
            </>
          ) : (
            <div className="space-y-3">
              <div className="rounded-sm bg-gray-50 p-3 text-xs leading-relaxed dark:bg-gray-800">
                This Split&apos;s earnings will show up here once funds have
                been received.
              </div>
            </div>
          )}
        </div>
      }
    />
  )
}

const SplitBalances = ({ account }: { account: IAccount }): JSX.Element => {
  const { address, chainId } = account

  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const split = validateSplit(
    useAppSelector((state) => selectAccount(state, address, chainId)),
  )
  const liquidSplit = validateLiquidSplit(
    useAppSelector((state) => selectAccount(state, address, chainId)),
  )
  const displaySplit = split ?? liquidSplit
  if (!displaySplit)
    throw new Error(`Address is neither split nor liquid split: ${address}`)

  const chain = useAppSelector(selectWeb3Chain)

  const isCurrentRecipient = split
    ? split.recipients.reduce((acc, recipient) => {
        if (acc) return true
        if (recipient.address.toLowerCase() === connectedAddress?.toLowerCase())
          return true
        return false
      }, false)
    : (liquidSplit?.holders.reduce((acc, holder) => {
        if (acc) return true
        if (holder.address.toLowerCase() === connectedAddress?.toLowerCase())
          return true
        return false
      }, false) ?? false)
  // Disable chaos multicall for now so we don't have to custom handle it on FE
  const canDistributeAndWithdraw = address !== CHAOS_LIQUID_SPLIT_ADDRESS

  const { parseTokensToCurrency } = useParseTokens()
  const totalBalancesSummary = parseTokensToCurrency.summary(
    displaySplit.balances,
    chainId,
  )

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

  const {
    distributeFunds: distributeLiquidSplit,
    distributeFundsCallData: distributeLiquidSplitCallData,
    isProcessing: isProcessingLiquidSplit,
  } = useDistributeLiquidSplit(liquidSplit)
  const { withdrawFundsCallData } = useContractWithdrawFunds()
  const { withdrawFundsCallData: splitmainWithdrawFundsCallData } =
    useWithdrawFunds()
  const { warehouseWithdrawFundsCallData } = useWarehouseWithdrawFunds()
  const { runMulticall, isProcessing: isProcessingMulticall } = useMulticall()
  const { runDistributeAndWithdrawForAll } = useDistributeAndWithdrawforAll(
    address,
    chainId,
  )
  const { handleWithdrawal, handleDistributeToken, handleWarehouseWithdrawal } =
    useEventHandlers()

  const isProcessing =
    isProcessingSplit ||
    isProcessingLiquidSplit ||
    isProcessingMulticall ||
    isProcessingSplitV2

  const splitDistribute = useCallback(
    async (tokenIds: string[], withdrawOption?: 'one' | 'all') => {
      if (!split?.address || !connectedAddress) return
      // Distributing needs the exact recipients, which the indexer could not
      // determine for this split.
      if (split.recipientsUnknown) return

      if (withdrawOption || tokenIds.length > 1) {
        // Doing a multicall
        const multicallActions = []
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
          if (withdrawOption === 'one') {
            if (split.type === 'split') {
              const withdrawCallData = await splitmainWithdrawFundsCallData(
                connectedAddress,
                tokenIds,
              )
              multicallActions.push(withdrawCallData)
            } else {
              const withdraws = await Promise.all(
                tokenIds.map(async (token) => {
                  return warehouseWithdrawFundsCallData(connectedAddress, token)
                }),
              )
              multicallActions.push(...withdraws)
            }
          } else {
            const recipientWithdraws = await Promise.all(
              split?.recipients.map(async (recipient) => {
                return await splitmainWithdrawFundsCallData(
                  recipient.address,
                  tokenIds,
                )
              }) ?? [],
            )
            multicallActions.push(...recipientWithdraws)
          }
          multicallAction = 'Distribution & withdrawal'
        }
        runMulticall(multicallActions, multicallAction, (events) => {
          handleDistributeToken(events ?? [])
          handleWithdrawal(events ?? [])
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
      split?.recipients,
      split?.recipientsUnknown,
      distributeFunds,
      distributeFundsCallData,
      handleDistributeToken,
      handleWithdrawal,
      handleWarehouseWithdrawal,
      runMulticall,
      splitmainWithdrawFundsCallData,
      distributeV2Funds,
      distributeV2FundsCallData,
      split?.type,
      warehouseWithdrawFundsCallData,
    ],
  )

  const liquidSplitDistribute = useCallback(
    async (tokenIds: IAddress[], withdrawOption?: 'one' | 'all') => {
      if (!connectedAddress) return

      const multicallActions = []

      const withdrawCallData = await withdrawFundsCallData(
        liquidSplit!,
        tokenIds,
      )
      if (withdrawCallData.length > 0)
        multicallActions.push(...withdrawCallData)

      if (
        multicallActions.length > 0 ||
        tokenIds.length > 1 ||
        withdrawOption
      ) {
        // Doing a multicall
        const liquidSplitDistributes = await Promise.all(
          tokenIds.map(async (token) => {
            return await distributeLiquidSplitCallData(token)
          }),
        )
        multicallActions.push(...liquidSplitDistributes)

        let multicallAction = 'Distribution'
        if (withdrawOption) {
          if (withdrawOption === 'one') {
            const withdrawCallData = await splitmainWithdrawFundsCallData(
              connectedAddress,
              tokenIds,
            )
            multicallActions.push(withdrawCallData)
          } else {
            const recipientWithdraws = await Promise.all(
              liquidSplit?.holders.map(async (holder) => {
                return await splitmainWithdrawFundsCallData(
                  holder.address,
                  tokenIds,
                )
              }) ?? [],
            )
            multicallActions.push(...recipientWithdraws)
          }
          multicallAction = 'Distribution & withdrawal'
        }
        runMulticall(multicallActions, multicallAction, (events) => {
          handleWithdrawal(events ?? [])
          handleWarehouseWithdrawal(events ?? [])
          handleDistributeToken(events ?? [])
          handleWithdrawal(events ?? [])
        })
      } else {
        // Doing a single transaction
        distributeLiquidSplit(tokenIds[0])
      }
    },
    [
      connectedAddress,
      liquidSplit,
      distributeLiquidSplit,
      distributeLiquidSplitCallData,
      handleDistributeToken,
      handleWithdrawal,
      handleWarehouseWithdrawal,
      runMulticall,
      withdrawFundsCallData,
      splitmainWithdrawFundsCallData,
    ],
  )

  return (
    <>
      <SelectableList
        title={'Balances'}
        tooltip={'Anyone can distribute these balances'}
        controls={<AddMissingTokens account={displaySplit} />}
        isFiltered
        isOneAtATime={address === CHAOS_LIQUID_SPLIT_ADDRESS}
        count={displayUsdTotal(totalBalancesSummary)}
        listItems={Object.keys(displaySplit.balances)
          .map((token) => {
            return {
              id: token,
              token,
              amount: displaySplit.balances[token],
            }
          })
          .filter(({ amount }) => amount > MIN_TOKEN_BALANCE)}
        submitOptions={[
          {
            buttonFullText: 'Distribute',
            submitActionFn: (tokenIds) => {
              if (liquidSplit) {
                liquidSplitDistribute(
                  tokenIds.map((token) => getAddress(token)),
                )
              } else {
                splitDistribute(tokenIds)
              }
            },
          },
          ...(isCurrentRecipient &&
          canDistributeAndWithdraw &&
          split?.distributeDirection === DistributeDirection.Pull
            ? [
                {
                  buttonFullText: 'Distribute & withdraw for myself',
                  submitActionFn: (tokenIds: string[]) => {
                    const withdrawOption = 'one'
                    if (liquidSplit) {
                      liquidSplitDistribute(
                        tokenIds.map((token) => getAddress(token)),
                        withdrawOption,
                      )
                    } else {
                      splitDistribute(tokenIds, withdrawOption)
                    }
                  },
                },
              ]
            : []),
          ...(canDistributeAndWithdraw && split?.type === 'split'
            ? [
                {
                  buttonFullText: 'Distribute & withdraw for all',
                  submitActionFn: (tokenIds: string[]) => {
                    const withdrawOption = 'all'
                    if (liquidSplit) {
                      liquidSplitDistribute(
                        tokenIds.map((token) => getAddress(token)),
                        withdrawOption,
                      )
                    } else {
                      if (isDistributeAndWithdrawForAllChain(chain?.id)) {
                        runDistributeAndWithdrawForAll(
                          tokenIds.map((token) => getAddress(token)),
                          (events) => {
                            handleDistributeToken(events ?? [])
                            handleWithdrawal(events ?? [])
                          },
                        )
                      } else {
                        splitDistribute(tokenIds, withdrawOption)
                      }
                    }
                  },
                },
              ]
            : []),
        ]}
        isActionProcessing={isProcessing}
        chainId={chainId}
      />
    </>
  )
}
