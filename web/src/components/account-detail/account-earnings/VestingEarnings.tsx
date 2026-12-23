import React from 'react'

import Segment, { ChildSegment } from '~/components/Segment'
import SelectableList from '~/components/SelectableList'
import TokenLogo from '~/components/TokenLogo'
import VestingGraph from '~/components/VestingGraph'
import AddMissingTokens from '~/components/account-detail/AddMissingTokens'
import { SupportedChainId } from '~/constants/chains'
import { useEventHandlers } from '~/hooks/useEventHandler'
import { useMulticall } from '~/hooks/useMulticall'
import useParseTokens from '~/hooks/useParseTokens'
import { useContractWithdrawFunds } from '~/hooks/useSplitAction'
import { useTokenMetadata } from '~/hooks/useTokens'
import { useReleaseFunds, useStartVest } from '~/hooks/useVestActions'
import { IBalance, IVestingModule, IVestingStream } from '~/types'
import { displayBigNumber, displayVestingPeriod } from '~/utils/display'
import { getNumberFromBigNumber, roundToDecimals } from '~/utils/numbers'
import { displayTokenValue, displayUsdTotal } from '~/utils/pricing'
import {
  getVestingModuleEarnings,
  getVestingModulePending,
  getVestingStreamsEarnings,
} from '~/utils/vesting'

export const VestingEarnings = ({
  vestingModule,
  render,
}: {
  vestingModule: IVestingModule
  render?: (completed: IBalance, active: IBalance) => JSX.Element
}): JSX.Element => {
  const { parseTokensToCurrency } = useParseTokens()
  const {
    handleWithdrawal,
    handleWarehouseWithdrawal,
    handleCreateVestingStream,
  } = useEventHandlers()
  const { releaseFunds, isProcessing: isReleasingFunds } = useReleaseFunds()
  const {
    startVest,
    startVestCallData,
    isProcessing: isStartingVest,
  } = useStartVest(vestingModule.address)
  const { withdrawFundsCallData } = useContractWithdrawFunds()
  const { runMulticall, isProcessing: isWithdrawingAndVesting } = useMulticall()

  const activeStreams = vestingModule.streams?.filter((stream) => {
    return stream.claimedAmount < stream.totalAmount
  })
  const completedStreams = vestingModule.streams?.filter((stream) => {
    return stream.claimedAmount === stream.totalAmount
  })

  const earnings = getVestingModuleEarnings(vestingModule)
  const pendingEarnings = getVestingModulePending(vestingModule)
  const activeEarnings = getVestingStreamsEarnings(activeStreams)
  const completedEarnings = getVestingStreamsEarnings(completedStreams)

  const totalEarningsSummary = parseTokensToCurrency.summary(
    earnings,
    vestingModule.chainId,
  )
  const totalPendingSummary = parseTokensToCurrency.summary(
    pendingEarnings,
    vestingModule.chainId,
  )
  const totalActiveSummary = parseTokensToCurrency.summary(
    activeEarnings,
    vestingModule.chainId,
  )
  const totalCompletedSummary = parseTokensToCurrency.summary(
    completedEarnings,
    vestingModule.chainId,
  )

  if (render) return render(completedEarnings, activeEarnings)

  return (
    <Segment
      title={'Vesting Streams'}
      count={displayUsdTotal(totalEarningsSummary)}
      body={
        <div className="space-y-4">
          {/* <DepositCard address={vestingModule.address} /> */}
          <p className="text-xs">
            Vesting streams in this contract end{' '}
            <span className="font-semibold">
              {displayVestingPeriod(vestingModule.vestingPeriod)}
            </span>{' '}
            after they begin.
          </p>
          <SelectableList
            title={'Pending'}
            controls={<AddMissingTokens account={vestingModule} />}
            isFiltered
            isWide
            tooltip={'These streams have not yet started vesting'}
            count={displayUsdTotal(totalPendingSummary)}
            listItems={Object.keys(pendingEarnings).map((token) => {
              return {
                id: token,
                token,
                amount: pendingEarnings[token],
              }
            })}
            emptyListMessage={'Tokens sent to this contract will show up here'}
            submitOptions={[
              {
                buttonFullText: 'Start Streams',
                buttonSelectedItemsText: ['Start', 'Stream'],
                submitActionFn: async (tokenIds) => {
                  const withdrawCallData = await withdrawFundsCallData(
                    vestingModule,
                    tokenIds,
                  )

                  if (withdrawCallData.length > 0) {
                    runMulticall(
                      [...withdrawCallData, await startVestCallData(tokenIds)],
                      'Vest start',
                      (events) => {
                        handleWithdrawal(events ?? [])
                        handleWarehouseWithdrawal(events ?? [])
                        handleCreateVestingStream(events ?? [])
                      },
                    )
                  } else {
                    startVest(tokenIds)
                  }
                },
              },
            ]}
            isActionProcessing={isStartingVest || isWithdrawingAndVesting}
            chainId={vestingModule.chainId}
          />
          {activeStreams && activeStreams.length > 0 && (
            <SelectableList
              title={'Active'}
              tooltip={'These streams are actively vesting'}
              count={displayUsdTotal(totalActiveSummary)}
              listItems={activeStreams.map((stream) => {
                return {
                  id: `${stream.streamId}`,
                  token: stream.token,
                  amount: stream.totalAmount,

                  leftDisplay: () => (
                    <VestingStreamDisplay
                      stream={stream}
                      vestingPeriod={vestingModule.vestingPeriod}
                    />
                  ),
                }
              })}
              submitOptions={[
                {
                  buttonFullText: 'Release Streams',
                  buttonSelectedItemsText: ['Release', 'Stream'],
                  submitActionFn: (streamIds) =>
                    releaseFunds(vestingModule.address, streamIds),
                },
              ]}
              isActionProcessing={isReleasingFunds}
              chainId={vestingModule.chainId}
            />
          )}
          {completedStreams && completedStreams.length > 0 && (
            <ChildSegment
              title={'Completed'}
              tooltip={
                'These streams have vested & been sent to the beneficiary'
              }
              count={displayUsdTotal(totalCompletedSummary)}
              body={
                <div className="divide-y divide-dotted divide-gray-200 dark:divide-gray-700">
                  {completedStreams.map((stream, index) => (
                    <VestingStream
                      key={`completed-stream-${index}`}
                      stream={stream}
                      chainId={vestingModule.chainId}
                      vestingPeriod={vestingModule.vestingPeriod}
                    />
                  ))}
                </div>
              }
            />
          )}
        </div>
      }
    />
  )
}

