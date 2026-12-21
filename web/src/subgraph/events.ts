import { gql } from '@urql/core'

import { ADDRESS_ZERO } from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import { ZERO } from '~/constants/splits'
import {
  IAccountEvent,
  IBalance,
  ILiquidSplitNFTAddedEvent,
  ILiquidSplitNFTRemovedEvent,
  ILiquidSplitNFTTransferredEvent,
  IReceiveOwnerSwappedDiversifierFundsEvent,
  IReceiveVestedFundsEvent,
  IReleaseVestingFundsEvent,
} from '~/types'
import { GqlAccountEvent } from '~/types/gqlTypes'
import { getAddress } from '~/utils/addresses'
import { unwrapToken } from '~/utils/tokens'

const DISTRIBUTION_EVENT_FRAGMENT = gql`
  fragment DistributionEventFragment on DistributionEvent {
    transaction {
      id
    }
    token {
      id
    }
    amount
    receiveDistributionEvents {
      account {
        id
      }
      amount
    }
    distributeDistributionEvent {
      account {
        id
      }
      amount
    }
  }
`

const RECEIVE_DISTRIBUTION_EVENT_FRAGMENT = gql`
  fragment ReceiveDistributionEventFragment on ReceiveDistributionEvent {
    token {
      id
    }
    amount
    distributionEvent {
      account {
        id
        ... on Split {
          type
        }
      }
      transaction {
        id
      }
    }
  }
`

const DISTRIBUTE_DISTRIBUTION_EVENT_FRAGMENT = gql`
  fragment DistributeDistributionEventFragment on DistributeDistributionEvent {
    token {
      id
    }
    amount
    distributionEvent {
      account {
        id
        ... on Split {
          type
        }
      }
      transaction {
        id
      }
    }
  }
`

const WITHDRAWAL_EVENT_FRAGMENT = gql`
  fragment WithdrawalEventFragment on WithdrawalEvent {
    transaction {
      id
    }
    tokenWithdrawalEvents {
      token {
        id
      }
      amount
    }
  }
`

const WAREHOUSE_WITHDRAW_EVENT_FRAGMENT = gql`
  fragment WarehouseWithdrawEventFragment on WarehouseWithdrawEvent {
    transaction {
      id
    }
    token {
      id
    }
    amount
  }
`

const CONTROL_TRANSFER_EVENT_FRAGMENT = gql`
  fragment ControlTransferEventFragment on ControlTransferEvent {
    controlTransferType: type
    transaction {
      id
    }
    fromUserEvent {
      account {
        id
      }
    }
    toUserEvent {
      account {
        id
      }
    }
  }
`

const FROM_USER_CONTROL_TRANSFER_EVENT_FRAGMENT = gql`
  fragment FromUserControlTransferEventFragment on FromUserControlTransferEvent {
    controlTransferEvent {
      account {
        id
      }
      type
      transaction {
        id
      }
      toUserEvent {
        account {
          id
        }
      }
    }
  }
`

const TO_USER_CONTROL_TRANSFER_EVENT_FRAGMENT = gql`
  fragment ToUserControlTransferEventFragment on ToUserControlTransferEvent {
    controlTransferEvent {
      account {
        id
      }
      type
      transaction {
        id
      }
      fromUserEvent {
        account {
          id
        }
      }
    }
  }
`

const SET_SPLIT_EVENT_FRAGMENT = gql`
  fragment SetSplitEventFragment on SetSplitEvent {
    transaction {
      id
    }
    setSplitType: type
    recipientAddedEvents {
      account {
        id
      }
    }
    recipientRemovedEvents {
      account {
        id
      }
    }
  }
`

const RECIPIENT_ADDED_EVENT_FRAGMENT = gql`
  fragment RecipientAddedEventFragment on RecipientAddedEvent {
    setSplitEvent {
      transaction {
        id
      }
      account {
        id
      }
    }
    ownership
    totalAllocation
  }
`

const RECIPIENT_REMOVED_EVENT_FRAGMENT = gql`
  fragment RecipientRemovedEventFragment on RecipientRemovedEvent {
    setSplitEvent {
      transaction {
        id
      }
      account {
        id
      }
    }
  }
`

const CREATE_VESTING_MODULE_EVENT_FRAGMENT = gql`
  fragment CreateVestingModuleEventFragment on CreateVestingModuleEvent {
    transaction {
      id
    }
  }
`

const CREATE_VESTING_STREAM_EVENT_FRAGMENT = gql`
  fragment CreateVestingStreamEventFragment on CreateVestingStreamEvent {
    transaction {
      id
    }
    token {
      id
    }
    amount
  }
`

const RELEASE_VESTING_FUNDS_EVENT_FRAGMENT = gql`
  fragment ReleaseVestingFundsEventFragment on ReleaseVestingFundsEvent {
    account {
      id
      ... on VestingModule {
        beneficiary {
          id
        }
      }
    }
    transaction {
      id
    }
    token {
      id
    }
    amount
  }
`

const RECEIVE_VESTED_FUNDS_EVENT_FRAGMENT = gql`
  fragment ReceiveVestedFundsEventFragment on ReceiveVestedFundsEvent {
    account {
      id
    }
    releaseVestingFundsEvent {
      account {
        id
      }
      transaction {
        id
      }
      token {
        id
      }
      amount
    }
  }
`

const CREATE_WATERFALL_MODULE_EVENT_FRAGMENT = gql`
  fragment CreateWaterfallModuleEventFragment on CreateWaterfallModuleEvent {
    transaction {
      id
    }
    recipientAddedEvents {
      account {
        id
      }
    }
  }
`

const WATERFALL_RECIPIENT_ADDED_EVENT_FRAGMENT = gql`
  fragment WaterfallRecipientAddedEventFragment on WaterfallRecipientAddedEvent {
    createWaterfallEvent {
      transaction {
        id
      }
      account {
        id
      }
    }
  }
`

const WATERFALL_FUNDS_EVENT_FRAGMENT = gql`
  fragment WaterfallFundsEventFragment on WaterfallFundsEvent {
    account {
      id
      ... on WaterfallModule {
        token {
          id
        }
      }
    }
    transaction {
      id
    }
    amount
    receiveFundsEvents {
      account {
        id
      }
      amount
    }
  }
`

