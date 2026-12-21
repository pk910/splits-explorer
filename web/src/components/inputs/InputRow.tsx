import React from 'react'

import { InformationCircleIcon } from '@heroicons/react/20/solid'

import Tooltip from '~/components/Tooltip'
import { cn } from '~/utils/tailwind-utils'

function InputRow({
  className,
  label,
  input,
  tooltip,
  link,
}: {
  className?: string
  label: string | JSX.Element
  input: JSX.Element
  tooltip?: string
  link?: string
}): JSX.Element {
  return (
    <div
      className={cn(
        'InputRow',
        'grid items-center overflow-visible bg-gray-50 text-base md:grid-cols-5 md:text-sm dark:bg-gray-900',
        className,
      )}
    >
      <div className="col-span-2 p-3">
        <div className="flex items-center">
          {tooltip ? (
            <Tooltip
              className="relative flex items-center"
              content={
                <div className="max-w-[200px] text-center">
                  {tooltip}
                  {link && (
                    <a
                      href={link}
                      target="blank"
                      rel="noreferrer"
                      className="pl-1 underline"
                    >
                      Learn more
                    </a>
                  )}
                </div>
              }
              delay={5}
            >
              <>
                <div className="w-full text-xs font-medium md:text-sm md:font-normal">
                  {label}
                </div>
                <InformationCircleIcon className="ml-1 hidden h-3.5 w-3.5 opacity-20 transition md:flex" />
              </>
            </Tooltip>
          ) : (
            <div className="w-full text-xs font-medium md:text-sm md:font-normal">
              {label}
            </div>
          )}
        </div>
      </div>
      <div className="col-span-3">{input}</div>
    </div>
  )
}

export default InputRow
