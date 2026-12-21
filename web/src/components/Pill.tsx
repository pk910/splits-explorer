import React from 'react'

import { cva, VariantProps } from 'class-variance-authority'
const pillVariants = cva(
  'rounded-full border cursor-default border-gray-900/10 text-gray-500 dark:border-gray-700 dark:text-gray-400 inline-block',
  {
    variants: {
      variant: {
        default: '',
        sponsor:
          'bg-gradient-to-tr from-yellow-500 via-yellow-400 to-yellow-600 text-white dark:text-black font-medium border-0',
      },
      size: {
        sm: 'text-[12px] px-2 ',
        md: 'px-3',
        lg: 'text-lg px-4',
      },
    },
    defaultVariants: {
      size: 'md',
    },
  },
)

type PillProps = VariantProps<typeof pillVariants> & {
  children: JSX.Element[] | JSX.Element | string
  color?: string
  hasBorder?: boolean
}
export default function Pill({
  children,
  color = '',
  size = 'md',
  hasBorder = false,
  variant,
}: PillProps): JSX.Element {
  const colorObj = color
    ? {
        backgroundColor: `#${color}10`, // 8 digit hex color code, last 2 digits are opacity
        color: `#${color}`,
      }
    : {}
  const border = hasBorder
    ? {
        border: `1px solid #${color}80`,
      }
    : {}
  return (
    <div
      className={pillVariants({ variant, size })}
      style={{
        ...colorObj,
        ...border,
      }}
    >
      <span className="whitespace-nowrap">{children}</span>
    </div>
  )
}
