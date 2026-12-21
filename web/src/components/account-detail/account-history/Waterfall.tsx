import React from 'react'

import {
  BanknotesIcon,
  UserPlusIcon,
  UsersIcon,
} from '@heroicons/react/20/solid'

import AddressLink from '~/components/AddressLink'
import SplitsAvatar from '~/components/SplitsAvatar'
import {
  HistoryEventDistributionSubrow,
  HistoryRowItem,
  HistoryRowSubItem,
} from '~/components/account-detail/account-history/HistoryItem'
import useParseTokens from '~/hooks/useParseTokens'
import { useTokenMetadata } from '~/hooks/useTokens'
import {
  IReceiveNonWaterfallFundsRecoveryEvent,
  IRecieveWaterfallDistributionEvent,
  IWaterfallModuleCreatedEvent,
  IWaterfallModuleDistributedEvent,
  IWaterfallModuleNonWaterfallFundsRecoveredEvent,
  IWaterfallRecipientAddedEvent,
} from '~/types'
import { displayBigNumber } from '~/utils/display'
import { displayUsdSuffix } from '~/utils/pricing'

export const HistoryEventCreateWaterfall = ({
  event,
  index,
}: {
  event: IWaterfallModuleCreatedEvent
  index: number
}): JSX.Element => {
  return (
    <HistoryRowItem
      icon={<UsersIcon />}
      color={'text-blue-500'}
      text={'Waterfall Created'}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          {event.addedRecipients.map((addedRecipientId, recipientIndex) => (
            <HistoryRowSubItem
              key={`create-waterfall-recipient-${index}-${recipientIndex}`}
              icon={<SplitsAvatar size={16} address={addedRecipientId} />}
              text={
                <div>
                  <AddressLink
                    address={addedRecipientId}
                    chainId={event.chainId}
                    shouldUseDisplayName={true}
                  />
                  <span> added to Waterfall</span>
                </div>
              }
            />
          ))}
        </>
      }
    />
  )
}

export const HistoryEventWaterfallRecipientAdded = ({
  event,
}: {
  event: IWaterfallRecipientAddedEvent
}): JSX.Element => {
  return (
    <HistoryRowItem
      icon={<UserPlusIcon />}
      color={'text-blue-500'}
      text={'Added to Waterfall'}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <HistoryRowSubItem
          icon={<SplitsAvatar size={16} address={event.waterfallModule} />}
          text={
            <div>
              <span>Added as a recipient to </span>
              <AddressLink
                address={event.waterfallModule}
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

export const HistoryEventWaterfallDistributed = ({
  event,
  index,
}: {
  event: IWaterfallModuleDistributedEvent
  index: number
}): JSX.Element => {
  const tokenMetadata = useTokenMetadata(event.token)
  const { parseTokenToCurrency } = useParseTokens()

  return (
    <HistoryRowItem
      icon={<BanknotesIcon />}
      color={`text-purple-500`}
      text={`Distributed ${displayBigNumber({
        amount: event.amount,
        tokenDecimals: tokenMetadata?.decimals,
      })} ${tokenMetadata?.symbol}${displayUsdSuffix(
        parseTokenToCurrency(event.token, event.amount, event.chainId),
      )}`}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          {event.receiveDistributions?.map(
            (receiveDistribution, eventIndex) => (
              <HistoryEventDistributionSubrow
                key={`waterfall-distribution-receiver-${index}-${eventIndex}`}
                address={receiveDistribution.address}
                chainId={event.chainId}
                token={event.token}
                amount={receiveDistribution.amount}
                isDistributor={false}
              />
            ),
          )}
        </>
      }
    />
  )
}

export const HistoryEventReceivedWaterfallDistribution = ({
  event,
}: {
  event: IRecieveWaterfallDistributionEvent
}): JSX.Element => {
  const tokenMetadata = useTokenMetadata(event.token)
  const { parseTokenToCurrency } = useParseTokens()

  return (
    <HistoryRowItem
      icon={<BanknotesIcon />}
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
        event.waterfallModule ? (
          <HistoryRowSubItem
            icon={<SplitsAvatar size={16} address={event.waterfallModule} />}
            text={
              <div>
                <AddressLink
                  address={event.waterfallModule}
                  chainId={event.chainId}
                  shouldUseDisplayName={true}
                />
                <span> was distributed</span>
              </div>
            }
          />
        ) : undefined
      }
    />
  )
}

export const HistoryEventRecoverNonWaterfallFunds = ({
  event,
}: {
  event: IWaterfallModuleNonWaterfallFundsRecoveredEvent
}): JSX.Element => {
  const tokenMetadata = useTokenMetadata(event.token)
  const { parseTokenToCurrency } = useParseTokens()

  return (
    <HistoryRowItem
      icon={<BanknotesIcon />}
      color={`text-purple-500`}
      text={`Recovered ${displayBigNumber({
        amount: event.amount,
        tokenDecimals: tokenMetadata?.decimals,
      })} ${tokenMetadata?.symbol}${displayUsdSuffix(
        parseTokenToCurrency(event.token, event.amount, event.chainId),
      )}`}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <HistoryRowSubItem
          icon={<SplitsAvatar size={16} address={event.receiver} />}
          text={
            <div>
              <AddressLink
                address={event.receiver}
                chainId={event.chainId}
                shouldUseDisplayName={true}
              />
              <span> recovered non-waterfall funds</span>
            </div>
          }
        />
      }
    />
  )
}

export const HistoryEventReceivedNonWaterfallFunds = ({
  event,
}: {
  event: IReceiveNonWaterfallFundsRecoveryEvent
}): JSX.Element => {
  const tokenMetadata = useTokenMetadata(event.token)
  const { parseTokenToCurrency } = useParseTokens()

  return (
    <HistoryRowItem
      icon={<BanknotesIcon />}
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
          icon={<SplitsAvatar size={16} address={event.waterfallModule} />}
          text={
            <div>
              <AddressLink
                chainId={event.chainId}
                address={event.waterfallModule}
                shouldUseDisplayName={true}
              />
              <span> had non-waterfall funds released</span>
            </div>
          }
        />
      }
    />
  )
}
