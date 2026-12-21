import React from 'react'

import Link from 'next/link'

import TokenLogo, { TokenWithoutMetadata } from '~/components/TokenLogo'
import { ADDRESS_ZERO } from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import useParseTokens from '~/hooks/useParseTokens'
import { useTokenMetadata } from '~/hooks/useTokens'
import { IAddress } from '~/types'
import { getExplorerAddressLinkChainId } from '~/utils/addresses'
import { displayBigNumber, displayTokenAmount } from '~/utils/display'
import { displayUsdSuffix } from '~/utils/pricing'

type TokenDisplayMetadata = {
  address: IAddress
  logoUri: string
  symbol: string
}

// Non-chain-aware Token
const TokenDisplay = ({
  tokenMetadata,
  normalizedAmount,
  hasIcon = true,
  hasSymbol,
}: {
  tokenMetadata: TokenDisplayMetadata
  normalizedAmount?: number
  hasIcon: boolean
  hasSymbol: boolean
}) => {
  return (
    <div className="inline-block">
      {hasIcon && (
        <div
          className="mr-1 inline-block"
          style={{ transform: 'translate(0, 10%)' }}
        >
          <TokenLogo tokenMetadata={tokenMetadata} size={14} />
        </div>
      )}
      {normalizedAmount && displayTokenAmount(normalizedAmount)}
      {(hasSymbol || normalizedAmount) && <span> {tokenMetadata?.symbol}</span>}
    </div>
  )
}

const TokenLookup = ({
  address = ADDRESS_ZERO,
  amount,
  chainId,
  hasExplorerLink = false,
  hasIcon = true,
  hasSymbol = false,
  displayUSD = false,
}: {
  address?: string
  amount?: bigint
  chainId: SupportedChainId
  hasExplorerLink?: boolean
  hasIcon?: boolean
  hasSymbol?: boolean
  displayUSD?: boolean
}) => {
  const resolvedMetadata = useTokenMetadata(address, chainId)
  const linkAddress = getExplorerAddressLinkChainId(address, chainId)
  const { parseTokenToCurrency } = useParseTokens()

  const tokenContent = (
    <div className="inline-block">
      {hasIcon && (
        <div
          className="mr-1 inline-block"
          style={{ transform: 'translate(0, 10%)' }}
        >
          <TokenWithoutMetadata token={address} chainId={chainId} size={14} />
        </div>
      )}
      {amount !== undefined &&
        displayBigNumber({
          amount,
          tokenDecimals: resolvedMetadata?.decimals,
        })}{' '}
      {(hasSymbol || amount !== undefined) && resolvedMetadata?.symbol && (
        <span>{resolvedMetadata?.symbol}</span>
      )}
      {displayUSD && (
        <span>{`${displayUsdSuffix(
          parseTokenToCurrency(address, amount ?? 0n, chainId),
        )}`}</span>
      )}
    </div>
  )
  if (hasExplorerLink && linkAddress) {
    return (
      <Link
        href={linkAddress}
        target="_blank"
        className="[&>span]:hover:underline"
      >
        {tokenContent}
      </Link>
    )
  }
  return tokenContent
}

const Token = ({
  address = ADDRESS_ZERO,
  amount,
  chainId,
  hasExplorerLink = false,
  hasIcon = true,
  hasSymbol = false,
  displayUSD = false,
  tokenMetadata,
  normalizedAmount,
}: {
  address?: string
  amount?: bigint
  chainId?: SupportedChainId
  hasExplorerLink?: boolean
  hasIcon?: boolean
  hasSymbol?: boolean
  displayUSD?: boolean
  tokenMetadata?: TokenDisplayMetadata
  normalizedAmount?: number
}) => {
  if (tokenMetadata) {
    return (
      <TokenDisplay
        tokenMetadata={tokenMetadata}
        normalizedAmount={normalizedAmount}
        hasIcon={hasIcon}
        hasSymbol={hasSymbol}
      />
    )
  }
  if (chainId) {
    return (
      <TokenLookup
        address={address}
        amount={amount}
        chainId={chainId}
        hasExplorerLink={hasExplorerLink}
        hasIcon={hasIcon}
        hasSymbol={hasSymbol}
        displayUSD={displayUSD}
      />
    )
  }
  //eslint-disable-next-line
  console.error('Neither tokenMetadata nor chainId was passed to Token')
  return null
}

export default Token
