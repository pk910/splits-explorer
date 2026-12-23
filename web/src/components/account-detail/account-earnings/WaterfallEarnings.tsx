import React, { useCallback } from 'react'

import { CallData } from '@0xsplits/splits-sdk'
import { InformationCircleIcon } from '@heroicons/react/20/solid'
import { flatMap, uniq } from 'lodash'

import { SecondarySegment } from '~/components/Segment'
import SelectableList from '~/components/SelectableList'
import TokenLogo from '~/components/TokenLogo'
import Tooltip from '~/components/Tooltip'
import AddMissingTokens from '~/components/account-detail/AddMissingTokens'
import { ADDRESS_ZERO } from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import { MIN_TOKEN_BALANCE, ONE, ZERO } from '~/constants/splits'
import { useAppSelector } from '~/hooks/redux'
import { useDisplayName } from '~/hooks/useENS'
import { useEventHandlers } from '~/hooks/useEventHandler'
import { useMulticall } from '~/hooks/useMulticall'
import useParseTokens from '~/hooks/useParseTokens'
import {
  useContractWithdrawFunds,
  useDistributeFunds,
  useWarehouseWithdrawFunds,
  useWithdrawFunds,
} from '~/hooks/useSplitAction'
import { useTokenMetadata } from '~/hooks/useTokens'
import {
  useRecoverNonWaterfallFunds,
  useWaterfallFunds,
} from '~/hooks/useWaterfallActions'
import { selectAccounts, selectWeb3ConnectedAddress } from '~/store/splitsSlice'
import { IBalance, ISplit, IWaterfallModule } from '~/types'
import { validateSplit } from '~/utils/account'
import { shortenAddress } from '~/utils/addresses'
import { displayBigNumber } from '~/utils/display'
import { displayUsdTotal } from '~/utils/pricing'
import { isSplitV2Type } from '~/utils/splits'
import { getWaterfallTotals } from '~/utils/waterfall'

const WaterfallEarnings = ({
  waterfallModule,
  render,
}: {
  waterfallModule: IWaterfallModule
  render?: (distributed: IBalance, balances: IBalance) => JSX.Element
}): JSX.Element => {
  const { parseTokensToCurrency } = useParseTokens()
  const { funded: totalWaterfallFunding } = getWaterfallTotals(waterfallModule)

  if (render)
    return render(waterfallModule.distributions, waterfallModule.balances)

  return (
    <SecondarySegment
      title={'Earnings'}
      count={displayUsdTotal(
        parseTokensToCurrency.summary(
          { [waterfallModule.token]: totalWaterfallFunding },
          waterfallModule.chainId,
        ),
      )}
      body={
        <div className="space-y-6">
          <WaterfallBalances waterfallModule={waterfallModule} />
          <WaterfallDistributions waterfallModule={waterfallModule} />
        </div>
      }
    />
  )
}

