import React from 'react'

import {
  ArrowRightLeft,
  ArrowRightToLine,
  Boxes,
  Clock,
  CornerDownRight,
  Split,
  Ticket,
  User,
} from 'lucide-react'

import Tooltip from '~/components/Tooltip'
import { IAccountType } from '~/types'
import { isSplitType } from '~/utils/splits'
import { cn } from '~/utils/tailwind-utils'

const Icon = ({
  type,
  parentEntityType,
  size,
}: {
  type: IAccountType['type']
  parentEntityType?: string
  size: number
}): JSX.Element => {
  switch (type) {
    case 'user':
      return <User width={size} height={size} />
    case 'split':
    case 'splitV2':
    case 'splitV2o1':
    case 'splitV2o2':
      return <Split className="rotate-90" width={size} height={size} />
    case 'waterfall':
      return <CornerDownRight width={size} height={size} />
    case 'swapper':
      return <ArrowRightLeft width={size} height={size} />
    case 'liquidSplit':
      return <Ticket width={size} height={size} />
    case 'vesting':
      return <Clock width={size} height={size} />
    case 'passThroughWallet': {
      if (
        parentEntityType === 'diversifier' ||
        parentEntityType === undefined
      ) {
        return <Boxes width={size} height={size} />
      } else {
        return <ArrowRightToLine width={size} height={size} />
      }
    }
  }
}

const AccountType = ({
  type,
  parentEntityType,
  size = 14,
  tooltip = false,
  className,
}: {
  type: IAccountType['type'] | undefined
  parentEntityType?: string
  size?: number
  className?: string
  tooltip?: boolean
}): JSX.Element => {
  const label = {
    user: 'User/external account',
    split: 'Split contract',
    splitV2: 'Split contract',
    splitV2o1: 'Split contract',
    splitV2o2: 'Split contract',
    waterfall: 'Waterfall contract',
    swapper: 'Swapper contract',
    liquidSplit: 'Liquid Split contract',
    passThroughWallet: 'Diversifier contract',
    vesting: 'Vesting contract',
  }

  const component = (
    <div className={className}>
      <div
        className={cn(
          'flex items-center justify-center rounded p-0.5 text-white',
          {
            'bg-gray-100 text-gray-500 dark:bg-gray-800': type === 'user',
            'bg-green-100 text-green-500 dark:bg-green-800': isSplitType(type),
            'bg-blue-100 text-blue-500 dark:bg-blue-800': type === 'waterfall',
            'bg-pink-100 text-pink-500 dark:bg-pink-800': type === 'swapper',
            'bg-teal-100 text-teal-500 dark:bg-teal-800':
              type === 'liquidSplit',
            'bg-purple-100 text-purple-500 dark:bg-purple-800':
              type === 'passThroughWallet' &&
              (parentEntityType === 'diversifier' ||
                parentEntityType === undefined),
            'bg-orange-100 text-orange-500 dark:bg-orange-800':
              type === 'passThroughWallet' && parentEntityType === null,
            'bg-yellow-100 text-yellow-500 dark:bg-yellow-800':
              type === 'vesting',
            'animate-pulse bg-gradient-to-tr from-gray-100 to-gray-200 dark:from-gray-800 dark:to-gray-900':
              type === undefined,
          },
        )}
      >
        {type && (
          <Icon type={type} parentEntityType={parentEntityType} size={size} />
        )}
      </div>
    </div>
  )

  if (tooltip) {
    return (
      <Tooltip content={(type && label[type]) ?? 'External account'}>
        {component}
      </Tooltip>
    )
  }

  return component
}

export default AccountType
