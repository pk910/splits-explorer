import React from 'react'

import { Metadata } from 'next'

import PageComponent from '~/app/new/swapper/new-swapper-page'

function Page() {
  return <PageComponent />
}

export const metadata: Metadata = { title: 'New Swapper' }

export default Page
