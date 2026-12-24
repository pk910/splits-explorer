'use client'

import React from 'react'

import { useRouter, useSearchParams } from 'next/navigation'

import ExploreActivity from '~/components/ExploreActivity'
import ExploreContracts from '~/components/ExploreContracts'
import FeaturedAccounts from '~/components/FeaturedAccounts'
import { PanelTab, PanelTabs } from '~/components/ui/panel-tabs'

const TABS = [
  { value: 'activity', display: 'Recent activity' },
  { value: 'contracts', display: 'Contracts' },
] as const

type TabValue = (typeof TABS)[number]['value']

// The Explore page: example accounts, and under them either the newest
// activity over all contracts of the selected chains or the contracts
// themselves, newest first. The address says which of the two is open.
export default function Explore(): JSX.Element {
  const router = useRouter()
  const searchParams = useSearchParams()
  const tab: TabValue =
    searchParams?.get('tab') === 'contracts' ? 'contracts' : 'activity'

  const open = (next: TabValue) => {
    const params = new URLSearchParams(searchParams?.toString())
    if (next === 'activity') params.delete('tab')
    else params.set('tab', next)
    const query = params.toString()
    router.replace(`/accounts/${query ? `?${query}` : ''}`, { scroll: false })
  }

  return (
    <div className="mt-8 flex flex-col gap-12 md:mt-16">
      <FeaturedAccounts />
      <PanelTabs
        label="What to explore"
        value={tab}
        onValueChange={open}
        options={[...TABS]}
      >
        <PanelTab value="activity">
          <ExploreActivity />
        </PanelTab>
        <PanelTab value="contracts">
          <ExploreContracts />
        </PanelTab>
      </PanelTabs>
    </div>
  )
}
