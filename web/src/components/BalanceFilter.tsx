import React from 'react'

import {
  CurrencyDollarIcon,
  QuestionMarkCircleIcon,
} from '@heroicons/react/20/solid'

import {
  AccountEventsFilter,
  AccountEventsFilterDialog,
} from '~/components/AccountEventsFilter'
import {
  BALANCE_FILTER_UNPRICED,
  BALANCE_FILTER_ZERO,
  useBalanceFilters,
} from '~/hooks/utils'

const BALANCE_FILTERS: AccountEventsFilter[] = [
  {
    id: BALANCE_FILTER_ZERO,
    type: 'balance',
    name: 'Show $0.00 balances',
    icon: <CurrencyDollarIcon className="size-[18px] shrink-0" />,
  },
  {
    id: BALANCE_FILTER_UNPRICED,
    type: 'balance',
    name: 'Show tokens without a price',
    icon: <QuestionMarkCircleIcon className="size-[18px] shrink-0" />,
  },
]

// The control that says which balances a list of balances shows. The
// choice is one for all lists and is kept in the browser.
const BalanceFilter = (): JSX.Element => {
  const { selected, setSelected } = useBalanceFilters()
  return (
    <AccountEventsFilterDialog
      allFilters={BALANCE_FILTERS}
      selectedFilters={selected}
      setSelectedFilters={setSelected}
    />
  )
}

export default BalanceFilter
