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
    <h1 className="text-2xl font-medium md:text-3xl">
      Ways to use the protocol
    </h1>
    {/* One row that scrolls sideways, fading out at its right edge. */}
    <div className="relative flex items-stretch">
      <ul className="no-scrollbar flex w-full flex-nowrap items-stretch gap-4 overflow-x-scroll pr-10">
        {FEATURED_ACCOUNTS.map((account) => (
          <li key={account.address} className="w-2/3 shrink-0 lg:w-1/3">
            <Link
              path={`/accounts/${account.address}/`}
              className="flex h-full flex-col gap-4 rounded-xl border border-gray-100 bg-white p-6 transition hover:bg-gray-50 lg:flex-row dark:border-gray-900 dark:bg-black dark:hover:bg-white/10"
            >
              <SplitsAvatar
                address={account.address}
                chainId={account.chainId}
                fallbackType={account.type}
                size={40}
                className="shrink-0"
              />
              <div className="flex min-w-0 flex-col gap-2">
                <div className="text-sm/5 font-medium">{account.heading}</div>
                <p className="grow text-xs/relaxed text-gray-500">
                  {account.description}
                </p>
                <div className="truncate text-xs">{account.name}</div>
              </div>
            </Link>
          </li>
        ))}
      </ul>
      <div className="pointer-events-none absolute right-0 h-full w-10 bg-gradient-to-l from-[#f9f9f9] dark:from-[#111111]" />
    </div>
  </section>
)

export default FeaturedAccounts
