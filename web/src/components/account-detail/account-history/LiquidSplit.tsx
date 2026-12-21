import React from 'react'

import {
  ArrowsRightLeftIcon,
  FireIcon,
  PlusCircleIcon,
  UsersIcon,
} from '@heroicons/react/20/solid'

import AddressLink from '~/components/AddressLink'
import SplitsAvatar from '~/components/SplitsAvatar'
import {
  HistoryRowItem,
  HistoryRowSubItem,
} from '~/components/account-detail/account-history/HistoryItem'
import {
  ILiquidSplitCreatedEvent,
  ILiquidSplitNFTTransferredEvent,
  ILiquidSplitNFTAddedEvent,
  ILiquidSplitNFTRemovedEvent,
  IAddress,
} from '~/types'

export const HistoryEventCreateLiquidSplit = ({
  event,
}: {
  event: ILiquidSplitCreatedEvent
}): JSX.Element => {
  return (
    <HistoryRowItem
      icon={<UsersIcon />}
      color={'text-blue-500'}
      text={'Liquid Split Created'}
      transactionId={event.transaction}
      timestamp={event.timestamp}
    />
  )
}

export const HistoryEventTransferLiquidSplitNFT = ({
  event,
  index,
}: {
  event: ILiquidSplitNFTTransferredEvent
  index: number
}): JSX.Element => {
  const getSubrowText = (transactionData: {
    amount: number
    fromUser?: IAddress
    toUser?: IAddress
  }) => {
    if (event.transferType === 'mint') {
      if (!transactionData.toUser) throw new Error('toUser required for mint')
      return (
        <div>
          <span>{`${transactionData.amount} NFT${
            transactionData.amount !== 1 ? 's' : ''
          } minted to `}</span>
          <AddressLink
            address={transactionData.toUser}
            chainId={event.chainId}
            shouldUseDisplayName={true}
          />
        </div>
      )
    }

    if (event.transferType === 'burn') {
      if (!transactionData.fromUser)
        throw new Error('fromUser required for burn')

      return (
        <div>
          <span>{`${transactionData.amount} NFT${
            transactionData.amount !== 1 ? 's' : ''
          } burned from `}</span>
          <AddressLink
            address={transactionData.fromUser}
            chainId={event.chainId}
            shouldUseDisplayName={true}
          />
        </div>
      )
    }

    if (!transactionData.fromUser || !transactionData.toUser)
      throw new Error('fromUser and toUser required for transfer')

    // Otherwise it's a transfer
    return (
      <div>
        <span>{`${transactionData.amount} NFT${
          transactionData.amount !== 1 ? 's' : ''
        } transferred from `}</span>
        <AddressLink
          address={transactionData.fromUser}
          chainId={event.chainId}
          shouldUseDisplayName={true}
        />
        <span> to </span>
        <AddressLink
          address={transactionData.toUser}
          chainId={event.chainId}
          shouldUseDisplayName={true}
        />
      </div>
    )
  }

  return (
    <HistoryRowItem
      icon={getTransferIcon(event.transferType)}
      color={getTransferColor(event.transferType)}
      text={getTransferItemText(event.transferType)}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          {event.transactionsList.map((transactionData, transactionIndex) => {
            const user = transactionData.toUser || transactionData.fromUser
            return (
              <HistoryRowSubItem
                key={`transfer-nft-${index}-${transactionIndex}`}
                icon={user ? <SplitsAvatar size={16} address={user} /> : <></>}
                text={getSubrowText(transactionData)}
              />
            )
          })}
        </>
      }
    />
  )
}