const VestingStreamDisplay = ({
  stream,
  vestingPeriod,
}: {
  stream: IVestingStream
  vestingPeriod: number
}) => {
  const tokenMetadata = useTokenMetadata(stream.token)

  const isActive = stream.claimedAmount < stream.totalAmount

  const claimedPercent = roundToDecimals(
    (getNumberFromBigNumber(stream.claimedAmount, tokenMetadata?.decimals) /
      getNumberFromBigNumber(stream.totalAmount, tokenMetadata?.decimals)) *
      100,
    2,
  )

  return (
    <>
      <TokenLogo tokenMetadata={tokenMetadata} size={18} />
      <div className={'justify-start space-y-0.5'}>
        <div className={'flex items-center space-x-2'}>
          <div>
            {displayBigNumber({
              amount: stream.totalAmount,
              tokenDecimals: tokenMetadata?.decimals,
            })}{' '}
            {tokenMetadata?.symbol}
          </div>
        </div>
        {isActive && (
          <VestingGraph
            startTime={stream.startTime}
            vestingPeriod={vestingPeriod}
            claimedPercent={claimedPercent}
          />
        )}
      </div>
    </>
  )
}

const VestingStream = ({
  stream,
  chainId,
  vestingPeriod,
}: {
  stream: IVestingStream
  chainId: SupportedChainId
  vestingPeriod: number
}) => {
  const tokenMetadata = useTokenMetadata(stream.token)
  const { parseTokenToCurrency, hasPrice } = useParseTokens()

  const isActive = stream.claimedAmount < stream.totalAmount

  const claimedPercent = roundToDecimals(
    (getNumberFromBigNumber(stream.claimedAmount, tokenMetadata?.decimals) /
      getNumberFromBigNumber(stream.totalAmount, tokenMetadata?.decimals)) *
      100,
    2,
  )

  return (
    <div
      className={`flex w-full items-center justify-between px-1 py-3 text-left text-xs`}
    >
      <div className={'flex items-center space-x-2'}>
        <TokenLogo tokenMetadata={tokenMetadata} size={27} />
        <div className={'justify-start space-y-0.5'}>
          <div className={'flex items-center space-x-2'}>
            <div>
              {displayBigNumber({
                amount: stream.totalAmount,
                tokenDecimals: tokenMetadata?.decimals,
              })}{' '}
              {tokenMetadata?.symbol}
            </div>
          </div>
          {isActive && (
            <VestingGraph
              startTime={stream.startTime}
              vestingPeriod={vestingPeriod}
              claimedPercent={claimedPercent}
            />
          )}
        </div>
      </div>
      <div className={'text-gray-400 dark:text-gray-500'}>
        {displayTokenValue(
          parseTokenToCurrency(stream.token, stream.totalAmount, chainId),
          hasPrice(stream.token, chainId),
        )}
      </div>
    </div>
  )
}
