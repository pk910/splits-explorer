import React from 'react'

import Link from '~/components/Link'
import SplitsAvatar from '~/components/SplitsAvatar'
import { FEATURED_ACCOUNTS } from '~/constants/featured'
import { cn } from '~/utils/tailwind-utils'

// "Ways to use the protocol" on the Explore page: a row of example accounts
// (~/constants/featured). Each card opens the account here; the picture is
// the app's own avatar of the address.
const FeaturedAccounts = ({
  className,
}: {
  className?: string
}): JSX.Element => (
  <section className={cn('flex flex-col gap-6', className)}>
    <h1 className="text-xl font-medium lg:text-3xl">
      Ways to use the protocol
    </h1>
    <ul className="flex gap-4 overflow-x-auto pb-2 [scrollbar-width:none]">
      {FEATURED_ACCOUNTS.map((account) => (
        <li key={account.address} className="w-72 shrink-0 lg:w-80">
          <Link
            path={`/accounts/${account.address}/`}
            className="flex h-full gap-4 rounded-xl border border-gray-200 bg-white p-5 transition hover:bg-gray-50 dark:border-gray-800 dark:bg-white/5 dark:hover:bg-white/10"
          >
            <SplitsAvatar
              address={account.address}
              chainId={account.chainId}
              fallbackType={account.type}
              size={40}
              className="shrink-0"
            />
            <div className="flex min-w-0 flex-col gap-2">
              <div className="font-medium">{account.heading}</div>
              <p className="text-xs/5 text-gray-500 dark:text-gray-400">
                {account.description}
              </p>
              <div className="truncate text-sm">{account.name}</div>
            </div>
          </Link>
        </li>
      ))}
    </ul>
  </section>
)

export default FeaturedAccounts
