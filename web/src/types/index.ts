import { Dictionary } from 'lodash'
import { Hex } from 'viem'

import { SupportedChainId } from '~/constants/chains'

export type IAddress = `0x${string}`
export type IBalance = Dictionary<bigint>
export type ISplitType = 'immutable' | 'mutable' | 'liquid'

export type IAccount = {
  address: IAddress
  chainId: SupportedChainId
}

type IAccountSharedFields = IAccount & {
  // A partial account is what another account's object says about this
  // one: enough to list it and to work out a share of its balances. The
  // account itself is loaded when it is opened.
  isPartial?: boolean
  // The account as its own file alone describes it, read for a preview or
  // a row of a list: its largest recipients, its most recently changed
  // totals, its newest roles. `memberCount` says how many recipients or
  // holders there are in all. A page that shows the account reads the rest.
  isHeadOnly?: boolean
  memberCount?: number
  // For a contract listed among an address's contracts: what the list is
  // ordered by, largest first. Contracts the address has recent activity
  // from come first, by the time of the newest; then the others by when
  // the address got its role.
  listedOrder?: number
  // The tokens whose balance is worth reading: for a partial account the
  // only ones, for a contract with its own file those the store names
  // for it.
  balanceTokens?: string[]
  latestBlock: number
  latestActivity: number
  parentEntityType?: string
  controllingSplits?: IAddress[]
  pendingControlSplits?: IAddress[]
  ownedSwappers?: IAddress[]
  ownedPassThroughWallets?: IAddress[]
  upstreamSplits?: IAddress[]
  upstreamWaterfalls?: IAddress[]
  upstreamLiquidSplits?: IAddress[]
  upstreamSwappers?: IAddress[]
  upstreamPassThroughWallets?: IAddress[]
  upstreamVesting?: IAddress[]
  contractEarnings: { [address: string]: IBalance }
}

export type IUser = IAccountSharedFields & {
  type: 'user'
  withdrawn: IBalance
  splitmainBalances: IBalance
  warehouseBalances: IBalance
  contractEarnings: { [address: string]: IBalance }
}

type IContractSharedFields = IAccountSharedFields & {
  balances: IBalance
  splitmainBalances: IBalance
  warehouseBalances: IBalance
  distributions: IBalance
}

export type SplitType = 'split' | 'splitV2' | 'splitV2o1' | 'splitV2o2'
export type ISplit = IContractSharedFields & {
  type: SplitType
  recipients: IRecipient[]
  totalOwnership: number
  distributorFee: number
  distributionsPaused: boolean
  distributeDirection: DistributeDirection
  controller: IAddress
  newPotentialController: IAddress
  // What each recipient has earned from this split, per token: kept in the
  // split's own data, so that listing recipients reads no other account.
  recipientEarnings?: { [recipient: string]: IBalance }
  liquidSplitId?: IAddress
  // The indexer could not determine the recipients; `recipients` is empty.
  recipientsUnknown?: boolean
}

export type IRecipient = {
  address: IAddress
  ownership: number
  // The position in the contract's own list of recipients.
  index?: number
  ens?: string
  // What kind of account the recipient is. A recipient that is a split
  // can be opened; its own recipients are loaded then.
  type?: IAccountType['type'] | null
}

export type IVestingStream = {
  streamId: number
  startTime: number
  totalAmount: bigint
  claimedAmount: bigint
  token: IAddress
}

export type IVestingModule = IContractSharedFields & {
  type: 'vesting'
  beneficiary: IAddress
  vestingPeriod: number
  streams?: IVestingStream[]
}

export type IWaterfallTranche = {
  startAmount: bigint
  size?: bigint
  fundedAmount: bigint
  claimedAmount: bigint
  recipient: IAddress
  // What kind of account the recipient is. A split can be opened.
  recipientType?: IAccountType['type'] | null
}

export type IWaterfallModule = IContractSharedFields & {
  type: 'waterfall'
  token: IAddress
  tranches: IWaterfallTranche[]
  nonWaterfallRecipient: IAddress
}

export type IHolder = {
  address: IAddress
  ownership: number
  type?: IAccountType['type'] | null
}

export type ILiquidSplit = IContractSharedFields & {
  type: 'liquidSplit'
  splitId: IAddress
  distributorFee: number
  holders: IHolder[]
  totalOwnership: number
  // What each holder has earned from the split behind the liquid split.
  recipientEarnings?: { [recipient: string]: IBalance }
  isFactoryGenerated: boolean
  encodedSvgLogo?: string
}

