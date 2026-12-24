'use client'

import * as React from 'react'

import * as TabsPrimitive from '@radix-ui/react-tabs'

import { cn } from '~/utils/tailwind-utils'

// Tabs that are attached to the panel they switch: the strip of tabs sits
// on the panel's top edge, and the open tab is one shape with the panel,
// with the panel's border running around both.
export const PanelTabs = <Value extends string>({
  value,
  onValueChange,
  options,
  label,
  children,
}: {
  value: Value
  onValueChange: (value: Value) => void
  options: { value: Value; display: string }[]
  // What the tabs switch, for a screen reader.
  label: string
  children: React.ReactNode
}): JSX.Element => (
  <TabsPrimitive.Root
    value={value}
    onValueChange={(next) => onValueChange(next as Value)}
  >
    <TabsPrimitive.List
      aria-label={label}
      // One pixel down, over the panel's top border.
      className="relative z-10 -mb-px flex items-end gap-1"
    >
      {options.map((option) => (
        <TabsPrimitive.Trigger
          key={option.value}
          value={option.value}
          className={cn(
            'rounded-t-xl border border-b-0 px-4 text-sm font-medium outline-none transition-colors',
            'focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500',
            'data-[state=active]:border-gray-200 data-[state=active]:bg-white data-[state=active]:py-2.5 data-[state=active]:dark:border-gray-700 data-[state=active]:dark:bg-black',
            'data-[state=inactive]:border-transparent data-[state=inactive]:bg-gray-200/50 data-[state=inactive]:py-2 data-[state=inactive]:text-gray-500 data-[state=inactive]:hover:text-black data-[state=inactive]:dark:bg-white/5 data-[state=inactive]:dark:hover:text-white',
          )}
        >
          {option.display}
        </TabsPrimitive.Trigger>
      ))}
    </TabsPrimitive.List>
    <div className="rounded-2xl rounded-tl-none border border-gray-200 bg-white p-6 shadow-md shadow-gray-400/5 dark:border-gray-700 dark:bg-black">
      {children}
    </div>
  </TabsPrimitive.Root>
)

// What one tab shows. It is there only while its tab is open.
export const PanelTab = ({
  value,
  children,
}: {
  value: string
  children: React.ReactNode
}): JSX.Element => (
  <TabsPrimitive.Content value={value} className="outline-none">
    {children}
  </TabsPrimitive.Content>
)
