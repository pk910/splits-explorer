import React from 'react'

import { Metadata } from 'next'

import PageComponent from '~/app/not-found-page'

function Page() {
  return <PageComponent />
}

export const metadata: Metadata = { title: 'Page not found' }

export default Page
