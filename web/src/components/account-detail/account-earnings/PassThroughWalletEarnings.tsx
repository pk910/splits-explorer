import React, { useCallback } from 'react'

import { toast } from 'sonner'
import { getAddress } from 'viem'

import { SecondarySegment } from '~/components/Segment'
import SelectableList from '~/components/SelectableList'
import UsdTotal from '~/components/UsdTotal'
import AddMissingTokens, {
  NoBalances,
} from '~/components/account-detail/AddMissingTokens'
import { ADDRESS_ZERO } from '~/constants/addresses'
import { useAppSelector } from '~/hooks/redux'
import { useEventHandlers } from '~/hooks/useEventHandler'
import { useMulticall } from '~/hooks/useMulticall'
import useParseTokens from '~/hooks/useParseTokens'
import {
  usePassThroughTokens,
  usePassThroughTokensPaused,
} from '~/hooks/usePassThroughWalletActions'
import { useContractWithdrawFunds } from '~/hooks/useSplitAction'
import { selectWeb3ConnectedAddress } from '~/store/splitsSlice'
import { IAddress, IBalance, IPassThroughWallet } from '~/types'
import { checkForBalance } from '~/utils/account'
import { getPassThroughWalletEarnings } from '~/utils/passThroughWallet'
import { displayUsdTotal } from '~/utils/pricing'
import { getTokenTransferCalls } from '~/utils/tokenTransfer'

export const PassThroughWalletEarnings = ({
  passThroughWallet,
  render,
}: {
  passThroughWallet: IPassThroughWallet
  render?: (distributed: IBalance, balances: IBalance) => JSX.Element
}): JSX.Element => {
  const { parseTokensToCurrency } = useParseTokens()
  const chainId = passThroughWallet.chainId

  const earnings = getPassThroughWalletEarnings(passThroughWallet)
  const totalEarningsSummary = parseTokensToCurrency.summary(earnings, chainId)

  const balanceDict = passThroughWallet.balances
  const distributedDict = passThroughWallet.distributions

  if (render) return render(distributedDict, balanceDict)

  return (
    <SecondarySegment
      title={'Earnings'}
      count={<UsdTotal total={totalEarningsSummary} />}
      body={
        <div className="space-y-6">
          {!checkForBalance(balanceDict) && (
            <NoBalances account={passThroughWallet} />
          )}
          {checkForBalance(balanceDict) || checkForBalance(distributedDict) ? (
            <>
              {checkForBalance(balanceDict) && (
                <PassThroughWalletBalances
                  passThroughWallet={passThroughWallet}
                />
              )}
              {checkForBalance(distributedDict) && (
                <SelectableList
                  title={'Distributed'}
                  tooltip={'These have been distributed to the beneficiary'}
                  count={displayUsdTotal(
                    parseTokensToCurrency.summary(distributedDict, chainId),
                  )}
                  listItems={Object.keys(passThroughWallet.distributions).map(
                    (token) => {
                      return {
                        id: token,
                        token,
                        amount: passThroughWallet.distributions[token],
                      }
                    },
                  )}
                  chainId={passThroughWallet.chainId}
                />
              )}
            </>
          ) : (
            <div className="space-y-3">
              <div className="rounded-sm bg-gray-50 p-3 text-xs leading-relaxed dark:bg-gray-800">
                This Pass Through Wallet&apos;s earnings will show up here once
                funds have been received.
              </div>
            </div>
          )}
        </div>
      }
    />
  )
}

const PassThroughWalletBalances = ({
  passThroughWallet,
}: {
  passThroughWallet: IPassThroughWallet
}): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const chainId = passThroughWallet.chainId
  const { parseTokensToCurrency } = useParseTokens()

  const {
    handleWithdrawal,
    handleWarehouseWithdrawal,
    handlePassThroughFunds,
  } = useEventHandlers()

  const { withdrawFundsCallData } = useContractWithdrawFunds()
  const {
    passThroughTokens,
    passThroughTokensCallData,
    isProcessing: isPassingThrough,
  } = usePassThroughTokens(passThroughWallet.address)

  const {
    passThroughTokens: passThroughTokensPaused,
    isProcessing: isPassingThroughWhilePaused,
  } = usePassThroughTokensPaused(passThroughWallet.address)

  const { runMulticall, isProcessing: isWithdrawingAndPassingThrough } =
    useMulticall()

  const isOwner =
    !!connectedAddress &&
    connectedAddress !== ADDRESS_ZERO &&
    connectedAddress === passThroughWallet.owner

  const onSubmit = useCallback(
    async (tokenIds: string[]) => {
      const formattedTokenIds = tokenIds.map((token) => getAddress(token))

      if (!isOwner && passThroughWallet.paused) {
        toast.error(
          'Pass through wallet is paused, only the owner can distribute funds.',
        )
        return
      }

      const withdrawCallData = await withdrawFundsCallData(
        passThroughWallet,
        formattedTokenIds,
      )

      if (isOwner && passThroughWallet.paused) {
        const calls = withdrawCallData.map((call) => {
          return {
            value: 0n,
            to: call.address as IAddress,
            data: call.data,
          }
        })

        calls.push(
          ...getTokenTransferCalls(
            passThroughWallet.passThroughAccount,
            formattedTokenIds.map((token) => {
              return {
                token: token,
                amount: passThroughWallet.balances[token],
              }
            }),
          ),
        )

        await passThroughTokensPaused(calls)
        return
      }

      if (withdrawCallData.length > 0) {
        await runMulticall(
          [
            ...withdrawCallData,
            await passThroughTokensCallData(formattedTokenIds),
          ],
          'Pass through',
          (events) => {
            handleWithdrawal(events ?? [])
            handleWarehouseWithdrawal(events ?? [])
            handlePassThroughFunds(events ?? [])
          },
        )
      } else {
        await passThroughTokens(formattedTokenIds)
      }
    },
    [
      passThroughWallet,
      isOwner,
      passThroughTokens,
      withdrawFundsCallData,
      passThroughTokensCallData,
      runMulticall,
      handleWithdrawal,
      handleWarehouseWithdrawal,
      handlePassThroughFunds,
      passThroughTokensPaused,
    ],
  )

  return (
    <SelectableList
      title={'Balances'}
      count={displayUsdTotal(
        parseTokensToCurrency.summary(passThroughWallet.balances, chainId),
      )}
      chainId={passThroughWallet.chainId}
      listItems={Object.entries(passThroughWallet.balances).map(
        ([inputToken, amount]) => {
          return {
            id: inputToken,
            token: inputToken,
            amount,
          }
        },
      )}
      submitOptions={[
        {
          buttonFullText: 'Distribute',
          submitActionFn: onSubmit,
        },
      ]}
      isActionProcessing={
        isPassingThrough ||
        isWithdrawingAndPassingThrough ||
        isPassingThroughWhilePaused
      }
      isFiltered
      controls={<AddMissingTokens account={passThroughWallet} />}
    />
  )
}
