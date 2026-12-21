import React from 'react'

import { Metadata } from 'next'

import PageComponent from '~/app/accounts/[account]/edit/edit-page'

async function Page({ params }: { params: Promise<{ account: string }> }) {
  return <PageComponent params={await params} />
}

export const metadata: Metadata = { title: 'Edit' }

export default Page
