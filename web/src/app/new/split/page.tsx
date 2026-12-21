import React from 'react'

import { Metadata } from 'next'

import PageComponent from '~/app/new/split/new-split-page'

function Page() {
  return <PageComponent />
}

export const metadata: Metadata = { title: 'New Split' }

export default Page
