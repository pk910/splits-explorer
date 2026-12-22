// How to say when the indexed data is from. The time is the time of the
// block the chain is indexed through, not the time the indexer last ran.

const MINUTE = 60
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

// Data older than this gets a notice wherever balances are acted on.
export const STALE_AFTER_SECONDS = HOUR

export const isStale = (ageSeconds: number): boolean =>
  ageSeconds > STALE_AFTER_SECONDS

const plural = (count: number, unit: string): string =>
  `${count} ${unit}${count === 1 ? '' : 's'}`

// "less than a minute", "12 minutes", "3 hours", "6 days".
export const describeAge = (ageSeconds: number): string => {
  if (ageSeconds < MINUTE) return 'less than a minute'
  if (ageSeconds < HOUR)
    return plural(Math.floor(ageSeconds / MINUTE), 'minute')
  if (ageSeconds < 2 * DAY) return plural(Math.floor(ageSeconds / HOUR), 'hour')
  return plural(Math.floor(ageSeconds / DAY), 'day')
}

// The time of a block in any of the forms it is written in: unix seconds, as a number or a
// string of digits, or an RFC 3339 time. Undefined if there is none or it
// cannot be read.
export const blockTimeSeconds = (value: unknown): number | undefined => {
  if (typeof value === 'number') {
    return Number.isFinite(value) && value > 0 ? Math.floor(value) : undefined
  }
  if (typeof value !== 'string' || value === '') return undefined
  if (/^\d+$/.test(value)) return blockTimeSeconds(Number(value))
  const parsed = Date.parse(value)
  return Number.isNaN(parsed) ? undefined : Math.floor(parsed / 1000)
}
