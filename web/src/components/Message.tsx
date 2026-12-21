import React from 'react'

import {
  ExclamationCircleIcon,
  InformationCircleIcon,
} from '@heroicons/react/20/solid'
import { VariantProps, cva } from 'class-variance-authority'
import { CheckCircle2Icon } from 'lucide-react'

import { cn } from '~/utils/tailwind-utils'

const messageVariants = cva(
  'w-full text-sm rounded-lg border-none p-3 flex space-x-2 items-start',
  {
    variants: {
      variant: {
        info: 'bg-blue-50 dark:bg-blue-950 text-blue-600 dark:text-blue-300',
        warning:
          'bg-yellow-50 dark:bg-yellow-950 text-yellow-600 dark:text-yellow-400',
        success:
          'bg-green-50 dark:bg-green-950 text-green-600 dark:text-green-300',
        danger: 'bg-red-50 dark:bg-red-950 text-red-600 dark:text-red-300',
      },
    },
    defaultVariants: {
      variant: 'info',
    },
  },
)

interface IMessageProps extends VariantProps<typeof messageVariants> {
  title?: string
  children?: JSX.Element | string
  text?: string
  className?: string
  icon?: JSX.Element
  action?: JSX.Element[] | JSX.Element
  meta?: JSX.Element[] | JSX.Element | string
}

const Message = ({
  children,
  icon,
  variant,
  text,
  className,
  action,
  meta,
}: IMessageProps): JSX.Element => {
  return (
    <div
      className={cn(
        'flex justify-between',
        messageVariants({ variant }),
        className,
      )}
    >
      <div className="items-center space-x-2 pt-0.5 [&>svg]:h-4 [&>svg]:w-4">
        {icon ? (
          icon
        ) : variant === 'info' ? (
          <InformationCircleIcon />
        ) : variant === 'warning' ? (
          <InformationCircleIcon />
        ) : variant === 'success' ? (
          <CheckCircle2Icon />
        ) : variant === 'danger' ? (
          <ExclamationCircleIcon />
        ) : null}
      </div>
      {<div className="w-full min-w-0">{text ?? children}</div>}
      {meta && <div className="whitespace-nowrap text-xs">{meta}</div>}
      {action && <div className="flex items-center space-x-3">{action}</div>}
    </div>
  )
}

export default Message