const RECEIVE_WATERFALL_FUNDS_EVENT_FRAGMENT = gql`
  fragment ReceiveWaterfallFundsEventFragment on ReceiveWaterfallFundsEvent {
    amount
    waterfallFundsEvent {
      account {
        id
        ... on WaterfallModule {
          token {
            id
          }
        }
      }
      transaction {
        id
      }
    }
  }
`

const RECOVER_NON_WATERFALL_FUNDS_EVENT_FRAGMENT = gql`
  fragment RecoverNonWaterfallFundsEventFragment on RecoverNonWaterfallFundsEvent {
    account {
      id
    }
    transaction {
      id
    }
    amount
    nonWaterfallToken {
      id
    }
    receiveNonWaterfallFundsEvent {
      account {
        id
      }
    }
  }
`

const RECEIVE_NON_WATERFALL_FUNDS_EVENT_FRAGMENT = gql`
  fragment ReceiveNonWaterfallFundsEventFragment on ReceiveNonWaterfallFundsEvent {
    recoverNonWaterfallFundsEvent {
      amount
      account {
        id
      }
      transaction {
        id
      }
      nonWaterfallToken {
        id
      }
    }
  }
`

const CREATE_LIQUID_SPLIT_EVENT_FRAGMENT = gql`
  fragment CreateLiquidSplitEventFragment on CreateLiquidSplitEvent {
    transaction {
      id
    }
  }
`

const LIQUID_SPLIT_NFT_TRANSFER_EVENT_FRAGMENT = gql`
  fragment LiquidSplitNFTTransferEventFragment on LiquidSplitNFTTransferEvent {
    transaction {
      id
    }
    nftTransferAmount: amount
    transferType
    nftAddedEvent {
      account {
        id
      }
    }
    nftRemovedEvent {
      account {
        id
      }
    }
  }
`

const LIQUID_SPLIT_NFT_ADDED_EVENT_FRAGMENT = gql`
  fragment LiquidSplitNFTAddedEventFragment on LiquidSplitNFTAddedEvent {
    nftTransferEvent {
      account {
        id
      }
      transaction {
        id
      }
      nftTransferAmount: amount
      transferType
      nftRemovedEvent {
        account {
          id
        }
      }
    }
  }
`

const LIQUID_SPLIT_NFT_REMOVED_EVENT_FRAGMENT = gql`
  fragment LiquidSplitNFTRemovedEventFragment on LiquidSplitNFTRemovedEvent {
    nftTransferEvent {
      account {
        id
      }
      transaction {
        id
      }
      nftTransferAmount: amount
      transferType
      nftAddedEvent {
        account {
          id
        }
      }
    }
  }
`

const CREATE_SWAPPER_EVENT_FRAGMENT = gql`
  fragment CreateSwapperEventFragment on CreateSwapperEvent {
    transaction {
      id
    }
    token {
      id
    }
    beneficiaryAddedEvent {
      account {
        id
      }
    }
  }
`

const SWAPPER_BENEFICIARY_ADDED_EVENT_FRAGMENT = gql`
  fragment SwapperBeneficiaryAddedEventFragment on SwapperBeneficiaryAddedEvent {
    createSwapperEvent {
      transaction {
        id
      }
      account {
        id
      }
    }
    addedUpdateSwapperEvent: updateSwapperEvent {
      transaction {
        id
      }
      account {
        id
      }
    }
  }
`

const SWAPPER_BENEFICIARY_REMOVED_EVENT_FRAGMENT = gql`
  fragment SwapperBeneficiaryRemovedEventFragment on SwapperBeneficiaryRemovedEvent {
    removedUpdateSwapperEvent: updateSwapperEvent {
      transaction {
        id
      }
      account {
        id
      }
    }
  }
`

const UPDATE_SWAPPER_BENEFICIARY_EVENT_FRAGMENT = gql`
  fragment UpdateSwapperBeneficiaryEventFragment on UpdateSwapperBeneficiaryEvent {
    transaction {
      id
    }
    beneficiaryRemovedEvent {
      account {
        id
      }
    }
    beneficiaryAddedEvent {
      account {
        id
      }
    }
  }
`

const UPDATE_SWAPPER_TOKEN_EVENT_FRAGMENT = gql`
  fragment UpdateSwapperTokenEventFragment on UpdateSwapperTokenEvent {
    transaction {
      id
    }
    oldToken {
      id
    }
    newToken {
      id
    }
  }
`

const SWAP_FUNDS_EVENT_FRAGMENT = gql`
  fragment SwapFundsEventFragment on SwapFundsEvent {
    transaction {
      id
    }
    inputAmount
    inputToken {
      id
    }
    outputAmount
    outputToken {
      id
    }
    recipient {
      account {
        id
      }
    }
  }
`

const RECEIVE_SWAPPED_FUNDS_EVENT_FRAGMENT = gql`
  fragment ReceiveSwappedFundsEventFragment on ReceiveSwappedFundsEvent {
    swapFundsEvent {
      transaction {
        id
      }
      account {
        id
      }
      outputAmount
      outputToken {
        id
      }
    }
  }
`

const CREATE_PASS_THROUGH_WALLET_EVENT_FRAGMENT = gql`
  fragment CreatePassThroughWalletEventFragment on CreatePassThroughWalletEvent {
    transaction {
      id
    }
    passThroughAccount {
      id
    }
  }
`

const UPDATE_PASS_THROUGH_ACCOUNT_EVENT_FRAGMENT = gql`
  fragment UpdatePassThroughAccountEventFragment on UpdatePassThroughAccountEvent {
    transaction {
      id
    }
    oldPassThroughAccount {
      id
    }
    newPassThroughAccount {
      id
    }
  }
`

const PASS_THROUGH_FUNDS_EVENT_FRAGMENT = gql`
  fragment PassThroughFundsEventFragment on PassThroughFundsEvent {
    transaction {
      id
    }
    passThroughBalances {
      token {
        id
      }
      amount
    }
    recipient {
      account {
        id
      }
    }
  }
`

