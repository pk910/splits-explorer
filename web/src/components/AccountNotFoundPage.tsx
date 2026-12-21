import React from 'react'

import { ArrowTopRightOnSquareIcon } from '@heroicons/react/20/solid'

import EmptyState from '~/components/EmptyState'
import Link from '~/components/Link'
import { CHAIN_INFO } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import { useDisplayName } from '~/hooks/useENS'
import { FINALITY_NOTE, useIndexedThrough } from '~/hooks/useSnapshot'
import {
  selectWeb3Chain,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import { IAddress } from '~/types'
import { getExplorerAddressLink } from '~/utils/addresses'

const FIND_CONTRACTS_GUIDE_URL =
  'https://github.com/0xSplits/protocol/blob/main/guides/find-your-contracts.md'

const AccountNotFoundPage = ({
  address,
}: {
  address: IAddress | undefined
}): JSX.Element => {
  const chain = useAppSelector(selectWeb3Chain)
  const explorerLink = chain && getExplorerAddressLink(address, chain)

  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const isConnectedAddress =
    address && connectedAddress && connectedAddress === address

  const displayName = useDisplayName(address, chain?.id)
  const indexed = useIndexedThrough(chain?.id)
  const network = (
    <span className="font-medium">
      {chain ? chain.name : 'current'} network
    </span>
  )
  const indexedThrough = indexed ? `, indexed through ${indexed.text}` : ''
  // An address without an object in the data store has no Splits activity
  // on the chain, as far as the chain is indexed.
  const delayNote = indexed?.frozen
    ? 'This network is not indexed any further.'
    : FINALITY_NOTE
  const guideLink = (
    <Link path={FIND_CONTRACTS_GUIDE_URL} newTab underline>
      find-your-contracts guide
    </Link>
  )

  return (
    <div className={'w-full space-y-5'}>
      {isConnectedAddress ? (
        <EmptyState
          title={
            <div className="text-xl">
              No Splits activity on {chain ? chain.name : 'this network'}
            </div>
          }
        >
          <div className="leading-normal">
            {displayName} has no protocol activity on the {network}
            {indexedThrough}. {delayNote} To find your contracts on chain,
            follow the {guideLink}.
          </div>
          <div className="inline-block">
            {chain && explorerLink && (
              <Link
                path={explorerLink}
                newTab
                className="flex items-center rounded border border-black/10 bg-black/[1%] px-3 py-1 shadow-sm transition hover:bg-black/5 focus:outline-none dark:border-white/20 dark:bg-white/[2%] dark:hover:bg-white/10"
              >
                View on {CHAIN_INFO[chain.id].explorerName}
                <ArrowTopRightOnSquareIcon className="ml-1 w-4" />
              </Link>
            )}
          </div>
        </EmptyState>
      ) : (
        <EmptyState
          title={
            <div className="text-xl">
              No Splits activity on {chain ? chain.name : 'this network'}
            </div>
          }
        >
          <div>
            This address isn&apos;t a protocol contract or user on the {network}
            {indexedThrough}. {delayNote} To look a contract up on chain, follow
            the {guideLink}.
          </div>
          <div className="my-4 inline-block">
            {chain && explorerLink && (
              <Link
                path={explorerLink}
                newTab
                className="flex items-center rounded border border-black/10 bg-black/[1%] px-3 py-1 shadow-sm transition hover:bg-black/5 focus:outline-none dark:border-white/20 dark:bg-white/[2%] dark:hover:bg-white/10"
              >
                View on {CHAIN_INFO[chain.id].explorerName}
                <ArrowTopRightOnSquareIcon className="ml-1 w-4" />
              </Link>
            )}
          </div>
        </EmptyState>
      )}
    </div>
  )
}

export default AccountNotFoundPage
