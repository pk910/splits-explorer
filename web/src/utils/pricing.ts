import { displayCurrency } from '~/utils/display'

// The self-hosted Explorer ships without a token price feed, so every token
// price resolves to 0 and USD amounts are hidden. To add a feed, return real
// prices from fetchPrices in utils/tokens.ts and set this to true.
export const SHOW_USD_VALUES = false

// A USD amount, or an empty string when USD values are hidden.
export const displayUsd = (amount: number, decimalPoints = 2): string =>
  SHOW_USD_VALUES ? displayCurrency(amount, decimalPoints) : ''

// " ($1.23)" for appending to a token amount, or an empty string when USD
// values are hidden.
export const displayUsdSuffix = (amount: number): string =>
  SHOW_USD_VALUES ? ` (${displayCurrency(amount)})` : ''
