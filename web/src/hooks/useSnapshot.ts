import { useQuery } from '@tanstack/react-query'

import { SupportedChainId } from '~/constants/chains'
import { loadStatus } from '~/data'
import { describeAge, isStale } from '~/utils/indexedAge'

// How far a chain is indexed, read from the status file of the data store.
// Undefined while loading, or if the store has no data for the chain.
export type IndexedThrough = {
  // "block 21,394,512", with " (Dec 11, 2026, 5:25 PM)" if the time of the
  // block is known.
  text: string
  // "block 21,394,512"
  block: string
  // The day the block was mined, for example "Dec 15, 2026". Undefined if
  // the store does not say when.
  date?: string
  // How old the block is: "6 days", "12 minutes". Undefined if the store
  // does not say when it was mined.
  age?: string
  // The block is more than an hour old.
  stale: boolean
  // The chain is not indexed any further.
  frozen: boolean
}

export function useIndexedThrough(
  chainId?: SupportedChainId,
): IndexedThrough | undefined {
  // One small file says how far every chain has been read. dataUpdatedAt
  // is when it was read, which is "now" for the age.
  const { data: status, dataUpdatedAt } = useQuery({
    queryKey: ['status'],
    queryFn: loadStatus,
    staleTime: 60_000,
  })

  const chain = status?.find((entry) => entry.chainId === chainId)
  if (!chain) return
  const snapshot = {
    latestBlock: chain.block,
    latestTimestamp: chain.blockTime,
    frozen: chain.frozen,
  }

  const block = `block ${snapshot.latestBlock.toLocaleString()}`
  // The time is the block's own. Without it no date is shown: when the
  // indexer last ran says nothing about how old the data is.
  if (!snapshot.latestTimestamp) {
    return { text: block, block, stale: false, frozen: !!snapshot.frozen }
  }

  const ageSeconds = Math.max(
    dataUpdatedAt / 1000 - snapshot.latestTimestamp,
    0,
  )
  const mined = new Date(snapshot.latestTimestamp * 1000)
  const time = mined.toLocaleString(undefined, {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
  return {
    text: `${block} (${time})`,
    block,
    date: mined.toLocaleDateString(undefined, { dateStyle: 'medium' }),
    age: describeAge(ageSeconds),
    stale: isStale(ageSeconds),
    frozen: !!snapshot.frozen,
  }
}

// What a visitor has to know about the delay between a transaction and its
// appearance here: only final blocks are indexed.
export const FINALITY_NOTE =
  'A confirmed transaction shows up once its block is final: after about a quarter of an hour on Ethereum, longer on rollups.'
