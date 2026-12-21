import React, { useState } from 'react'

import {
  Square2StackIcon,
  ArrowTopRightOnSquareIcon,
} from '@heroicons/react/20/solid'

import ChainLogo from '~/components/ChainLogo'
import Link from '~/components/Link'
import SplitsAvatar from '~/components/SplitsAvatar'
import Tooltip from '~/components/Tooltip'
import DepositButton from '~/components/account-detail/DepositButton'
import { CHAIN_INFO } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import { useDisplayName } from '~/hooks/useENS'
import {
  selectIsChainMismatch,
  selectWeb3Chain,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import { IAccount } from '~/types'
import { getExplorerAddressLink } from '~/utils/addresses'
import { copyToClipboard } from '~/utils/copyToClipboard'

const WalletActions = ({ account }: { account: IAccount }): JSX.Element => {
  const { address, chainId } = account

  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const isChainMismatch = useAppSelector(selectIsChainMismatch)

  return (
    <>
      <div className="flex items-center space-x-4 pl-3">
        <Tooltip
          position="bottom"
          content={
            connectedAddress
              ? isChainMismatch
                ? `Update your connected wallet to ${CHAIN_INFO[chainId].label}`
                : 'Deposit funds'
              : 'Connect wallet to deposit funds'
          }
        >
          <DepositButton address={address} type={'vest'} />
        </Tooltip>
      </div>
    </>
  )
}

const GlobalActions = ({ address }: { address: string }): JSX.Element => {
  const chain = useAppSelector(selectWeb3Chain)
  const explorerLink = chain && getExplorerAddressLink(address, chain)

  return (
    <>
      <div className="flex items-center space-x-4 pl-3">
        <Tooltip position="bottom" content="Copy address">
          <button
            onClick={() => copyToClipboard(address, 'Address copied!')}
            className="focus:outline-none"
          >
            <Square2StackIcon className="w-4 text-gray-500 transition hover:text-black dark:hover:text-white" />
          </button>
        </Tooltip>
        {chain && explorerLink && (
          <Tooltip
            position="bottom"
            content={`${CHAIN_INFO[chain.id].explorerName}`}
          >
            <Link
              path={explorerLink}
              newTab
              className="cursor-pointer text-gray-500 transition hover:text-black focus:outline-none dark:hover:text-white"
            >
              <ArrowTopRightOnSquareIcon className={'w-4'} />
            </Link>
          </Tooltip>
        )}
      </div>
    </>
  )
}

const AccountHeader = ({
  account,
  badge,
}: {
  account: IAccount
  badge?: JSX.Element
}): JSX.Element => {
  const { address } = account

  const [showFullAddress, setShowFullAddress] = useState(false)
  const shortenName = useDisplayName(account.address, account.chainId)
  const displayName = showFullAddress ? address : shortenName

  return (
    <>
      <div className="sticky top-0 z-10 w-full backdrop-blur">
        <div className="flex items-center justify-between gap-3 px-3 py-4 lg:px-6">
          <div className="flex w-full items-center space-x-2 overflow-hidden md:overflow-visible">
            <div className="flex space-x-4">
              <ChainLogo chainId={account.chainId} size="lg" withLabel />
              <div
                onMouseEnter={() => setShowFullAddress(true)}
                onMouseLeave={() => setShowFullAddress(false)}
                onClick={() => copyToClipboard(address, 'Address copied!')}
                className="cursor-pointer overflow-hidden"
              >
                <div
                  className={
                    'flex items-center space-x-2 truncate active:bg-yellow-200 dark:active:text-black'
                  }
                >
                  <SplitsAvatar
                    address={account.address}
                    chainId={account.chainId}
                    size={22}
                    className="flex-shrink-0"
                  />
                  <div className="truncate text-sm">{displayName}</div>
                </div>
              </div>
            </div>
            {badge}
            {!showFullAddress && (
              <div className="ml-3 flex flex-shrink-0 items-center space-x-3 divide-x divide-gray-200 dark:divide-gray-700">
                <div className="flex items-center space-x-2">
                  <WalletActions account={account} />
                </div>
                <GlobalActions address={address} />
              </div>
            )}
          </div>
        </div>
      </div>
    </>
  )
}

export default AccountHeader
