import React, { useState, useEffect } from 'react'

import {
  ChevronDownIcon,
  ChevronRightIcon,
  Square2StackIcon,
} from '@heroicons/react/20/solid'

import AddressLink from '~/components/AddressLink'
import Label, { SponsorIcon } from '~/components/Label'
import SplitsAvatar from '~/components/SplitsAvatar'
import Tooltip from '~/components/Tooltip'
import { SupportedChainId } from '~/constants/chains'
import { PERCENTAGE_SCALE, SPONSORSHIP_THRESHOLD } from '~/constants/splits'
import { loadAccount } from '~/data'
import { useAppDispatch, useAppSelector } from '~/hooks/redux'
import useParseTokens from '~/hooks/useParseTokens'
import {
  selectAccount,
  selectWeb3ConnectedAddress,
  splitsActions,
} from '~/store/splitsSlice'
import { IAddress } from '~/types'
import { validateLiquidSplit, validateSplit } from '~/utils/account'
import { copyToClipboard } from '~/utils/copyToClipboard'
import { displayNFTCount, displayPercentage } from '~/utils/display'
import { captureException } from '~/utils/errors'
import { displayUsdTotal } from '~/utils/pricing'
import {
  sortRecipients,
  isSplitType,
  isSponsorshipAddress,
} from '~/utils/splits'

export default function RecipientPreview({
  splitId,
  chainId,
  recipientAddress,
  recipientOwnership,
  splitOwnershipOfRoot = 1,
  isController,
  hideEarnings = false,
}: {
  splitId: IAddress
  chainId: SupportedChainId
  recipientAddress: IAddress
  recipientOwnership: number
  splitOwnershipOfRoot?: number
  isController?: boolean
  hideEarnings?: boolean
}): JSX.Element {
  const { parseTokensToCurrency } = useParseTokens()
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  const split = validateSplit(
    useAppSelector((state) => selectAccount(state, splitId, chainId)),
  )
  const liquidSplit = validateLiquidSplit(
    useAppSelector((state) => selectAccount(state, splitId, chainId)),
  )
  const totalOwnership =
    split?.totalOwnership ??
    liquidSplit?.totalOwnership ??
    Number(PERCENTAGE_SCALE)

  // What the list shows about a recipient is in the contract's own data:
  // its kind and what it has earned here. A recipient that is a split is
  // read as well, for the number of its recipients and for opening it.
  const recipient = (split?.recipients ?? liquidSplit?.holders ?? []).find(
    ({ address }) => address === recipientAddress,
  )
  const isRecipientSplit = isSplitType(recipient?.type ?? undefined)
  const earned =
    (split ?? liquidSplit)?.recipientEarnings?.[recipientAddress] ?? {}

  const dispatch = useAppDispatch()
  const recipientSplit = validateSplit(
    useAppSelector((state) => selectAccount(state, recipientAddress, chainId)),
  )

  const [isExpanded, setIsExpanded] = useState<boolean>(false)

  useEffect(() => setIsExpanded(false), [recipientAddress])

  const isRecipientSplitLoaded = !!recipientSplit && !recipientSplit.isHeadOnly
  useEffect(() => {
    if (!isRecipientSplit || isRecipientSplitLoaded) return
    loadAccount(recipientAddress, chainId)
      .then((loaded) => {
        if (loaded) dispatch(splitsActions.loadAccounts([loaded]))
      })
      .catch(captureException)
  }, [
    chainId,
    dispatch,
    isRecipientSplit,
    isRecipientSplitLoaded,
    recipientAddress,
  ])

  const toggleExpanded = () => setIsExpanded(!isExpanded)

  return (
    <div className={`mt-4`}>
      <div className={`grid grid-cols-7 text-xs`}>
        <div
          className={`group col-span-4 flex flex-grow items-center space-x-2`}
        >
          <div className={`flex-0 flex self-center`}>
            {isRecipientSplit ? (
              <button
                className={`${
                  isExpanded
                    ? `text-black dark:text-white`
                    : `text-gray-400 hover:text-black dark:text-gray-500 dark:hover:text-white`
                } pr-0.5 transition focus:outline-none`}
                onClick={toggleExpanded}
              >
                {isExpanded ? (
                  <ChevronDownIcon className="h-4 w-4" />
                ) : (
                  <ChevronRightIcon className="h-4 w-4" />
                )}
              </button>
            ) : (
              <SplitsAvatar
                address={recipientAddress}
                size={20}
                fallbackType={recipient?.type ?? undefined}
              />
            )}
          </div>
          <div>
            <div className={'flex items-center space-x-1'}>
              <AddressLink address={recipientAddress} chainId={chainId} />
              {isSponsorshipAddress(recipientAddress) &&
                recipientOwnership * splitOwnershipOfRoot >
                  SPONSORSHIP_THRESHOLD && <SponsorIcon />}
              {connectedAddress === recipientAddress && <Label text="You" />}
              {isController && <Label text="Controller" />}
              {liquidSplit && liquidSplit.isFactoryGenerated && (
                <div className="text-xs text-gray-400 dark:text-gray-500">
                  {displayNFTCount(recipientOwnership)}
                </div>
              )}
              {isRecipientSplit && (
                <button
                  onClick={toggleExpanded}
                  className={
                    'flex flex-grow items-center space-x-0.5 truncate whitespace-nowrap text-xs opacity-50 focus:outline-none'
                  }
                >
                  {recipientSplit
                    ? `(${recipientSplit.memberCount ?? recipientSplit.recipients.length})`
                    : ''}
                </button>
              )}
              <Tooltip content={'Copy address'}>
                <Square2StackIcon
                  onClick={() =>
                    copyToClipboard(recipientAddress, 'Address copied')
                  }
                  className="invisible w-3.5 text-gray-300 transition hover:text-black group-hover:visible dark:text-gray-600 dark:hover:text-white"
                />
              </Tooltip>
            </div>
          </div>
        </div>
        <div
          className={`flex items-center justify-self-end ${
            recipientSplit && isExpanded && `opacity-30`
          }`}
        >
          {!hideEarnings &&
            displayUsdTotal(parseTokensToCurrency.summary(earned, chainId))}
        </div>
        <div
          className={`col-span-2 flex items-center justify-self-end ${
            recipientSplit && isExpanded && `opacity-30`
          }`}
        >
          {displayPercentage(
            recipientOwnership * splitOwnershipOfRoot,
            2,
            totalOwnership,
          )}
        </div>
      </div>
      {recipientSplit && isExpanded && (
        <div className={'ml-2'}>
          {sortRecipients(recipientSplit.recipients, connectedAddress).map(
            (r, i) => (
              <RecipientPreview
                key={i}
                chainId={chainId}
                splitId={recipientSplit.address}
                recipientAddress={r.address}
                recipientOwnership={r.ownership}
                splitOwnershipOfRoot={
                  (recipientOwnership * splitOwnershipOfRoot) / totalOwnership
                }
                hideEarnings // Not showing recursive earnings
              />
            ),
          )}
        </div>
      )}
    </div>
  )
}
