import React from 'react'

import Link from '~/components/Link'
import SplitsAvatar from '~/components/SplitsAvatar'
import { FEATURED_ACCOUNTS } from '~/constants/featured'
import { cn } from '~/utils/tailwind-utils'

// Example accounts on the home page (~/constants/featured). Each card opens
// the account here; the picture is the app's own avatar of the address.
const FeaturedAccounts = ({
  className,
}: {
  className?: string
}): JSX.Element => (
  <section className={cn('flex flex-col gap-4', className)}>
    <h2 className="text-sm font-medium text-gray-500 dark:text-gray-400">
      Featured
    </h2>
    <ul className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
      {FEATURED_ACCOUNTS.map((account) => (
        <li key={account.address}>
          <Link
            path={`/accounts/${account.address}/`}
            className="flex h-full flex-col gap-3 rounded-xl border border-gray-200 bg-white p-4 transition hover:bg-gray-50 dark:border-gray-800 dark:bg-white/5 dark:hover:bg-white/10"
          >
            <div className="flex items-center gap-3">
              <SplitsAvatar
                address={account.address}
                chainId={account.chainId}
                fallbackType={account.type}
                size={32}
                className="shrink-0"
              />
              <div className="min-w-0">
                <div className="truncate font-medium">{account.heading}</div>
                <div className="truncate text-sm text-gray-500 dark:text-gray-400">
                  {account.name}
                </div>
              </div>
            </div>
            <p className="text-sm/6 text-gray-600 dark:text-gray-300">
              {account.description}
            </p>
          </Link>
        </li>
      ))}
    </ul>
  </section>
)

export default FeaturedAccounts
