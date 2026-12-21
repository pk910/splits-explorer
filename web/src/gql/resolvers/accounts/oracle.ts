import {
  ChainlinkFeed,
  ChainlinkOracle,
  ChainlinkPairDetail,
  Oracle,
  UniswapV3TWAPPairDetail,
  UniswapV3TWAPOracle,
} from '../../db/types/oracle'
import {
  fetchChainlinkPairDetailFeeds,
  fetchChainlinkPairDetails,
  fetchUniswapV3TwapPairDetails,
} from '../loaders'
import { ContextValue, tokenResolver } from '../utils'

// Subgraph `Bytes` columns arrive from Postgres as a Buffer (bytea). Return
// them as 0x-prefixed hex, and pass through values that are already strings.
const bytesToHex = (value: Buffer | string): string =>
  typeof value === 'string' ? value : '0x' + value.toString('hex')

export const oracleResolvers = {
  Oracle: {
    __resolveType(obj: Oracle) {
      if (obj.type === 'uniswapV3TWAP') return 'UniswapV3TWAPOracle'
      if (obj.type === 'chainlink') return 'ChainlinkOracle'
      if (obj.type === 'unknown') return 'UnknownOracle'
    },
  },
  UniswapV3TWAPOracle: {
    pairDetails: (parent: UniswapV3TWAPOracle) => {
      return fetchUniswapV3TwapPairDetails(parent.id, parent._gsChain)
    },
  },
  UniswapV3TWAPPairDetail: {
    base: (
      parent: UniswapV3TWAPPairDetail,
      _: never,
      contextValue: ContextValue,
    ) => {
      const tokenData = { token: parent.base, _gsChain: parent._gsChain }
      return tokenResolver(tokenData, _, contextValue)
    },
    quote: (
      parent: UniswapV3TWAPPairDetail,
      _: never,
      contextValue: ContextValue,
    ) => {
      const tokenData = { token: parent.quote, _gsChain: parent._gsChain }
      return tokenResolver(tokenData, _, contextValue)
    },
    pool: (parent: UniswapV3TWAPPairDetail) => bytesToHex(parent.pool),
  },
  ChainlinkPairDetail: {
    base: (
      parent: ChainlinkPairDetail,
      _: never,
      contextValue: ContextValue,
    ) => {
      const tokenData = { token: parent.base, _gsChain: parent._gsChain }
      return tokenResolver(tokenData, _, contextValue)
    },
    quote: (
      parent: ChainlinkPairDetail,
      _: never,
      contextValue: ContextValue,
    ) => {
      const tokenData = { token: parent.quote, _gsChain: parent._gsChain }
      return tokenResolver(tokenData, _, contextValue)
    },
    feeds: (parent: ChainlinkPairDetail) => {
      return fetchChainlinkPairDetailFeeds(parent.id, parent._gsChain)
    },
  },
  ChainlinkFeed: {
    aggregatorV3: (parent: ChainlinkFeed) => bytesToHex(parent.aggregatorV3),
  },
  ChainlinkOracle: {
    sequencerFeed: (parent: ChainlinkOracle) =>
      parent.sequencerFeed === null || parent.sequencerFeed === undefined
        ? parent.sequencerFeed
        : bytesToHex(parent.sequencerFeed),
    chainlinkPairDetails: (parent: ChainlinkOracle) => {
      return fetchChainlinkPairDetails(parent.id, parent._gsChain)
    },
  },
}
