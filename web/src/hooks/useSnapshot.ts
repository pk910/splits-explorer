import { useQuery } from '@tanstack/react-query'

import { SupportedChainId } from '~/constants/chains'
import { loadCursor } from '~/spx/account'
import { blockTimeSeconds, describeAge } from '~/utils/indexedAge'

// How far a chain is indexed, read from the chain's cursor in the data
// store. Undefined while loading, or if the store has no data for the chain.
export type IndexedThrough = {
  // "block 21,394,512", with " (Dec 11, 2026, 5:25 PM)" if the time of the
  // block is known.
  text: string
  // "block 21,394,512"
  block: string
  // The day the block was mined, for example "Dec 15, 2026". Undefined if
  // the store does not say when.
  date?: string
  // "6 days old" if the block is more than an hour old.
  age?: string
  // The chain is not indexed any further.
  frozen: boolean
}

export function useIndexedThrough(
  chainId?: SupportedChainId,
): IndexedThrough | undefined {
  // Only the cursor of the chain that is shown is read: one small object,
  // not the cursors of all chains. dataUpdatedAt is when it was read, which
  // is "now" for the age.
  const { data: cursor, dataUpdatedAt } = useQuery({
    queryKey: ['cursor', chainId],
    queryFn: () => (chainId ? loadCursor(chainId) : null),
    enabled: !!chainId,
    // The indexer moves the cursor as blocks become final.
    staleTime: 60_000,
  })

  if (!cursor) return
  const snapshot = {
    latestBlock: cursor.block,
    latestTimestamp: blockTimeSeconds(cursor.blockTime) ?? 0,
    frozen: cursor.frozen,
  }

  const block = `block ${snapshot.latestBlock.toLocaleString()}`
  // The time is the block's own. A store whose cursor does not have it yet
  // reports 0, and then no date is shown: when the indexer last ran says
  // nothing about how old the data is.
  if (!snapshot.latestTimestamp) {
    return { text: block, block, frozen: !!snapshot.frozen }
  }

  const mined = new Date(snapshot.latestTimestamp * 1000)
  const time = mined.toLocaleString(undefined, {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
  return {
    text: `${block} (${time})`,
    block,
    date: mined.toLocaleDateString(undefined, { dateStyle: 'medium' }),
    age: describeAge(dataUpdatedAt / 1000 - snapshot.latestTimestamp),
    frozen: !!snapshot.frozen,
  }
}

// What a visitor has to know about the delay between a transaction and its
// appearance here: only final blocks are indexed.
export const FINALITY_NOTE =
  'A confirmed transaction shows up once its block is final: after about a quarter of an hour on Ethereum, longer on rollups.'
