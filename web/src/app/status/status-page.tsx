'use client'

import React from 'react'

import { useQuery } from '@tanstack/react-query'
import Image from 'next/image'
import { useRouter, useSearchParams } from 'next/navigation'
import { mainnet } from 'viem/chains'

import TokensTab from '~/app/status/tokens-tab'
import LoadingSpinner from '~/components/LoadingSpinner'
import OneColumnLayout from '~/components/page-layouts/OneColumnLayout'
import Button from '~/components/ui/button'
import { CHAIN_INFO, SUPPORTED_CHAINS } from '~/constants/chains'
import { loadServices, loadStatus } from '~/data'
import { ChainStatus } from '~/data/types'
import { isSupportedChainId, isTestnet } from '~/utils'
import { describeAge } from '~/utils/indexedAge'
import {
  INDEXER_STATE_LABELS,
  IndexerState,
  indexerStateOf,
  serviceLinesOf,
} from '~/utils/indexerState'
import { cn } from '~/utils/tailwind-utils'

const REFRESH_MS = 60_000

// Chains the app shows first, in its own order; then testnets; chains that
// are no longer read come last.
const rankOf = (chain: ChainStatus): number => {
  const position = SUPPORTED_CHAINS.findIndex(({ id }) => id === chain.chainId)
  const group = chain.frozen ? 2 : isTestnet(chain.chainId) ? 1 : 0
  return group * 1000 + (position < 0 ? 999 : position)
}

// "optimism-sepolia" as "Optimism Sepolia", for a chain the app has no
// name of its own for.
const titled = (name: string): string =>
  name
    .split('-')
    .map((word) => word.charAt(0).toUpperCase() + word.slice(1))
    .join(' ')

const ago = (seconds: number): string =>
  `${describeAge(Math.max(seconds, 0))} ago`

