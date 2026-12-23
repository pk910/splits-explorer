import React, { useEffect } from 'react'

import { ArrowDownRightIcon } from '@heroicons/react/20/solid'
import { CircleAlert } from 'lucide-react'

import { ChildSegment, SecondarySegment } from '~/components/Segment'
import SelectableList from '~/components/SelectableList'
import TokenLogo from '~/components/TokenLogo'
import Tooltip from '~/components/Tooltip'
import UsdTotal from '~/components/UsdTotal'
import AddMissingTokens, {
  NoBalances,
} from '~/components/account-detail/AddMissingTokens'
import { ZERO } from '~/constants/splits'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import useParseTokens from '~/hooks/useParseTokens'
import { useTokenMetadata } from '~/hooks/useTokens'
import {
  fetchPassThroughWalletBalances,
  selectAccount,
  selectAccounts,
  selectIsLoadingAccount,
  selectWeb3Chain,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import { IBalance, IPassThroughWallet, ISwapper } from '~/types'
import { checkForBalance, validateSplit } from '~/utils/account'
import { displayBigNumber } from '~/utils/display'
import { NO_PRICE, SHOW_USD_VALUES, displayUsdTotal } from '~/utils/pricing'
import {
  getDiversifierBalances,
  getDiversifierDistributed,
  getDiversifierEarnings,
  getDiversifierSwapBalancesOutputTotal,
  getDiversifierSwappedInputTokens,
  getDiversifierSwappedTokenTotalInput,
  getDiversifierSwappedTokenTotalOutput,
  getDiversifierTokenTotalInput,
  getDiversifierTokenTotalOutput,
} from '~/utils/templates'

export const DiversifierEarnings = ({
  passThroughWallet,
  render,
}: {
  passThroughWallet: IPassThroughWallet
  render?: (distributed: IBalance, balances: IBalance) => JSX.Element
}): JSX.Element => {
  const { parseTokensToCurrency } = useParseTokens()

  const chainId = passThroughWallet.chainId

  const split = validateSplit(
    useAppSelector((state) =>
      selectAccount(state, passThroughWallet.passThroughAccount, chainId),
    ),
  )

  if (!split)
    throw new Error(
      `Invalid split on diversifier: ${passThroughWallet.address} - ${passThroughWallet.passThroughAccount}`,
    )

  const recipientAccounts = useAppSelector((state) =>
    selectAccounts(
      state,
      split?.recipients.map(({ address }) => ({ address, chainId })) ?? [],
    ),
  )
  const swappers = recipientAccounts.filter(
    (account) => account?.type === 'swapper',
  ) as ISwapper[]

  const totalEarningsSummary = parseTokensToCurrency.summary(
    getDiversifierEarnings(passThroughWallet, split, swappers),
    chainId,
  )
  const balanceDict = getDiversifierBalances(passThroughWallet, split, swappers)

  const distributedDict = getDiversifierDistributed(
    passThroughWallet,
    split,
    swappers,
  )
  const totalDistributedSummary = parseTokensToCurrency.summary(
    distributedDict,
    chainId,
  )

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
                <DiversifierBalances passThroughWallet={passThroughWallet} />
              )}
              {checkForBalance(distributedDict) && (
                <ChildSegment
                  title={'Swapped'}
                  tooltip={
                    'These have been swapped and transferred to the beneficiary'
                  }
                  count={displayUsdTotal(totalDistributedSummary)}
                  body={
                    <div className="divide-y divide-dotted divide-gray-200 dark:divide-gray-700">
                      {getDiversifierSwappedInputTokens(
                        passThroughWallet,
                        split,
                      ).map((token, index) => {
                        const inputAmount =
                          getDiversifierSwappedTokenTotalInput(
                            token,
                            passThroughWallet,
                            split,
                          )
                        const outputs = getDiversifierSwappedTokenTotalOutput(
                          token,
                          passThroughWallet,
                          split,
                          swappers,
                        )
                        return (
                          <div
                            key={`swap-distribution-${index}`}
                            className={`flex flex-col py-2 text-xs`}
                          >
                            <div
                              className={`group flex w-full items-start justify-between py-2 text-left transition`}
                            >
                              <div className={'flex items-center space-x-2.5'}>
                                <DiversifierSwapTokenBalanceDisplay
                                  isSelected={false}
                                  inputToken={token}
                                  inputAmount={inputAmount}
                                />
                              </div>
                              <div>
                                {displayUsdTotal(
                                  parseTokensToCurrency.summary(
                                    outputs,
                                    chainId,
                                  ),
                                )}
                              </div>
                            </div>
                            <DiversifierSwapTokenBalanceOutputs
                              isSelected={false}
                              outputs={outputs}
                            />
                          </div>
                        )
                      })}
                    </div>
                  }
                />
              )}
            </>
          ) : (
            <div className="space-y-3">
              <div className="rounded-sm bg-gray-50 p-3 text-xs leading-relaxed dark:bg-gray-800">
                This Diversifier&apos;s earnings will show up here once funds
                have been received.
              </div>
            </div>
          )}
        </div>
      }
    />
  )
}

