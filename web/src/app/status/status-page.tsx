'use client'

import React from 'react'

import { useQuery } from '@tanstack/react-query'
import Image from 'next/image'

import LoadingSpinner from '~/components/LoadingSpinner'
import OneColumnLayout from '~/components/page-layouts/OneColumnLayout'
import { CHAIN_INFO, SUPPORTED_CHAINS } from '~/constants/chains'
import { loadStatus } from '~/data'
import { ChainStatus } from '~/data/types'
import { isTestnet } from '~/utils'
import { describeAge } from '~/utils/indexedAge'
import {
  INDEXER_STATE_LABELS,
  IndexerState,
  indexerStateOf,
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

// How far the stored data of every chain reaches, from the status file of
// the store alone.
export default function Status(): JSX.Element {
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
    <OneColumnLayout>
      <div className="space-y-6 rounded-3xl bg-white p-6 dark:bg-black">
        <div className="space-y-6">
          <div className="text-xl font-medium">Status</div>
          <div className="text-sm">
            The stored data covers final blocks only, so even a chain that is
            followed without delay is some minutes behind. With a wallet
            connected, pages add the newest blocks themselves.
          </div>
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
      </div>
    </OneColumnLayout>
  )
}
