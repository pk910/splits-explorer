// What the status file of the store says about how a chain is read.

import { ChainStatus, ServiceStatus } from '~/data/types'
import { describeAge } from '~/utils/indexedAge'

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

// One line of the status about the indexer or a piece of work it does
// beside reading the chains.
export type ServiceLine = {
  name: string
  // What it last did, one fact per entry.
  facts: string[]
  // Set when it is not doing its work.
  warning?: string
}

// The indexer writes the status at least once a minute.
const NOT_WRITING_AFTER = 5 * MINUTE
// Prices are written every few minutes.
const PRICES_LATE_AFTER = 15 * MINUTE
// Reports of held tokens are fetched every minute or so.
const REPORTS_LATE_AFTER = 5 * MINUTE

const sinceText = (time: number, now: number): string =>
  time > 0
    ? `${describeAge(Math.max(now - time, 0))} ago`
    : 'not since the indexer started'

const isLate = (time: number, now: number, after: number): boolean =>
  time === 0 || now - time > after

const counted = (count: number, one: string, many: string): string =>
  `${count.toLocaleString('en-US')} ${count === 1 ? one : many}`

// What the status says apart from the chains, for the parts it has. `now`
// in seconds.
export const serviceLinesOf = (
  status: ServiceStatus,
  now: number,
): ServiceLine[] => {
  const lines: ServiceLine[] = []
  const { indexer, prices, hints, cache, oversized } = status
  if (indexer)
    lines.push({
      name: 'Indexer',
      facts: [
        `Build ${indexer.version}`,
        `started ${sinceText(indexer.started, now)}`,
        `status written ${sinceText(indexer.time, now)}`,
      ],
      ...(isLate(indexer.time, now, NOT_WRITING_AFTER) && {
        warning: 'Not writing',
      }),
    })
  if (prices) {
    const sources: [string, number | undefined][] = [
      ['DefiLlama', prices.defiLlama],
      ['DEX Screener', prices.dexScreener],
      ['CoinGecko', prices.coinGecko],
    ]
    lines.push({
      name: 'Prices',
      facts: [
        `Last written ${sinceText(prices.time, now)}`,
        ...sources.flatMap(([name, time]) =>
          time ? [`${name}: last answer ${sinceText(time, now)}`] : [],
        ),
      ],
      ...(isLate(prices.time, now, PRICES_LATE_AFTER) && {
        warning: 'Not refreshed',
      }),
    })
  }
  if (hints)
    lines.push({
      name: 'Token reports',
      facts: [
        `Last fetched ${sinceText(hints.pulled, now)}`,
        hints.checked > 0
          ? `last checked ${sinceText(hints.checked, now)}`
          : 'none checked since the indexer started',
        `${counted(hints.pending, 'report waits', 'reports wait')} to be checked`,
        `${counted(hints.waiting, 'waits', 'wait')} for the next batch of the chain`,
      ],
      ...(isLate(hints.pulled, now, REPORTS_LATE_AFTER) && {
        warning: 'Not fetched',
      }),
    })
  if (cache && cache.writeFailures > 0)
    lines.push({
      name: 'Local cache',
      facts: [
        `${counted(cache.writeFailures, 'file', 'files')} could not be written since the indexer started`,
      ],
      warning: 'Write failures',
    })
  if (oversized && oversized > 0)
    lines.push({
      name: 'Oversized files',
      facts: [
        `${counted(oversized, 'file', 'files')} above the size of its kind written since the indexer started`,
      ],
      warning: 'Above the limit',
    })
  return lines
}