const RECEIVE_PASS_THROUGH_FUNDS_EVENT_FRAGMENT = gql`
  fragment ReceivePassThroughFundsEventFragment on ReceivePassThroughFundsEvent {
    passThroughFundsEvent {
      transaction {
        id
      }
      account {
        id
      }
      passThroughBalances {
        token {
          id
        }
        amount
      }
    }
  }
`

const OWNER_SWAP_DIVERSIFIER_FUNDS_EVENT_FRAGMENT = gql`
  fragment OwnerSwapDiversifierFundsEventFragment on OwnerSwapDiversifierFundsEvent {
    transaction {
      id
    }
    swapDiversifierFundsBalances {
      inputToken {
        id
      }
      inputAmount
    }
  }
`

const RECEIVE_OWNER_SWAPPED_DIVERSIFIER_FUNDS_EVENT_FRAGMENT = gql`
  fragment ReceiveOwnerSwappedDiversifierFundsEventFragment on ReceiveOwnerSwappedDiversifierFundsEvent {
    swapDiversifierFundsBalance {
      outputToken {
        id
      }
      outputAmount
      ownerSwapDiversifierFundsEvent {
        account {
          id
        }
        transaction {
          id
        }
      }
    }
  }
`

export const ACCOUNT_EVENT_FRAGMENT = gql`
  fragment AccountEventFragment on AccountEvent {
    __typename
    id
    timestamp
    logIndex
    account {
      __typename
      id
      chainId
      type
    }
    ... on DistributionEvent {
      ...DistributionEventFragment
    }
    ... on ReceiveDistributionEvent {
      ...ReceiveDistributionEventFragment
    }
    ... on DistributeDistributionEvent {
      ...DistributeDistributionEventFragment
    }
    ... on WithdrawalEvent {
      ...WithdrawalEventFragment
    }
    ... on WarehouseWithdrawEvent {
      ...WarehouseWithdrawEventFragment
    }
    ... on ControlTransferEvent {
      ...ControlTransferEventFragment
    }
    ... on FromUserControlTransferEvent {
      ...FromUserControlTransferEventFragment
    }
    ... on ToUserControlTransferEvent {
      ...ToUserControlTransferEventFragment
    }
    ... on SetSplitEvent {
      ...SetSplitEventFragment
    }
    ... on RecipientAddedEvent {
      ...RecipientAddedEventFragment
    }
    ... on RecipientRemovedEvent {
      ...RecipientRemovedEventFragment
    }
    ... on CreateVestingModuleEvent {
      ...CreateVestingModuleEventFragment
    }
    ... on CreateVestingStreamEvent {
      ...CreateVestingStreamEventFragment
    }
    ... on ReleaseVestingFundsEvent {
      ...ReleaseVestingFundsEventFragment
    }
    ... on ReceiveVestedFundsEvent {
      ...ReceiveVestedFundsEventFragment
    }
    ... on CreateWaterfallModuleEvent {
      ...CreateWaterfallModuleEventFragment
    }
    ... on WaterfallRecipientAddedEvent {
      ...WaterfallRecipientAddedEventFragment
    }
    ... on WaterfallFundsEvent {
      ...WaterfallFundsEventFragment
    }
    ... on ReceiveWaterfallFundsEvent {
      ...ReceiveWaterfallFundsEventFragment
    }
    ... on RecoverNonWaterfallFundsEvent {
      ...RecoverNonWaterfallFundsEventFragment
    }
    ... on ReceiveNonWaterfallFundsEvent {
      ...ReceiveNonWaterfallFundsEventFragment
    }
    ... on CreateLiquidSplitEvent {
      ...CreateLiquidSplitEventFragment
    }
    ... on LiquidSplitNFTTransferEvent {
      ...LiquidSplitNFTTransferEventFragment
    }
    ... on LiquidSplitNFTAddedEvent {
      ...LiquidSplitNFTAddedEventFragment
    }
    ... on LiquidSplitNFTRemovedEvent {
      ...LiquidSplitNFTRemovedEventFragment
    }
    ... on CreateSwapperEvent {
      ...CreateSwapperEventFragment
    }
    ... on SwapperBeneficiaryAddedEvent {
      ...SwapperBeneficiaryAddedEventFragment
    }
    ... on SwapperBeneficiaryRemovedEvent {
      ...SwapperBeneficiaryRemovedEventFragment
    }
    ... on UpdateSwapperBeneficiaryEvent {
      ...UpdateSwapperBeneficiaryEventFragment
    }
    ... on UpdateSwapperTokenEvent {
      ...UpdateSwapperTokenEventFragment
    }
    ... on SwapFundsEvent {
      ...SwapFundsEventFragment
    }
    ... on ReceiveSwappedFundsEvent {
      ...ReceiveSwappedFundsEventFragment
    }
    ... on CreatePassThroughWalletEvent {
      ...CreatePassThroughWalletEventFragment
    }
    ... on UpdatePassThroughAccountEvent {
      ...UpdatePassThroughAccountEventFragment
    }
    ... on PassThroughFundsEvent {
      ...PassThroughFundsEventFragment
    }
    ... on ReceivePassThroughFundsEvent {
      ...ReceivePassThroughFundsEventFragment
    }
    ... on OwnerSwapDiversifierFundsEvent {
      ...OwnerSwapDiversifierFundsEventFragment
    }
    ... on ReceiveOwnerSwappedDiversifierFundsEvent {
      ...ReceiveOwnerSwappedDiversifierFundsEventFragment
    }
  }

  ${DISTRIBUTION_EVENT_FRAGMENT}
  ${RECEIVE_DISTRIBUTION_EVENT_FRAGMENT}
  ${DISTRIBUTE_DISTRIBUTION_EVENT_FRAGMENT}
  ${WITHDRAWAL_EVENT_FRAGMENT}
  ${WAREHOUSE_WITHDRAW_EVENT_FRAGMENT}
  ${CONTROL_TRANSFER_EVENT_FRAGMENT}
  ${FROM_USER_CONTROL_TRANSFER_EVENT_FRAGMENT}
  ${TO_USER_CONTROL_TRANSFER_EVENT_FRAGMENT}
  ${SET_SPLIT_EVENT_FRAGMENT}
  ${RECIPIENT_ADDED_EVENT_FRAGMENT}
  ${RECIPIENT_REMOVED_EVENT_FRAGMENT}
  ${CREATE_VESTING_MODULE_EVENT_FRAGMENT}
  ${CREATE_VESTING_STREAM_EVENT_FRAGMENT}
  ${RELEASE_VESTING_FUNDS_EVENT_FRAGMENT}
  ${RECEIVE_VESTED_FUNDS_EVENT_FRAGMENT}
  ${CREATE_WATERFALL_MODULE_EVENT_FRAGMENT}
  ${WATERFALL_RECIPIENT_ADDED_EVENT_FRAGMENT}
  ${WATERFALL_FUNDS_EVENT_FRAGMENT}
  ${RECEIVE_WATERFALL_FUNDS_EVENT_FRAGMENT}
  ${RECOVER_NON_WATERFALL_FUNDS_EVENT_FRAGMENT}
  ${RECEIVE_NON_WATERFALL_FUNDS_EVENT_FRAGMENT}
  ${CREATE_LIQUID_SPLIT_EVENT_FRAGMENT}
  ${LIQUID_SPLIT_NFT_TRANSFER_EVENT_FRAGMENT}
  ${LIQUID_SPLIT_NFT_ADDED_EVENT_FRAGMENT}
  ${LIQUID_SPLIT_NFT_REMOVED_EVENT_FRAGMENT}
  ${CREATE_SWAPPER_EVENT_FRAGMENT}
  ${SWAPPER_BENEFICIARY_ADDED_EVENT_FRAGMENT}
  ${SWAPPER_BENEFICIARY_REMOVED_EVENT_FRAGMENT}
  ${UPDATE_SWAPPER_BENEFICIARY_EVENT_FRAGMENT}
  ${UPDATE_SWAPPER_TOKEN_EVENT_FRAGMENT}
  ${SWAP_FUNDS_EVENT_FRAGMENT}
  ${RECEIVE_SWAPPED_FUNDS_EVENT_FRAGMENT}
  ${CREATE_PASS_THROUGH_WALLET_EVENT_FRAGMENT}
  ${UPDATE_PASS_THROUGH_ACCOUNT_EVENT_FRAGMENT}
  ${PASS_THROUGH_FUNDS_EVENT_FRAGMENT}
  ${RECEIVE_PASS_THROUGH_FUNDS_EVENT_FRAGMENT}
  ${OWNER_SWAP_DIVERSIFIER_FUNDS_EVENT_FRAGMENT}
  ${RECEIVE_OWNER_SWAPPED_DIVERSIFIER_FUNDS_EVENT_FRAGMENT}
`

