import React, { CSSProperties } from 'react'

import { InformationCircleIcon } from '@heroicons/react/20/solid'
import * as RadixTooltip from '@radix-ui/react-tooltip'

import { cn } from '~/utils/tailwind-utils'

export default function Tooltip({
  children,
  content,
  position = 'top',
  delay = 100,
  isDisabled = false,
  showTooltipOnContentHover = false,
  className = 'relative flex',
  style = {},
  zIndex,
  preventCloseOnClick = false,
}: {
  children: JSX.Element
  content: string | JSX.Element
  position?: 'top' | 'bottom' | 'left' | 'right'
  delay?: number
  isDisabled?: boolean
  showTooltipOnContentHover?: boolean
  className?: string
  style?: CSSProperties
  zIndex?: number
  preventCloseOnClick?: boolean
}): JSX.Element {
  return (
    <RadixTooltip.Provider
      delayDuration={delay}
      disableHoverableContent={showTooltipOnContentHover}
    >
      <RadixTooltip.Root>
        <RadixTooltip.Trigger
          asChild
          onClick={(event) => {
            // *** Warning: this prevents click behavior
            // of anything inside the tooltip.
            // use only when tooltip is nested inside of a button.
            if (preventCloseOnClick) {
              event.preventDefault()
            }
          }}
        >
          <div className={className} style={{ zIndex, ...style }}>
            {children}
          </div>
        </RadixTooltip.Trigger>
        {!isDisabled && (
          <RadixTooltip.Portal>
            <RadixTooltip.Content
              className="invisible z-40 transform rounded-lg border border-gray-200 bg-white px-3 py-2 text-xs leading-relaxed text-black shadow-md transition md:visible dark:border-gray-700 dark:bg-gray-950 dark:text-white"
              sideOffset={8}
              side={position}
              onPointerDownOutside={(event) => {
                // allows to tooltip to stay on content click, found here:
                // https://github.com/radix-ui/primitives/issues/2029
                if (preventCloseOnClick) {
                  event.preventDefault()
                }
              }}
            >
              {content}
              <div
                className={cn('absolute flex h-4 items-center justify-center', {
                  'inset-x-0 -bottom-2': position === 'top',
                  'inset-x-0 -top-2': position === 'bottom',
                  'inset-y-0 -right-1 h-full flex-col': position === 'left',
                  'inset-y-0 -left-1 h-full flex-col': position === 'right',
                })}
              >
                <div
                  className={cn(
                    'h-2 w-2 rotate-45 border-gray-200 bg-white dark:border-gray-700 dark:bg-gray-950',
                    {
                      'border-b border-r': position === 'top',
                      'border-l border-t': position === 'bottom',
                      'border-r border-t': position === 'left',
                      'border-b border-l': position === 'right',
                    },
                  )}
                />
              </div>
            </RadixTooltip.Content>
          </RadixTooltip.Portal>
        )}
      </RadixTooltip.Root>
    </RadixTooltip.Provider>
  )
}

export const InformationLinkTooltip = ({
  tooltipContent,
  linkHref,
  iconSize = '3.5',
}: {
  tooltipContent: string | JSX.Element
  linkHref: string
  iconSize?: string
}): JSX.Element => {
  return (
    <Tooltip content={tooltipContent}>
      <a href={linkHref} target="_blank" rel="noreferrer">
        <InformationCircleIcon
          className={`h-${iconSize} w-${iconSize} flex-shrink-0 opacity-30 transition hover:opacity-100`}
        />
      </a>
    </Tooltip>
  )
}