export type IUniswapV3TWAPPairDetails = Dictionary<{
  base: IAddress
  quote: IAddress
  pool: string
  fee: number
  period: number
}>

export type IChainlinkPairDetails = Dictionary<{
  base: IAddress
  quote: IAddress
}>

type IBaseOracle = {
  address: IAddress
}

type IUnknownOracle = IBaseOracle & {
  type: 'unknown'
}

type IUniswapV3TWAPOracle = IBaseOracle & {
  type: 'uniswapV3TWAP'
  defaultPeriod: number
  pairDetails: IUniswapV3TWAPPairDetails
}

type IChainlinkOracle = IBaseOracle & {
  type: 'chainlink'
  sequencerFeed?: string
  chainlinkPairDetails: IChainlinkPairDetails
}

export type IOracle = IUnknownOracle | IUniswapV3TWAPOracle | IChainlinkOracle

export type ISwapBalance = Dictionary<{
  inputAmount: bigint
  outputAmount: bigint
}>

export type ISwapperScaledOfferFactorOverrides = Dictionary<{
  base: IAddress
  quote: IAddress
  scaledOfferFactor: number
}>

export type ISwapper = IContractSharedFields & {
  type: 'swapper'
  balanceQuoteAmounts: ISwapBalance
  swapBalances: ISwapBalance
  owner: IAddress
  beneficiary: IAddress
  tokenToBeneficiary: IAddress
  defaultScaledOfferFactor: number
  scaledOfferFactorOverrides: ISwapperScaledOfferFactorOverrides
  oracle: IOracle
  paused: boolean
}

export type IDiversifierSwapBalance = Dictionary<
  Dictionary<{
    inputAmount: bigint
    outputToken: IAddress
    outputAmount: bigint
  }>
>

export type IPassThroughWalletSwapBalance = Dictionary<{
  inputAmount: bigint
  outputs: IBalance
}>

export type IPassThroughWallet = IContractSharedFields & {
  type: 'passThroughWallet'
  owner: IAddress
  passThroughAccount: IAddress
  balanceQuoteAmounts: IDiversifierSwapBalance
  paused: boolean
  swapBalances: IPassThroughWalletSwapBalance
}

// TODO: better name???
export type IAccountType =
  | ISplit
  | IWaterfallModule
  | IVestingModule
  | ILiquidSplit
  | ISwapper
  | IPassThroughWallet
  | IUser

export type ISubgraphAccount = {
  account?: IAccountType
  upstreamSplits?: ISplit[]
  upstreamWaterfalls?: IWaterfallModule[]
  upstreamVesting?: IVestingModule[]
  upstreamLiquidSplits?: ILiquidSplit[]
  upstreamSwappers?: ISwapper[]
  upstreamPassThroughWallets?: IPassThroughWallet[]
  controllingSplits?: ISplit[]
  pendingControlSplits?: ISplit[]
  ownedSwappers?: ISwapper[]
  ownedPassThroughWallets?: IPassThroughWallet[]
}

type IBaseEventData = {
  chainId: SupportedChainId
  timestamp: number
  account: IAddress
  transaction: string
  logIndex: number
  // What the addresses named by the event are, as recorded with it, by
  // lower-cased address.
  accountTypes?: { [address: string]: IAccountType['type'] }
}

export type IRecieveDistributionEvent = IBaseEventData & {
  type: 'ReceiveDistributionEvent'
  split: IAddress
  splitType: SplitType
  token: IAddress
  amount: bigint
}

export type IDistributeDistributionEvent = IBaseEventData & {
  type: 'DistributeDistributionEvent'
  split: IAddress
  splitType: SplitType
  token: IAddress
  amount: bigint
}

export type IDistributionEvent = IBaseEventData & {
  type: 'DistributionEvent'
  amount: bigint
  token: IAddress
  splitType: SplitType
  receiveDistributions: {
    address: IAddress
    amount: bigint
  }[]
  // The distributor and its fee, if a fee was paid.
  distributeDistribution?: {
    address: IAddress
    amount: bigint
  }
}

export type IWithdrawalEvent = IBaseEventData & {
  type: 'WithdrawalEvent'
  balances: IBalance
}

export type IWarehouseWithdrawEvent = IBaseEventData & {
  type: 'WarehouseWithdrawEvent'
  token: IAddress
  amount: bigint
}

export type IControlTransferEvent = IBaseEventData & {
  type: 'ControlTransferEvent'
  action: 'initiate' | 'cancel' | 'transfer' | 'immutable'
  fromUser: IAddress
  toUser: IAddress
}