export const formatAccountEvents: (
  arg0: GqlAccountEvent[],
  arg1?: boolean,
) => IAccountEvent[] = (gqlAccountEvents, ignoreUserEvents) => {
  const releaseFundsEvents: { [key: string]: IReleaseVestingFundsEvent } = {}
  const receiveFundsEvents: { [key: string]: IReceiveVestedFundsEvent } = {}
  const transferLiquidSplitNFTEvents: {
    [key: string]: ILiquidSplitNFTTransferredEvent
  } = {}
  const addLiquidSplitNFTEvents: {
    [key: string]: ILiquidSplitNFTAddedEvent
  } = {}
  const removeLiquidSplitNFTEvents: {
    [key: string]: ILiquidSplitNFTRemovedEvent
  } = {}
  const receiveOwnerSwappedDiversifierFundsEvents: {
    [key: string]: IReceiveOwnerSwappedDiversifierFundsEvent
  } = {}

  const includeWithdraws = !ignoreUserEvents
  const includeReceives = !ignoreUserEvents

  return (
    gqlAccountEvents
      .sort((a, b) => {
        if (a.timestamp === b.timestamp) return b.logIndex - a.logIndex
        return b.timestamp - a.timestamp
      })
      .map((gqlAccountEvent) => {
        const baseReturnData = {
          account: getAddress(gqlAccountEvent.account.id),
          chainId: parseInt(
            gqlAccountEvent.account.chainId,
          ) as SupportedChainId,
          timestamp: gqlAccountEvent.timestamp,
          type: gqlAccountEvent.__typename,
          logIndex: gqlAccountEvent.logIndex,
        }

        if (gqlAccountEvent.__typename === 'DistributionEvent') {
          return {
            ...baseReturnData,
            splitType:
              gqlAccountEvent.account.__typename === 'Split'
                ? gqlAccountEvent.account.type
                : undefined,
            token: unwrapToken(getAddress(gqlAccountEvent.token.id)),
            transaction: gqlAccountEvent.transaction.id,
            amount: BigInt(gqlAccountEvent.amount),
            receiveDistributions:
              gqlAccountEvent.receiveDistributionEvents?.map(
                (receiveDistributionEvent) => {
                  return {
                    address: getAddress(receiveDistributionEvent.account.id),
                    amount: BigInt(receiveDistributionEvent.amount),
                  }
                },
              ),
            ...(gqlAccountEvent.distributeDistributionEvent && {
              distributeDistribution: {
                address: getAddress(
                  gqlAccountEvent.distributeDistributionEvent.account.id,
                ),
                amount: BigInt(
                  gqlAccountEvent.distributeDistributionEvent.amount,
                ),
              },
            }),
          }
        }

        if (gqlAccountEvent.__typename === 'ControlTransferEvent') {
          if (gqlAccountEvent.fromUserEvent!.account.id === ADDRESS_ZERO) return

          const toUser = getAddress(
            gqlAccountEvent.toUserEvent?.account.id ?? ADDRESS_ZERO,
          )
          return {
            action:
              toUser === ADDRESS_ZERO
                ? 'immutable'
                : gqlAccountEvent.controlTransferType,
            ...baseReturnData,
            transaction: gqlAccountEvent.transaction.id,
            fromUser: getAddress(gqlAccountEvent.fromUserEvent.account.id),
            toUser,
          }
        }

        if (gqlAccountEvent.__typename === 'FromUserControlTransferEvent') {
          const toUser = getAddress(
            gqlAccountEvent.controlTransferEvent.toUserEvent?.account.id ??
              ADDRESS_ZERO,
          )
          return {
            action:
              toUser === ADDRESS_ZERO
                ? 'immutable'
                : gqlAccountEvent.controlTransferEvent.controlTransferType,
            ...baseReturnData,
            transaction: gqlAccountEvent.controlTransferEvent.transaction.id,
            split: getAddress(gqlAccountEvent.controlTransferEvent.account.id),
            toUser,
          }
        }

        if (gqlAccountEvent.__typename === 'ToUserControlTransferEvent') {
          if (
            gqlAccountEvent.controlTransferEvent.fromUserEvent.account.id ===
            ADDRESS_ZERO
          )
            return
          return {
            action: gqlAccountEvent.controlTransferEvent.controlTransferType,
            ...baseReturnData,
            transaction: gqlAccountEvent.controlTransferEvent.transaction.id,
            split: getAddress(gqlAccountEvent.controlTransferEvent.account.id),
            fromUser: getAddress(
              gqlAccountEvent.controlTransferEvent.fromUserEvent.account.id,
            ),
          }
        }

        if (gqlAccountEvent.__typename === 'SetSplitEvent') {
          return {
            ...baseReturnData,
            type:
              gqlAccountEvent.setSplitType === 'create'
                ? 'CreateSplitEvent'
                : 'UpdateSplitEvent',
            transaction: gqlAccountEvent.transaction.id,
            addedRecipients: gqlAccountEvent.recipientAddedEvents.map(
              (recipientAddedEvent) =>
                getAddress(recipientAddedEvent.account.id),
            ),
            ...(gqlAccountEvent.setSplitType === 'update' && {
              removedRecipients: gqlAccountEvent.recipientRemovedEvents.map(
                (recipientRemovedEvent) =>
                  getAddress(recipientRemovedEvent.account.id),
              ),
            }),
          }
        }

        if (
          gqlAccountEvent.__typename === 'RecipientAddedEvent' ||
          gqlAccountEvent.__typename === 'RecipientRemovedEvent'
        ) {
          return {
            ...baseReturnData,
            split: getAddress(gqlAccountEvent.setSplitEvent.account.id),
            transaction: gqlAccountEvent.setSplitEvent.transaction.id,
            ...(gqlAccountEvent.__typename === 'RecipientAddedEvent'
              ? {
                  ownership: BigInt(gqlAccountEvent.ownership),
                  totalAllocation: BigInt(gqlAccountEvent.totalAllocation),
                }
              : {}),
          }
        }

        if (gqlAccountEvent.__typename === 'CreateVestingModuleEvent') {
          return {
            ...baseReturnData,
            transaction: gqlAccountEvent.transaction.id,
          }
        }

        if (gqlAccountEvent.__typename === 'ReleaseVestingFundsEvent') {
          const token = getAddress(gqlAccountEvent.token.id)
          const amount = BigInt(gqlAccountEvent.amount)
          const transaction = gqlAccountEvent.transaction.id

          // Group release funds events together if they share a transaction id.
          // They are already grouped together by vesting module id when getting
          // passed into formatAccountEvents
          const existingEvent = releaseFundsEvents[transaction]
          if (existingEvent) {
            existingEvent.balancesArray.push({
              token,
              amount,
            })
            return
          }

          releaseFundsEvents[gqlAccountEvent.transaction.id] = {
            ...baseReturnData,
            type: gqlAccountEvent.__typename,
            transaction,
            beneficiary: getAddress(gqlAccountEvent.account.beneficiary.id),
            balancesArray: [
              {
                token,
                amount,
              },
            ],
          }

          return releaseFundsEvents[gqlAccountEvent.transaction.id]
        }

        if (gqlAccountEvent.__typename === 'CreateVestingStreamEvent') {
          return {
            ...baseReturnData,
            transaction: gqlAccountEvent.transaction.id,
            token: getAddress(gqlAccountEvent.token.id),
            amount: BigInt(gqlAccountEvent.amount),
          }
        }

        if (gqlAccountEvent.__typename === 'CreateWaterfallModuleEvent') {
          return {
            ...baseReturnData,
            transaction: gqlAccountEvent.transaction.id,
            addedRecipients: gqlAccountEvent.recipientAddedEvents.map(
              (addedEvent) => getAddress(addedEvent.account.id),
            ),
          }
        }

        if (gqlAccountEvent.__typename === 'WaterfallRecipientAddedEvent') {
          return {
            ...baseReturnData,
            transaction: gqlAccountEvent.createWaterfallEvent.transaction.id,
            waterfallModule: getAddress(
              gqlAccountEvent.createWaterfallEvent.account.id,
            ),
          }
        }

        if (gqlAccountEvent.__typename === 'WaterfallFundsEvent') {
          return {
            ...baseReturnData,
            transaction: gqlAccountEvent.transaction.id,
            token: getAddress(gqlAccountEvent.account.token.id),
            amount: BigInt(gqlAccountEvent.amount),
            receiveDistributions: gqlAccountEvent.receiveFundsEvents.map(
              (receiveFundEvent) => {
                return {
                  address: getAddress(receiveFundEvent.account.id),
                  amount: BigInt(receiveFundEvent.amount),
                }
              },
            ),
          }
        }

        if (gqlAccountEvent.__typename === 'RecoverNonWaterfallFundsEvent') {
          return {
            ...baseReturnData,
            transaction: gqlAccountEvent.transaction.id,
            token: getAddress(gqlAccountEvent.nonWaterfallToken.id),
            amount: BigInt(gqlAccountEvent.amount),
            receiver: getAddress(
              gqlAccountEvent.receiveNonWaterfallFundsEvent.account.id,
            ),
          }
        }

        if (gqlAccountEvent.__typename === 'CreateLiquidSplitEvent') {
          return {
            ...baseReturnData,
            transaction: gqlAccountEvent.transaction.id,
          }
        }

        if (gqlAccountEvent.__typename === 'LiquidSplitNFTTransferEvent') {
          const transaction = gqlAccountEvent.transaction.id

          // Group transfer nft events together if they share a transaction id.
          // A separate event is registered for each transfer even though they
          // are happening in the same transaction
          const existingEvent = transferLiquidSplitNFTEvents[transaction]
          if (existingEvent) {
            const amount = gqlAccountEvent.nftTransferAmount
              ? parseInt(gqlAccountEvent.nftTransferAmount)
              : undefined
            if (amount !== undefined) {
              const toUser = gqlAccountEvent.nftAddedEvent
                ? getAddress(gqlAccountEvent.nftAddedEvent.account.id)
                : undefined
              const fromUser = gqlAccountEvent.nftRemovedEvent
                ? getAddress(gqlAccountEvent.nftRemovedEvent.account.id)
                : undefined

              let didUpdate = false
              // If a transaction exists in the list with this from / to, just update the amount
              // instead of adding a new entry
              existingEvent.transactionsList.map((transactionData) => {
                if (
                  transactionData.fromUser === fromUser &&
                  transactionData.toUser === toUser
                ) {
                  didUpdate = true
                  transactionData.amount += amount
                }
              })

              if (!didUpdate) {
                existingEvent.transactionsList.push({
                  amount,
                  toUser,
                  fromUser,
                })
              }
            }

            return
          }

          transferLiquidSplitNFTEvents[transaction] = {
            ...baseReturnData,
            type: gqlAccountEvent.__typename,
            transaction: gqlAccountEvent.transaction.id,
            transferType: gqlAccountEvent.transferType,
            transactionsList: gqlAccountEvent.nftTransferAmount
              ? [
                  {
                    amount: parseInt(gqlAccountEvent.nftTransferAmount),
                    toUser: gqlAccountEvent.nftAddedEvent
                      ? getAddress(gqlAccountEvent.nftAddedEvent.account.id)
                      : undefined,
                    fromUser: gqlAccountEvent.nftRemovedEvent
                      ? getAddress(gqlAccountEvent.nftRemovedEvent.account.id)
                      : undefined,
                  },
                ]
              : [],
          }

          return transferLiquidSplitNFTEvents[transaction]
        }

        if (gqlAccountEvent.__typename === 'LiquidSplitNFTAddedEvent') {
          const transaction = gqlAccountEvent.nftTransferEvent.transaction.id

          // Group add nft events together if they share a transaction id.
          // A separate event may be registered for each transfer even though they
          // are happening in the same transaction
          const existingEvent = addLiquidSplitNFTEvents[transaction]
          if (existingEvent) {
            const amount = gqlAccountEvent.nftTransferEvent.nftTransferAmount
              ? parseInt(gqlAccountEvent.nftTransferEvent.nftTransferAmount)
              : undefined
            if (amount !== undefined) {
              const liquidSplit = getAddress(
                gqlAccountEvent.nftTransferEvent.account.id,
              )
              const fromUser = gqlAccountEvent.nftTransferEvent.nftRemovedEvent
                ? getAddress(
                    gqlAccountEvent.nftTransferEvent.nftRemovedEvent.account.id,
                  )
                : undefined

              let didUpdate = false
              // If a transaction exists in the list with this split / from, just update the amount
              // instead of adding a new entry
              existingEvent.transactionsList.map((transactionData) => {
                if (
                  transactionData.fromUser === fromUser &&
                  transactionData.liquidSplit === liquidSplit
                ) {
                  didUpdate = true
                  transactionData.amount += amount
                }
              })

              if (!didUpdate) {
                existingEvent.transactionsList.push({
                  amount,
                  liquidSplit,
                  fromUser,
                })
              }
            }

            return
          }

          addLiquidSplitNFTEvents[transaction] = {
            ...baseReturnData,
            type: gqlAccountEvent.__typename,
            transaction: gqlAccountEvent.nftTransferEvent.transaction.id,
            transferType: gqlAccountEvent.nftTransferEvent.transferType,
            transactionsList: gqlAccountEvent.nftTransferEvent.nftTransferAmount
              ? [
                  {
                    amount: parseInt(
                      gqlAccountEvent.nftTransferEvent.nftTransferAmount,
                    ),
                    liquidSplit: getAddress(
                      gqlAccountEvent.nftTransferEvent.account.id,
                    ),
                    fromUser: gqlAccountEvent.nftTransferEvent.nftRemovedEvent
                      ? getAddress(
                          gqlAccountEvent.nftTransferEvent.nftRemovedEvent
                            .account.id,
                        )
                      : undefined,
                  },
                ]
              : [],
          }

          return addLiquidSplitNFTEvents[transaction]
        }

        if (gqlAccountEvent.__typename === 'LiquidSplitNFTRemovedEvent') {
          const transaction = gqlAccountEvent.nftTransferEvent.transaction.id

          // Group remove nft events together if they share a transaction id.
          // A separate event may be registered for each transfer even though they
          // are happening in the same transaction
          const existingEvent = removeLiquidSplitNFTEvents[transaction]
          if (existingEvent) {
            const amount = gqlAccountEvent.nftTransferEvent.nftTransferAmount
              ? parseInt(gqlAccountEvent.nftTransferEvent.nftTransferAmount)
              : undefined
            if (amount !== undefined) {
              const liquidSplit = getAddress(
                gqlAccountEvent.nftTransferEvent.account.id,
              )
              const toUser = gqlAccountEvent.nftTransferEvent.nftAddedEvent
                ? getAddress(
                    gqlAccountEvent.nftTransferEvent.nftAddedEvent.account.id,
                  )
                : undefined

              let didUpdate = false
              // If a transaction exists in the list with this split / from, just update the amount
              // instead of adding a new entry
              existingEvent.transactionsList.map((transactionData) => {
                if (
                  transactionData.toUser === toUser &&
                  transactionData.liquidSplit === liquidSplit
                ) {
                  didUpdate = true
                  transactionData.amount += amount
                }
              })

              if (!didUpdate) {
                existingEvent.transactionsList.push({
                  amount,
                  liquidSplit,
                  toUser,
                })
              }
            }

            return
          }

          removeLiquidSplitNFTEvents[transaction] = {
            ...baseReturnData,
            type: gqlAccountEvent.__typename,
            transaction: gqlAccountEvent.nftTransferEvent.transaction.id,
            transferType: gqlAccountEvent.nftTransferEvent.transferType,
            transactionsList: gqlAccountEvent.nftTransferEvent.nftTransferAmount
              ? [
                  {
                    amount: parseInt(
                      gqlAccountEvent.nftTransferEvent.nftTransferAmount,
                    ),
                    liquidSplit: getAddress(
                      gqlAccountEvent.nftTransferEvent.account.id,
                    ),
                    toUser: gqlAccountEvent.nftTransferEvent.nftAddedEvent
                      ? getAddress(
                          gqlAccountEvent.nftTransferEvent.nftAddedEvent.account
                            .id,
                        )
                      : undefined,
                  },
                ]
              : [],
          }

          return removeLiquidSplitNFTEvents[transaction]
        }

        if (gqlAccountEvent.__typename === 'CreateSwapperEvent') {
          return {
            ...baseReturnData,
            transaction: gqlAccountEvent.transaction.id,
            token: getAddress(gqlAccountEvent.token.id),
            beneficiary: getAddress(
              gqlAccountEvent.beneficiaryAddedEvent.account.id,
            ),
          }
        }

        if (gqlAccountEvent.__typename === 'SwapperBeneficiaryAddedEvent') {
          const parentEvent =
            gqlAccountEvent.createSwapperEvent ??
            gqlAccountEvent.addedUpdateSwapperEvent

          return {
            ...baseReturnData,
            transaction: parentEvent.transaction.id,
            swapper: getAddress(parentEvent.account.id),
          }
        }

        if (gqlAccountEvent.__typename === 'SwapperBeneficiaryRemovedEvent') {
          return {
            ...baseReturnData,
            transaction:
              gqlAccountEvent.removedUpdateSwapperEvent.transaction.id,
            swapper: getAddress(
              gqlAccountEvent.removedUpdateSwapperEvent.account.id,
            ),
          }
        }

        if (gqlAccountEvent.__typename === 'UpdateSwapperBeneficiaryEvent') {
          return {
            ...baseReturnData,
            transaction: gqlAccountEvent.transaction.id,
            oldBeneficiary: getAddress(
              gqlAccountEvent.beneficiaryRemovedEvent.account.id,
            ),
            newBeneficiary: getAddress(
              gqlAccountEvent.beneficiaryAddedEvent.account.id,
            ),
          }
        }

        if (gqlAccountEvent.__typename === 'UpdateSwapperTokenEvent') {
          return {
            ...baseReturnData,
            transaction: gqlAccountEvent.transaction.id,
            oldToken: getAddress(gqlAccountEvent.oldToken.id),
            newToken: getAddress(gqlAccountEvent.newToken.id),
          }
        }

        if (gqlAccountEvent.__typename === 'SwapFundsEvent') {
          return {
            ...baseReturnData,
            transaction: gqlAccountEvent.transaction.id,
            inputToken: getAddress(gqlAccountEvent.inputToken.id),
            inputAmount: BigInt(gqlAccountEvent.inputAmount),
            outputToken: getAddress(gqlAccountEvent.outputToken.id),
            outputAmount: BigInt(gqlAccountEvent.outputAmount),
            recipient: getAddress(gqlAccountEvent.recipient.account.id),
          }
        }

        if (gqlAccountEvent.__typename === 'CreatePassThroughWalletEvent') {
          return {
            ...baseReturnData,
            transaction: gqlAccountEvent.transaction.id,
            passThroughAccount: getAddress(
              gqlAccountEvent.passThroughAccount.id,
            ),
          }
        }

        if (gqlAccountEvent.__typename === 'UpdatePassThroughAccountEvent') {
          return {
            ...baseReturnData,
            transaction: gqlAccountEvent.transaction.id,
            oldPassThroughAccount: getAddress(
              gqlAccountEvent.oldPassThroughAccount.id,
            ),
            newPassThroughAccount: getAddress(
              gqlAccountEvent.newPassThroughAccount.id,
            ),
          }
        }

        if (gqlAccountEvent.__typename === 'PassThroughFundsEvent') {
          return {
            ...baseReturnData,
            transaction: gqlAccountEvent.transaction.id,
            balances: gqlAccountEvent.passThroughBalances.reduce(
              (acc, balanceData) => {
                const tokenId = getAddress(balanceData.token.id)
                acc[tokenId] = acc[tokenId] ?? BigInt(0)
                acc[tokenId] = acc[tokenId] + BigInt(balanceData.amount)
                return acc
              },
              {} as IBalance,
            ),
            recipient: getAddress(gqlAccountEvent.recipient.account.id),
          }
        }

        if (gqlAccountEvent.__typename === 'OwnerSwapDiversifierFundsEvent') {
          return {
            ...baseReturnData,
            transaction: gqlAccountEvent.transaction.id,
            balances: gqlAccountEvent.swapDiversifierFundsBalances.reduce(
              (acc, balanceData) => {
                const inputToken = getAddress(balanceData.inputToken.id)
                const inputAmount = BigInt(balanceData.inputAmount)

                acc[inputToken] = (acc[inputToken] ?? ZERO) + inputAmount
                return acc
              },
              {} as IBalance,
            ),
          }
        }

        if (includeWithdraws) {
          if (gqlAccountEvent.__typename === 'WithdrawalEvent') {
            return {
              ...baseReturnData,
              transaction: gqlAccountEvent.transaction.id,
              balances: gqlAccountEvent.tokenWithdrawalEvents.reduce(
                (acc, tokenWithdrawalEvent) => {
                  const tokenId = unwrapToken(
                    getAddress(tokenWithdrawalEvent.token.id),
                  )
                  if (tokenWithdrawalEvent.amount > 0)
                    acc[tokenId] = BigInt(tokenWithdrawalEvent.amount)
                  return acc
                },
                {} as IBalance,
              ),
            }
          }

          if (gqlAccountEvent.__typename === 'WarehouseWithdrawEvent') {
            return {
              ...baseReturnData,
              transaction: gqlAccountEvent.transaction.id,
              token: unwrapToken(getAddress(gqlAccountEvent.token.id)),
              amount: BigInt(gqlAccountEvent.amount),
            }
          }
        }

        if (includeReceives) {
          if (
            gqlAccountEvent.__typename === 'ReceiveDistributionEvent' ||
            gqlAccountEvent.__typename === 'DistributeDistributionEvent'
          ) {
            return {
              ...baseReturnData,
              split: getAddress(gqlAccountEvent.distributionEvent.account.id),
              splitType:
                gqlAccountEvent.distributionEvent.account.__typename === 'Split'
                  ? gqlAccountEvent.distributionEvent.account.type
                  : undefined,
              transaction: gqlAccountEvent.distributionEvent.transaction.id,
              token: unwrapToken(getAddress(gqlAccountEvent.token.id)),
              amount: BigInt(gqlAccountEvent.amount),
            }
          }

          if (gqlAccountEvent.__typename === 'ReceiveVestedFundsEvent') {
            const token = getAddress(
              gqlAccountEvent.releaseVestingFundsEvent.token.id,
            )
            const amount = BigInt(
              gqlAccountEvent.releaseVestingFundsEvent.amount,
            )
            const transaction =
              gqlAccountEvent.releaseVestingFundsEvent.transaction.id

            // Group receive vested funds events together if they share a transaction id.
            // They are already grouped together by beneficiary id when getting
            // passed into formatAccountEvents
            const existingEvent = receiveFundsEvents[transaction]
            if (existingEvent) {
              existingEvent.balancesArray.push({
                token,
                amount,
              })
              return
            }

            receiveFundsEvents[transaction] = {
              ...baseReturnData,
              type: gqlAccountEvent.__typename,
              transaction,
              vestingModule: getAddress(
                gqlAccountEvent.releaseVestingFundsEvent.account.id,
              ),
              balancesArray: [
                {
                  token,
                  amount,
                },
              ],
            }

            return receiveFundsEvents[transaction]
          }

          if (gqlAccountEvent.__typename === 'ReceiveWaterfallFundsEvent') {
            return {
              ...baseReturnData,
              transaction: gqlAccountEvent.waterfallFundsEvent.transaction.id,
              token: getAddress(
                gqlAccountEvent.waterfallFundsEvent.account.token.id,
              ),
              amount: BigInt(gqlAccountEvent.amount),
              waterfallModule: getAddress(
                gqlAccountEvent.waterfallFundsEvent.account.id,
              ),
            }
          }

          if (gqlAccountEvent.__typename === 'ReceiveNonWaterfallFundsEvent') {
            return {
              ...baseReturnData,
              transaction:
                gqlAccountEvent.recoverNonWaterfallFundsEvent.transaction.id,
              token: getAddress(
                gqlAccountEvent.recoverNonWaterfallFundsEvent.nonWaterfallToken
                  .id,
              ),
              amount: BigInt(
                gqlAccountEvent.recoverNonWaterfallFundsEvent.amount,
              ),
              waterfallModule: getAddress(
                gqlAccountEvent.recoverNonWaterfallFundsEvent.account.id,
              ),
            }
          }

          if (gqlAccountEvent.__typename === 'ReceiveSwappedFundsEvent') {
            return {
              ...baseReturnData,
              transaction: gqlAccountEvent.swapFundsEvent.transaction.id,
              swapper: getAddress(gqlAccountEvent.swapFundsEvent.account.id),
              token: getAddress(gqlAccountEvent.swapFundsEvent.outputToken.id),
              amount: BigInt(gqlAccountEvent.swapFundsEvent.outputAmount),
            }
          }

          if (gqlAccountEvent.__typename === 'ReceivePassThroughFundsEvent') {
            return {
              ...baseReturnData,
              transaction: gqlAccountEvent.passThroughFundsEvent.transaction.id,
              passThroughWallet: getAddress(
                gqlAccountEvent.passThroughFundsEvent.account.id,
              ),
              balances:
                gqlAccountEvent.passThroughFundsEvent.passThroughBalances.reduce(
                  (acc, balanceData) => {
                    const tokenId = getAddress(balanceData.token.id)
                    acc[tokenId] = acc[tokenId] ?? BigInt(0)
                    acc[tokenId] = acc[tokenId] + BigInt(balanceData.amount)
                    return acc
                  },
                  {} as IBalance,
                ),
            }
          }

          if (
            gqlAccountEvent.__typename ===
            'ReceiveOwnerSwappedDiversifierFundsEvent'
          ) {
            const transaction =
              gqlAccountEvent.swapDiversifierFundsBalance
                .ownerSwapDiversifierFundsEvent.transaction.id
            const outputToken = getAddress(
              gqlAccountEvent.swapDiversifierFundsBalance.outputToken.id,
            )
            const outputAmount = BigInt(
              gqlAccountEvent.swapDiversifierFundsBalance.outputAmount,
            )

            const existingEvent =
              receiveOwnerSwappedDiversifierFundsEvents[transaction]
            if (existingEvent) {
              existingEvent.balances[outputToken] =
                (existingEvent.balances[outputToken] ?? ZERO) + outputAmount
              return
            }

            receiveOwnerSwappedDiversifierFundsEvents[transaction] = {
              ...baseReturnData,
              type: gqlAccountEvent.__typename,
              transaction:
                gqlAccountEvent.swapDiversifierFundsBalance
                  .ownerSwapDiversifierFundsEvent.transaction.id,
              passThroughWallet: getAddress(
                gqlAccountEvent.swapDiversifierFundsBalance
                  .ownerSwapDiversifierFundsEvent.account.id,
              ),
              balances: {
                [outputToken]: outputAmount,
              },
            }

            return receiveOwnerSwappedDiversifierFundsEvents[transaction]
          }
        }
      })

      // Filter out any undefined elements, this will occur if a new event type gets added
      // to the subgraph before the UI has been updated or it's an event we want to hide (
      // e.g. a receive event for a contract )
      .filter((x): x is IAccountEvent => x !== undefined)
  )
}
