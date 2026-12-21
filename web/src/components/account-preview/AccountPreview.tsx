import React from 'react'

import {
  ArrowsRightLeftIcon,
  ArrowTopRightOnSquareIcon,
  EllipsisVerticalIcon,
  KeyIcon,
  Square2StackIcon,
} from '@heroicons/react/20/solid'
import { PuzzlePieceIcon } from '@heroicons/react/24/outline'
import { CirclePauseIcon } from 'lucide-react'

import AccountType from '~/components/AccountType'
import AddressLink from '~/components/AddressLink'
import DropdownMenu from '~/components/DropdownMenu'
import Pill from '~/components/Pill'
import Tooltip from '~/components/Tooltip'
import { CHAIN_INFO } from '~/constants/chains'
import { PERCENTAGE_SCALE } from '~/constants/splits'
import { useAppSelector } from '~/hooks/redux'
import { useDisplayName } from '~/hooks/useENS'
import {
  selectWeb3Chain,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import { IAccount, IAccountType, IAddress } from '~/types'
import { isAccountPaused } from '~/utils/account'
import { getExplorerAddressLink } from '~/utils/addresses'
import { copyToClipboard } from '~/utils/copyToClipboard'
import { displayPercentage, displayTimeSince } from '~/utils/display'
import { SHOW_USD_VALUES, displayUsd } from '~/utils/pricing'
import { isSplit, ownershipOf, ownershipOfLiquidSplit } from '~/utils/splits'

export const AccountName = ({
  account,
  parentAccountAddress,
}: {
  account: IAccountType
  parentAccountAddress?: IAddress
}): JSX.Element => {
  return (
    <div className="w-full flex-grow space-y-1 text-xs">
      <div className="flex items-center space-x-1.5">
        <AccountType
          type={account.type}
          parentEntityType={account.parentEntityType}
        />
        <div className={'flex w-full flex-wrap items-center space-x-1'}>
          <AddressLink address={account.address} chainId={account.chainId} />
          <PreviewTags
            parentAccountAddress={parentAccountAddress}
            account={account}
          />
        </div>
      </div>
    </div>
  )
}

export const AccountTotalEarnings = ({
  totalBalance,
  totalEarnings,
}: {
  totalBalance: number
  totalEarnings: number
}): JSX.Element => {
  if (!SHOW_USD_VALUES) return <></>

  return (
    <div className="flex items-center justify-end text-xs">
      <Tooltip
        delay={0}
        isDisabled={totalBalance == 0}
        content={
          <div className="flex items-center">
            <div className="mr-1.5 h-1.5 w-1.5 rounded-full bg-red-500" />
            <div>{displayUsd(totalBalance)} balance</div>
          </div>
        }
      >
        <div className="flex items-center">
          {totalBalance > 0 && (
            <div className="absolute -right-[6px] -top-[1px] h-[8px] w-[8px] rounded-full border border-white bg-red-500 dark:border-black" />
          )}
          <div className={`font-tabular tracking-tighter`}>
            {totalEarnings !== undefined && displayUsd(totalEarnings)}
          </div>
        </div>
      </Tooltip>
    </div>
  )
}

export const AccountLastActivity = ({
  account,
}: {
  account: IAccountType
}): JSX.Element => {
  return (
    <div className="flex items-center justify-end space-x-2 pl-1 text-right text-xs">
      <div className="truncate">{displayTimeSince(account.latestActivity)}</div>
      <AccountPreviewMenu account={account} />
    </div>
  )
}

const PreviewTags = ({
  parentAccountAddress,
  account,
}: {
  parentAccountAddress?: IAddress
  account: IAccountType
}): JSX.Element => {
  return (
    <div className="flex items-center space-x-1">
      <EarningsPercentageTag
        account={account}
        parentAccountAddress={parentAccountAddress}
      />
      <PotentialControllerTag
        account={account}
        parentAccountAddress={parentAccountAddress}
      />
      <ControllerOrOwnerTag
        account={account}
        parentAccountAddress={parentAccountAddress}
      />
      <PausedTag account={account} />
      {account.type !== 'waterfall' &&
        account.parentEntityType === 'recoup' && (
          <Tooltip content={'Piece of a Waterfall template'} delay={0}>
            <PuzzlePieceIcon className="h-3 w-3" />
          </Tooltip>
        )}
      {account.type !== 'passThroughWallet' &&
        account.parentEntityType === 'diversifier' && <DiversifierTag />}
    </div>
  )
}

const EarningsPercentageTag = ({
  parentAccountAddress,
  account,
}: {
  parentAccountAddress?: IAddress
  account: IAccountType
}): JSX.Element => {
  const displayName = useDisplayName(parentAccountAddress, account.chainId)
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const isConnectedAddress =
    connectedAddress !== undefined && parentAccountAddress === connectedAddress

  const isSplitFlag = isSplit(account)
  const parentAccountOwnershipScaled = parentAccountAddress
    ? isSplitFlag
      ? ownershipOf(parentAccountAddress, account)
      : account.type === 'liquidSplit'
        ? ownershipOfLiquidSplit(parentAccountAddress, account)
        : 0
    : 0
  const totalOwnership =
    isSplitFlag || account.type === 'liquidSplit'
      ? account.totalOwnership
      : Number(PERCENTAGE_SCALE)
  const displayOwnership = displayPercentage(
    parentAccountOwnershipScaled,
    1,
    totalOwnership,
  )
  const displayDetailedOwnership = displayPercentage(
    parentAccountOwnershipScaled,
    3,
    totalOwnership,
  )

  return parentAccountOwnershipScaled > 0 ? (
    <Tooltip
      content={`${
        isConnectedAddress
          ? `You ${isSplitFlag ? 'earn' : 'hold'}`
          : `${displayName} ${isSplitFlag ? 'earns' : 'holds'}`
      } ${displayDetailedOwnership}`}
      delay={0}
    >
      <Pill>{displayOwnership}</Pill>
    </Tooltip>
  ) : (
    <></>
  )
}

const PotentialControllerTag = ({
  parentAccountAddress,
  account,
}: {
  parentAccountAddress?: IAddress
  account: IAccountType
}): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const displayName = useDisplayName(parentAccountAddress, account.chainId)
  const isPotentialController =
    account.type === 'split' &&
    account.newPotentialController &&
    account.newPotentialController === parentAccountAddress

  return isPotentialController ? (
    <Tooltip
      content={`Control transferred to ${
        parentAccountAddress === connectedAddress ? 'you' : displayName
      }`}
      delay={0}
    >
      <ArrowsRightLeftIcon className="h-3 w-3 text-pink-500" />
    </Tooltip>
  ) : (
    <></>
  )
}