export type IFromUserControlTransferEvent = IBaseEventData & {
  type: 'FromUserControlTransferEvent'
  action: 'initiate' | 'cancel' | 'transfer' | 'immutable'
  split: IAddress
  toUser: IAddress
}

export type IToUserControlTransferEvent = IBaseEventData & {
  type: 'ToUserControlTransferEvent'
  action: 'initiate' | 'cancel' | 'transfer'
  split: IAddress
  fromUser: IAddress
}

export type ICreateSplitEvent = IBaseEventData & {
  type: 'CreateSplitEvent'
  addedRecipients: IAddress[]
  // The number of recipients added, known before they are.
  addedCount?: number
}

export type IUpdateSplitEvent = IBaseEventData & {
  type: 'UpdateSplitEvent'
  addedRecipients: IAddress[]
  addedCount?: number
  removedRecipients?: IAddress[]
}

export type IRecipientAddedEvent = IBaseEventData & {
  type: 'RecipientAddedEvent'
  split: IAddress
  ownership: bigint
  totalAllocation: bigint
}

export type IRecipientRemovedEvent = IBaseEventData & {
  type: 'RecipientRemovedEvent'
  split: IAddress
}

export type IVestingModuleCreatedEvent = IBaseEventData & {
  type: 'CreateVestingModuleEvent'
}

export type IVestingStreamCreatedEvent = IBaseEventData & {
  type: 'CreateVestingStreamEvent'
  token: IAddress
  amount: bigint
}

export type IReleaseVestingFundsEvent = IBaseEventData & {
  type: 'ReleaseVestingFundsEvent'
  beneficiary: IAddress
  balancesArray: {
    token: IAddress
    amount: bigint
  }[]
}

export type IReceiveVestedFundsEvent = IBaseEventData & {
  type: 'ReceiveVestedFundsEvent'
  vestingModule: IAddress
  balancesArray: {
    token: IAddress
    amount: bigint
  }[]
}

export type IWaterfallModuleCreatedEvent = IBaseEventData & {
  type: 'CreateWaterfallModuleEvent'
  addedRecipients: IAddress[]
  addedCount?: number
}

export type IWaterfallRecipientAddedEvent = IBaseEventData & {
  type: 'WaterfallRecipientAddedEvent'
  waterfallModule: IAddress
}

export type IWaterfallModuleDistributedEvent = IBaseEventData & {
  type: 'WaterfallFundsEvent'
  token: IAddress
  amount: bigint
  receiveDistributions: {
    address: IAddress
    amount: bigint
  }[]
}

export type IRecieveWaterfallDistributionEvent = IBaseEventData & {
  type: 'ReceiveWaterfallFundsEvent'
  waterfallModule: IAddress
  token: IAddress
  amount: bigint
}

export type IWaterfallModuleNonWaterfallFundsRecoveredEvent = IBaseEventData & {
  type: 'RecoverNonWaterfallFundsEvent'
  token: IAddress
  amount: bigint
  receiver: IAddress
}

export type IReceiveNonWaterfallFundsRecoveryEvent = IBaseEventData & {
  type: 'ReceiveNonWaterfallFundsEvent'
  waterfallModule: IAddress
  token: IAddress
  amount: bigint
}

export type ILiquidSplitCreatedEvent = IBaseEventData & {
  type: 'CreateLiquidSplitEvent'
}

export type ILiquidSplitNFTTransferredEvent = IBaseEventData & {
  type: 'LiquidSplitNFTTransferEvent'
  transferType: string
  transactionsList: {
    amount: number
    fromUser?: IAddress
    toUser?: IAddress
  }[]
}

export type ILiquidSplitNFTAddedEvent = IBaseEventData & {
  type: 'LiquidSplitNFTAddedEvent'
  transferType: string
  transactionsList: {
    amount: number
    liquidSplit: IAddress
    fromUser?: IAddress
  }[]
}

export type ILiquidSplitNFTRemovedEvent = IBaseEventData & {
  type: 'LiquidSplitNFTRemovedEvent'
  transferType: string
  transactionsList: {
    amount: number
    liquidSplit: IAddress
    toUser?: IAddress
  }[]
}

export type ICreateSwapperEvent = IBaseEventData & {
  type: 'CreateSwapperEvent'
  token: IAddress
  beneficiary: IAddress
}

export type ISwapperBeneficiaryAddedEvent = IBaseEventData & {
  type: 'SwapperBeneficiaryAddedEvent'
  swapper: IAddress
}

