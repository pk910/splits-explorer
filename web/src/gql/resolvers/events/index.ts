import { AccountEvent } from '../../db/types/events'
import { liquidSplitEventResolvers } from './liquid_split'
import { passThroughWalletEventResolvers } from './pass_through_wallet'
import { splitEventResolvers } from './split'
import { swapperEventResolvers } from './swapper'
import { userEventResolvers } from './user'
import { vestingEventResolvers } from './vesting'
import { waterfallEventResolvers } from './waterfall'

export const accountEventResolvers = {
  AccountEvent: {
    __resolveType(obj: AccountEvent) {
      if (obj.id.startsWith('we-')) return 'WithdrawalEvent'
      if (obj.id.startsWith('wwe-')) return 'WarehouseWithdrawEvent'

      // NOTE: excluded, should not be directly queried
      // if (obj.id.startsWith('wte-')) return 'WarehouseTransferEvent'
      // if (obj.id.startsWith('wrte-')) return 'WarehouseReceivedTransferEvent'

      if (obj.id.startsWith('sse-')) return 'SetSplitEvent'
      if (obj.id.startsWith('add-sse-')) return 'RecipientAddedEvent'
      if (obj.id.startsWith('rem-sse-')) return 'RecipientRemovedEvent'
      if (obj.id.startsWith('d-de-')) return 'DistributeDistributionEvent'
      if (obj.id.startsWith('rec-de-')) return 'ReceiveDistributionEvent'
      if (obj.id.startsWith('de-')) return 'DistributionEvent'
      if (obj.id.startsWith('ct-')) return 'ControlTransferEvent'
      if (obj.id.startsWith('fu-ct-')) return 'FromUserControlTransferEvent'
      if (obj.id.startsWith('tu-ct-')) return 'ToUserControlTransferEvent'

      if (obj.id.startsWith('cvme-')) return 'CreateVestingModuleEvent'
      if (obj.id.startsWith('cvse-')) return 'CreateVestingStreamEvent'
      if (obj.id.startsWith('rvfe-')) return 'ReleaseVestingFundsEvent'
      if (obj.id.startsWith('rec-rvfe-')) return 'ReceiveVestedFundsEvent'

      if (obj.id.startsWith('cwme-')) return 'CreateWaterfallModuleEvent'
      if (obj.id.startsWith('add-cwme-')) return 'WaterfallRecipientAddedEvent'
      if (obj.id.startsWith('wfe-')) return 'WaterfallFundsEvent'
      if (obj.id.startsWith('rec-wfe-')) return 'ReceiveWaterfallFundsEvent'
      if (obj.id.startsWith('rnwfe-')) return 'RecoverNonWaterfallFundsEvent'
      if (obj.id.startsWith('rec-rnwfe-'))
        return 'ReceiveNonWaterfallFundsEvent'

      if (obj.id.startsWith('clse-')) return 'CreateLiquidSplitEvent'
      if (obj.id.startsWith('tne-')) return 'LiquidSplitNFTTransferEvent'
      if (obj.id.startsWith('add-tne-')) return 'LiquidSplitNFTAddedEvent'
      if (obj.id.startsWith('rem-tne-')) return 'LiquidSplitNFTRemovedEvent'

      if (obj.id.startsWith('cswe-')) return 'CreateSwapperEvent'
      if (obj.id.startsWith('usbe-')) return 'UpdateSwapperBeneficiaryEvent'
      if (obj.id.startsWith('add-usbe-')) return 'SwapperBeneficiaryAddedEvent'
      if (obj.id.startsWith('add-cswe-')) return 'SwapperBeneficiaryAddedEvent'
      if (obj.id.startsWith('rem-usbe-'))
        return 'SwapperBeneficiaryRemovedEvent'
      if (obj.id.startsWith('uste-')) return 'UpdateSwapperTokenEvent'
      if (obj.id.startsWith('usoe-')) return 'UpdateSwapperOracleEvent'
      if (obj.id.startsWith('usdsofe-'))
        return 'UpdateSwapperDefaultScaledOfferFactorEvent'
      if (obj.id.startsWith('ussofoe-'))
        return 'UpdateSwapperScaledOfferFactorOverridesEvent'
      if (obj.id.startsWith('sfe-')) return 'SwapFundsEvent'
      if (obj.id.startsWith('rec-sfe-')) return 'ReceiveSwappedFundsEvent'

      if (obj.id.startsWith('cptwe-')) return 'CreatePassThroughWalletEvent'
      if (obj.id.startsWith('uptae-')) return 'UpdatePassThroughAccountEvent'
      if (obj.id.startsWith('ptfe-')) return 'PassThroughFundsEvent'
      if (obj.id.startsWith('rec-ptfe-')) return 'ReceivePassThroughFundsEvent'
      if (obj.id.startsWith('rec-osdfe-'))
        return 'ReceiveOwnerSwappedDiversifierFundsEvent'
      if (obj.id.startsWith('osdfe-')) return 'OwnerSwapDiversifierFundsEvent'
      if (obj.id.startsWith('dfe-')) return 'DistributionFeeUpdatedEvent'
      if (obj.id.startsWith('dpe-')) return 'DistributionPausedEvent'
      if (obj.id.startsWith('ote-')) return 'OwnershipTransferredEvent'

      throw new Error(`Could not resolve type ${obj.id}`)
    },
  },
  ...userEventResolvers,
  ...splitEventResolvers,
  ...vestingEventResolvers,
  ...waterfallEventResolvers,
  ...liquidSplitEventResolvers,
  ...swapperEventResolvers,
  ...passThroughWalletEventResolvers,
}
