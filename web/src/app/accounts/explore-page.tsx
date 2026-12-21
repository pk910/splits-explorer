'use client'

import React from 'react'

import Card from '~/components/Card'
import ExploreActivity from '~/components/ExploreActivity'
import FeaturedAccounts from '~/components/FeaturedAccounts'

// The Explore page: example accounts, and the newest activity over all
// contracts of the selected chains.
export default function Explore(): JSX.Element {
  return (
    <div className="mt-8 flex flex-col gap-12 md:mt-16">
      <FeaturedAccounts />
      <Card>
        <ExploreActivity />
      </Card>
    </div>
  )
}
