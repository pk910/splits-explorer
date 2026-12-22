import React, { useContext } from 'react'

import { mainnet } from 'viem/chains'
import { normalize } from 'viem/ens'
import { useEnsAvatar } from 'wagmi'

import Avatar from '~/components/Avatar'
import { KnownAccountTypesContext } from '~/components/knownAccountTypes'
import { SupportedChainId } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import { hasENSDomain } from '~/hooks/useENS'
import { selectEns } from '~/store/ensSlice'
import { selectAccount, selectAccountMultichain } from '~/store/splitsSlice'
import { IAccountType, IAddress } from '~/types'

const SplitsAvatar = ({
  address,
  chainId,
  fallbackType,
  size = 16,
  ensName,
  className,
}: {
  address: IAddress
  chainId?: SupportedChainId
  fallbackType?: IAccountType['type']
  size?: number
  ensName?: string
  className?: string
}): JSX.Element => {
  const ens = useAppSelector((state) =>
    selectEns(state, address, chainId ?? mainnet.id),
  )

  const ensQuery =
    ensName && hasENSDomain(ensName)
      ? ensName
      : ens && hasENSDomain(ens)
        ? ens
        : undefined

  const ensAvatar = useEnsAvatar({
    chainId: mainnet.id,
    name: ensQuery ? normalize(ensQuery) : undefined,
  })

  const accounts = useAppSelector((state) =>
    selectAccountMultichain(state, address),
  )
  const account = useAppSelector((state) =>
    chainId ? selectAccount(state, address, chainId) : undefined,
  )
  const recordedType = useContext(KnownAccountTypesContext)[
    address.toLowerCase()
  ]
  // use the first non-null account type
  const accountType =
    recordedType ?? account?.type ?? accounts[0]?.type ?? fallbackType

  return (
    <div className={className}>
      <Avatar
        address={address}
        image={ensAvatar.data}
        accountType={accountType}
        parentEntityType={account?.parentEntityType}
        size={size}
      />
    </div>
  )
}

export default SplitsAvatar