const ChainRow = ({
  chain,
  now,
}: {
  chain: ChainStatus
  now: number
}): JSX.Element => {
  const info = CHAIN_INFO[chain.chainId]
  const state: IndexerState = indexerStateOf(chain, now)
  const mined = new Date(chain.blockTime * 1000).toLocaleString(undefined, {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
  return (
    <tr
      className={cn(
        'text-xs even:bg-gray-100/40 dark:even:bg-white/[3%]',
        state === 'frozen' && 'text-gray-500 dark:text-gray-400',
      )}
    >
      <td className="p-2">
        <div className="flex items-center gap-2">
          {info ? (
            <Image
              src={info.logoUrl}
              alt={info.label}
              width={20}
              height={20}
              className="rounded-full"
            />
          ) : (
            <div className="size-5 rounded-full bg-gray-200 dark:bg-gray-700" />
          )}
          <div className="whitespace-nowrap">
            {info?.label ?? titled(chain.name)}
          </div>
        </div>
      </td>
      <td className="p-2 text-right tabular-nums">
        {chain.block.toLocaleString()}
      </td>
      <td className="whitespace-nowrap p-2">
        {mined}
        <span className="text-gray-500 dark:text-gray-400">
          {' '}
          ({ago(now - chain.blockTime)})
        </span>
      </td>
      <td className="whitespace-nowrap p-2">{ago(now - chain.updated)}</td>
      <td
        className={cn(
          'whitespace-nowrap p-2',
          state === 'stalled' && 'text-red-500',
        )}
      >
        {INDEXER_STATE_LABELS[state]}
      </td>
    </tr>
  )
}

// The indexer itself and the work it does beside reading the chains, as far
// as the status names them. Nothing is shown for a status without them.
const Services = ({ now }: { now: number }): JSX.Element | null => {
  const { data: services } = useQuery({
    queryKey: ['status', 'services'],
    queryFn: loadServices,
    staleTime: REFRESH_MS,
    refetchInterval: REFRESH_MS,
  })
  const lines = services ? serviceLinesOf(services, now) : []
  if (lines.length === 0) return null
  return (
    <div className="space-y-2">
      <div className="text-sm font-medium">Services</div>
      <div className="no-scrollbar overflow-x-scroll">
        <table className="w-full">
          <tbody>
            {lines.map(({ name, facts, warning }) => (
              <tr
                key={name}
                className="align-top text-xs even:bg-gray-100/40 dark:even:bg-white/[3%]"
              >
                <td className="whitespace-nowrap p-2">{name}</td>
                <td className="p-2 text-gray-500 dark:text-gray-400">
                  {facts.join(' · ')}
                </td>
                <td
                  className={cn(
                    'whitespace-nowrap p-2 text-right',
                    warning && 'text-red-500',
                  )}
                >
                  {warning ?? 'OK'}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  )
}

// How far the stored data of every chain reaches, from the status file of
// the store alone.
const IndexerTab = (): JSX.Element => {
  const {
    data: chains,
    dataUpdatedAt,
    isError,
  } = useQuery({
    queryKey: ['status'],
    queryFn: loadStatus,
    staleTime: REFRESH_MS,
    // Read again once a minute while the page is on show.
    refetchInterval: REFRESH_MS,
  })
  const now = dataUpdatedAt / 1000
  const sorted = chains?.slice().sort((a, b) => rankOf(a) - rankOf(b))

  return (
    <div className="space-y-6">
      <div className="text-sm">
        The stored data covers final blocks only, so even a chain that is
        followed without delay is some minutes behind. With a wallet connected,
        pages add the newest blocks themselves.
      </div>
      {sorted ? (
        <div className="no-scrollbar overflow-x-scroll">
          <table className="w-full">
            <thead>
              <tr className="text-left text-xs">
                {[
                  'Chain',
                  'Block',
                  'Time of the block',
                  'Written',
                  'State',
                ].map((title) => (
                  <th
                    key={title}
                    className={cn(
                      'border-b border-black/10 p-2 font-normal dark:border-white/10',
                      title === 'Block' && 'text-right',
                    )}
                  >
                    {title}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {sorted.map((chain) => (
                <ChainRow key={chain.chainId} chain={chain} now={now} />
              ))}
            </tbody>
          </table>
        </div>
      ) : isError ? (
        <div className="text-sm">The status could not be loaded.</div>
      ) : (
        <LoadingSpinner />
      )}
      {sorted && <Services now={now} />}
    </div>
  )
}

const TABS = [
  { id: 'indexer', label: 'Indexer' },
  { id: 'tokens', label: 'Tokens' },
] as const

// The state of the indexer per chain, and the tokens it knows per network.
// The address says which of the two is open, and for the tokens which
// network.
export default function Status(): JSX.Element {
  const router = useRouter()
  const searchParams = useSearchParams()
  const tab = searchParams?.get('tab') === 'tokens' ? 'tokens' : 'indexer'
  const network = Number(searchParams?.get('network'))
  const chainId = isSupportedChainId(network) ? network : mainnet.id

  const open = (next: { tab: string; network?: number }) => {
    const params = new URLSearchParams()
    if (next.tab !== 'indexer') params.set('tab', next.tab)
    if (next.network) params.set('network', String(next.network))
    const query = params.toString()
    router.replace(`/status/${query ? `?${query}` : ''}`, { scroll: false })
  }

  return (
    <OneColumnLayout>
      <div className="space-y-6 rounded-3xl bg-white p-6 dark:bg-black">
        <div className="flex items-center justify-between">
          <div className="text-xl font-medium">Status</div>
          <div className="flex items-center gap-2">
            {TABS.map(({ id, label }) => (
              <Button
                key={id}
                size="xs"
                variant={tab === id ? 'default' : 'secondary'}
                onClick={() =>
                  open({
                    tab: id,
                    ...(id === 'tokens' && { network: chainId }),
                  })
                }
              >
                {label}
              </Button>
            ))}
          </div>
        </div>
        {tab === 'tokens' ? (
          <TokensTab
            chainId={chainId}
            setChainId={(next) => open({ tab: 'tokens', network: next })}
          />
        ) : (
          <IndexerTab />
        )}
      </div>
    </OneColumnLayout>
  )
}
