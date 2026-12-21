import React from 'react'

import { cn } from '~/utils/tailwind-utils'

const Skeleton = ({
  length,
  height,
  size = 'md',
  circle = false,
  customCircleSize,
  className = '',
}: {
  length?: number
  height?: number
  circle?: boolean
  size?: 'sm' | 'md' | 'lg'
  customCircleSize?: number
  className?: string
}) => {
  const sizes = {
    sm: 4,
    md: 8,
    lg: 16,
  }
  return circle ? (
    <div
      className={cn(
        `inline-block rounded-full bg-gray-200 dark:bg-gray-800 w-${sizes[size]} h-${sizes[size]}`,
        className,
      )}
      style={
        customCircleSize
          ? {
              width: `${customCircleSize}px`,
              height: `${customCircleSize}px`,
            }
          : {}
      }
    />
  ) : (
    <div
      className={cn(
        `h-${sizes[size]} w-full animate-pulse rounded bg-gray-200 dark:bg-gray-800`,
        className,
      )}
      style={{
        ...(length && { maxWidth: `${length}rem` }),
        ...(height && { height: `${height}rem` }),
      }}
    />
  )
}
export const ActivityItemSkeleton = () => {
  return (
    <div className="mb-4 flex space-x-4 py-3">
      <Skeleton circle />
      <div className="flex flex-grow justify-between text-sm">
        <div className="flex flex-grow items-center space-x-4">
          <div className="flex flex-grow flex-col space-y-1">
            <div className="inline space-x-1">
              <Skeleton size="sm" length={16} />
            </div>
            <div className="flex items-center space-x-2 text-xs text-gray-500 dark:text-gray-400">
              <Skeleton size="sm" length={3} />
              <div>•</div>
              <Skeleton size="sm" length={3} />
            </div>
          </div>
        </div>

        <Skeleton size="sm" length={4} />
      </div>
    </div>
  )
}
