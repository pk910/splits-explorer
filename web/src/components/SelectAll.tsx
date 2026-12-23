import React from 'react'

import { CheckIcon, MinusIcon } from '@heroicons/react/20/solid'

import { SelectAllRow, selectAllOf } from '~/utils/selectAll'
import { cn } from '~/utils/tailwind-utils'

// The row at the head of a list of rows with a checkbox each: ticks every
// row that can be ticked, or unticks them when all are. Its box is empty,
// ticked, or dashed when only some rows are ticked. Nothing shows for a
// list with fewer than two rows to tick.
const SelectAll = ({
  rows,
  onToggle,
  isDisabled = false,
  className,
}: {
  rows: SelectAllRow[]
  // Called with the positions of the rows to change.
  onToggle: (positions: number[]) => void
  isDisabled?: boolean
  className?: string
}): JSX.Element | null => {
  const { isOffered, state, toToggle } = selectAllOf(rows)
  if (!isOffered) return null
  return (
    <button
      type="button"
      role="checkbox"
      aria-checked={state === 'all' ? true : state === 'some' ? 'mixed' : false}
      disabled={isDisabled}
      onClick={() => onToggle(toToggle)}
      className={cn(
        'group flex w-full items-center space-x-2.5 py-3 text-left text-xs transition focus:outline-none focus-visible:ring-2 md:hover:bg-gray-50 md:dark:hover:bg-white/5',
        isDisabled && 'cursor-wait opacity-40',
        className,
      )}
    >
      {state === 'none' ? (
        <div className="h-3.5 w-3.5 rounded-sm border border-gray-400 transition group-hover:border-black dark:border-gray-500 group-hover:dark:border-white" />
      ) : state === 'all' ? (
        <CheckIcon className="h-3.5 w-3.5 rounded-sm bg-black text-white dark:bg-white dark:text-black" />
      ) : (
        <MinusIcon className="h-3.5 w-3.5 rounded-sm bg-black text-white dark:bg-white dark:text-black" />
      )}
      <span>Select all</span>
    </button>
  )
}

export default SelectAll
