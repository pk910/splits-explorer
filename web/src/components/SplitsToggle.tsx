import React, { ElementType } from 'react'

import { Switch } from '@headlessui/react'

import { cn } from '~/utils/tailwind-utils'

const SplitsToggle = ({
  isEnabled,
  setValue,
  disabled = false,
  wrapperComponent = 'button',
  size = 'base',
}: {
  isEnabled: boolean
  setValue: (enabled: boolean) => void
  disabled?: boolean
  wrapperComponent?: ElementType
  size?: 'sm' | 'base'
}): JSX.Element => {
  return (
    <Switch
      checked={isEnabled}
      onChange={setValue}
      as={wrapperComponent}
      className={cn(
        `relative inline-flex w-7 flex-shrink-0 cursor-pointer items-center rounded-full ring-2`,
        {
          'w-5': size == 'sm',
          'pointer-events-none': disabled,
          'bg-sky-500 ring-sky-500': isEnabled,
          'bg-gray-400/60 ring-gray-400/60 dark:bg-white/20 dark:ring-white/20':
            !isEnabled,
        },
      )}
    >
      <span
        className={cn(
          `inline-block h-3.5 w-3.5 transform rounded-full bg-white shadow transition`,
          {
            'h-2.5 w-2.5': size == 'sm',
            'translate-x-full': isEnabled,
            'translate-x-0': !isEnabled,
          },
        )}
      />
    </Switch>
  )
}

export default SplitsToggle
