import { DBAccounts } from './accounts'
import { DBBalances } from './balances'
import { DBAccountEvents } from './events'
import { DBOracles } from './oracle'
import { BaseType } from './utils'

type Token = BaseType
type Transaction = BaseType

export type SplitRecipient = BaseType & {
  split: string
  account: string
  ownership: number
  blockRange: string
  idx: number
}

type VestingStream = BaseType & {
  streamId: string
  token: string
  totalAmount: string
  startTime: string
  account: string
  claimedAmount: string
}

export type WaterfallTranche = BaseType & {
  account: string
  startAmount: string
  size?: string
  claimedAmount: string
  recipient: string
}

type Holder = BaseType & {
  liquidSplit: string
  account: string
  ownership: string
  blockRange: string
}

export type SwapBalance = BaseType & {
  swapper: string
  inputToken: string
  inputAmount: string
  outputToken: string
  outputAmount: string
}

export type SwapperPairOverride = BaseType & {
  swapper: string
  base: string
  quote: string
  scaledOfferFactor: string
  blockRange: string
}

type PassThroughWalletSwapBalanceOutput = BaseType & {
  token: string
  amount: string
  passThroughWalletSwapBalance: string
}

export type PassThroughWalletSwapBalance = BaseType & {
  inputToken: string
  inputAmount: string
  passThroughWallet: string
}

type WarehouseWithdrawConfig = BaseType & {
  account: string
  incentive: string
  paused: boolean
}

export type DB = DBAccounts &
  DBAccountEvents &
  DBBalances &
  DBOracles & {
    splitRecipients: SplitRecipient
    vestingStreams: VestingStream
    waterfallTranches: WaterfallTranche
    holders: Holder
    tokens: Token
    transactions: Transaction
    swapBalances: SwapBalance
    swapperPairOverrides: SwapperPairOverride
    passThroughWalletSwapBalanceOutputs: PassThroughWalletSwapBalanceOutput
    passThroughWalletSwapBalances: PassThroughWalletSwapBalance
    warehouseWithdrawConfigs: WarehouseWithdrawConfig
  }
