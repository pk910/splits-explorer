import React, { useContext, useEffect, useRef, useState } from 'react'

import {
  ArrowTopRightOnSquareIcon,
  ChevronDownIcon,
  ChevronUpIcon,
  LinkIcon,
} from '@heroicons/react/20/solid'

import AddressLink from '~/components/AddressLink'
import Link from '~/components/Link'
import LoadingSpinner from '~/components/LoadingSpinner'
import SplitsAvatar from '~/components/SplitsAvatar'
import Tooltip from '~/components/Tooltip'
import { ActivityDetailContext } from '~/components/account-detail/account-history/detail'
import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import useParseTokens from '~/hooks/useParseTokens'
import { useTokenMetadata } from '~/hooks/useTokens'
import { selectWeb3Chain } from '~/store/splitsSlice'
import { IAddress } from '~/types'
import { getExplorerTransactionLink } from '~/utils/addresses'
import { copyToClipboard } from '~/utils/copyToClipboard'
import { displayBigNumber, displayTimeSince } from '~/utils/display'
import { displayUsdSuffix } from '~/utils/pricing'

export const HistoryEventDistributionSubrow = ({
  address,
  chainId,
  token,
  amount,
  isDistributor,
}: {
  address: IAddress
  chainId: SupportedChainId
  token: string
  amount: bigint
  isDistributor: boolean
}): JSX.Element => {
  const tokenMetadata = useTokenMetadata(token)
  const displayAmount = displayBigNumber({
    amount,
    tokenDecimals: tokenMetadata?.decimals,
  })
  const { parseTokenToCurrency } = useParseTokens()

  return (
    <HistoryRowSubItem
      icon={<SplitsAvatar size={16} address={address} />}
      text={
        <div>
          <AddressLink
            address={address}
            chainId={chainId}
            shouldUseDisplayName={true}
          />
          <span>{`${
            isDistributor ? ' (distributor) earned' : ' received'
          } ${displayAmount} ${tokenMetadata?.symbol}${displayUsdSuffix(
            parseTokenToCurrency(token, amount, chainId),
          )}`}</span>
        </div>
      }
    />
  )
}

export const HistoryRowItem = ({
  icon,
  color,
  text,
  transactionId,
  timestamp,
  subrows,
}: {
  icon: JSX.Element
  color: string
  text: string | JSX.Element
  transactionId: string
  timestamp: number
  subrows?: JSX.Element
}): JSX.Element => {
  const chain = useAppSelector(selectWeb3Chain)
  const [subrowsOpen, setSubrowsOpen] = useState(false)
  const explorerLink = chain && getExplorerTransactionLink(transactionId, chain)
  const myRef = useRef<HTMLDivElement>(null)
  const { onOpen, isLoading } = useContext(ActivityDetailContext)

  useEffect(() => {
    if (subrowsOpen) onOpen()
  }, [subrowsOpen, onOpen])

  useEffect(() => {
    if (
      window.location.hash.slice(1).toLowerCase() ===
      transactionId.toLowerCase()
    ) {
      setSubrowsOpen(true)
      myRef.current?.scrollIntoView({ behavior: 'smooth', block: 'center' })
      myRef.current?.focus()
    }
  }, [transactionId])

  return (
    <>
      <div
        ref={myRef}
        id={transactionId}
        className={'group mb-1 flex items-center space-x-3'}
      >
        <div className={'flex items-center space-x-2'}>
          <div className={`flex h-3.5 w-3.5 ${color}`}>{icon}</div>
          <a
            href={explorerLink}
            target="_blank"
            rel="noreferrer"
            className="text-xs hover:underline"
          >
            {text}
          </a>
        </div>
        <div
          onClick={() => setSubrowsOpen(!subrowsOpen)}
          className={`flex cursor-default text-gray-400 hover:text-black dark:text-gray-500 dark:hover:text-white`}
        >
          {displayTimeSince(timestamp)}
          {subrowsOpen ? (
            <ChevronUpIcon className="ml-0.5 h-4 w-4" />
          ) : (
            <ChevronDownIcon className="ml-0.5 h-4 w-4" />
          )}
        </div>
        <div
          className={`cursor-default hover:underline ${
            subrowsOpen ? `inline-block` : `hidden group-hover:inline-block`
          }`}
          onClick={(e) => {
            history.pushState({}, '', `#${transactionId}`)
            copyToClipboard(window.location.href, 'Transaction URL copied')
            e.preventDefault()
          }}
        >
          <Tooltip content={'Copy transaction URL'}>
            <LinkIcon className="h-4 w-4 text-gray-400 hover:text-black dark:text-gray-500 dark:hover:text-white" />
          </Tooltip>
        </div>
        {chain && explorerLink && (
          <div
            className={`cursor-default hover:underline ${
              subrowsOpen ? `inline-block` : `hidden group-hover:inline-block`
            }`}
          >
            <Tooltip content={`${CHAIN_INFO[chain.id].explorerName}`}>
              <Link
                path={explorerLink}
                newTab
                className="cursor-pointer text-gray-400 transition hover:text-black focus:outline-none dark:text-gray-500 dark:hover:text-white"
              >
                <ArrowTopRightOnSquareIcon className={'h-4 w-4'} />
              </Link>
            </Tooltip>
          </div>
        )}
      </div>
      {subrowsOpen && subrows && (
        <div className={'mt-2 w-full space-y-2 pl-5'}>
          {isLoading ? <LoadingSpinner size="md" /> : subrows}
        </div>
      )}
    </>
  )
}

export const HistoryRowSubItem = ({
  icon,
  text,
}: {
  icon?: JSX.Element
  text: string | JSX.Element
}): JSX.Element => {
  return (
    <div className={'flex space-x-1 pl-1 text-gray-600 dark:text-gray-400'}>
      {icon && <div className={'h-4 w-4'}>{icon}</div>}
      <div>{text}</div>
    </div>
  )
}
