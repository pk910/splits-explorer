import React from 'react'

import { parseUnits } from 'viem'

import { SupportedChainId } from '~/constants/chains'
import useParseTokens from '~/hooks/useParseTokens'
import { useTokenMetadata } from '~/hooks/useTokens'
import { displayCurrency, displayCurrencyShorthand } from '~/utils/display'
import { cn } from '~/utils/tailwind-utils'

const TokenUSDApproximation = ({
  value,
  token,
  chainId,
  displayShorthand = true,
  className,
}: {
  value: number
  token: string
  chainId: SupportedChainId
  displayShorthand?: boolean
  className?: string
}) => {
  let usdAmount: number | undefined
  const tokenMetadata = useTokenMetadata(token, chainId)

  const shouldCalculateUSDAmount =
    token && tokenMetadata?.validToken && value && chainId

  const { parseTokenToCurrency } = useParseTokens()

  if (shouldCalculateUSDAmount) {
    try {
      const tokenAmount = parseUnits(
        value.toString(),
        tokenMetadata?.decimals ?? 18,
      )
      usdAmount = parseTokenToCurrency(token, tokenAmount, chainId)
    } catch {
      // Likely parseUnits BigInt overflow, just ignore and let maxVal handle it
    }
  }
  return usdAmount && usdAmount > 0 ? (
    <div className={cn('inline text-xs text-gray-400', className)}>
      ~
      {displayShorthand
        ? displayCurrencyShorthand(usdAmount)
        : displayCurrency(usdAmount)}
    </div>
  ) : (
    <></>
  )
}

export default TokenUSDApproximation
