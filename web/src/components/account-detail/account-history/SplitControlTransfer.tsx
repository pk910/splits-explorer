import React from 'react'

import {
  LockClosedIcon,
  ArrowsRightLeftIcon,
  XMarkIcon,
} from '@heroicons/react/20/solid'

import AddressLink from '~/components/AddressLink'
import SplitsAvatar from '~/components/SplitsAvatar'
import {
  HistoryRowItem,
  HistoryRowSubItem,
} from '~/components/account-detail/account-history/HistoryItem'
import {
  IControlTransferEvent,
  IFromUserControlTransferEvent,
  IToUserControlTransferEvent,
} from '~/types'

export const HistoryEventControlTransfer = ({
  event,
}: {
  event: IControlTransferEvent
}): JSX.Element => {
  const getSubrowText = () => {
    switch (event.action) {
      case 'initiate':
        return (
          <div>
            <AddressLink
              address={event.fromUser}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
            <span> initiated transfer to </span>
            <AddressLink
              address={event.toUser}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
          </div>
        )
      case 'cancel':
        return (
          <div>
            <AddressLink
              address={event.fromUser}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
            <span> cancelled transfer to </span>
            <AddressLink
              address={event.toUser}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
          </div>
        )
      case 'immutable':
        return (
          <div>
            <AddressLink
              address={event.fromUser}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
            <span> made the split immutable</span>
          </div>
        )
      case 'transfer':
      default:
        return (
          <div>
            <AddressLink
              address={event.fromUser}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
            <span> transferred control to </span>
            <AddressLink
              address={event.toUser}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
          </div>
        )
    }
  }

  return (
    <HistoryRowItem
      icon={getControlTransferIcon(event.action)}
      color={getControlTransferColor(event.action)}
      text={getControlTransferItemText(event.action)}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <HistoryRowSubItem
          icon={<SplitsAvatar size={16} address={event.toUser} />}
          text={getSubrowText()}
        />
      }
    />
  )
}

export const HistoryEventFromUserControlTransfer = ({
  event,
}: {
  event: IFromUserControlTransferEvent
}): JSX.Element => {
  const getSubrowText = () => {
    switch (event.action) {
      case 'initiate':
        return (
          <div>
            <span>Initiated transfer of </span>
            <AddressLink
              address={event.split}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
            <span> to </span>
            <AddressLink
              address={event.toUser}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
          </div>
        )
      case 'cancel':
        return (
          <div>
            <span>Canceled transfer of </span>
            <AddressLink
              address={event.split}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
            <span> to </span>
            <AddressLink
              address={event.toUser}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
          </div>
        )
      case 'immutable':
        return (
          <div>
            <AddressLink
              address={event.split}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
            <span> made immutable</span>
          </div>
        )
      case 'transfer':
      default:
        return (
          <div>
            <span>Transferred control of </span>
            <AddressLink
              address={event.split}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
            <span> to </span>
            <AddressLink
              address={event.toUser}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
          </div>
        )
    }
  }

  return (
    <HistoryRowItem
      icon={getControlTransferIcon(event.action)}
      color={getControlTransferColor(event.action)}
      text={getControlTransferItemText(event.action)}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <HistoryRowSubItem
          icon={<SplitsAvatar size={16} address={event.split} />}
          text={getSubrowText()}
        />
      }
    />
  )
}

export const HistoryEventToUserControlTransfer = ({
  event,
}: {
  event: IToUserControlTransferEvent
}): JSX.Element => {
  const getSubrowText = () => {
    switch (event.action) {
      case 'initiate':
        return (
          <div>
            <span>Transfer of </span>
            <AddressLink
              address={event.split}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
            <span> initiated by </span>
            <AddressLink
              address={event.fromUser}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
          </div>
        )
      case 'cancel':
        return (
          <div>
            <span>Transfer of </span>
            <AddressLink
              address={event.split}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
            <span> canceled by </span>
            <AddressLink
              address={event.fromUser}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
          </div>
        )
      case 'transfer':
      default:
        return (
          <div>
            <span>Control of </span>
            <AddressLink
              address={event.split}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
            <span> transferred by </span>
            <AddressLink
              address={event.fromUser}
              chainId={event.chainId}
              shouldUseDisplayName={true}
            />
          </div>
        )
    }
  }

  return (
    <HistoryRowItem
      icon={getControlTransferIcon(event.action)}
      color={getControlTransferColor(event.action)}
      text={getControlTransferItemText(event.action)}
      transactionId={event.transaction}
      timestamp={event.timestamp}
      subrows={
        <HistoryRowSubItem
          icon={<SplitsAvatar size={16} address={event.split} />}
          text={getSubrowText()}
        />
      }
    />
  )
}

const getControlTransferItemText = (action: string) => {
  switch (action) {
    case 'initiate':
      return 'Control transfer initiated'
    case 'cancel':
      return 'Control transfer cancelled'
    case 'immutable':
      return 'Split made immutable'
    case 'transfer':
    default:
      return 'Control transferred'
  }
}

const getControlTransferIcon = (action: string) => {
  switch (action) {
    case 'initiate':
      return <ArrowsRightLeftIcon />
    case 'cancel':
      return <XMarkIcon />
    case 'immutable':
      return <LockClosedIcon />
    case 'transfer':
    default:
      return <ArrowsRightLeftIcon />
  }
}

const getControlTransferColor = (action: string) => {
  switch (action) {
    case 'initiate':
      return 'text-blue-500'
    case 'cancel':
      return 'text-red-500'
    case 'immutable':
      return 'text-blue-500'
    case 'transfer':
    default:
      return 'text-blue-500'
  }
}
