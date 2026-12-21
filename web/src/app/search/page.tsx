import React from 'react'

import { Metadata } from 'next'

import PageComponent from '~/app/search/search-page'

function Page() {
  return <PageComponent />
}

export const metadata: Metadata = { title: 'Search' }

export default Page