const WaterfallBalances = ({
  waterfallModule,
}: {
  waterfallModule: IWaterfallModule
}): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  const {
    handleDistributeToken,
    handleWithdrawal,
    handleWarehouseWithdrawal,
    handleWaterfallFunds,
    handleRecoverNonWaterfallFunds,
  } = useEventHandlers()
  const { runMulticall, isProcessing: isRunningMulticall } = useMulticall()
  const {
    waterfallFunds,
    waterfallFundsCallData,
    isProcessing: isWaterfallingFunds,
  } = useWaterfallFunds(waterfallModule.address)
  const {
    recoverNonWaterfallFunds,
    recoverNonWaterfallFundsCallData,
    isProcessing: isRecoveringFunds,
  } = useRecoverNonWaterfallFunds(waterfallModule.address)
  const { withdrawFundsCallData: splitmainWithdrawFundsCallData } =
    useWithdrawFunds()
  const { warehouseWithdrawFundsCallData } = useWarehouseWithdrawFunds()
  const { withdrawFundsCallData } = useContractWithdrawFunds()
  const { parseTokensToCurrency } = useParseTokens()
  const { distributeFundsCallData } = useDistributeFunds()

  const recoverTrancheIndex = waterfallModule.tranches.findIndex(
    (t) => t.recipient === waterfallModule.nonWaterfallRecipient,
  )
  const recoverAddress =
    waterfallModule.nonWaterfallRecipient === ADDRESS_ZERO
      ? waterfallModule.tranches[waterfallModule.tranches.length - 1].recipient
      : waterfallModule.nonWaterfallRecipient
  const recoverUser =
    waterfallModule.nonWaterfallRecipient === ADDRESS_ZERO
      ? 'the residual tranche'
      : recoverTrancheIndex > -1
        ? recoverTrancheIndex === waterfallModule.tranches.length - 1
          ? 'the residual tranche'
          : `tranche ${recoverTrancheIndex + 1}`
        : shortenAddress(waterfallModule.nonWaterfallRecipient)

  const trancheAccounts = waterfallModule.tranches.map((tranche) => {
    return { address: tranche.recipient, chainId: waterfallModule.chainId }
  })
  const trancheSplits = useAppSelector((state) =>
    selectAccounts(state, trancheAccounts),
  ).map((account) => validateSplit(account))

  const isConnectedUserSplitRecipient = trancheSplits.some((split) => {
    if (!split) return false
    return split.recipients.some(
      (recipient) => recipient.address === connectedAddress,
    )
  })
  const waterfallHasSplitRecipients = trancheSplits.some(
    (split) => split !== undefined,
  )

  const waterfallAndRecoverFunds = useCallback(
    async (tokenIds: string[]) => {
      const waterfallFundsCalls: CallData[] = []
      const recoverNonWaterfallFundsCalls: CallData[] = []

      await Promise.all(
        tokenIds.map(async (token) => {
          if (token === waterfallModule.token) {
            const waterfallCall = await waterfallFundsCallData()
            waterfallFundsCalls.push(waterfallCall)
          } else {
            const recoverCall = await recoverNonWaterfallFundsCallData(
              token,
              recoverAddress,
            )
            recoverNonWaterfallFundsCalls.push(recoverCall)
          }
        }),
      )

      return {
        waterfallFundsCalls,
        recoverNonWaterfallFundsCalls,
      }
    },
    [
      recoverAddress,
      waterfallModule.token,
      waterfallFundsCallData,
      recoverNonWaterfallFundsCallData,
    ],
  )

  const distributeSplits = useCallback(
    async (tokenIds: string[]) => {
      const distributionCalls: CallData[] = []
      const distributedSplits: ISplit[] = []
      const distributedTokens: string[] = []

      await Promise.all(
        tokenIds.map(async (token) => {
          // Handle non-waterfall tokens to recover address
          if (token !== waterfallModule.token) {
            const recoverSplits = trancheSplits.filter(
              (split) =>
                split !== undefined && split.address === recoverAddress,
            )
            if (recoverSplits.length > 0) {
              const split = recoverSplits[0] as ISplit
              const distributionCall = await distributeFundsCallData(
                split.address,
                token,
              )
              distributionCalls.push(distributionCall)
              distributedSplits.push(split)
              distributedTokens.push(token)
            }
          } else {
            let amountRemainingToBeDistributed = waterfallModule.balances[token]
            await Promise.all(
              waterfallModule.tranches.map(async (tranche, index) => {
                if (amountRemainingToBeDistributed === BigInt(0)) return

                if (!tranche.size) {
                  // It's the residual
                  const split = trancheSplits[trancheSplits.length - 1]
                  if (split) {
                    const distributionCall = await distributeFundsCallData(
                      split.address,
                      token,
                    )
                    distributionCalls.push(distributionCall)
                    distributedSplits.push(split)
                    distributedTokens.push(token)
                  }
                } else {
                  if (tranche.claimedAmount === tranche.size) return

                  // If we get here, the tranche isn't filled. Meaning it will receive funds
                  const remainingSpace = tranche.size - tranche.claimedAmount
                  if (remainingSpace >= amountRemainingToBeDistributed)
                    amountRemainingToBeDistributed = BigInt(0)
                  else
                    amountRemainingToBeDistributed =
                      amountRemainingToBeDistributed - remainingSpace

                  const trancheSplit = trancheSplits[index]
                  if (trancheSplit) {
                    const distributionCall = await distributeFundsCallData(
                      trancheSplit.address,
                      token,
                    )
                    distributionCalls.push(distributionCall)
                    distributedSplits.push(trancheSplit)
                    distributedTokens.push(token)
                  }
                }
              }),
            )
          }
        }),
      )

      return {
        distributionCalls,
        distributedSplits,
        distributedTokens: uniq(distributedTokens),
      }
    },
    [
      waterfallModule.balances,
      waterfallModule.token,
      waterfallModule.tranches,
      recoverAddress,
      trancheSplits,
      distributeFundsCallData,
    ],
  )

  const distributeFunds = useCallback(
    async (tokenIds: string[], withdrawOption?: 'one' | 'all') => {
      if (!connectedAddress) return

      const multicallData = []

      const withdrawToWaterfallCalls = await withdrawFundsCallData(
        waterfallModule,
        tokenIds,
      )
      multicallData.push(...withdrawToWaterfallCalls)

      const { waterfallFundsCalls, recoverNonWaterfallFundsCalls } =
        await waterfallAndRecoverFunds(tokenIds)
      multicallData.push(...waterfallFundsCalls)
      multicallData.push(...recoverNonWaterfallFundsCalls)

      const { distributionCalls, distributedSplits, distributedTokens } =
        await distributeSplits(tokenIds)
      multicallData.push(...distributionCalls)

      const needSplitMainWithdrawal = distributedSplits.some(
        (split) => split.type === 'split',
      )
      const needWarehouseWithdrawal = distributedSplits.some((split) =>
        isSplitV2Type(split.type),
      )

      // Handle recipient withdraws
      let multicallAction = 'Distribution'
      if (withdrawOption && distributedTokens.length > 0) {
        const withdrawAddresses = flatMap(distributedSplits, (split) =>
          split.recipients.map((recipient) => recipient.address),
        )
        const dedupedAddresses = uniq(withdrawAddresses)

        if (withdrawOption === 'one') {
          if (withdrawAddresses.includes(connectedAddress)) {
            if (needSplitMainWithdrawal) {
              const callData = await splitmainWithdrawFundsCallData(
                connectedAddress,
                distributedTokens,
              )
              multicallData.push(callData)
            }
            if (needWarehouseWithdrawal) {
              const callDatas = await Promise.all(
                distributedTokens.map((token) =>
                  warehouseWithdrawFundsCallData(connectedAddress, token),
                ),
              )
              multicallData.push(...callDatas)
            }
          }
        } else {
          if (dedupedAddresses.length > 0) {
            const recipientWithdraws = await Promise.all(
              dedupedAddresses.map(async (address) => {
                if (needSplitMainWithdrawal) {
                  const callData = await splitmainWithdrawFundsCallData(
                    address,
                    distributedTokens,
                  )
                  return [callData]
                }
                if (needWarehouseWithdrawal) {
                  const callDatas = await Promise.all(
                    distributedTokens.map((token) =>
                      warehouseWithdrawFundsCallData(address, token),
                    ),
                  )
                  return callDatas
                }
                return []
              }),
            )
            multicallData.push(...recipientWithdraws.flat())
          }
        }
        multicallAction = 'Distribution & withdrawal'
      }

      if (multicallData.length > 1) {
        runMulticall(multicallData, multicallAction, (events) => {
          if (withdrawToWaterfallCalls.length > 0) {
            handleWithdrawal(events ?? [])
            handleWarehouseWithdrawal(events ?? [])
          }
          if (waterfallFundsCalls.length > 0) handleWaterfallFunds(events ?? [])
          if (recoverNonWaterfallFundsCalls.length > 0)
            handleRecoverNonWaterfallFunds(events ?? [])
          if (distributionCalls.length > 0) handleDistributeToken(events ?? [])
        })
      } else {
        if (tokenIds[0] === waterfallModule.token) waterfallFunds()
        else recoverNonWaterfallFunds(tokenIds[0], recoverAddress)
      }
    },
    [
      waterfallModule,
      connectedAddress,
      recoverAddress,
      splitmainWithdrawFundsCallData,
      warehouseWithdrawFundsCallData,
      waterfallAndRecoverFunds,
      distributeSplits,
      waterfallFunds,
      withdrawFundsCallData,
      recoverNonWaterfallFunds,
      runMulticall,
      handleWithdrawal,
      handleWarehouseWithdrawal,
      handleWaterfallFunds,
      handleDistributeToken,
      handleRecoverNonWaterfallFunds,
    ],
  )

  return (
    <SelectableList
      title={'Balance'}
      controls={<AddMissingTokens account={waterfallModule} />}
      isFiltered
      tooltip={'These funds are waiting to be distributed'}
      count={displayUsdTotal(
        parseTokensToCurrency.summary(
          {
            [waterfallModule.token]:
              waterfallModule.balances[waterfallModule.token] ?? ZERO,
          },
          waterfallModule.chainId,
        ),
      )}
      listItems={Object.keys(waterfallModule.balances)
        .map((token) => {
          return {
            id: token,
            token,
            amount: waterfallModule.balances[token],

            leftDisplay: (isSelected: boolean) => (
              <WaterfallEarningsTokenBalance
                waterfallModule={waterfallModule}
                token={token}
                isSelected={isSelected}
                recoverUser={recoverUser}
              />
            ),
          }
        })
        .filter(({ amount }) => amount > MIN_TOKEN_BALANCE)}
      emptyListMessage={'Tokens sent to this contract will show up here'}
      submitOptions={[
        {
          buttonFullText: 'Distribute',
          submitActionFn: (tokenIds) => {
            distributeFunds(tokenIds)
          },
        },
        ...(isConnectedUserSplitRecipient
          ? [
              {
                buttonFullText: 'Distribute & withdraw for myself',
                submitActionFn: (tokenIds: string[]) => {
                  const withdrawOption = 'one'
                  distributeFunds(tokenIds, withdrawOption)
                },
              },
            ]
          : []),
        ...(waterfallHasSplitRecipients
          ? [
              {
                buttonFullText: 'Distribute & withdraw for all',
                submitActionFn: (tokenIds: string[]) => {
                  const withdrawOption = 'all'
                  distributeFunds(tokenIds, withdrawOption)
                },
              },
            ]
          : []),
      ]}
      isActionProcessing={
        isWaterfallingFunds || isRecoveringFunds || isRunningMulticall
      }
      chainId={waterfallModule.chainId}
    />
  )
}

