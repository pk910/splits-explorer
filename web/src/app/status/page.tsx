import React from 'react'

import { Metadata } from 'next'

import PageComponent from '~/app/status/status-page'

function Page() {
  return <PageComponent />
}

export const metadata: Metadata = { title: 'Status' }

export default Page
