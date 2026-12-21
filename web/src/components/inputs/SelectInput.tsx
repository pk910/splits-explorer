import React, { Fragment } from 'react'

import { Listbox, Transition } from '@headlessui/react'
import { ChevronDownIcon, LockClosedIcon } from '@heroicons/react/20/solid'
import { Check } from 'lucide-react'

import { cn } from '~/utils/tailwind-utils'

type SelectOption<ValueType> = {
  value: ValueType
  display: (active: boolean) => JSX.Element
  disabled?: boolean
}

const SelectInput = <ValueType,>({
  className,
  selectedOption,
  options,
  emptyText,
  selectValue,
  hideSelectedValue = false,
  isDisabled = false,
}: {
  className?: string
  top?: number
  selectedOption: ValueType
  options: SelectOption<ValueType>[]
  emptyText: string
  selectValue: (value: ValueType) => void
  hideSelectedValue?: boolean
  isDisabled?: boolean
}): JSX.Element => {
  const validSelection =
    options.filter((option) => option.value === selectedOption).length > 0
  const hasSelectedOption =
    validSelection && (selectedOption || selectedOption === 0)
  const selectedDisplay = hasSelectedOption
    ? getSelectedDisplay(selectedOption, options)
    : undefined

  return (
    <Listbox
      value={selectedOption}
      disabled={isDisabled}
      onChange={selectValue}
    >
      {({ open }) => {
        return (
          <div className={`relative transition`}>
            <Listbox.Button
              className={cn(
                'SelectInputButton',
                'group flex w-full items-center justify-between transition',
                className,
                {
                  'bg-gray-100 dark:bg-gray-800': open,
                  'bg-gray-50 dark:bg-gray-900': !open,
                  'cursor-not-allowed text-opacity-50': isDisabled,
                  'hover:bg-gray-100 dark:hover:bg-gray-800': !isDisabled,
                },
              )}
            >
              <div className="w-full min-w-0 p-3 text-left">
                {hasSelectedOption ? selectedDisplay : emptyText}
              </div>
              {isDisabled ? (
                <LockClosedIcon className="mr-3 h-3 w-3 flex-shrink-0 opacity-25" />
              ) : (
                <ChevronDownIcon
                  className={cn('mr-3 h-4 w-4 flex-shrink-0 transition', {
                    'opacity-100': open,
                    'opacity-50 group-hover:opacity-100': !open,
                  })}
                />
              )}
            </Listbox.Button>
            <Transition
              show={open}
              as={Fragment}
              enter="transform duration-100 transition"
              enterFrom="opacity-50 -translate-y-0.5"
              enterTo="opacity-100"
              leave="transform duration-100 transition"
              leaveFrom="opacity-100 translate-y-0 "
              leaveTo="opacity-25 -translate-y-1"
            >
              <Listbox.Options
                className={cn(
                  'no-scrollbar absolute z-40 mt-0 w-full overflow-clip rounded-lg bg-white shadow-lg focus:outline-none md:shadow-2xl dark:bg-gray-800',
                )}
              >
                {options
                  .filter((option) => {
                    if (!hideSelectedValue) return true
                    return option.value !== selectedOption
                  })
                  .map((option, index) => (
                    <Listbox.Option
                      key={index}
                      value={option.value}
                      disabled={option.disabled}
                    >
                      {({ active }) => {
                        return (
                          <div
                            key={index}
                            className={cn(
                              'flex w-full cursor-pointer items-center justify-between space-x-2 p-3 focus:outline-none',
                              { 'bg-primary-500 text-white': active },
                            )}
                          >
                            <div className="flex-grow">
                              {option.display(active)}
                            </div>

                            <Check
                              className={cn('h-4', {
                                visible: selectedOption === option.value,
                                invisible: selectedOption !== option.value,
                              })}
                            />
                          </div>
                        )
                      }}
                    </Listbox.Option>
                  ))}
              </Listbox.Options>
            </Transition>
          </div>
        )
      }}
    </Listbox>
  )
}

const getSelectedDisplay = <ValueType,>(
  selected: ValueType,
  options: SelectOption<ValueType>[],
) => {
  const selectedOption = options.filter((option) => option.value === selected)
  if (selectedOption.length !== 1)
    throw new Error('Invalid arguments, selected not found in options')

  return selectedOption[0].display(false)
}

export default SelectInput
