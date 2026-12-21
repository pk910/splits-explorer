import { useQuery } from '@tanstack/react-query'

import { SupportedChainId } from '~/constants/chains'
import { loadSnapshot } from '~/subgraph'

// The snapshot's last indexed change on a chain, for example "block 21,394,512,
// Dec 11, 2026". The indexer may have gone further with nothing to record, so
// this is a lower bound. Undefined while loading, or if the snapshot has no data
// for the chain.
export function useSnapshotLastChange(
  chainId?: SupportedChainId,
): string | undefined {
  const { data } = useQuery({
    queryKey: ['snapshot'],
    queryFn: loadSnapshot,
    staleTime: Infinity,
  })

  const snapshot = chainId ? data?.[chainId] : undefined
  if (!snapshot) return

  const date = new Date(snapshot.latestTimestamp * 1000).toLocaleDateString(
    undefined,
    { year: 'numeric', month: 'short', day: 'numeric' },
  )
  return `block ${snapshot.latestBlock.toLocaleString()}, ${date}`
}
