import { formatUnits } from 'viem'

import { SupportedChainId } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import { selectTokensMultichain } from '~/store/tokensSlice'
import { IBalance } from '~/types'

export default function useParseTokens(): {
  parseTokenToCurrency: (
    arg0: string,
    arg1: bigint,
    chainId: SupportedChainId,
  ) => number
  parseTokensToCurrency: (arg0: IBalance, chainId: SupportedChainId) => number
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

  const parseTokensToCurrency: (
    arg0: IBalance,
    chainId: SupportedChainId,
  ) => number = (balance, chainId) =>
    Object.keys(balance).reduce(
      (acc, token) =>
        acc + parseTokenToCurrency(token, balance[token], chainId),
      0,
    )

  return { parseTokenToCurrency, parseTokensToCurrency }
}
