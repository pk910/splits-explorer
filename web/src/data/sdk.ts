// The Splits SDK builds some transactions from data about the contract:
// distributing a v1 split or a liquid split needs every recipient, a
// waterfall's recovery and a swap are checked against the contract's
// settings. The SDK would ask a server for that. Here its data client is
// given the answers from the contract's files.

import { DataClient } from '@0xsplits/splits-sdk'
import {
  LiquidSplit,
  Split,
  Swapper,
  WaterfallModule,
} from '@0xsplits/splits-sdk/types'

import { ADDRESS_ZERO } from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import { loadAccount, loadAllMembers } from '~/data'
import { DistributeDirection, IAccountType } from '~/types'

const notFound = (what: string, address: string, chainId: number): Error =>
  new Error(`No ${what} found at address ${address} on chain ${chainId}`)

const account = async <T extends IAccountType['type']>(
  what: string,
  address: string,
  chainId: number,
  types: T[],
): Promise<Extract<IAccountType, { type: T }>> => {
  const found = await loadAccount(address, chainId, true)
  if (!found || !(types as string[]).includes(found.type))
    throw notFound(what, address, chainId)
  return found as Extract<IAccountType, { type: T }>
}

const recipient = (address: string) =>
  address === ADDRESS_ZERO ? null : { address: address as `0x${string}` }

const answers = {
  async getSplitMetadata({
    chainId,
    splitAddress,
  }: {
    chainId: number
    splitAddress: string
  }): Promise<Split> {
    const split = await account('split', splitAddress, chainId, [
      'split',
      'splitV2',
      'splitV2o1',
      'splitV2o2',
    ])
    // Every current recipient, in the contract's own order.
    const members = (
      await loadAllMembers({
        address: split.address,
        chainId: chainId as SupportedChainId,
      })
    )
      .filter((member) => !member.former)
      .sort((a, b) => a.index - b.index)
    const total = BigInt(split.totalOwnership)
    return {
      type: split.type === 'split' ? 'Split' : 'SplitV2',
      address: split.address,
      controller: recipient(split.controller),
      newPotentialController: recipient(split.newPotentialController),
      distributorFeePercent: split.distributorFee / 10_000,
      distributionsPaused: split.distributionsPaused,
      distributeDirection:
        split.distributeDirection === DistributeDirection.Pull
          ? 'pull'
          : 'push',
      totalOwnership: total,
      recipients: members.map((member) => ({
        percentAllocation:
          Number((member.allocation * 1_000_000n) / total) / 10_000,
        ownership: member.allocation,
        recipient: { address: member.address },
      })),
    }
  },

  async getLiquidSplitMetadata({
    chainId,
    liquidSplitAddress,
  }: {
    chainId: number
    liquidSplitAddress: string
  }): Promise<LiquidSplit> {
    const liquid = await account('liquid split', liquidSplitAddress, chainId, [
      'liquidSplit',
    ])
    const holders = (
      await loadAllMembers({
        address: liquid.address,
        chainId: chainId as SupportedChainId,
      })
    ).filter((member) => !member.former)
    const supply = holders.reduce((sum, h) => sum + h.allocation, 0n)
    return {
      type: 'LiquidSplit',
      address: liquid.address,
      distributorFeePercent: liquid.distributorFee / 10_000,
      holders: holders.map((holder) => ({
        percentAllocation:
          supply > 0n
            ? Number((holder.allocation * 1_000_000n) / supply) / 10_000
            : 0,
        recipient: { address: holder.address },
      })),
      payoutSplitAddress: liquid.splitId,
      isFactoryGenerated: liquid.isFactoryGenerated,
    }
  },

  async getWaterfallMetadata({
    chainId,
    waterfallModuleAddress,
  }: {
    chainId: number
    waterfallModuleAddress: string
  }): Promise<WaterfallModule> {
    const waterfall = await account(
      'waterfall module',
      waterfallModuleAddress,
      chainId,
      ['waterfall'],
    )
    return {
      type: 'WaterfallModule',
      address: waterfall.address,
      token: { address: waterfall.token },
      nonWaterfallRecipient: recipient(waterfall.nonWaterfallRecipient),
      // Amounts in the token's smallest unit; the SDK's callers here use
      // the recipients only.
      tranches: waterfall.tranches.map((tranche) => ({
        recipient: { address: tranche.recipient },
        startAmount: Number(tranche.startAmount),
        ...(tranche.size !== undefined && { size: Number(tranche.size) }),
      })),
    }
  },

  async getSwapperMetadata({
    chainId,
    swapperAddress,
  }: {
    chainId: number
    swapperAddress: string
  }): Promise<Swapper> {
    const swapper = await account('swapper', swapperAddress, chainId, [
      'swapper',
    ])
    return {
      type: 'Swapper',
      address: swapper.address,
      beneficiary: { address: swapper.beneficiary },
      tokenToBeneficiary: { address: swapper.tokenToBeneficiary },
      oracle: swapper.oracle,
      owner: recipient(swapper.owner),
      paused: swapper.paused,
      defaultScaledOfferFactorPercent:
        (1_000_000 - swapper.defaultScaledOfferFactor) / 10_000,
      scaledOfferFactorOverrides: Object.values(
        swapper.scaledOfferFactorOverrides,
      ).map((override) => ({
        baseToken: { address: override.base },
        quoteToken: { address: override.quote },
        scaledOfferFactorPercent:
          (1_000_000 - override.scaledOfferFactor) / 10_000,
      })),
    }
  },
}

// Every data client the SDK makes answers these four calls from the files.
// Called once, when the app starts.
export const answerSdkFromFiles = (): void => {
  Object.assign(DataClient.prototype, answers)
}
