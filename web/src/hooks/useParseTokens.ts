import { formatUnits } from 'viem'

import { SupportedChainId } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import { selectTokensMultichain } from '~/store/tokensSlice'
import { IBalance } from '~/types'

import type { TokenValue } from '~/utils/pricing'

export default function useParseTokens(): {
  parseTokenToCurrency: (
    arg0: string,
    arg1: bigint,
    chainId: SupportedChainId,
  ) => number
  // Also callable as parseTokensToCurrency.summary(...), which is
  // summarizeTokens: what a total needs to say which tokens it left out.
  parseTokensToCurrency: ((
    arg0: IBalance,
    chainId: SupportedChainId,
  ) => number) & {
    summary: (arg0: IBalance, chainId: SupportedChainId) => TokenValue
  }
  // Like parseTokensToCurrency, and says how many of the tokens have a price.
  summarizeTokens: (arg0: IBalance, chainId: SupportedChainId) => TokenValue
  // A price of 0 or none means the token has no price.
  hasPrice: (token: string, chainId: SupportedChainId) => boolean
} {
  const tokens = useAppSelector(selectTokensMultichain)

  const parseTokenToCurrency: (
    arg0: string,
    arg1: bigint,
    chainId: SupportedChainId,
  ) => number = (token, amount, chainId) => {
    if (!tokens[chainId]?.[token]) return 0
    return (
      parseFloat(formatUnits(amount, tokens[chainId][token]?.decimals ?? 18)) *
      (tokens[chainId][token]?.price ?? 0)
    )
  }

  const sumTokens: (arg0: IBalance, chainId: SupportedChainId) => number = (
    balance,
    chainId,
  ) =>
    Object.keys(balance).reduce(
      (acc, token) =>
        acc + parseTokenToCurrency(token, balance[token], chainId),
      0,
    )

  const hasPrice = (token: string, chainId: SupportedChainId): boolean =>
    (tokens[chainId]?.[token]?.price ?? 0) > 0

  const summarizeTokens = (
    balance: IBalance,
    chainId: SupportedChainId,
  ): TokenValue =>
    Object.keys(balance).reduce(
      (acc, token) => {
        if (balance[token] <= 0n) return acc
        if (!hasPrice(token, chainId)) {
          return { ...acc, unpriced: acc.unpriced + 1 }
        }
        return {
          ...acc,
          priced: acc.priced + 1,
          value:
            acc.value + parseTokenToCurrency(token, balance[token], chainId),
        }
      },
      { value: 0, priced: 0, unpriced: 0 } as TokenValue,
    )

  const parseTokensToCurrency = Object.assign(sumTokens, {
    summary: summarizeTokens,
  })

  return {
    parseTokenToCurrency,
    parseTokensToCurrency,
    summarizeTokens,
    hasPrice,
  }
}
