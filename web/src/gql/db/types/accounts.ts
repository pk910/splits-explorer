import {
  AccountType,
  DistributeDirection,
  ParentEntityType,
} from './enums'
import { BaseType } from './utils'

// Every account includes base account
type BaseContract = BaseType & {
  account: string
  parentEntityType: ParentEntityType | null
}

export type Account = BaseType & {
  type: AccountType
  createdBlock: number
  latestBlock: number
  latestActivity: number
}

export type Split = BaseContract & {
  controller: string
  newPotentialController: string
  distributorFee: number
  distributionsPaused: boolean
  distributeDirection: DistributeDirection
  creator: string
}

export type Vesting = BaseContract & {
  vestingPeriod: number
  beneficiary: string
}

export type Waterfall = BaseContract & {
  token: string
  totalClaimedAmount: string
  nonWaterfallRecipient: string
}

export type LiquidSplit = BaseContract & {
  distributorFee: string
  split: string
  isFactoryGenerated: boolean
}

export type Swapper = BaseContract & {
  owner: string
  paused: boolean
  beneficiary: string
  tokenToBeneficiary: string
  defaultScaledOfferFactor: string
  oracle: string
}

export type PassThroughWallet = BaseContract & {
  owner: string
  paused: boolean
  passThroughAccount: string
}

type BasicContract = BaseContract

export type DBContracts = {
  basicContracts: BasicContract
  splits: Split
  vestingModules: Vesting
  waterfallModules: Waterfall
  liquidSplits: LiquidSplit
  swappers: Swapper
  passThroughWallets: PassThroughWallet
}

export type DBAccounts = {
  accounts: Account
} & DBContracts
