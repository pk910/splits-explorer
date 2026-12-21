import React from 'react'

import Link from '~/components/Link'
import AccountPopover from '~/components/account-preview/AccountPopover'
import { SupportedChainId } from '~/constants/chains'
import { useDisplayName } from '~/hooks/useENS'
import { IAddress } from '~/types'
import { shortenAddress } from '~/utils/addresses'

const AddressLink = ({
  address,
  chainId,
  shouldUseDisplayName = true,
  multichain,
  shouldShortenAddress,
  linkCss,
  align = 'center',
}: {
  address: IAddress
  chainId: SupportedChainId
  shouldUseDisplayName?: boolean
  multichain?: boolean
  shouldShortenAddress?: boolean
  linkCss?: string
  align?: 'start' | 'center' | 'end'
}): JSX.Element => {
  return (
    <AccountPopover account={{ address, chainId }} align={align}>
      <Link
        path={`/accounts/${address}?chainId=${chainId}`}
        className={`hover:underline ${linkCss}`}
      >
        {multichain ? (
          <MultichainAddressDisplayName address={address} />
        ) : shouldUseDisplayName ? (
          <AddressDisplayName chainId={chainId} address={address} />
        ) : shouldShortenAddress ? (
          shortenAddress(address)
        ) : (
          address
        )}
      </Link>
    </AccountPopover>
  )
}

const MultichainAddressDisplayName = ({ address }: { address: IAddress }) => {
  const displayNameMultichain = useDisplayName(address)
  return <>{displayNameMultichain}</>
}

const AddressDisplayName = ({
  address,
  chainId,
}: {
  address: IAddress
  chainId: SupportedChainId
}) => {
  const displayName = useDisplayName(address, chainId)
  return <>{displayName}</>
}

export default AddressLink
