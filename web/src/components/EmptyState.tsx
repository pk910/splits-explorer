import React from 'react'

import { cva } from 'class-variance-authority'

import { cn } from '~/utils/tailwind-utils'

const emptyStateVariants = cva('', {
  variants: {
    textSize: {
      xs: 'text-xs',
      inherit: '',
    },
  },
  defaultVariants: {
    textSize: 'inherit',
  },
})

const EmptyState = ({
  children,
  icon,
  title,
  textSize,
  fullScreen = false,
}: {
  children?: JSX.Element[] | JSX.Element | string
  icon?: JSX.Element
  title?: JSX.Element | string
  textSize?: 'xs' | 'inherit'
  fullScreen?: boolean
}) => {
  return (
    <div
      className={cn(
        'flex flex-col justify-center rounded-lg bg-gray-50 text-black dark:bg-gray-900 dark:text-white',
        fullScreen && 'h-screen w-full bg-white',
      )}
    >
      <div
        className={
          'flex w-full max-w-md flex-col items-center space-y-2 p-8 text-center md:mx-auto [&>svg]:mb-4'
        }
      >
        {icon && icon}
        {title && (
          <div className={'mb-4 text-center font-medium tracking-tight'}>
            {title}
          </div>
        )}

        <div
          className={cn(
            'space-y-4 text-center text-gray-600',
            emptyStateVariants({ textSize }),
          )}
        >
          {children}
        </div>
      </div>
    </div>
  )
}

export default EmptyState
