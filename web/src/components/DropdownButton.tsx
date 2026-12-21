import * as React from 'react'

import { ChevronUp } from 'lucide-react'

import Button, { ButtonProps } from '~/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '~/components/ui/dropdown-menu'
import { cn } from '~/utils/tailwind-utils'

export type DropdownButtonItem = {
  description: string
  title: string
  onClick: () => void
  default?: boolean
  icon?: React.ReactNode
}

type DropdownButtonProps = ButtonProps & {
  items: DropdownButtonItem[]
  title?: string
}

const DropdownButton = React.forwardRef<HTMLButtonElement, DropdownButtonProps>(
  (props, ref) => {
    return (
      <div className="flex w-full divide-x divide-gray-600">
        <Button
          ref={ref}
          fullWidth={true}
          className="!rounded-r-none"
          {...props}
        >
          {props.title ?? props.children}
        </Button>
        <DropdownMenu>
          <DropdownMenuTrigger asChild disabled={props.isDisabled}>
            <div
              className={cn(
                'flex cursor-pointer items-center rounded-r-lg bg-black dark:bg-gray-300',
                {
                  'cursor-default opacity-50': props.isDisabled,
                },
              )}
            >
              <ChevronUp className="mx-2 h-5 w-5 text-white dark:text-black" />
            </div>
          </DropdownMenuTrigger>
          <DropdownMenuContent
            side="top"
            align="end"
            className="divide-y divide-gray-200 dark:divide-gray-800"
          >
            {props.items.map((item, index) => (
              <DropdownMenuItem
                key={index}
                onClick={() => {
                  item.onClick()
                }}
              >
                <div className="flex space-x-3">
                  <div className="shrink-0">{item.icon}</div>
                  <div className="flex flex-col">
                    <div>{item.title}</div>
                    <div className="text-xs text-gray-500">
                      {item.description}
                    </div>
                  </div>
                </div>
              </DropdownMenuItem>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    )
  },
)
DropdownButton.displayName = 'DropdownButton'
export default DropdownButton
