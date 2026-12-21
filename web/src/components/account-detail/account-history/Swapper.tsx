import React from 'react'

import {
  ArrowDownTrayIcon,
  ArrowPathIcon,
  PencilSquareIcon,
  PlusCircleIcon,
  UserMinusIcon,
  UserPlusIcon,
} from '@heroicons/react/20/solid'

import AddressLink from '~/components/AddressLink'
import SplitsAvatar from '~/components/SplitsAvatar'
import TokenLogo from '~/components/TokenLogo'
import {
  HistoryRowItem,
  HistoryRowSubItem,
} from '~/components/account-detail/account-history/HistoryItem'
import useParseTokens from '~/hooks/useParseTokens'
import { useTokenMetadata } from '~/hooks/useTokens'
import {
  ICreateSwapperEvent,
  IReceiveSwappedFundsEvent,
  ISwapFundsEvent,
  ISwapperBeneficiaryAddedEvent,
  ISwapperBeneficiaryRemovedEvent,
  IUpdateSwapperBeneficiaryEvent,
  IUpdateSwapperTokenEvent,
} from '~/types'
import { displayBigNumber } from '~/utils/display'
import { displayUsdSuffix } from '~/utils/pricing'

export const HistoryEventCreateSwapper = ({
  event,
}: {
  event: ICreateSwapperEvent
}): JSX.Element => {
  const tokenMetadata = useTokenMetadata(event.token)

  return (
    <HistoryRowItem
      icon={<PlusCircleIcon />}
      color={'text-blue-500'}
      text={'Swapper Created'}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          <HistoryRowSubItem
            icon={<SplitsAvatar size={16} address={event.beneficiary} />}
            text={
              <div>
                <AddressLink
                  address={event.beneficiary}
                  chainId={event.chainId}
                  shouldUseDisplayName={true}
                />
                <span> set to beneficiary</span>
              </div>
            }
          />
          <HistoryRowSubItem
            icon={<TokenLogo size={16} tokenMetadata={tokenMetadata} />}
            text={
              <div>
                <span>{tokenMetadata?.symbol} set to output token</span>
              </div>
            }
          />
        </>
      }
    />
  )
}

export const HistoryEventSwapperBeneficiaryAdded = ({
  event,
}: {
  event: ISwapperBeneficiaryAddedEvent
}): JSX.Element => {
  return (
    <HistoryRowItem
      icon={<UserPlusIcon />}
      color={'text-blue-500'}
      text={'Added to Swapper'}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <HistoryRowSubItem
          icon={<SplitsAvatar size={16} address={event.swapper} />}
          text={
            <div>
              <span>Added as the beneficiary of </span>
              <AddressLink
                address={event.swapper}
                chainId={event.chainId}
                shouldUseDisplayName={true}
              />
            </div>
          }
        />
      }
    />
  )
}

export const HistoryEventSwapperBeneficiaryRemoved = ({
  event,
}: {
  event: ISwapperBeneficiaryRemovedEvent
}): JSX.Element => {
  return (
    <HistoryRowItem
      icon={<UserMinusIcon />}
      color={'text-red-500'}
      text={'Removed from Swapper'}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <HistoryRowSubItem
          icon={<SplitsAvatar size={16} address={event.swapper} />}
          text={
            <div>
              <span>Removed as the beneficiary of </span>
              <AddressLink
                address={event.swapper}
                chainId={event.chainId}
                shouldUseDisplayName={true}
              />
            </div>
          }
        />
      }
    />
  )
}

