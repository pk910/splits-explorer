// The warehouse keeps, per address, who may trigger a withdrawal of that
// address's balances to it: anybody (the default), anybody for a share of
// the amount, or only the address itself.

import { getWarehouseAddress } from '@0xsplits/splits-sdk/constants'
import { warehouseAbi } from '@0xsplits/splits-sdk/constants/abi'

import { SupportedChainId } from '~/constants/chains'
import { IAddress } from '~/types'
import { getReadPublicClient } from '~/utils/requests'

export type WithdrawConfig = {
  // The share of a withdrawn amount that somebody else may keep for
  // triggering the withdrawal, in percent.
  incentivePercent: number
  // Nobody but the address itself can withdraw its balances.
  isBlockedForOthers: boolean
}

// The warehouse counts the share in millionths and keeps it in 16 bits.
const INCENTIVE_UNITS_PER_PERCENT = 10_000
export const MAX_INCENTIVE_PERCENT = 6.5

export const incentiveToPercent = (units: number): number =>
  units / INCENTIVE_UNITS_PER_PERCENT

// The share as the warehouse stores it; a percentage out of its range is
// brought into it.
export const incentiveToUnits = (percent: number): number =>
  Math.round(
    Math.min(Math.max(percent, 0), MAX_INCENTIVE_PERCENT) *
      INCENTIVE_UNITS_PER_PERCENT,
  )

// What the warehouse holds for the address, read from the chain.
export const readWithdrawConfig = async (
  chainId: SupportedChainId,
  address: IAddress,
): Promise<WithdrawConfig> => {
  const [incentive, paused] = await getReadPublicClient(chainId).readContract({
    address: getWarehouseAddress() as IAddress,
    abi: warehouseAbi,
    functionName: 'withdrawConfig',
    args: [address],
  })
  return {
    incentivePercent: incentiveToPercent(Number(incentive)),
    isBlockedForOthers: paused,
  }
}

// "allowed", "blocked", and what a share for others adds to "allowed".
export const describeWithdrawConfig = (config: WithdrawConfig): string =>
  config.isBlockedForOthers
    ? 'blocked'
    : config.incentivePercent > 0
      ? `allowed, others may keep ${config.incentivePercent} % for withdrawing`
      : 'allowed'
