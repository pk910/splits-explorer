import React from 'react'

import { Metadata } from 'next'

import PageComponent from '~/app/accounts/explore-page'

function Page() {
  return <PageComponent />
}

export const metadata: Metadata = { title: 'Explore' }

export default Page
