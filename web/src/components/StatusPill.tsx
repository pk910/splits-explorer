import React from 'react'

import { ArrowDownCircleIcon, CheckCircleIcon } from '@heroicons/react/20/solid'
import { AlertOctagonIcon } from 'lucide-react'

import Pill from '~/components/Pill'
function StatusPill({
  text = '',
  variant = 'default',
}: {
  text?: string
  variant?: 'active' | 'complete' | 'default' | 'danger'
}): JSX.Element {
  return variant === 'active' ? (
    <Pill size="sm" color={'3b82f6'} hasBorder>
      <div className="flex items-center">
        <div className="flex">
          <ArrowDownCircleIcon className="-ml-1 mr-1 h-3.5 w-3.5" />
        </div>
        {text || 'Active'}
      </div>
    </Pill>
  ) : variant === 'complete' ? (
    <Pill size="sm" color={'059669'} hasBorder>
      <div className="flex items-center">
        <div className="flex">
          <CheckCircleIcon className="-ml-1 mr-1 h-3.5 w-3.5" />
        </div>
        {text || 'Complete'}
      </div>
    </Pill>
  ) : variant === 'danger' ? (
    <Pill size="sm" color={'eb3200'} hasBorder>
      <div className="flex items-center">
        <div className="flex">
          <AlertOctagonIcon className="-ml-1 mr-1 h-3.5 w-3.5" />
        </div>
        {text || 'Cancelled'}
      </div>
    </Pill>
  ) : (
    <Pill size="sm" color={'78716c'} hasBorder>
      <div className="flex items-center">{text}</div>
    </Pill>
  )
}

export default StatusPill
