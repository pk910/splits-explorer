import { BaseType } from '../utils'

type PassThroughFundsBalance = BaseType & {
  token: string
  amount: string
  passThroughFundsEvent: string
}

export type SwapDiversifierFundsBalance = BaseType & {
  inputToken: string
  inputAmount: string
  outputToken: string
  outputAmount: string

  ownerSwapDiversifierFundsEvent: string
}

export type DBPassThroughWalletAccountEvents = {
  passThroughFundsBalances: PassThroughFundsBalance
  swapDiversifierFundsBalances: SwapDiversifierFundsBalance
}
