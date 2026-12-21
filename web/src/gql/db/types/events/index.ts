import { DBPassThroughWalletAccountEvents } from './pass_through_wallet'
import { BaseType } from '../utils'

export type AccountEvent = BaseType & {
  eventType: EventType
  account: string
  timestamp: number
  upstreamAccount: string
  upstreamEventId: string
  logIndex: number
  transaction: string

  data: string
}

export const EventType = {
  setSplitEvent: 'setSplitEvent',
  recipientAddedEvent: 'recipientAddedEvent',
  recipientRemovedEvent: 'recipientRemovedEvent',
  distributionFeeUpdatedEvent: 'distributionFeeUpdatedEvent',
  distributionPausedEvent: 'distributionPausedEvent',
  distributionEvent: 'distributionEvent',
  receiveDistributionEvent: 'receiveDistributionEvent',
  distributeDistributionEvent: 'distributeDistributionEvent',
  withdrawalEvent: 'withdrawalEvent',
  tokenWithdrawalEvent: 'tokenWithdrawalEvent',
  controlTransferEvent: 'controlTransferEvent',
  fromUserControlTransferEvent: 'fromUserControlTransferEvent',
  toUserControlTransferEvent: 'toUserControlTransferEvent',
  createVestingModuleEvent: 'createVestingModuleEvent',
  createVestingStreamEvent: 'createVestingStreamEvent',
  releaseVestingFundsEvent: 'releaseVestingFundsEvent',
  receiveVestedFundsEvent: 'receiveVestedFundsEvent',
  createWaterfallModuleEvent: 'createWaterfallModuleEvent',
  waterfallRecipientAddedEvent: 'waterfallRecipientAddedEvent',
  waterfallFundsEvent: 'waterfallFundsEvent',
  receiveWaterfallFundsEvent: 'receiveWaterfallFundsEvent',
  recoverNonWaterfallFundsEvent: 'recoverNonWaterfallFundsEvent',
  receiveNonWaterfallFundsEvent: 'receiveNonWaterfallFundsEvent',
  createLiquidSplitEvent: 'createLiquidSplitEvent',
  nftTransferEvent: 'nftTransferEvent',
  nftAddedEvent: 'nftAddedEvent',
  nftRemovedEvent: 'nftRemovedEvent',
  createSwapperEvent: 'createSwapperEvent',
  updateSwapperBeneficiaryEvent: 'updateSwapperBeneficiaryEvent',
  swapperBeneficiaryAddedEvent: 'swapperBeneficiaryAddedEvent',
  swapperBeneficiaryRemovedEvent: 'swapperBeneficiaryRemovedEvent',
  updateSwapperTokenEvent: 'updateSwapperTokenEvent',
  updateSwapperOracleEvent: 'updateSwapperOracleEvent',
  updateDefaultScaledOfferFactorEvent: 'updateDefaultScaledOfferFactorEvent',
  updateScaledOfferFactorOverridesEvent:
    'updateScaledOfferFactorOverridesEvent',
  swapFundsEvent: 'swapFundsEvent',
  receiveSwappedFundsEvent: 'receiveSwappedFundsEvent',
  createPassThroughWalletEvent: 'createPassThroughWalletEvent',
  updatePassThroughAccountEvent: 'updatePassThroughAccountEvent',
  passThroughFundsEvent: 'passThroughFundsEvent',
  receivePassThroughFundsEvent: 'receivePassThroughFundsEvent',
  receiveOwnerSwappedDiversifierFundsEvent:
    'receiveOwnerSwappedDiversifierFundsEvent',
  ownerSwapDiversifierFundsEvent: 'ownerSwapDiversifierFundsEvent',
  warehouseReceivedTransferEvent: 'warehouseReceivedTransferEvent',
  warehouseSentTransferEvent: 'warehouseSentTransferEvent',
  warehouseTransferEvent: 'warehouseTransferEvent',
  warehouseWithdrawEvent: 'warehouseWithdrawEvent',
  warehouseApprovalEvent: 'warehouseApprovalEvent',
  warehouseNonceInvalidationEvent: 'warehouseNonceInvalidationEvent',
  warehouseOperatorSetEvent: 'warehouseOperatorSetEvent',
  warehouseWithdrawConfigUpdateEvent: 'warehouseWithdrawConfigUpdateEvent',
  walletExecCallEvent: 'walletExecCallEvent',
  ownershipTransferredEvent: 'ownershipTransferredEvent',
} as const
export type EventType = (typeof EventType)[keyof typeof EventType]

export type DBAccountEvents = {
  accountEvents: AccountEvent
} & DBPassThroughWalletAccountEvents
