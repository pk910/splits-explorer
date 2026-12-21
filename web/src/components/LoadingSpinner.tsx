import React from 'react'

import { cva, VariantProps } from 'class-variance-authority'
const spinnerVariants = cva('animate-spin rounded-full border-2 border-solid', {
  variants: {
    variant: {
      black: 'border-black dark:border-white',
      default: 'border-gray-500 dark:border-gray-400',
      white: 'border-white dark:border-black',
    },
    size: {
      sm: 'h-2.5 w-2.5',
      md: 'h-3 w-3',
      lg: 'h-3.5 w-3.5',
      xl: 'h-4 w-4',
    },
  },
  defaultVariants: {
    size: 'xl',
    variant: 'default',
  },
})
const LoadingSpinner = ({
  size,
  variant,
}: VariantProps<typeof spinnerVariants>): JSX.Element => {
  return (
    <div>
      <div
        style={{ borderTopColor: 'transparent' }}
        className={spinnerVariants({ size, variant })}
      />
    </div>
  )
}

export default LoadingSpinner
