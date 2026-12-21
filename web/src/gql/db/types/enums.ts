export const ParentEntityType = {
  liquidSplit: 'liquidSplit',
  recoup: 'recoup',
  diversifier: 'diversifier',
} as const
export type ParentEntityType =
  (typeof ParentEntityType)[keyof typeof ParentEntityType]

export const AccountType = {
  user: 'user',
  split: 'split',
  splitV2: 'splitV2',
  splitV2o1: 'splitV2o1',
  splitV2o2: 'splitV2o2',
  vesting: 'vesting',
  waterfall: 'waterfall',
  liquidSplit: 'liquidSplit',
  swapper: 'swapper',
  passThroughWallet: 'passThroughWallet',
} as const
export type AccountType = (typeof AccountType)[keyof typeof AccountType]

export const OracleType = {
  uniswapV3TWAP: 'uniswapV3TWAP',
  chainlink: 'chainlink',
  unknown: 'unknown',
} as const
export type OracleType = (typeof OracleType)[keyof typeof OracleType]

export const DistributeDirection = {
  pull: 'pull',
  push: 'push',
} as const
export type DistributeDirection =
  (typeof DistributeDirection)[keyof typeof DistributeDirection]
