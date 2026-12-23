// What the status file of the store says about how a chain is read.

import { ChainStatus } from '~/data/types'

export type IndexerState = 'following' | 'catchingUp' | 'stalled' | 'frozen'

const MINUTE = 60
const HOUR = 60 * MINUTE

// The store holds final blocks only, so the data of a chain that is read
// without delay is still some minutes old: about a quarter of an hour on
// Ethereum, up to half an hour on most rollups. Within this age the data
// follows the chain.
const FOLLOWING_WITHIN = HOUR

// A chain that is read is written at least every few minutes. One that has
// not been written for this long is not being read.
const STALLED_AFTER = 30 * MINUTE

// Zora's final block moves in steps that are up to two hours apart, and
// nothing is written in between.
const SLOW_FINALITY: { [chainId: number]: number } = {
  7777777: 3 * HOUR,
}

// `now` in seconds.
export const indexerStateOf = (
  chain: ChainStatus,
  now: number,
): IndexerState => {
  if (chain.frozen) return 'frozen'
  const slow = SLOW_FINALITY[chain.chainId]
  if (now - chain.updated > (slow ?? STALLED_AFTER)) return 'stalled'
  return now - chain.blockTime <= (slow ?? FOLLOWING_WITHIN)
    ? 'following'
    : 'catchingUp'
}

export const INDEXER_STATE_LABELS: { [state in IndexerState]: string } = {
  following: 'Following',
  catchingUp: 'Catching up',
  stalled: 'Stalled',
  frozen: 'No longer indexed',
}
