import React, { useEffect, useState } from 'react'

import { FunnelIcon, XMarkIcon } from '@heroicons/react/20/solid'
import { isEqual } from 'lodash'

import ChainLogo from '~/components/ChainLogo'
import List from '~/components/List'
import Button from '~/components/ui/button'
import {
  Dialog,
  DialogTrigger,
  SplitsDialogContent,
} from '~/components/ui/dialog'
import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import { IAccountType, IAddress } from '~/types'

type FilterType = 'wallet' | 'chain' | 'accountType' | 'balance'

interface BaseFilter {
  id: string
  type: FilterType
  name: string
  icon: JSX.Element
}

export interface WalletFilter extends BaseFilter {
  type: 'wallet'
  address: IAddress
}

export interface ChainFilter extends BaseFilter {
  type: 'chain'
  chainId: SupportedChainId
}

interface AccountTypeFilter extends BaseFilter {
  type: 'accountType'
  accountType: IAccountType['type']
}

// Which balances a list of balances shows.
export interface BalanceFilter extends BaseFilter {
  type: 'balance'
}

export type AccountEventsFilter =
  WalletFilter | ChainFilter | AccountTypeFilter | BalanceFilter

export const getChainFilter = (chainId: SupportedChainId): ChainFilter => {
  return {
    id: `chain-${chainId}`,
    type: 'chain',
    chainId,
    name: CHAIN_INFO[chainId].label,
    icon: <ChainLogo chainId={chainId} />,
  }
}

export const AccountEventsFilterDialog = ({
  allFilters,
  selectedFilters,
  setSelectedFilters,
}: {
  allFilters: AccountEventsFilter[]
  selectedFilters: AccountEventsFilter['id'][]
  setSelectedFilters: (filters: AccountEventsFilter['id'][]) => void
}) => {
  const [pendingFilters, setPendingFilters] =
    useState<AccountEventsFilter['id'][]>(selectedFilters)

  const [open, setOpen] = useState(false)

  useEffect(() => {
    if (!open) {
      setPendingFilters(selectedFilters)
    }
  }, [allFilters, open, selectedFilters])

  const onSelectFilter = (e: AccountEventsFilter) => {
    setPendingFilters((pendingFilters) => {
      if (pendingFilters.includes(e.id)) {
        return pendingFilters.filter((id) => id !== e.id)
      } else {
        return [...pendingFilters, e.id]
      }
    })
  }

  const onSubmit = () => {
    setSelectedFilters(pendingFilters)
    setOpen(false)
  }

  const onClear = () => {
    setPendingFilters([])
  }

  const FILTER_TYPE_TO_HEADER: Record<string, string> = {
    wallet: 'Wallets',
    chain: 'Networks',
    accountType: 'Contract Type',
    balance: 'Balances',
  }

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger>
        <Button variant="tertiary" asChild prefix={<FunnelIcon />}>
          <div>Filter</div>
        </Button>
      </DialogTrigger>
      <SplitsDialogContent
        id="filter"
        title="Filter"
        appButton={{
          text: 'Apply',
          variant: 'appAction',
          onClick: onSubmit,
          isDisabled: isEqual(selectedFilters, pendingFilters),
        }}
        cancelButton={{
          text: 'Clear',
          isDisabled: pendingFilters.length === 0,
          onClick: onClear,
        }}
      >
        <>
          {['accountType', 'wallet', 'chain', 'balance']
            .filter((type) => allFilters.some((filter) => filter.type === type))
            .map((type) => {
              return (
                <List
                  key={type}
                  header={FILTER_TYPE_TO_HEADER[type]}
                  items={allFilters
                    .filter((filter) => filter.type === type)
                    .map((filter) => ({
                      content: filter.name,
                      image: filter.icon,
                      isSelected: pendingFilters.some((f) => f === filter.id),
                      onClick: () => onSelectFilter(filter),
                    }))}
                />
              )
            })}
        </>
      </SplitsDialogContent>
    </Dialog>
  )
}

export const AccountEventsFilterPill = ({
  filter,
  removeFilter,
}: {
  filter: AccountEventsFilter
  removeFilter: (id: AccountEventsFilter['id']) => void
}) => {
  return (
    <div className="flex flex-shrink-0 items-center space-x-1.5 rounded-lg bg-gray-100 p-2 dark:bg-gray-800">
      <div>{filter.icon}</div>
      <div className="cursor-default text-xs font-medium">{filter.name}</div>
      <XMarkIcon
        className="h-4 w-4 cursor-pointer opacity-40 transition hover:opacity-100"
        onClick={() => removeFilter(filter.id)}
      />
    </div>
  )
}