export const HistoryEventUpdateSwapperBeneficiary = ({
  event,
}: {
  event: IUpdateSwapperBeneficiaryEvent
}): JSX.Element => {
  return (
    <HistoryRowItem
      icon={<PencilSquareIcon />}
      color={'text-yellow-500'}
      text={'Swapper Beneficiary Updated'}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          <HistoryRowSubItem
            icon={<SplitsAvatar size={16} address={event.newBeneficiary} />}
            text={
              <div>
                <span>Beneficiary updated from </span>
                <AddressLink
                  address={event.oldBeneficiary}
                  chainId={event.chainId}
                  shouldUseDisplayName={true}
                />
                <span> to </span>
                <AddressLink
                  address={event.newBeneficiary}
                  chainId={event.chainId}
                  shouldUseDisplayName={true}
                />
              </div>
            }
          />
        </>
      }
    />
  )
}

export const HistoryEventUpdateSwapperToken = ({
  event,
}: {
  event: IUpdateSwapperTokenEvent
}): JSX.Element => {
  const oldTokenMetadata = useTokenMetadata(event.oldToken)
  const newTokenMetadata = useTokenMetadata(event.newToken)

  return (
    <HistoryRowItem
      icon={<PencilSquareIcon />}
      color={'text-yellow-500'}
      text={'Swapper Token Updated'}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          <HistoryRowSubItem
            icon={<TokenLogo size={16} tokenMetadata={newTokenMetadata} />}
            text={
              <div>
                <span>
                  Output token updated from {oldTokenMetadata?.symbol} to{' '}
                  {newTokenMetadata?.symbol}
                </span>
              </div>
            }
          />
        </>
      }
    />
  )
}

export const HistoryEventSwapFunds = ({
  event,
}: {
  event: ISwapFundsEvent
}): JSX.Element => {
  const inputTokenMetadata = useTokenMetadata(event.inputToken)
  const outputTokenMetadata = useTokenMetadata(event.outputToken)
  const { parseTokenToCurrency } = useParseTokens()

  return (
    <HistoryRowItem
      icon={<ArrowPathIcon />}
      color={`text-purple-500`}
      text={`Swapped ${displayBigNumber({
        amount: event.inputAmount,
        tokenDecimals: inputTokenMetadata?.decimals,
      })} ${inputTokenMetadata?.symbol} to ${outputTokenMetadata?.symbol}${displayUsdSuffix(
        parseTokenToCurrency(
          event.inputToken,
          event.inputAmount,
          event.chainId,
        ),
      )}`}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          <HistoryRowSubItem
            icon={<SplitsAvatar size={16} address={event.recipient} />}
            text={
              <div>
                <AddressLink
                  address={event.recipient}
                  chainId={event.chainId}
                  shouldUseDisplayName={true}
                />
                <span>
                  {' '}
                  received{' '}
                  {displayBigNumber({
                    amount: event.outputAmount,
                    tokenDecimals: outputTokenMetadata?.decimals,
                  })}{' '}
                  {outputTokenMetadata?.symbol}
                  {displayUsdSuffix(
                    parseTokenToCurrency(
                      event.outputToken,
                      event.outputAmount,
                      event.chainId,
                    ),
                  )}
                </span>
              </div>
            }
          />
        </>
      }
    />
  )
}

export const HistoryEventReceiveSwappedFunds = ({
  event,
}: {
  event: IReceiveSwappedFundsEvent
}): JSX.Element => {
  const tokenMetadata = useTokenMetadata(event.token)
  const { parseTokenToCurrency } = useParseTokens()

  return (
    <HistoryRowItem
      icon={<ArrowDownTrayIcon />}
      color={`text-purple-500`}
      text={`Received ${displayBigNumber({
        amount: event.amount,
        tokenDecimals: tokenMetadata?.decimals,
      })} ${tokenMetadata?.symbol}${displayUsdSuffix(
        parseTokenToCurrency(event.token, event.amount, event.chainId),
      )}`}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <HistoryRowSubItem
          icon={<SplitsAvatar size={16} address={event.swapper} />}
          text={
            <div>
              <AddressLink
                address={event.swapper}
                chainId={event.chainId}
                shouldUseDisplayName={true}
              />
              <span> had funds swapped</span>
            </div>
          }
        />
      }
    />
  )
}
