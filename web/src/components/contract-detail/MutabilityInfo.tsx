import React from 'react'

import { LucideUnlock, LockIcon } from 'lucide-react'

import AddressLink from '~/components/AddressLink'
import styles from '~/styles/components/contract-detail/MutabilityInfo.module.scss'
import { ISplit } from '~/types'
import { isMutable } from '~/utils/splits'
import { cn } from '~/utils/tailwind-utils'

const MutabilityInfo = ({ split }: { split: ISplit }) => {
  return isMutable(split) ? (
    <div className={cn('text-s', styles['mutability-warning'])}>
      <div
        className={styles['mutability-icon-wrap']}
        // style={{ transform: 'rotateY(180deg)' }}
      >
        <LucideUnlock />
      </div>
      <div>
        <strong>Mutable Split:</strong> Percentages and recipients can be
        changed by&nbsp;
        <AddressLink
          chainId={split.chainId}
          address={split.controller}
          shouldShortenAddress
        />
      </div>
    </div>
  ) : (
    <div className={cn('text-s', styles['mutability-warning'])}>
      <div className={styles['mutability-icon-wrap']}>
        <LockIcon />
      </div>
      <div>
        <strong>Immutable Split:</strong> Percentages and recipients can never
        be&nbsp;changed.
      </div>
    </div>
  )
}

export default MutabilityInfo
