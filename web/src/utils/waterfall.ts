import { isAddress } from 'viem'

import { WaterfallFormTranche } from '~/components/split-editor/WaterfallSplitAddressEntry'
import { SupportedChainId } from '~/constants/chains'
import { ZERO } from '~/constants/splits'
import { IAddress, IRecipient, IWaterfallModule } from '~/types'
import { getAddress } from '~/utils/addresses'
import { isValidSplit } from '~/utils/splits'

export const updateWaterfallTrancheBalances: (
  arg0: IWaterfallModule,
) => void = (waterfallModule) => {
  let remainingPayout = waterfallModule.balances[waterfallModule.token] ?? ZERO

  waterfallModule.tranches.map((tranche) => {
    // Always start with the claimed amount
    tranche.fundedAmount = tranche.claimedAmount

    if (remainingPayout <= ZERO) return

    if (!tranche.size) {
      // It's the residual
      tranche.fundedAmount = tranche.fundedAmount + remainingPayout
      remainingPayout = ZERO
      return
    }

    const trancheSpaceRemaining = tranche.size - tranche.fundedAmount
    if (trancheSpaceRemaining >= remainingPayout) {
      // Use the rest of the payout
      tranche.fundedAmount = tranche.fundedAmount + remainingPayout
      remainingPayout = ZERO
    } else {
      // Fill the tranche and continue on
      tranche.fundedAmount = tranche.size
      remainingPayout = remainingPayout - trancheSpaceRemaining
    }
  })
}

export const updateWaterfallTrancheClaims: (
  arg0: IWaterfallModule,
  arg1: bigint,
) => void = (waterfallModule, claimedAmount) => {
  let remainingClaimPayout = claimedAmount

  waterfallModule.tranches.map((tranche) => {
    if (remainingClaimPayout <= ZERO) return

    if (!tranche.size) {
      // It's the residual
      tranche.claimedAmount = tranche.claimedAmount + remainingClaimPayout
      remainingClaimPayout = ZERO
      return
    }

    const trancheClaimSpaceRemaining = tranche.size - tranche.claimedAmount
    if (trancheClaimSpaceRemaining >= remainingClaimPayout) {
      // Use the rest of the payout
      tranche.claimedAmount = tranche.claimedAmount + remainingClaimPayout
      remainingClaimPayout = ZERO
    } else {
      // Fill the tranche
      tranche.claimedAmount = tranche.size
      remainingClaimPayout = remainingClaimPayout - trancheClaimSpaceRemaining
    }
  })
}

export const getWaterfallTotals: (arg0: IWaterfallModule) => {
  size: bigint
  funded: bigint
  claimed: bigint
} = (waterfallModule) => {
  const startTotals = {
    size: ZERO,
    funded: ZERO,
    claimed: ZERO,
  }

  if (!waterfallModule) return startTotals

  return waterfallModule.tranches.reduce((acc, waterfallTranche) => {
    if (!waterfallTranche.size) {
      return {
        size: acc.size,
        funded: acc.funded + waterfallTranche.fundedAmount,
        claimed: acc.claimed + waterfallTranche.claimedAmount,
      }
    }

    return {
      size: acc.size + waterfallTranche.size,
      funded: acc.funded + waterfallTranche.fundedAmount,
      claimed: acc.claimed + waterfallTranche.claimedAmount,
    }
  }, startTotals)
}

export const isValidWaterfallTranche: (
  arg0: SupportedChainId,
  arg1: WaterfallFormTranche,
  arg2: boolean,
) => boolean = (chainId, tranche, isResidual) => {
  // Validate tranche size
  if (isResidual) {
    if (tranche.size !== undefined) return false
  } else {
    if (!tranche.size) return false
    if (tranche.size <= 0) return false
  }

  // Validate recipient(s)
  if (tranche.recipients.length === 1) {
    if (!isAddress(tranche.recipients[0].address)) return false
  } else {
    if (
      !isValidSplit(
        tranche.recipients as IRecipient[],
        tranche.controller,
        tranche.distributionFee,
      )
    )
      return false
  }

  return true
}

export const getWaterfallRecipientsAndSizes: (
  arg0: WaterfallFormTranche[],
  arg1: (string | undefined)[],
) => {
  recipients: IAddress[]
  sizes: number[]
} = (tranches, existingSplitIds) => {
  const [recipients, sizes] = tranches.reduce(
    ([recipients, sizes], tranche, index) => {
      if (index < tranches.length - 1) {
        if (!tranche.size)
          throw new Error('Size required in all tranches but residual')
        sizes.push(tranche.size)
      }
      if (tranche.recipients.length === 1)
        recipients.push(getAddress(tranche.recipients[0].address))
      else {
        const existingSplitId = existingSplitIds[index]
        if (!existingSplitId)
          throw new Error('Should be creating a recoup if its a new split')
        recipients.push(getAddress(existingSplitId))
      }

      return [recipients, sizes]
    },
    [[] as IAddress[], [] as number[]],
  )

  return {
    recipients,
    sizes,
  }
}
