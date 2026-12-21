import React from 'react'

import { Metadata } from 'next'

import PageComponent from '~/app/new/waterfall/new-waterfall-page'

function Page() {
  return <PageComponent />
}

export const metadata: Metadata = { title: 'New Waterfall' }

export default Page
