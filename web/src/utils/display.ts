import { formatUnits } from 'viem'

import { CHAIN_INFO, SupportedChain } from '~/constants/chains'
import { LIQUID_SPLIT_NFT_COUNT, PERCENTAGE_SCALE } from '~/constants/splits'
import { IAccountType } from '~/types'

export function displaySearchResultType(type: IAccountType['type']) {
  switch (type) {
    case 'user':
      return 'Users/EOAs'
    case 'split':
    case 'splitV2':
    case 'splitV2o1':
    case 'splitV2o2':
      return 'Splits'
    case 'waterfall':
      return 'Waterfalls'
    case 'swapper':
      return 'Swappers'
    case 'liquidSplit':
      return 'Liquid Splits'
    case 'passThroughWallet':
      return 'Diversifiers'
    case 'vesting':
      return 'Vestings'
    default:
      return 'Not found'
  }
}

export function displayVestingPeriod(vestingPeriod: number) {
  const vestingNumDays = Math.floor(vestingPeriod / (60 * 60 * 24))
  return `${vestingNumDays} day${vestingNumDays !== 1 ? 's' : ''}`
}

export function displayTokenAmount(
  number: number,
  decimals: number = 3,
): string {
  const roundedNumber = Number(number.toFixed(3))
  const formattedNumber = roundedNumber.toLocaleString(undefined, {
    minimumFractionDigits: decimals,
    maximumFractionDigits: decimals,
  })
  return formattedNumber
}

const DEFAULT_DISPLAY_DECIMALS = 4

export const displayBigNumber = ({
  amount,
  displayDecimals = DEFAULT_DISPLAY_DECIMALS,
  tokenDecimals = 18,
}: {
  amount: bigint
  displayDecimals?: number
  tokenDecimals?: number
}): string => {
  if (amount === BigInt(0)) return '0'

  const formattedNumber = parseFloat(formatUnits(amount, tokenDecimals))
  const minimum = 1 / Math.pow(10, displayDecimals)
  if (formattedNumber < minimum) return `< ${minimum}`

  return formattedNumber.toLocaleString(undefined, {
    minimumFractionDigits: displayDecimals,
    maximumFractionDigits: displayDecimals,
  })
}

export const displayBigNumberShorthand = ({
  amount,
  displayDecimals = DEFAULT_DISPLAY_DECIMALS,
  tokenDecimals = 18,
}: {
  amount: bigint
  displayDecimals?: number
  tokenDecimals?: number
}): string => {
  const n = parseFloat(formatUnits(amount, tokenDecimals))
  const minimum = 1 / Math.pow(10, displayDecimals)
  if (n < minimum) return `< ${minimum}`

  if (n > 1_000_000_000_000) {
    return `${Math.trunc(n / 10_000_000_000) / 100}T`
  }
  if (n > 1_000_000_000) {
    return `${Math.trunc(n / 10_000_000) / 100}B`
  }
  if (n > 1_000_000) {
    return `${Math.trunc(n / 10_000) / 100}M`
  }
  if (n > 1000) {
    return `${Math.trunc(n / 10) / 100}K`
  }
  return parseFloat(formatUnits(amount, tokenDecimals)).toLocaleString(
    undefined,
    {
      minimumFractionDigits: displayDecimals,
      maximumFractionDigits: displayDecimals,
    },
  )
}

export const displayPercentage: (
  arg0: number,
  arg1?: number,
  arg2?: number,
) => string = (
  percentage,
  decimals = 1,
  scaleAmount = Number(PERCENTAGE_SCALE),
) => ((100 * percentage) / scaleAmount).toFixed(decimals) + '%'

export const displayNFTCount: (arg0: number, arg1?: boolean) => string = (
  percentage,
  isScaled = true,
) => {
  const val =
    (LIQUID_SPLIT_NFT_COUNT * percentage) /
    (isScaled ? Number(PERCENTAGE_SCALE) : 1)

  return `${val} NFT${val === 1 ? '' : 's'}`
}

export const displayCurrency = (amount: number, decimalPoints = 2) => {
  return new Intl.NumberFormat('en-US', {
    style: 'currency',
    currency: 'USD',
    minimumFractionDigits: decimalPoints,
    maximumFractionDigits: decimalPoints,
  }).format(amount)
}

export const displayCurrencyShorthand: (arg0: number) => string = (amount) => {
  if (amount > 1e9) {
    return `${new Intl.NumberFormat('en-US', {
      style: 'currency',
      currency: 'USD',
      maximumFractionDigits: 1,
    }).format(amount / 1e9)}B`
  }
  if (amount > 1e6) {
    return `${new Intl.NumberFormat('en-US', {
      style: 'currency',
      currency: 'USD',
      maximumFractionDigits: 1,
    }).format(amount / 1e6)}M`
  }
  const formattedAmount = new Intl.NumberFormat('en-US', {
    style: 'currency',
    currency: 'USD',
  }).format(amount)

  return amount >= 100 ? formattedAmount.split('.')[0] : formattedAmount
}

export const displayTimeSince: (arg0: number) => string = (timestamp) => {
  const now = new Date()
  const eventDate = new Date(timestamp * 1000) // Convert Unix timestamp to JavaScript date
  const diffDays = Math.floor(
    (now.getTime() - eventDate.getTime()) / (1000 * 60 * 60 * 24),
  )

  if (diffDays > 7) {
    let dateString =
      eventDate.toLocaleString('default', { month: 'short' }) +
      ' ' +
      eventDate.getDate()
    if (now.getFullYear() !== eventDate.getFullYear()) {
      dateString += ', ' + eventDate.getFullYear()
    }
    return dateString
  } else {
    const seconds = Math.floor(now.getTime() / 1000 - timestamp)

    const years = seconds / (60 * 60 * 24 * 365)
    if (years >= 1) {
      return getTimeString('year', years)
    }

    const months = seconds / 2592000
    if (months >= 1) {
      return getTimeString('month', months)
    }

    const days = seconds / 86400
    if (days >= 1) {
      return getTimeString('day', days)
    }

    const hours = seconds / 3600
    if (hours >= 1) {
      return getTimeString('hour', hours)
    }

    const minutes = seconds / 60
    if (minutes >= 1) {
      return getTimeString('minute', minutes)
    }

    return getTimeString('second', seconds)
  }
}

const getTimeString: (arg0: string, arg1: number) => string = (
  interval,
  count,
) => {
  const value = Math.floor(count)
  return `${value} ${interval}${value !== 1 ? 's' : ''} ago`
}

export const getNativeTokenSymbol: (arg0?: SupportedChain) => string = (
  chain,
) => {
  if (!chain) return 'ETH'

  return CHAIN_INFO[chain.id].nativeCurrency.symbol
}

export function lowercaseFirstLetter(str: string): string {
  if (!str) return str
  return str.charAt(0).toLowerCase() + str.slice(1)
}
