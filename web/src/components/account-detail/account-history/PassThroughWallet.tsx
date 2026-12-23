import React from 'react'

import {
  BanknotesIcon,
  PencilSquareIcon,
  UsersIcon,
} from '@heroicons/react/20/solid'

import AddressLink from '~/components/AddressLink'
import SplitsAvatar from '~/components/SplitsAvatar'
import TokenLogo from '~/components/TokenLogo'
import {
  HistoryRowItem,
  HistoryRowSubItem,
} from '~/components/account-detail/account-history/HistoryItem'
import { SupportedChainId } from '~/constants/chains'
import useParseTokens from '~/hooks/useParseTokens'
import { useTokenMetadata } from '~/hooks/useTokens'
import {
  IAddress,
  ICreatePassThroughWalletEvent,
  IOwnerSwapDiversifierFundsEvent,
  IPassThroughFundsEvent,
  IReceiveOwnerSwappedDiversifierFundsEvent,
  IReceivePassThroughFundsEvent,
  IUpdatePassThroughAccountEvent,
} from '~/types'
import { displayBigNumber } from '~/utils/display'
import { displayUsdSuffix, displayUsdTotalInText } from '~/utils/pricing'

export const HistoryEventCreatePassThroughWallet = ({
  event,
}: {
  event: ICreatePassThroughWalletEvent
}): JSX.Element => {
  return (
    <HistoryRowItem
      icon={<UsersIcon />}
      color={'text-blue-500'}
      text={'Diversifier Created'}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          <HistoryRowSubItem
            icon={<SplitsAvatar size={16} address={event.passThroughAccount} />}
            text={
              <div>
                <AddressLink
                  address={event.passThroughAccount}
                  chainId={event.chainId}
                  shouldUseDisplayName={true}
                />
                <span> set to underlying split</span>
              </div>
            }
          />
        </>
      }
    />
  )
}

export const HistoryEventUpdatePassThroughAccount = ({
  event,
}: {
  event: IUpdatePassThroughAccountEvent
}): JSX.Element => {
  return (
    <HistoryRowItem
      icon={<PencilSquareIcon />}
      color={'text-yellow-500'}
      text={'Diversifier Split Updated'}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          <HistoryRowSubItem
            icon={
              <SplitsAvatar size={16} address={event.newPassThroughAccount} />
            }
            text={
              <div>
                <span>Underlying split updated from </span>
                <AddressLink
                  address={event.oldPassThroughAccount}
                  chainId={event.chainId}
                  shouldUseDisplayName={true}
                />
                <span> to </span>
                <AddressLink
                  address={event.newPassThroughAccount}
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

export const HistoryEventPassThroughFunds = ({
  event,
  index,
}: {
  event: IPassThroughFundsEvent
  index: number
}): JSX.Element => {
  const { parseTokensToCurrency } = useParseTokens()

  const currencyAmountSummary = parseTokensToCurrency.summary(
    event.balances,
    event.chainId,
  )

  return (
    <HistoryRowItem
      icon={<BanknotesIcon />}
      color={`text-purple-500`}
      text={`Distributed ${displayUsdTotalInText(currencyAmountSummary)}`.trim()}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          {Object.keys(event.balances).map((token, tokenIndex) => (
            <HistoryEventPassThroughFundsSubrow
              key={`pass-through-funds-${index}-${tokenIndex}`}
              recipient={event.recipient}
              chainId={event.chainId}
              token={token}
              amount={event.balances[token]}
            />
          ))}
        </>
      }
    />
  )
}

const HistoryEventPassThroughFundsSubrow = ({
  recipient,
  token,
  amount,
  chainId,
}: {
  recipient: IAddress
  token: string
  amount: bigint
  chainId: SupportedChainId
}): JSX.Element => {
  const tokenMetadata = useTokenMetadata(token)
  const { parseTokenToCurrency } = useParseTokens()

  return (
    <HistoryRowSubItem
      icon={<SplitsAvatar size={16} address={recipient} />}
      text={
        <div>
          <AddressLink
            address={recipient}
            shouldUseDisplayName={true}
            chainId={chainId}
          />
          <span> received </span>
          {displayBigNumber({
            amount,
            tokenDecimals: tokenMetadata?.decimals,
          })}{' '}
          {tokenMetadata?.symbol}
          {displayUsdSuffix(parseTokenToCurrency(token, amount, chainId))}
        </div>
      }
    />
  )
}

export const HistoryEventReceivePassThroughFunds = ({
  event,
  index,
}: {
  event: IReceivePassThroughFundsEvent
  index: number
}): JSX.Element => {
  const { parseTokensToCurrency } = useParseTokens()

  const currencyAmountSummary = parseTokensToCurrency.summary(
    event.balances,
    event.chainId,
  )

  return (
    <HistoryRowItem
      icon={<BanknotesIcon />}
      color={`text-purple-500`}
      text={`Received ${displayUsdTotalInText(currencyAmountSummary)}`.trim()}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          {Object.keys(event.balances).map((token, tokenIndex) => (
            <HistoryEventReceivePassThroughFundsSubrow
              key={`receive-pass-through-${index}-${tokenIndex}`}
              passThroughWallet={event.passThroughWallet}
              chainId={event.chainId}
              token={token}
              amount={event.balances[token]}
            />
          ))}
        </>
      }
    />
  )
}

const HistoryEventReceivePassThroughFundsSubrow = ({
  passThroughWallet,
  token,
  amount,
  chainId,
}: {
  passThroughWallet: IAddress
  token: string
  amount: bigint
  chainId: SupportedChainId
}): JSX.Element => {
  const tokenMetadata = useTokenMetadata(token)
  const { parseTokenToCurrency } = useParseTokens()

  return (
    <HistoryRowSubItem
      icon={<TokenLogo size={16} tokenMetadata={tokenMetadata} />}
      text={
        <div>
          <span>Received </span>
          {displayBigNumber({
            amount,
            tokenDecimals: tokenMetadata?.decimals,
          })}{' '}
          {tokenMetadata?.symbol}
          {displayUsdSuffix(parseTokenToCurrency(token, amount, chainId))}
          <span> from </span>
          <AddressLink
            address={passThroughWallet}
            chainId={chainId}
            shouldUseDisplayName={true}
          />
        </div>
      }
    />
  )
}

export const HistoryEventOwnerSwapDiversifierFunds = ({
  event,
  index,
}: {
  event: IOwnerSwapDiversifierFundsEvent
  index: number
}): JSX.Element => {
  const { parseTokensToCurrency } = useParseTokens()

  const currencyAmountSummary = parseTokensToCurrency.summary(
    event.balances,
    event.chainId,
  )

  return (
    <HistoryRowItem
      icon={<BanknotesIcon />}
      color={`text-purple-500`}
      text={`Owner distributed ${displayUsdTotalInText(currencyAmountSummary)}`.trim()}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          {Object.keys(event.balances).map((token, tokenIndex) => (
            <HistoryEventOwnerSwapFundsSubrow
              key={`owner-swap-${index}-${tokenIndex}`}
              chainId={event.chainId}
              token={token}
              amount={event.balances[token]}
            />
          ))}
        </>
      }
    />
  )
}

