import React from 'react'

import { Metadata } from 'next'

import PageComponent from '~/app/new/new-page'

function Page() {
  return <PageComponent />
}

export const metadata: Metadata = { title: 'New contract' }

export default Page