export const HistoryEventReceivedLiquidSplitNFT = ({
  event,
}: {
  event: ILiquidSplitNFTAddedEvent
}): JSX.Element => {
  const getSubrowText = (transactionData: {
    amount: number
    liquidSplit: IAddress
    fromUser?: IAddress
  }) => {
    if (event.transferType === 'mint') {
      return (
        <div>
          <span>{`Minted ${transactionData.amount} NFT${
            transactionData.amount !== 1 ? 's' : ''
          } from `}</span>
          <AddressLink
            address={transactionData.liquidSplit}
            chainId={event.chainId}
            shouldUseDisplayName={true}
          />
        </div>
      )
    }

    if (!transactionData.fromUser)
      throw new Error('fromUser required for transfer')

    // Otherwise it's a transfer
    return (
      <div>
        <span>{`Received ${transactionData.amount} NFT${
          transactionData.amount !== 1 ? 's' : ''
        } of `}</span>
        <AddressLink
          address={transactionData.liquidSplit}
          chainId={event.chainId}
          shouldUseDisplayName={true}
        />
        <span> from </span>
        <AddressLink
          address={transactionData.fromUser}
          chainId={event.chainId}
          shouldUseDisplayName={true}
        />
      </div>
    )
  }

  return (
    <HistoryRowItem
      icon={getTransferIcon(event.transferType)}
      color={getTransferColor(event.transferType)}
      text={getTransferItemText(event.transferType)}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          {event.transactionsList.map((transactionData, transactionIndex) => (
            <HistoryRowSubItem
              key={`transfer-nft-${transactionIndex}`}
              icon={
                <SplitsAvatar size={16} address={transactionData.liquidSplit} />
              }
              text={getSubrowText(transactionData)}
            />
          ))}
        </>
      }
    />
  )
}

export const HistoryEventRemovedLiquidSplitNFT = ({
  event,
}: {
  event: ILiquidSplitNFTRemovedEvent
}): JSX.Element => {
  const getSubrowText = (transactionData: {
    amount: number
    liquidSplit: IAddress
    toUser?: IAddress
  }) => {
    if (event.transferType === 'burn') {
      return (
        <div>
          <span>{`${transactionData.amount} NFT${
            transactionData.amount !== 1 ? 's' : ''
          } burned from `}</span>
          <AddressLink
            address={transactionData.liquidSplit}
            chainId={event.chainId}
            shouldUseDisplayName={true}
          />
        </div>
      )
    }

    if (!transactionData.toUser) throw new Error('toUser required for transfer')

    // Otherwise it's a transfer
    return (
      <div>
        <span>{`Transferred ${transactionData.amount} NFT${
          transactionData.amount !== 1 ? 's' : ''
        } of `}</span>
        <AddressLink
          address={transactionData.liquidSplit}
          chainId={event.chainId}
          shouldUseDisplayName={true}
        />
        <span> to </span>
        <AddressLink
          address={transactionData.toUser}
          chainId={event.chainId}
          shouldUseDisplayName={true}
        />
      </div>
    )
  }

  return (
    <HistoryRowItem
      icon={getTransferIcon(event.transferType)}
      color={getTransferColor(event.transferType)}
      text={getTransferItemText(event.transferType)}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <>
          {event.transactionsList.map((transactionData, transactionIndex) => (
            <HistoryRowSubItem
              key={`transfer-nft-${transactionIndex}`}
              icon={
                <SplitsAvatar size={16} address={transactionData.liquidSplit} />
              }
              text={getSubrowText(transactionData)}
            />
          ))}
        </>
      }
    />
  )
}

const getTransferItemText = (action: string) => {
  switch (action) {
    case 'mint':
      return 'NFTs minted'
    case 'burn':
      return 'NFTs burned'
    case 'transfer':
    default:
      return 'NFTs Transferred'
  }
}

const getTransferIcon = (action: string) => {
  switch (action) {
    case 'mint':
      return <PlusCircleIcon />
    case 'burn':
      return <FireIcon />
    case 'transfer':
    default:
      return <ArrowsRightLeftIcon />
  }
}

const getTransferColor = (action: string) => {
  switch (action) {
    case 'mint':
      return 'text-blue-500'
    case 'burn':
      return 'text-red-500'
    case 'transfer':
    default:
      return 'text-blue-500'
  }
}
