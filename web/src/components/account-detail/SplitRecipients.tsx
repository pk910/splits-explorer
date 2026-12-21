import React, { useCallback, useState } from 'react'

import {
  ArrowDownTrayIcon,
  DocumentDuplicateIcon,
} from '@heroicons/react/20/solid'
import { CSVLink } from 'react-csv'

import Link from '~/components/Link'
import RecipientPreview from '~/components/RecipientPreview'
import { BasicSegment } from '~/components/Segment'
import Button from '~/components/ui/button'
import { ADDRESS_ZERO } from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import { DEFAULT_LIST_DISPLAY_LENGTH } from '~/constants/display'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import {
  fetchAllMembers,
  selectAccount,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import { IAddress, IHolder, IRecipient } from '~/types'
import {
  validateLiquidSplit,
  validateSplit,
  validateVesting,
} from '~/utils/account'
import { sortRecipients, getSplitRouterParams } from '~/utils/splits'

const SplitRecipients = ({
  id,
  chainId,
  recipients,
  displayMenu,
}: {
  id: IAddress
  chainId: SupportedChainId
  recipients: IRecipient[] | IHolder[]
  displayMenu: boolean
}): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const [displayAllRecipients, setDisplayAllRecipients] = useState(false)

  const account = useAppSelector((state) => selectAccount(state, id, chainId))

  const split = validateSplit(account)
  const liquidSplit = validateLiquidSplit(account)
  const vesting = validateVesting(account)

  // The contract's file holds its largest recipients. The rest is loaded
  // when the visitor asks for all of them.
  const dispatch = useAppDispatch()
  const members = (split ?? liquidSplit)?.lists?.members
  const isComplete = members?.complete ?? true
  const memberCount = members?.count ?? recipients.length
  const [isLoadingAll, setIsLoadingAll] = useState(false)
  const showAll = useCallback(async () => {
    if (!isComplete) {
      setIsLoadingAll(true)
      await dispatch(fetchAllMembers({ address: id, chainId }))
      setIsLoadingAll(false)
    }
    setDisplayAllRecipients(true)
  }, [chainId, dispatch, id, isComplete])

  const sortedRecipients = sortRecipients(recipients, connectedAddress)
  const displayRecipients = displayAllRecipients
    ? sortedRecipients
    : sortedRecipients.slice(0, DEFAULT_LIST_DISPLAY_LENGTH)

  const controller = split
    ? split.controller !== ADDRESS_ZERO
      ? split.controller
      : undefined
    : undefined

  return (
    <BasicSegment
      body={
        <div className="space-y-4">
          <div className="grid grid-cols-7 text-xs text-gray-400 dark:text-gray-500">
            <div className="col-span-4">
              {liquidSplit ? 'Holders' : 'Recipients'}{' '}
              {memberCount > 1 && `(${memberCount.toLocaleString()})`}
            </div>
            <div className="justify-self-end">{!vesting && 'Earned'}</div>
            <div className="col-span-2 justify-self-end">Share</div>
          </div>
          {displayRecipients.map((r, i) => {
            return (
              <RecipientPreview
                key={i}
                splitId={id}
                chainId={chainId}
                recipientAddress={r.address}
                recipientOwnership={r.ownership}
                isController={r.address === controller}
                hideEarnings={!!vesting}
              />
            )
          })}
          {(!isComplete ||
            (!displayAllRecipients &&
              sortedRecipients.length > DEFAULT_LIST_DISPLAY_LENGTH)) && (
            <Button
              variant={'secondary'}
              isLoading={isLoadingAll}
              onClick={showAll}
            >
              Show all recipients
            </Button>
          )}
          {/* Duplicating and exporting need every recipient. */}
          {displayMenu && isComplete && (
            <div>
              <SplitRecipientsMenu
                id={id}
                chainId={chainId}
                sortedRecipients={sortedRecipients}
              />
            </div>
          )}
        </div>
      }
    />
  )
}

const SplitRecipientsMenu = ({
  id,
  chainId,
  sortedRecipients,
}: {
  id: IAddress
  chainId: SupportedChainId
  sortedRecipients: IRecipient[] | IHolder[]
}): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  const split = validateSplit(
    useAppSelector((state) => selectAccount(state, id, chainId)),
  )
  const liquidSplit = validateLiquidSplit(
    useAppSelector((state) => selectAccount(state, id, chainId)),
  )
  const displaySplit = split || liquidSplit

  const csvData = sortedRecipients.map((recipient) => {
    const ownershipPercent =
      (100 * recipient.ownership) / displaySplit!.totalOwnership
    return [recipient.address, ownershipPercent]
  })

  return (
    <div className="flex items-center space-x-6 pt-2">
      {displaySplit && (
        <Link
          path={`/new/split?${getSplitRouterParams(
            displaySplit,
            connectedAddress,
          )}`}
          className="flex items-center justify-center whitespace-nowrap text-xs text-gray-500 transition hover:text-black focus:outline-none dark:hover:text-white"
        >
          <DocumentDuplicateIcon className="mr-1 h-3.5 w-3.5" />
          Duplicate Split
        </Link>
      )}
      <CSVLink
        data={csvData}
        filename={`0xSplits--recipient-export--${id}--network_${chainId}.csv`}
        target={'_blank'}
        className="flex items-center justify-center whitespace-nowrap text-xs text-gray-500 transition hover:text-black focus:outline-none dark:hover:text-white"
      >
        <ArrowDownTrayIcon className="mr-1 h-3.5 w-3.5" />
        Download CSV
      </CSVLink>
    </div>
  )
}

export default SplitRecipients