const ControllerOrOwnerTag = ({
  parentAccountAddress,
  account,
}: {
  parentAccountAddress?: IAddress
  account: IAccountType
}): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const displayName = useDisplayName(parentAccountAddress, account.chainId)

  const isSplitFlag = isSplit(account)

  const getTooltipContent = () => {
    if (isSplitFlag)
      return `${
        parentAccountAddress === connectedAddress
          ? 'You control'
          : `${displayName} controls`
      } this Split`
    else if (account.type === 'swapper')
      return `${
        parentAccountAddress === connectedAddress
          ? 'You own'
          : `${displayName} owns`
      } this Swapper`
    else if (account.type === 'passThroughWallet')
      return `${
        parentAccountAddress === connectedAddress
          ? 'You own'
          : `${displayName} owns`
      } this Diversifier`
    else throw new Error(`Unsupported type for control tag: ${account.type}`)
  }

  const isController =
    (isSplitFlag &&
      account.controller &&
      account.controller === parentAccountAddress) ||
    (account.type === 'swapper' &&
      account.owner &&
      account.owner === parentAccountAddress) ||
    (account.type === 'passThroughWallet' &&
      account.owner &&
      account.owner === parentAccountAddress)

  return isController ? (
    <Tooltip content={getTooltipContent()} delay={0}>
      <KeyIcon className="h-3 w-3 text-pink-500" />
    </Tooltip>
  ) : (
    <></>
  )
}

const PausedTag = ({ account }: { account: IAccountType }): JSX.Element => {
  const isSplitFlag = isSplit(account)

  const getTooltipContent = () => {
    if (isSplitFlag) return 'Split is paused'
    else if (account.type === 'swapper') return 'Swapper is paused'
    else if (account.type === 'passThroughWallet')
      return 'Diversifier is paused'
    else throw new Error(`Unsupported type for paused tag: ${account.type}`)
  }

  return isAccountPaused(account) ? (
    <Tooltip content={getTooltipContent()} delay={0}>
      <CirclePauseIcon className="h-3 w-3 text-red-500" />
    </Tooltip>
  ) : (
    <></>
  )
}

const DiversifierTag = (): JSX.Element => {
  return (
    <Tooltip content={`Piece of a Diversifier template`} delay={0}>
      <PuzzlePieceIcon className="h-3 w-3" />
    </Tooltip>
  )
}

const AccountPreviewMenu = ({
  account,
}: {
  account: IAccount
}): JSX.Element => {
  const { address } = account

  const chain = useAppSelector(selectWeb3Chain)

  const explorerName = chain && CHAIN_INFO[chain.id].explorerName
  const explorerAddressLink = chain && getExplorerAddressLink(address, chain)

  const menuItems = [
    {
      title: 'Copy address',
      onClick: () => copyToClipboard(account.address, 'Address copied!'),
      icon: <Square2StackIcon className="w-3.5" />,
    },
    ...(explorerAddressLink
      ? [
          {
            title: `Open ${explorerName}`,
            onClick: () => window.open(explorerAddressLink, '_blank'),
            icon: <ArrowTopRightOnSquareIcon className="w-3.5" />,
          },
        ]
      : []),
  ]

  return (
    <DropdownMenu
      buttonBody={<EllipsisVerticalIcon className="w-4" />}
      menuItems={menuItems}
      menuPosition="left"
    />
  )
}
