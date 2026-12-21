import React from 'react'

import { Check, ChevronRight } from 'lucide-react'

import Group from '~/components/Group'
import Link from '~/components/Link'
import Tooltip from '~/components/Tooltip'
import { Dialog, DialogTrigger } from '~/components/ui/dialog'
import { cn } from '~/utils/tailwind-utils'

interface ListItem {
  content: JSX.Element | string
  actionIcon?: JSX.Element
  onClick?: (item: ListItem) => void
  image?: JSX.Element
  meta?: JSX.Element | string
  subtitle?: JSX.Element | string
  href?: { path: string; newTab: boolean }
  isDisabled?: boolean
  isProcessing?: boolean
  isSelected?: boolean
  isSelectable?: boolean
  isCTA?: boolean
  tooltip?: string
  className?: string
  dialog?: {
    content: JSX.Element
    open?: boolean
    onOpenChange?: (state: boolean) => void
  }
}

interface ListGroupProps {
  header?: string
  items: ListItem[]
  emptyListText?: string
  className?: string
  footer?: string | JSX.Element
}

const ListContainer = ({
  allowOverflow,
  className,
  children,
}: {
  allowOverflow?: boolean
  className?: string
  children: JSX.Element[]
}) => {
  return (
    <ul
      className={cn(
        'no-scrollbar flex flex-col divide-y divide-gray-200 border border-gray-200 bg-white dark:divide-gray-700 dark:border-gray-700 dark:bg-black',
        className,
        {
          'overflow-y-scroll': !allowOverflow,
        },
      )}
    >
      {children}
    </ul>
  )
}

const ListGroup = ({
  items,
  header,
  emptyListText,
  className,
  footer,
}: ListGroupProps) => {
  return (
    <div className={cn('flex flex-col space-y-2')}>
      <Group label={header ?? ''}>
        {items.length > 0 ? (
          <ListContainer className={className}>
            {items.map((item, index) => (
              <ListItem key={index} item={item} />
            ))}
          </ListContainer>
        ) : (
          <div className="border border-dashed border-gray-200 p-3 text-center text-sm text-gray-500 dark:border-gray-700">
            {emptyListText ?? 'No items'}
          </div>
        )}
      </Group>
      {footer && (
        <div className="px-3 text-xs text-gray-500 dark:text-gray-400">
          {footer}
        </div>
      )}
    </div>
  )
}

interface ListItemProps {
  item: ListItem
}

const ListItemContent = ({
  item,
}: {
  item: Pick<ListItem, 'image' | 'content' | 'isCTA' | 'subtitle'>
}) => {
  return (
    <div className="flex items-center space-x-2.5">
      {item.image}
      <div className="space-y-0">
        <div
          className={cn('text-wrap text-left text-sm', {
            'text-primary-500': item.isCTA,
          })}
        >
          {item.content}
        </div>
        {item.subtitle && (
          <div className="-mt-1 text-[12px] text-gray-500">{item.subtitle}</div>
        )}
      </div>
    </div>
  )
}

const ListItem = ({ item }: ListItemProps) => {
  const listItem = (
    <li
      className={cn(
        'flex w-full cursor-pointer justify-between space-x-2 bg-transparent p-3 hover:bg-gray-50 md:space-x-6 dark:hover:bg-gray-900',
        item.className,
        {
          'hover:bg-inherit dark:hover:bg-inherit cursor-not-allowed':
            item.isDisabled,
          'cursor-wait bg-gray-50 dark:bg-gray-900': item.isProcessing,
          'opacity-50': item.isProcessing || item.isDisabled,
          'hover:bg-inherit dark:hover:bg-inherit cursor-default':
            item.isSelectable === false,
        },
      )}
      onClick={() => {
        if (
          item.onClick &&
          !item.isDisabled &&
          !item.isProcessing &&
          item.isSelectable !== false
        ) {
          item.onClick(item)
        }
      }}
    >
      <ListItemContent item={item} />
      <div className="flex flex-shrink-0 items-center space-x-1.5 text-gray-500">
        <div className="text-sm">{item.meta}</div>
        {item.actionIcon ? (
          item.actionIcon
        ) : item.isSelected !== undefined ? (
          item.isSelected ? (
            <Check
              className="h-4 w-4 rounded bg-blue-500 p-0.5 text-white"
              strokeWidth={3}
            />
          ) : (
            <div className="h-4 w-4 rounded border-2 border-gray-300 transition group-hover:border-black dark:border-gray-500 group-hover:dark:border-white" />
          )
        ) : item.isCTA ? undefined : (
          <ChevronRight size={16} className="flex-shrink-0" />
        )}
      </div>
    </li>
  )

  if (item.dialog && !item.isDisabled) {
    return (
      <Dialog open={item.dialog.open} onOpenChange={item.dialog.onOpenChange}>
        <DialogTrigger>{listItem}</DialogTrigger>
        {item.dialog.content}
      </Dialog>
    )
  }
  if (item.href && !item.isDisabled) {
    return (
      <Link path={item.href.path} newTab={item.href.newTab}>
        {listItem}
      </Link>
    )
  }
  if (item.tooltip) {
    return <Tooltip content={item.tooltip}>{listItem}</Tooltip>
  }
  return listItem
}

export default ListGroup