export type ISwapperBeneficiaryRemovedEvent = IBaseEventData & {
  type: 'SwapperBeneficiaryRemovedEvent'
  swapper: IAddress
}

export type IUpdateSwapperBeneficiaryEvent = IBaseEventData & {
  type: 'UpdateSwapperBeneficiaryEvent'
  oldBeneficiary: IAddress
  newBeneficiary: IAddress
}

export type IUpdateSwapperTokenEvent = IBaseEventData & {
  type: 'UpdateSwapperTokenEvent'
  oldToken: IAddress
  newToken: IAddress
}

export type ISwapFundsEvent = IBaseEventData & {
  type: 'SwapFundsEvent'
  inputToken: IAddress
  inputAmount: bigint
  outputToken: IAddress
  outputAmount: bigint
  recipient: IAddress
}

export type IReceiveSwappedFundsEvent = IBaseEventData & {
  type: 'ReceiveSwappedFundsEvent'
  swapper: IAddress
  token: IAddress
  amount: bigint
}

export type ICreatePassThroughWalletEvent = IBaseEventData & {
  type: 'CreatePassThroughWalletEvent'
  passThroughAccount: IAddress
}

export type IUpdatePassThroughAccountEvent = IBaseEventData & {
  type: 'UpdatePassThroughAccountEvent'
  oldPassThroughAccount: IAddress
  newPassThroughAccount: IAddress
}

export type IPassThroughFundsEvent = IBaseEventData & {
  type: 'PassThroughFundsEvent'
  balances: IBalance
  recipient: IAddress
}

export type IReceivePassThroughFundsEvent = IBaseEventData & {
  type: 'ReceivePassThroughFundsEvent'
  passThroughWallet: IAddress
  balances: IBalance
}

export type IReceiveOwnerSwappedDiversifierFundsEvent = IBaseEventData & {
  type: 'ReceiveOwnerSwappedDiversifierFundsEvent'
  passThroughWallet: IAddress
  balances: IBalance
}

export type IOwnerSwapDiversifierFundsEvent = IBaseEventData & {
  type: 'OwnerSwapDiversifierFundsEvent'
  balances: IBalance
}

export type IAccountEvent =
  | IDistributionEvent
  | IRecieveDistributionEvent
  | IDistributeDistributionEvent
  | IWithdrawalEvent
  | IWarehouseWithdrawEvent
  | IControlTransferEvent
  | IFromUserControlTransferEvent
  | IToUserControlTransferEvent
  | ICreateSplitEvent
  | IUpdateSplitEvent
  | IRecipientAddedEvent
  | IRecipientRemovedEvent
  | IVestingModuleCreatedEvent
  | IVestingStreamCreatedEvent
  | IReleaseVestingFundsEvent
  | IReceiveVestedFundsEvent
  | IWaterfallModuleCreatedEvent
  | IWaterfallRecipientAddedEvent
  | IWaterfallModuleDistributedEvent
  | IRecieveWaterfallDistributionEvent
  | IWaterfallModuleNonWaterfallFundsRecoveredEvent
  | IReceiveNonWaterfallFundsRecoveryEvent
  | ILiquidSplitCreatedEvent
  | ILiquidSplitNFTTransferredEvent
  | ILiquidSplitNFTAddedEvent
  | ILiquidSplitNFTRemovedEvent
  | ICreateSwapperEvent
  | ISwapperBeneficiaryAddedEvent
  | ISwapperBeneficiaryRemovedEvent
  | IUpdateSwapperBeneficiaryEvent
  | IUpdateSwapperTokenEvent
  | ISwapFundsEvent
  | IReceiveSwappedFundsEvent
  | ICreatePassThroughWalletEvent
  | IUpdatePassThroughAccountEvent
  | IPassThroughFundsEvent
  | IReceivePassThroughFundsEvent
  | IOwnerSwapDiversifierFundsEvent
  | IReceiveOwnerSwappedDiversifierFundsEvent

export type IAccountEventCsv = {
  type: string
  timestamp: number
  formattedTimestamp: string
  transaction: string
  token: string
  amount: number
  from?: string
  to?: string
  allocatedTo?: string
}

export type Multichain<T> = {
  [chainId: number]: T
}

export enum BalanceType {
  Main,
  Warehouse,
  Both,
}

export type UserBalance = Dictionary<{
  token: string
  amount: bigint
  type: BalanceType
}>

export enum DistributeDirection {
  Pull,
  Push,
}

export type Call = {
  to: IAddress
  value: bigint
  data: Hex
}
