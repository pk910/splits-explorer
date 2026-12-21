'use client'

import React from 'react'

import { RefreshCwIcon } from 'lucide-react'

import EmptyState from '~/components/EmptyState'
import Button from '~/components/ui/button'

export default function Custom404(): JSX.Element {
  return (
    <EmptyState fullScreen title={<div className="text-4xl">404</div>}>
      <div>Page not found. Try refreshing.</div>
      <div className="inline-block">
        <Button
          variant={'secondary'}
          onClick={() => window.location.reload()}
          suffix={<RefreshCwIcon />}
        >
          Refresh Page
        </Button>
      </div>
    </EmptyState>
  )
}
