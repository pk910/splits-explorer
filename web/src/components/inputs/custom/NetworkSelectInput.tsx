import React, { useState } from 'react'

import { ChevronDownIcon, LockClosedIcon } from '@heroicons/react/20/solid'

import ChainLogo from '~/components/ChainLogo'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '~/components/ui/dropdown-menu'
import { SupportedChainId } from '~/constants/chains'
import { getAllChainIds } from '~/utils'
import { cn } from '~/utils/tailwind-utils'

const NetworkSelectInput = ({
  className,
  selectedOption,
  emptyText,
  selectValue,
  isDisabled = false,
  allowedProdnetChainIds,
  allowedTestnetChainIds,
}: {
  className?: string
  selectedOption: SupportedChainId
  emptyText: string
  selectValue: (value: SupportedChainId) => void
  isDisabled?: boolean
  allowedProdnetChainIds?: SupportedChainId[]
  allowedTestnetChainIds?: SupportedChainId[]
}): JSX.Element => {
  const prodnetChainIds = allowedProdnetChainIds
    ? allowedProdnetChainIds
    : getAllChainIds(false)
  const testnetChainIds = allowedTestnetChainIds
    ? allowedTestnetChainIds
    : getAllChainIds(true)
  const allChainIds = [...prodnetChainIds, ...testnetChainIds]

  const validSelection = allChainIds.some(
    (chainId) => chainId === selectedOption,
  )
  const hasSelectedOption = validSelection && selectedOption

  if (!allChainIds.some((chainId) => chainId === selectedOption)) {
    throw new Error('Invalid arguments, selected not found in options')
  }
  const [open, setOpen] = useState(false)

  return (
    <DropdownMenu open={open} onOpenChange={setOpen}>
      <DropdownMenuTrigger asChild disabled={isDisabled}>
        <div
          className={cn(
            'SelectInputButton',
            'flex w-full min-w-0 cursor-pointer items-center justify-between text-left',
            className,
            {
              'bg-gray-100 dark:bg-gray-800': open,
              'cursor-not-allowed text-opacity-50': isDisabled,
              'hover:bg-gray-100 dark:hover:bg-gray-800': !isDisabled,
            },
          )}
        >
          <div className="p-3">
            {hasSelectedOption ? (
              <ChainLogo withLabel chainId={selectedOption} />
            ) : (
              emptyText
            )}
          </div>
          {isDisabled ? (
            <LockClosedIcon className="mr-3 h-3 w-3 flex-shrink-0 opacity-25" />
          ) : (
            <ChevronDownIcon
              className={`mr-1.5 h-4 w-4 flex-shrink-0 transition ${
                open ? `opacity-100` : `opacity-50 group-hover:opacity-100`
              }`}
            />
          )}
        </div>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        className={`no-scrollbar z-40 w-48 max-w-xs overflow-clip rounded-lg bg-white focus:outline-none md:w-60 md:shadow-2xl dark:bg-gray-800`}
      >
        {prodnetChainIds.map((chainId, index) => (
          <DropdownMenuItem key={index} onClick={() => selectValue(chainId)}>
            <ChainLogo withLabel chainId={chainId} />
          </DropdownMenuItem>
        ))}
        {testnetChainIds.length > 0 && (
          <DropdownMenuSub>
            <DropdownMenuSubTrigger>
              <span>Testnets</span>
            </DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              {testnetChainIds.map((chainId, index) => (
                <DropdownMenuItem
                  key={index}
                  onClick={() => selectValue(chainId)}
                >
                  <ChainLogo withLabel chainId={chainId} />
                </DropdownMenuItem>
              ))}
            </DropdownMenuSubContent>
          </DropdownMenuSub>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export default NetworkSelectInput