const WaterfallDistributions = ({
  waterfallModule,
}: {
  waterfallModule: IWaterfallModule
}): JSX.Element => {
  const isNonWaterfallRecipientATranche = waterfallModule.tranches.some(
    (tranche) => {
      if (waterfallModule.nonWaterfallRecipient === ADDRESS_ZERO) return true
      return waterfallModule.nonWaterfallRecipient === tranche.recipient
    },
  )
  const nonWaterfallRecipientDisplayName = useDisplayName(
    waterfallModule.nonWaterfallRecipient,
    waterfallModule.chainId,
  )

  return (
    <>
      {waterfallModule.tranches.map((tranche, index) => {
        const isNonWaterfallRecipient =
          waterfallModule.nonWaterfallRecipient === ADDRESS_ZERO
            ? index === waterfallModule.tranches.length - 1
            : tranche.recipient === waterfallModule.nonWaterfallRecipient

        const trancheDistributions = Object.keys(waterfallModule.distributions)
          .filter((token) => {
            if (!isNonWaterfallRecipient) return false
            return token !== waterfallModule.token
          })
          .reduce(
            (acc, token) => {
              acc[token] = waterfallModule.distributions[token]
              return acc
            },
            { [waterfallModule.token]: tranche.claimedAmount },
          )

        return (
          <WaterfallTrancheDistributions
            key={`tranche-distributions-${index}`}
            trancheDistributions={trancheDistributions}
            chainId={waterfallModule.chainId}
            trancheIndex={index}
            isResidual={index === waterfallModule.tranches.length - 1}
          />
        )
      })}
      {!isNonWaterfallRecipientATranche && (
        <WaterfallTrancheDistributions
          trancheDistributions={Object.keys(waterfallModule.distributions)
            .filter((token) => token !== waterfallModule.token)
            .reduce((acc, token) => {
              acc[token] = waterfallModule.distributions[token]
              return acc
            }, {} as IBalance)}
          trancheIndex={0} // This is not used, doesn't matter
          chainId={waterfallModule.chainId}
          isResidual={false}
          customTitle="Non-Waterfall Distributions"
          customTooltip={`These funds were sent to ${nonWaterfallRecipientDisplayName}`}
        />
      )}
    </>
  )
}

