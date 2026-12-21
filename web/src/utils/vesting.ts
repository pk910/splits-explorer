import { MIN_TOKEN_BALANCE, ZERO } from '~/constants/splits'
import { IBalance, IVestingModule, IVestingStream } from '~/types'

export const getVestingModuleEarnings: (arg0: IVestingModule) => IBalance = (
  vestingModule,
) => {
  const streamsEarnings = getVestingStreamsEarnings(vestingModule.streams)
  const claimedEarnings = getTotalClaimed(vestingModule.streams)

  const allTokens = new Set(
    Object.keys(vestingModule.balances).concat(Object.keys(streamsEarnings)),
  )

  return Array.from(allTokens).reduce((acc, token) => {
    acc[token] =
      (vestingModule.balances[token] ?? ZERO) + (claimedEarnings[token] ?? ZERO)
    return acc
  }, {} as IBalance)
}

export const getVestingModulePending: (arg0: IVestingModule) => IBalance = (
  vestingModule,
) => {
  const streamsEarnings = getVestingStreamsEarnings(vestingModule.streams)
  const claimedEarnings = getTotalClaimed(vestingModule.streams)

  return Object.keys(vestingModule.balances).reduce((acc, token) => {
    const tokenPending =
      vestingModule.balances[token] -
      (streamsEarnings[token] ?? ZERO) +
      (claimedEarnings[token] ?? ZERO)
    if (tokenPending > MIN_TOKEN_BALANCE) acc[token] = tokenPending
    return acc
  }, {} as IBalance)
}

export const getVestingStreamsEarnings: (
  arg0?: IVestingStream[],
) => IBalance = (vestingStreams) => {
  if (!vestingStreams) return {}

  return vestingStreams.reduce((acc, stream) => {
    acc[stream.token] = (acc[stream.token] ?? ZERO) + stream.totalAmount
    return acc
  }, {} as IBalance)
}

const getTotalClaimed: (arg0?: IVestingStream[]) => IBalance = (
  vestingStreams,
) => {
  if (!vestingStreams) return {}

  return vestingStreams.reduce((acc, stream) => {
    acc[stream.token] = (acc[stream.token] ?? ZERO) + stream.claimedAmount
    return acc
  }, {} as IBalance)
}