const HistoryEventOwnerSwapFundsSubrow = ({
  token,
  amount,
  chainId,
}: {
  token: string
  amount: bigint
  chainId: SupportedChainId
}): JSX.Element => {
  const tokenMetadata = useTokenMetadata(token)
  const { parseTokenToCurrency } = useParseTokens()

  return (
    <HistoryRowSubItem
      icon={<TokenLogo size={16} tokenMetadata={tokenMetadata} />}
      text={
        <div>
          <span>Swapped </span>
          {displayBigNumber({
            amount,
            tokenDecimals: tokenMetadata?.decimals,
          })}{' '}
          {tokenMetadata?.symbol}
          {displayUsdSuffix(parseTokenToCurrency(token, amount, chainId))}
        </div>
      }
    />
  )
}

export const HistoryEventReceiveOwnerSwappedDiversifierFunds = ({
  event,
  index,
}: {
  event: IReceiveOwnerSwappedDiversifierFundsEvent
  index: number
}): JSX.Element => {
  const { parseTokensToCurrency } = useParseTokens()

  const currencyAmountSummary = parseTokensToCurrency.summary(
    event.balances,
    event.chainId,
  )

  return (
    <HistoryRowItem
      icon={<BanknotesIcon />}
      color={`text-purple-500`}
      text={`Received ${displayUsdTotalInText(currencyAmountSummary)}`.trim()}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          {Object.keys(event.balances).map((token, tokenIndex) => (
            <HistoryEventReceiveOwnerSwapFundsSubrow
              key={`receive-owner-swap-${index}-${tokenIndex}`}
              passThroughWallet={event.passThroughWallet}
              token={token}
              amount={event.balances[token]}
              chainId={event.chainId}
            />
          ))}
        </>
      }
    />
  )
}

const HistoryEventReceiveOwnerSwapFundsSubrow = ({
  passThroughWallet,
  token,
  amount,
  chainId,
}: {
  passThroughWallet: IAddress
  token: string
  amount: bigint
  chainId: SupportedChainId
}): JSX.Element => {
  const tokenMetadata = useTokenMetadata(token)
  const { parseTokenToCurrency } = useParseTokens()

  return (
    <HistoryRowSubItem
      icon={<TokenLogo size={16} tokenMetadata={tokenMetadata} />}
      text={
        <div>
          <span>Received </span>
          {displayBigNumber({
            amount,
            tokenDecimals: tokenMetadata?.decimals,
          })}{' '}
          {tokenMetadata?.symbol}
          {displayUsdSuffix(parseTokenToCurrency(token, amount, chainId))}
          <span> from </span>
          <AddressLink
            address={passThroughWallet}
            chainId={chainId}
            shouldUseDisplayName={true}
          />
        </div>
      }
    />
  )
}
