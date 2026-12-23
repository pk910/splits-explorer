import React, { useEffect, useMemo } from 'react'

import { ArrowDownRightIcon } from '@heroicons/react/20/solid'

import { ChildSegment, SecondarySegment } from '~/components/Segment'
import SelectableList from '~/components/SelectableList'
import TokenLogo from '~/components/TokenLogo'
import Tooltip from '~/components/Tooltip'
import UsdTotal from '~/components/UsdTotal'
import AddMissingTokens, {
  NoBalances,
} from '~/components/account-detail/AddMissingTokens'
import { SupportedChainId } from '~/constants/chains'
import {
  MIN_TOKEN_BALANCE,
  OWNER_SWAP_MIN_VALUE_USD,
  ZERO,
} from '~/constants/splits'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import useParseTokens from '~/hooks/useParseTokens'
import { useMultiTokenMetadata, useTokenMetadata } from '~/hooks/useTokens'
import {
  fetchSwapperBalances,
  selectAccount,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import { IAccount, IBalance, ISwapper } from '~/types'
import { checkForBalance, validateSwapper } from '~/utils/account'
import { displayBigNumber } from '~/utils/display'
import {
  SHOW_USD_VALUES,
  displayTokenValue,
  displayUsdTotal,
} from '~/utils/pricing'
import {
  getSwapBalanceId,
  getSwapBalancesOutputTotal,
  getSwapBalanceTokens,
  getSwapperEarnings,
} from '~/utils/swapper'

export const SwapperEarnings = ({
  swapper,
  render,
}: {
  swapper: ISwapper
  render?: (distributed: IBalance, balances: IBalance) => JSX.Element
}): JSX.Element => {
  const { parseTokensToCurrency } = useParseTokens()

  const distributed = getSwapBalancesOutputTotal(swapper.swapBalances)

  const totalEarningsSummary = parseTokensToCurrency.summary(
    getSwapperEarnings(swapper),
    swapper.chainId,
  )
  const totalDistributedSummary = parseTokensToCurrency.summary(
    distributed,
    swapper.chainId,
  )

  if (render) return render(distributed, swapper.balances)

  return (
    <SecondarySegment
      title={'Earnings'}
      count={<UsdTotal total={totalEarningsSummary} />}
      body={
        <div className="space-y-6">
          {!checkForBalance(swapper.balances) && (
            <NoBalances account={swapper} />
          )}
          {checkForBalance(swapper.balances) || checkForBalance(distributed) ? (
            <>
              {checkForBalance(swapper.balances) && (
                <SwapperBalances
                  address={swapper.address}
                  chainId={swapper.chainId}
                />
              )}
              {checkForBalance(distributed) && (
                <ChildSegment
                  title={'Swapped'}
                  tooltip={
                    'These have been swapped and transferred to the beneficiary'
                  }
                  count={displayUsdTotal(totalDistributedSummary)}
                  body={
                    <div className="divide-y divide-dotted divide-gray-200 dark:divide-gray-700">
                      {Object.keys(swapper.swapBalances).map(
                        (swapBalanceId, index) => {
                          const [inputToken, outputToken] =
                            getSwapBalanceTokens(swapBalanceId)

                          return (
                            <SwapDistribution
                              key={`swap-distribution-${index}`}
                              inputToken={inputToken}
                              chainId={swapper.chainId}
                              inputAmount={
                                swapper.swapBalances[swapBalanceId].inputAmount
                              }
                              outputToken={outputToken}
                              outputAmount={
                                swapper.swapBalances[swapBalanceId].outputAmount
                              }
                            />
                          )
                        },
                      )}
                    </div>
                  }
                />
              )}
            </>
          ) : (
            <div className="space-y-3">
              <div className="rounded-sm bg-gray-50 p-3 text-xs leading-relaxed dark:bg-gray-800">
                This Swapper&apos;s earnings will show up here once funds have
                been received.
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
const SwapperBalances = ({ address, chainId }: IAccount): JSX.Element => {
  const appDispatch = useAppDispatch()
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const swapper = validateSwapper(
    useAppSelector((state) => selectAccount(state, address, chainId)),
  )
  if (!swapper)
    throw new Error(`Invalid address for swapper balances: ${address}`)

  const { parseTokenToCurrency, parseTokensToCurrency } = useParseTokens()

  const totalBalancesSummary = parseTokensToCurrency.summary(
    getSwapBalancesOutputTotal(swapper.balanceQuoteAmounts),
    swapper.chainId,
  )

  useEffect(() => {
    if (chainId) {
      appDispatch(
        fetchSwapperBalances({
          address,
          chainId,
          connectedAddress,
        }),
      )
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const tooltipText = `Balances waiting to be swapped for the output token and sent to the beneficiary`

  // Loads token metadata for the balances
  const balanceTokens = useMemo(
    () => Object.keys(swapper.balances),
    [swapper.balances],
  )
  useMultiTokenMetadata(balanceTokens, chainId)

  const unsupportedTokens = balanceTokens.filter((token) => {
    if (!chainId) return false
    if (swapper.balances[token] <= MIN_TOKEN_BALANCE) return false
    // With prices, low-value balances (usually spam) are hidden
    if (
      SHOW_USD_VALUES &&
      parseTokenToCurrency(token, swapper.balances[token], chainId) <
        OWNER_SWAP_MIN_VALUE_USD
    )
      return false

    const swapBalanceId = getSwapBalanceId(token, swapper.tokenToBeneficiary)
    return !swapper.balanceQuoteAmounts[swapBalanceId]
  })

  return (
    <div className="flex-col items-center justify-between space-y-2 text-sm">
      <SelectableList
        title={'Balances'}
        tooltip={tooltipText}
        controls={<AddMissingTokens account={swapper} />}
        isFiltered
        count={displayUsdTotal(totalBalancesSummary)}
        listItems={Object.keys(swapper.balanceQuoteAmounts)
          .concat(unsupportedTokens)
          .map((swapBalanceId) => {
            // swapBalanceId can be just a token if it's an unsupported token. Kinda hacky
            // but unblocks us for now
            if (unsupportedTokens.includes(swapBalanceId)) {
              return {
                id: swapBalanceId,
                token: swapBalanceId,
                amount: ZERO,

                leftDisplay: () => {
                  return (
                    <Tooltip
                      content={`This token is not supported by the Swapper's oracle`}
                    >
                      <SwapTokenBalanceDisplay
                        isSelected={false}
                        inputToken={swapBalanceId}
                        inputAmount={swapper.balances[swapBalanceId]}
                        outputToken={swapper.tokenToBeneficiary}
                        outputAmount={ZERO}
                      />
                    </Tooltip>
                  )
                },
                isSelectable: false,
              }
            }

            const [inputToken, outputToken] =
              getSwapBalanceTokens(swapBalanceId)
            const inputAmount =
              swapper.balanceQuoteAmounts[swapBalanceId].inputAmount
            const outputAmount =
              swapper.balanceQuoteAmounts[swapBalanceId].outputAmount

            return {
              id: inputToken,
              token: outputToken,
              amount: outputAmount,

              leftDisplay: (isSelected: boolean) => {
                return (
                  <SwapTokenBalanceDisplay
                    isSelected={isSelected}
                    inputToken={inputToken}
                    inputAmount={inputAmount}
                    outputToken={outputToken}
                    outputAmount={outputAmount}
                  />
                )
              },
            }
          })}
        chainId={chainId}
      />
    </div>
  )
}

const SwapDistribution = ({
  inputToken,
  inputAmount,
  outputToken,
  outputAmount,
  chainId,
}: {
  inputToken: string
  inputAmount: bigint
  outputToken: string
  outputAmount: bigint
  chainId: SupportedChainId
}): JSX.Element => {
  const { parseTokenToCurrency, hasPrice } = useParseTokens()

  return (
    <div
      className={`group flex w-full justify-between py-3 text-left text-xs transition`}
    >
      <SwapTokenBalanceDisplay
        inputToken={inputToken}
        inputAmount={inputAmount}
        outputToken={outputToken}
        outputAmount={outputAmount}
      />
      <div>
        {displayTokenValue(
          parseTokenToCurrency(outputToken, outputAmount, chainId),
          hasPrice(outputToken, chainId),
        )}
      </div>
    </div>
  )
}

const SwapTokenBalanceDisplay = ({
  isSelected = false,
  inputToken,
  inputAmount,
  outputToken,
  outputAmount,
}: {
  isSelected?: boolean
  inputToken: string
  inputAmount: bigint
  outputToken: string
  outputAmount: bigint
}): JSX.Element => {
  const inputTokenMetadata = useTokenMetadata(inputToken)
  const outputTokenMetadata = useTokenMetadata(outputToken)

  return (
    <div className="flex flex-col space-y-2">
      <div className="flex items-center space-x-2">
        <TokenLogo tokenMetadata={inputTokenMetadata} size={18} />
        <div className={`flex items-center ${isSelected ? `font-medium` : ``}`}>
          {displayBigNumber({
            amount: inputAmount,
            tokenDecimals: inputTokenMetadata?.decimals,
          })}{' '}
          {inputTokenMetadata?.symbol}
        </div>
      </div>
      <div className="flex items-center space-x-2">
        <ArrowDownRightIcon className="h-4 w-4 text-gray-400 dark:text-gray-600" />
        <TokenLogo tokenMetadata={outputTokenMetadata} size={18} />
        <div>
          {displayBigNumber({
            amount: outputAmount,
            tokenDecimals: outputTokenMetadata?.decimals,
          })}{' '}
          {outputTokenMetadata?.symbol}
        </div>
      </div>
    </div>
  )
}
