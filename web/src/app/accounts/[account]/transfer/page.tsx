import React from 'react'

import { Metadata } from 'next'

import PageComponent from '~/app/accounts/[account]/transfer/transfer-page'
import { AccountRoute } from '~/app/accounts/account-route'
import { ACCOUNT_PLACEHOLDER } from '~/app/accounts/placeholder'

// Static export: one page for all accounts, see ~/app/accounts/placeholder.
export const dynamicParams = false

export function generateStaticParams() {
  return [{ account: ACCOUNT_PLACEHOLDER }]
}

function Page() {
  return <AccountRoute component={PageComponent} />
}

export const metadata: Metadata = { title: 'Transfer' }

export default Page
