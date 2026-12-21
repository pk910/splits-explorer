import React, { useState } from 'react'

import { cva, type VariantProps } from 'class-variance-authority'
import { CopyIcon, CheckCircle2Icon } from 'lucide-react'

import Tooltip from '~/components/Tooltip'
import { copyToClipboard } from '~/utils/copyToClipboard'
import { cn } from '~/utils/tailwind-utils'

const copyableVariants = cva('', {
  variants: {
    variant: {
      default: '',
      code: 'bg-gray-100 dark:bg-gray-900 rounded px-3 py-2 font-mono w-full',
    },
    buttonClass: {
      default: 'hover:underline',
      code: 'w-full',
    },
    iconClass: {
      default: 'w-4 text-primary-500',
      code: 'w-4 text-gray-500',
    },
  },
})
const COPY_SUCCESS_TIMEOUT = 3000

const Copyable = ({
  textToCopy,
  children,
  className,
  variant = 'default',
  copySuccessMessage = 'Copied to clipboard',
}: VariantProps<typeof copyableVariants> & {
  textToCopy: string
  children?: JSX.Element | string
  className?: string
  copySuccessMessage?: string
}) => {
  const [isCopied, setIsCopied] = useState(false)

  return (
    <button
      onClick={() => {
        setIsCopied(true)
        copyToClipboard(textToCopy, copySuccessMessage)
        setTimeout(() => {
          setIsCopied(false)
        }, COPY_SUCCESS_TIMEOUT)
      }}
      className={copyableVariants({ buttonClass: variant })}
    >
      <Tooltip
        showTooltipOnContentHover
        content={isCopied ? 'Copied' : 'Click to copy'}
        preventCloseOnClick
      >
        <div
          className={cn(
            'flex items-center justify-between gap-2',
            copyableVariants({ variant }),
            className,
          )}
        >
          {children || textToCopy}
          <div>
            {isCopied ? (
              <CheckCircle2Icon className="w-4 text-green-500" />
            ) : (
              <CopyIcon className={copyableVariants({ iconClass: variant })} />
            )}
          </div>
        </div>
      </Tooltip>
    </button>
  )
}
export default Copyable