const WaterfallTrancheDistributions = ({
  trancheDistributions,
  trancheIndex,
  chainId,
  isResidual,
  customTitle,
  customTooltip,
}: {
  trancheDistributions: IBalance
  trancheIndex: number
  chainId: SupportedChainId
  isResidual: boolean
  customTitle?: string
  customTooltip?: string
}): JSX.Element => {
  const { parseTokensToCurrency } = useParseTokens()

  const title = isResidual ? 'Residual Tranche' : `Tranche ${trancheIndex + 1}`
  const hasDistributions = Object.keys(trancheDistributions).some(
    (token) => trancheDistributions[token] > ONE,
  )
  const totalDistributedSummary = parseTokensToCurrency.summary(
    trancheDistributions,
    chainId,
  )

  return hasDistributions ? (
    <SelectableList
      title={customTitle ? customTitle : `${title} Distributions`}
      tooltip={customTooltip ? customTooltip : undefined}
      count={displayUsdTotal(totalDistributedSummary)}
      listItems={Object.keys(trancheDistributions)
        .filter((token) => trancheDistributions[token] > ONE)
        .map((token) => {
          return {
            id: token,
            token,
            amount: trancheDistributions[token],
          }
        })}
      chainId={chainId}
    />
  ) : (
    <></>
  )
}

const WaterfallEarningsTokenBalance = ({
  waterfallModule,
  token,
  isSelected,
  recoverUser,
}: {
  waterfallModule: IWaterfallModule
  token: string
  isSelected: boolean
  recoverUser: string
}): JSX.Element => {
  const isWaterfallToken = token === waterfallModule.token
  const amount = waterfallModule.balances[token]
  const tokenMetadata = useTokenMetadata(token)

  return (
    <>
      <TokenLogo tokenMetadata={tokenMetadata} size={18} />
      <div className={`flex items-center ${isSelected ? `font-medium` : ``}`}>
        {displayBigNumber({ amount, tokenDecimals: tokenMetadata?.decimals })}{' '}
        {tokenMetadata?.symbol}
        {!isWaterfallToken && (
          <Tooltip
            content={`This balance will be distributed to ${recoverUser}`}
            delay={0}
          >
            <InformationCircleIcon className="ml-1 h-3.5 w-3.5 text-gray-300 dark:text-gray-600" />
          </Tooltip>
        )}
      </div>
    </>
  )
}

export default WaterfallEarnings