// Read-only: swapping needs a swap router and price quotes, which the
// self-hosted Explorer does not include.
const DiversifierBalances = ({
  passThroughWallet,
}: {
  passThroughWallet: IPassThroughWallet
}): JSX.Element => {
  const chainId = passThroughWallet.chainId
  const appDispatch = useAppDispatch()
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const { parseTokensToCurrency } = useParseTokens()

  const isLoadingAccount = useAppSelector((state) =>
    selectIsLoadingAccount(
      state,
      passThroughWallet.address,
      passThroughWallet.chainId,
    ),
  )

  const account = useAppSelector((state) =>
    selectAccount(state, passThroughWallet.address, passThroughWallet.chainId),
  )

  const totalBalancesSummary = parseTokensToCurrency.summary(
    getDiversifierSwapBalancesOutputTotal(
      passThroughWallet.balanceQuoteAmounts,
    ),
    chainId,
  )

  // Fetch quotes if none are loaded yet
  useEffect(() => {
    if (chainId && !(account as IPassThroughWallet)?.balanceQuoteAmounts) {
      appDispatch(
        fetchPassThroughWalletBalances({
          address: passThroughWallet.address,
          chainId,
          connectedAddress,
        }),
      )
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const tooltipText = 'Balances waiting to be swapped for the beneficiaries.'

  return (
    <div className="flex-col items-center justify-between space-y-2 text-sm">
      <SelectableList
        title={'Balances'}
        tooltip={tooltipText}
        controls={<AddMissingTokens account={passThroughWallet} />}
        isFiltered
        count={displayUsdTotal(totalBalancesSummary)}
        listItems={Object.keys(passThroughWallet.balanceQuoteAmounts).map(
          (inputToken) => {
            return {
              id: inputToken,
              token: inputToken,
              amount: ZERO,
              outputs: getDiversifierTokenTotalOutput(
                passThroughWallet,
                inputToken,
              ),

              leftDisplay: (isSelected: boolean) => {
                return (
                  <DiversifierSwapTokenBalanceDisplay
                    isSelected={isSelected}
                    inputToken={inputToken}
                    inputAmount={getDiversifierTokenTotalInput(
                      passThroughWallet,
                      inputToken,
                    )}
                  />
                )
              },
              bottomDisplay: (isSelected: boolean) => {
                return (
                  <DiversifierSwapTokenBalanceOutputs
                    isSelected={isSelected}
                    outputs={getDiversifierTokenTotalOutput(
                      passThroughWallet,
                      inputToken,
                    )}
                  />
                )
              },
            }
          },
        )}
        isActionProcessing={isLoadingAccount}
        chainId={chainId}
      />
    </div>
  )
}

const DiversifierSwapTokenBalanceDisplay = ({
  isSelected = false,
  inputToken,
  inputAmount,
}: {
  isSelected?: boolean
  inputToken: string
  inputAmount: bigint
}): JSX.Element => {
  const inputTokenMetadata = useTokenMetadata(inputToken)

  return (
    <div
      className={`flex flex-col items-start space-y-2 ${
        isSelected ? `font-medium` : ``
      }`}
    >
      <div className="flex items-center space-x-2">
        <TokenLogo tokenMetadata={inputTokenMetadata} size={18} />
        <div>
          {displayBigNumber({
            amount: inputAmount,
            tokenDecimals: inputTokenMetadata?.decimals,
          })}{' '}
          {inputTokenMetadata?.symbol}
        </div>
      </div>
    </div>
  )
}

const DiversifierSwapTokenBalanceOutputs = ({
  isSelected = false,
  outputs,
}: {
  isSelected?: boolean
  outputs: IBalance
}): JSX.Element => {
  return (
    <div
      className={`flex flex-col items-start space-y-2 ${
        isSelected ? `font-medium` : ``
      }`}
    >
      {Object.keys(outputs).map((token, index) => (
        <DiversifierSwapOutputDisplay
          key={`diversifier-balance-swap-output-${index}`}
          token={token}
          amount={outputs[token]}
        />
      ))}
    </div>
  )
}

const DiversifierSwapOutputDisplay = ({
  token,
  amount,
}: {
  token: string
  amount: bigint
}): JSX.Element => {
  const tokenMetadata = useTokenMetadata(token)
  const { parseTokensToCurrency } = useParseTokens()
  const chain = useAppSelector(selectWeb3Chain)

  return (
    <div className="flex w-full items-center justify-between">
      <div className="flex items-center space-x-2">
        <ArrowDownRightIcon className="h-4 w-4 text-gray-400 dark:text-gray-600" />
        <TokenLogo tokenMetadata={tokenMetadata} size={18} />
        <div>
          {displayBigNumber({ amount, tokenDecimals: tokenMetadata?.decimals })}{' '}
          {tokenMetadata?.symbol}
        </div>
      </div>
      <div>
        <div className="text-xs text-gray-500 dark:text-gray-400">
          {!SHOW_USD_VALUES ? null : tokenMetadata?.price && chain ? (
            displayUsdTotal(
              parseTokensToCurrency.summary(
                {
                  [token]: amount,
                },
                chain.id,
              ),
            )
          ) : (
            <div className="flex items-center space-x-1">
              <Tooltip content={'Unable to price token'}>
                <CircleAlert className="h-3 w-3 text-gray-400 dark:text-gray-600" />
              </Tooltip>
              <div>{NO_PRICE}</div>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
