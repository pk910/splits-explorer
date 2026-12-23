import { displayCurrency } from '~/utils/display'

// USD values are shown where a token has a price. Prices come from the
// data store (data/prices.ts); a token it lists no price for has the price
// 0, which everywhere means "no price", not "worth nothing". Such a token
// is shown by its amount, and a sum over tokens says how many it left out.
export const SHOW_USD_VALUES = true

// A USD amount. An amount of zero is not shown at all: it is either nothing,
// or tokens without a price, and "$0.00" would be wrong for those.
export const displayUsd = (amount: number, decimalPoints = 2): string =>
  SHOW_USD_VALUES && amount !== 0 ? displayCurrency(amount, decimalPoints) : ''

// " ($1.23)" for appending to a token amount, or an empty string where the
// token has no price.
export const displayUsdSuffix = (amount: number): string =>
  SHOW_USD_VALUES && amount !== 0 ? ` (${displayCurrency(amount)})` : ''

// The value of a set of token amounts: the sum of those that have a price,
// and how many have one and how many do not. Amounts of zero are not counted.
export type TokenValue = {
  value: number
  priced: number
  unpriced: number
}

export const addTokenValues = (...values: TokenValue[]): TokenValue =>
  values.reduce(
    (sum, value) => ({
      value: sum.value + value.value,
      priced: sum.priced + value.priced,
      unpriced: sum.unpriced + value.unpriced,
    }),
    { value: 0, priced: 0, unpriced: 0 },
  )

const tokens = (count: number): string =>
  `${count} ${count === 1 ? 'token' : 'tokens'}`

// What a total says about the tokens it could not price: "" if there are
// none.
export const unpricedNote = ({ unpriced }: TokenValue): string =>
  unpriced > 0 ? `+ ${tokens(unpriced)} without price` : ''

// What stands in place of the value of one token that has no price.
export const NO_PRICE = 'No price'

// The value of an amount of one token, for a row that shows one token.
export const displayTokenValue = (value: number, hasPrice: boolean): string =>
  hasPrice ? displayCurrency(value) : NO_PRICE

// A total as text, for a figure that stands by itself:
//   "$12.34"                            every token has a price
//   "$12.34 + 2 tokens without price"   some have none
//   "2 tokens without price"            none has a price
//   "No price"                          it is one token, without a price
//   "$0.00"                             there is nothing
export const displayUsdTotal = (total: TokenValue): string => {
  if (total.priced === 0 && total.unpriced === 1) return NO_PRICE
  return displayUsdTotalInText(total)
}

// The same total as part of a sentence ("Withdrew ..."), where one token
// without a price is still counted: "Withdrew 1 token without price".
export const displayUsdTotalInText = (total: TokenValue): string => {
  if (total.priced === 0)
    return total.unpriced > 0
      ? `${tokens(total.unpriced)} without price`
      : displayCurrency(0)
  const note = unpricedNote(total)
  return `${displayCurrency(total.value)}${note ? ` ${note}` : ''}`
}
