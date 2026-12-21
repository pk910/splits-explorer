import React from 'react'

import Image from 'next/image'
import Blockies from 'react-blockies'
import { getAddress } from 'viem'

import AccountType from '~/components/AccountType'
import { ADDRESS_ZERO } from '~/constants/addresses'
import { IAccountType, IAddress } from '~/types'

const Avatar = ({
  image,
  address = ADDRESS_ZERO,
  accountType = 'user',
  parentEntityType,
  size = 16,
}: {
  image?: string | null
  address?: IAddress
  accountType?: IAccountType['type']
  parentEntityType?: string
  size?: number
}): JSX.Element => {
  if (image) {
    return (
      <Image
        src={image}
        alt={address}
        width={size}
        height={size}
        style={{ height: size, width: size }}
        className="max-w-none flex-shrink-0 rounded-full object-cover"
      />
    )
  }
  if (accountType !== 'user') {
    return (
      <AccountType
        type={accountType}
        parentEntityType={parentEntityType}
        size={size}
        className={`h-${size / 4} w-${size / 4}`}
      />
    )
  }

  return (
    <Blockies
      seed={getAddress(address)}
      scale={size / 8}
      className="rounded-full"
    />
  )
}

export default Avatar
