import { OracleType } from './enums'
import { BaseType } from './utils'

type BaseOracle = BaseType & {
  type: OracleType
  createdBlock: number
  latestBlock: number
  latestActivity: number
}

export type UniswapV3TWAPPairDetail = BaseType & {
  oracle: string
  base: string
  quote: string
  pool: Buffer | string
  fee: number
  period: string
}

export type UniswapV3TWAPOracle = BaseOracle & {
  owner: string
  paused: boolean
  defaultPeriod: number
}

export type ChainlinkFeed = BaseType & {
  chainlinkPairDetail: string
  aggregatorV3: Buffer | string
  decimals: string
  staleAfter: string
  mul: boolean
}

export type ChainlinkPairDetail = BaseType & {
  oracle: string
  base: string
  quote: string
  inverted: boolean
}

export type ChainlinkOracle = BaseOracle & {
  owner: string
  paused: boolean
  sequencerFeed: Buffer | string | null
}

type UnknownOracle = BaseOracle

export type Oracle = UniswapV3TWAPOracle | ChainlinkOracle | UnknownOracle

export type DBOracles = {
  uniswapV3twapPairDetails: UniswapV3TWAPPairDetail
  uniswapV3twapOracles: UniswapV3TWAPOracle
  chainlinkFeeds: ChainlinkFeed
  chainlinkPairDetails: ChainlinkPairDetail
  chainlinkOracles: ChainlinkOracle
  unknownOracles: UnknownOracle
}
