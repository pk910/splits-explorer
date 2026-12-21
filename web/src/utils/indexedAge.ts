// How to say when the indexed data is from. The time is the time of the
// block the chain is indexed through, not the time the indexer last ran.

const HOUR = 3600
const DAY = 24 * HOUR

// Data older than this is called old in plain words.
export const STALE_AFTER_SECONDS = HOUR

const plural = (count: number, unit: string): string =>
  `${count} ${unit}${count === 1 ? '' : 's'}`

// "3 hours old", "6 days old"; undefined for data of the last hour.
export const describeAge = (ageSeconds: number): string | undefined => {
  if (ageSeconds <= STALE_AFTER_SECONDS) return undefined
  if (ageSeconds < 2 * DAY) {
    return `${plural(Math.floor(ageSeconds / HOUR), 'hour')} old`
  }
  return `${plural(Math.floor(ageSeconds / DAY), 'day')} old`
}

// The time of a block as the cursor gives it: unix seconds, as a number or a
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
