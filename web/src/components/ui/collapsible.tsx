'use client'
import React from 'react'

import * as CollapsiblePrimitive from '@radix-ui/react-collapsible'
import { ChevronDown } from 'lucide-react'

import { cn } from '~/utils/tailwind-utils'

const Collapsible = ({
  children,
  defaultOpen = false,
}: {
  children: JSX.Element[]
  defaultOpen?: boolean
}) => (
  <CollapsiblePrimitive.Root className="space-y-2" defaultOpen={defaultOpen}>
    {children}
  </CollapsiblePrimitive.Root>
)

const CollapsibleTrigger = ({
  children,
  className,
}: {
  children: JSX.Element | string
  className?: string
}) => (
  <CollapsiblePrimitive.CollapsibleTrigger
    className={cn(
      'flex items-center focus:outline-none [&>svg]:data-[state=open]:-rotate-180',
      className || 'text-xs text-gray-500',
    )}
  >
    {children}
    <ChevronDown className="ml-0.5 h-3.5 w-3.5 rotate-0 transition" />
  </CollapsiblePrimitive.CollapsibleTrigger>
)

const CollapsibleContent = CollapsiblePrimitive.CollapsibleContent

export { Collapsible, CollapsibleTrigger, CollapsibleContent }
