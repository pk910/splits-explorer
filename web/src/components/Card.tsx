import React from 'react'

import { cn } from '~/utils/tailwind-utils'

const Card = ({
  children,
  grow = true,
}: {
  children: JSX.Element | JSX.Element[]
  grow?: boolean
}) => {
  return (
    <div
      className={cn(
        'flex-shrink space-y-6 rounded-2xl border border-gray-200 bg-white p-6 shadow-md shadow-gray-400/5 dark:border-gray-700 dark:bg-black',
        {
          'flex-grow': grow,
        },
      )}
    >
      {children}
    </div>
  )
}

export default Card
