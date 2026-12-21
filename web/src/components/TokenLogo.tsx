import React, { useState } from 'react'

import Image from 'next/image'

import ChainLogo from '~/components/ChainLogo'
import { SupportedChainId } from '~/constants/chains'
import { useTokenMetadata } from '~/hooks/useTokens'
import { displayBigNumber } from '~/utils/display'
import { cn } from '~/utils/tailwind-utils'

// NOTE: maybe restrict sizes to only a few? Like 20 & 24 for now? Or could go with
// something more readable (e.g. x-small, small, medium, large, etc.)
const TokenLogo = ({
  tokenMetadata,
  size,
  className,
  displayChain,
  chainId,
}: {
  tokenMetadata?: { logoUri: string; symbol: string }
  size: number
  className?: string
  displayChain?: boolean
  chainId?: SupportedChainId
}): JSX.Element => {
  const [logoError, setLogoError] = useState(false)

  return (
    <div className={cn('relative flex flex-shrink-0', className)}>
      {tokenMetadata?.logoUri && !logoError ? (
        <>
          <Image
            src={tokenMetadata?.logoUri}
            alt={tokenMetadata?.symbol}
            width={size}
            height={size}
            className="rounded-full"
            onError={() => setLogoError(true)}
          />
          {displayChain && chainId && (
            <div className="absolute bottom-0 right-0">
              <ChainLogo chainId={chainId} size="xs" />
            </div>
          )}
        </>
      ) : (
        <div
          className={`inline-block rounded-full bg-gray-200 dark:bg-gray-800`}
          style={{ height: `${size}px`, width: `${size}px` }}
        />
      )}
    </div>
  )
}

export const TokenWithoutMetadata = ({
  token,
  size = 20,
  chainId,
  amount,
  hideImage,
  displaySymbol,
  displayDecimals,
  displayChain,
  className,
}: {
  token: string
  size?: number
  chainId?: SupportedChainId
  amount?: bigint
  hideImage?: boolean
  displaySymbol?: boolean
  displayDecimals?: number
  displayChain?: boolean
  className?: string
}): JSX.Element => {
  const tokenMetadata = useTokenMetadata(token, chainId)
  return (
    <>
      <div className="flex items-center">
        {!hideImage && (
          <TokenLogo
            tokenMetadata={tokenMetadata}
            size={size}
            className={className}
            displayChain={displayChain}
            chainId={chainId}
          />
        )}
        {amount &&
          displayBigNumber({
            amount,
            displayDecimals,
            tokenDecimals: tokenMetadata?.decimals,
          })}{' '}
        {displaySymbol && <div className="ml-1">{tokenMetadata?.symbol}</div>}
      </div>
    </>
  )
}

export default TokenLogo
