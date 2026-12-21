import { useQuery } from '@tanstack/react-query'

import { SupportedChainId } from '~/constants/chains'
import { loadSnapshot } from '~/subgraph'

// How far a chain is indexed, read from the chain's cursor in the data
// store. Undefined while loading, or if the store has no data for the chain.
export type IndexedThrough = {
  // For example "block 21,394,512 (Dec 11, 2026, 5:25 PM)".
  text: string
  // The chain is not indexed any further.
  frozen: boolean
}

export function useIndexedThrough(
  chainId?: SupportedChainId,
): IndexedThrough | undefined {
  const { data } = useQuery({
    queryKey: ['snapshot'],
    queryFn: loadSnapshot,
    // The indexer moves the cursor as blocks become final.
    staleTime: 60_000,
  })

  const snapshot = chainId ? data?.[chainId] : undefined
  if (!snapshot) return

  const time = new Date(snapshot.latestTimestamp * 1000).toLocaleString(
    undefined,
    { dateStyle: 'medium', timeStyle: 'short' },
  )
  return {
    text: `block ${snapshot.latestBlock.toLocaleString()} (${time})`,
    frozen: !!snapshot.frozen,
  }
}

// What a visitor has to know about the delay between a transaction and its
// appearance here: only final blocks are indexed.
export const FINALITY_NOTE =
  'A confirmed transaction shows up once its block is final: after about a quarter of an hour on Ethereum, longer on rollups.'
