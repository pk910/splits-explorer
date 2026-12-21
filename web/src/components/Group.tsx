import React from 'react'

import { MinusIcon } from 'lucide-react'

import Button, { ButtonProps } from '~/components/ui/button'
import styles from '~/styles/components/Group.module.scss'
import { cn } from '~/utils/tailwind-utils'

const Group = ({
  children,
  secondaryDisplay,
  label,
}: {
  children?: JSX.Element[] | JSX.Element
  secondaryDisplay?: JSX.Element
  label?: string
}) => {
  return (
    <div>
      {label && (
        <div className="flex justify-between">
          <div className="mb-2 text-sm">{label}</div>
          <div>{secondaryDisplay}</div>
        </div>
      )}
      <div className={cn('flex-grow', styles.wrap)}>{children}</div>
    </div>
  )
}

export const GroupButton = (props: ButtonProps) => {
  return (
    <Button
      type="button"
      variant="newAppAction"
      className="rounded-none"
      alignLeft
      {...props}
    >
      {props.children}
    </Button>
  )
}
export const GroupHeader = ({
  children,
  isRemovable = true,
  buttonProps,
}: {
  children: JSX.Element | string
  isRemovable?: boolean
  buttonProps?: ButtonProps
}) => {
  return (
    <div className="flex items-center justify-between rounded-t-xl bg-gray-100 p-3 pr-4 text-sm dark:bg-gray-800">
      <div className="font-medium">{children}</div>
      {isRemovable && (
        <Button type="button" circle size="xs" variant="gray" {...buttonProps}>
          <MinusIcon />
        </Button>
      )}
    </div>
  )
}

export default Group
