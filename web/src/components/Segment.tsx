import React from 'react'

import { QuestionMarkCircleIcon } from '@heroicons/react/20/solid'

import Card from '~/components/Card'
import Tooltip from '~/components/Tooltip'

interface ISegment {
  title?: string | JSX.Element
  count?: string | JSX.Element | false
  titleButton?: JSX.Element
  body: JSX.Element
  tooltip?: string | JSX.Element
  showTooltipOnContentHover?: boolean
}

export const ChildSegment = (segment: ISegment): JSX.Element => {
  return (
    <div className="text-sm">
      <div className="mb-2 flex items-center justify-between space-x-1.5">
        {segment.title && (
          <div className="flex items-center space-x-1">
            {<div className="font-medium">{segment.title}</div>}
            {segment.tooltip && (
              <Tooltip
                content={segment.tooltip}
                delay={0}
                showTooltipOnContentHover={segment.showTooltipOnContentHover}
              >
                <QuestionMarkCircleIcon className="h-4 w-4 text-gray-300 dark:text-gray-600" />
              </Tooltip>
            )}
          </div>
        )}
        {segment.titleButton && <div>{segment.titleButton}</div>}
      </div>
      <div>{segment.body}</div>
      {segment.count && (
        <div className="flex items-center justify-between border-t border-gray-300 pt-2 dark:border-gray-600">
          <div>Total {segment.title}</div>
          <div>{segment.count}</div>
        </div>
      )}
    </div>
  )
}

export const BasicSegment = (segment: ISegment): JSX.Element => {
  return (
    <div className="w-full space-y-2">
      <div className="flex items-center space-x-2 text-sm">
        {segment.title && <div className="font-medium">{segment.title}</div>}
        {segment.titleButton && <div>{segment.titleButton}</div>}
        <div className="text-gray-400">{segment.count}</div>
      </div>
      <div>{segment.body}</div>
    </div>
  )
}

export const SecondarySegment = (segment: ISegment): JSX.Element => {
  return (
    <div className="space-y-6 rounded-3xl bg-white p-6 dark:bg-black">
      {segment.title && (
        <div className="flex items-center justify-between">
          <div className="flex w-full items-center justify-between space-x-2">
            {segment.title && (
              <div className="font-medium">{segment.title}</div>
            )}
            {segment.tooltip && (
              <Tooltip content={segment.tooltip} delay={0}>
                <QuestionMarkCircleIcon className="h-4 w-4 text-gray-300 dark:text-gray-600" />
              </Tooltip>
            )}
            {segment.titleButton && <div>{segment.titleButton}</div>}
          </div>
          <div className="text-gray-500">{segment.count}</div>
        </div>
      )}
      <div>{segment.body}</div>
    </div>
  )
}

const Segment = (segment: ISegment): JSX.Element => {
  return (
    <Card>
      <>
        <div className="flex items-center space-x-3">
          {segment.title && <div className="font-medium">{segment.title}</div>}
          {segment.titleButton && <div>{segment.titleButton}</div>}
        </div>
        {segment.count && <div>{segment.count}</div>}
        <div>{segment.body}</div>
      </>
    </Card>
  )
}

export default Segment
