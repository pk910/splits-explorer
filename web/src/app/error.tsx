'use client'

import React, { useEffect } from 'react'

import { CircleAlert, RefreshCwIcon } from 'lucide-react'

import Button from '~/components/ui/button'
import { captureException } from '~/utils/errors'

const ErrorPage = ({ error }: { error?: Error }): JSX.Element => {
  useEffect(() => {
    if (error) captureException(error)
  }, [error])

  return (
    <div className="mt-32 flex flex-col items-center justify-center space-y-8">
      <div>
        <CircleAlert className="h-12 w-12 dark:text-gray-300" />
      </div>
      <div className="flex flex-col items-center space-y-2">
        <div>Oops! Something went wrong.</div>
        <p>Please try refreshing the page.</p>
        <div className="inline-block">
          <Button
            variant={'secondary'}
            onClick={() => window.location.reload()}
            suffix={<RefreshCwIcon />}
          >
            Refresh page
          </Button>
        </div>
      </div>
    </div>
  )
}

export default ErrorPage
