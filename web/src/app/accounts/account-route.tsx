'use client'

import React, { useEffect, useState } from 'react'

import { usePathname } from 'next/navigation'

import { ACCOUNT_PLACEHOLDER } from '~/app/accounts/placeholder'

type AccountPage = React.ComponentType<{ params: { account: string } }>

// Renders an account page for the address in the URL path. The route params
// cannot be used: in the static export they are always the placeholder the
// page was built for.
export function AccountRoute({ component: Page }: { component: AccountPage }) {
  const pathname = usePathname()
  const [account, setAccount] = useState<string | null>(null)

  // Read the path after mount only, so that the first client render matches
  // the exported HTML, which was rendered for the placeholder.
  useEffect(() => {
    const segment = pathname.split('/')[2] ?? ''
    setAccount(segment === ACCOUNT_PLACEHOLDER ? null : segment)
  }, [pathname])

  if (account === null) return null
  return <Page key={account} params={{ account }} />
}
