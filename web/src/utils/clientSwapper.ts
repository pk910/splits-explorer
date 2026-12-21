import { SupportedChainId } from '~/constants/chains'
import { MIN_TOKEN_BALANCE } from '~/constants/splits'
import { IBalance, ISwapBalance, ISwapper } from '~/types'
import { getAddress } from '~/utils/addresses'
import { getReadSplitsClient } from '~/utils/splitsClient'
import {
  getQuoteAmounts,
  getScaledAmount,
  getSwapBalanceId,
  isSupportedToken,
} from '~/utils/swapper'

// Quotes each balance the swapper's oracle supports, scaled by the swapper's
// offer factor. The hosted Explorer also quoted owner swaps through a swap
// router; the self-hosted one only shows oracle quotes.
export const getSwapperQuoteAmounts: (
  arg0: SupportedChainId,
  arg1: ISwapper,
  arg2: IBalance,
) => Promise<ISwapBalance> = async (chainId, swapper, swapperBalances) => {
  const splitsClient = getReadSplitsClient(chainId)
  if (!splitsClient.oracle) throw new Error('Invalid chain')

  const quoteParams = Object.keys(swapperBalances)
    .filter((token) => {
      if (!isSupportedToken(chainId, token, swapper)) return false
      return swapperBalances[token] > MIN_TOKEN_BALANCE
    })
    .map((token) => {
      return {
        quotePair: {
          base: getAddress(token),
          quote: swapper.tokenToBeneficiary,
        },
        baseAmount: swapperBalances[token],
      }
    })
  if (quoteParams.length === 0) return {}

  const quoteAmounts = await getQuoteAmounts({
    chainId,
    oracleAddress: swapper.oracle.address,
    quoteParams,
  })

  return quoteParams.reduce((acc, quoteParam, index) => {
    const inputToken = quoteParam.quotePair.base
    const outputToken = quoteParam.quotePair.quote
    const swapBalanceId = getSwapBalanceId(inputToken, outputToken)

    acc[swapBalanceId] = {
      inputAmount: quoteParam.baseAmount,
      outputAmount: getScaledAmount(swapper, inputToken, quoteAmounts[index]),
    }

    return acc
  }, {} as ISwapBalance)
}
