import { splitMainEthereumAbi } from '@0xsplits/splits-sdk/constants/abi'
import { CreateSplitV2Config } from '@0xsplits/splits-sdk/types'
import { filter, mergeWith, round, sortBy, sumBy } from 'lodash'
import { encodeFunctionData, encodePacked, isAddress, keccak256 } from 'viem'
import { polygon } from 'viem/chains'

import {
  ADDRESS_ZERO,
  SPLITS_ADDRESS,
  SPLITS_DONATION_ADDRESS,
  SPLITS_SAVINGS_ADDRESS,
} from '~/constants/addresses'
import { CHAIN_INFO, SupportedChainId } from '~/constants/chains'
import {
  DEFAULT_GAS_PRICE_GWEI,
  DEFAULT_DISTRIBUTION_THRESHOLD,
  DISTRIBUTOR_FEE_MAX_DECIMALS,
  GWEI_TO_ETH,
  LIQUID_RECIPIENT_MAX_DECIMALS,
  MAX_DISTRIBUTOR_FEE,
  MIN_DISTRIBUTOR_FEE,
  PERCENTAGE_SCALE,
  SPLIT_RECIPIENT_MAX_DECIMALS,
  SPONSORSHIP_THRESHOLD,
  ZERO,
} from '~/constants/splits'
import {
  ISplit,
  IRecipient,
  IBalance,
  ILiquidSplit,
  IHolder,
  IAddress,
  IAccountEvent,
  IAccountType,
  SplitType,
} from '~/types'
import { getBigNumberFromPercent } from '~/utils/numbers'

// Derived from the splits-sdk public surface (the `SplitV2Versions` union is not
// re-exported directly). Avoids reaching into `splits-sdk/dist/**` internals,
// which `moduleResolution: bundler` rejects.
export type SplitV2Versions = NonNullable<CreateSplitV2Config['version']>

export const isMutable: (arg0: ISplit) => boolean = (split) =>
  split.controller !== ADDRESS_ZERO

export const isV2SplitUpdated: (
  type: SplitType,
  accountEvents: IAccountEvent[],
) => boolean = (type, accountEvents) => {
  const updateEvents = (accountEvents ?? []).filter(
    (event) => event.type === 'UpdateSplitEvent',
  )

  // v2o1 splits have an update event right at creation
  if (type === 'splitV2o1' || type === 'splitV2o2')
    return updateEvents.length > 1
  return updateEvents.length > 0
}

export const isV2SplitArbitraryTotalAllocation: (arg0: ISplit) => boolean = (
  split,
) => {
  return split.totalOwnership !== 1000000
}

export const ownershipOf: (arg0: IAddress, arg1: ISplit) => number = (
  address,
  split,
) =>
  (
    filter(split?.recipients, {
      address,
    }) as IRecipient[]
  ).reduce((acc, recipient) => acc + recipient.ownership, 0)

export const ownershipOfLiquidSplit: (
  arg0: IAddress,
  arg1: ILiquidSplit,
) => number = (address, liquidSplit) =>
  (
    filter(liquidSplit?.holders, {
      address,
    }) as IHolder[]
  ).reduce((acc, holder) => acc + holder.ownership, 0)

export const getTokenBalanceOwnership: (
  arg0: IAddress,
  arg1: ISplit | ILiquidSplit,
  arg2: string,
) => bigint = (address, split, token) => {
  const tokenBalance = split.balances[token]
  return getRecipientTokenBalance(address, split, tokenBalance)
}

export const getRecipientTokenBalance: (
  arg0: IAddress,
  arg1: ISplit | ILiquidSplit,
  arg2: bigint,
) => bigint = (address, split, tokenBalance) => {
  const ownership =
    split.type === 'liquidSplit'
      ? ownershipOfLiquidSplit(address, split)
      : ownershipOf(address, split)
  if (!tokenBalance) return ZERO

  const totalOwnership = BigInt(split.totalOwnership)

  return (
    (((tokenBalance * (totalOwnership - BigInt(split.distributorFee))) /
      totalOwnership) *
      BigInt(ownership)) /
    totalOwnership
  )
}

export const hashSplitV2: (
  arg0: IAddress[],
  arg1: bigint[],
  arg2: bigint,
  arg3: number,
) => string = (
  accounts,
  percentAllocations,
  totalAllocations,
  distributorFee,
) => {
  return keccak256(
    encodePacked(
      ['address[]', 'uint256[]', 'uint256', 'uint16'],
      [accounts, percentAllocations, totalAllocations, distributorFee],
    ),
  )
}

export const hashSplitV1: (
  arg0: IAddress[],
  arg1: number[],
  arg2: number,
) => string = (accounts, percentAllocations, distributorFee) => {
  return keccak256(
    encodePacked(
      ['address[]', 'uint32[]', 'uint32'],
      [accounts, percentAllocations, distributorFee],
    ),
  )
}

// The hash the contract keeps of a split's recipients and fee. It is over
// every recipient in the contract's own order, so it is only right for a
// split whose recipients are all loaded.
export const splitHash = (split: ISplit): string => {
  const recipients = sortBy(split.recipients, (r) => r.index ?? 0)
  const [accounts, percentAllocations] =
    getAccountsAndPercentAllocations(recipients)
  if (split.type === 'split')
    return hashSplitV1(accounts, percentAllocations, split.distributorFee)
  const allocations = percentAllocations.map((value) =>
    getBigNumberFromPercent(value, split.totalOwnership),
  )
  return hashSplitV2(
    accounts,
    allocations,
    allocations.reduce((a, b) => a + b, 0n),
    split.distributorFee,
  )
}

export const sortRecipients: (
  arg0: {
    address: IAddress
    ownership: number
  }[],
  arg1?: IAddress,
) => IRecipient[] = (recipients, account) => {
  return sortBy(recipients, [
    (r) => -(r.address === account),
    (r) => -r.ownership,
  ])
}

export const getAccountsAndPercentAllocations: (
  arg0: IRecipient[],
  arg1?: boolean,
) => [IAddress[], number[]] = (recipients, shouldSort = false) => {
  const accounts: IAddress[] = []
  const percentAllocations: number[] = []

  const recipientsCopy = recipients.slice()

  if (shouldSort) {
    recipientsCopy.sort((a, b) => {
      if (a.address.toLowerCase() > b.address.toLowerCase()) return 1
      return -1
    })
  }

  recipientsCopy.forEach((recipient) => {
    accounts.push(recipient.address)
    percentAllocations.push(recipient.ownership)
  })

  return [accounts, percentAllocations]
}

export const getSplitEarnings: (arg0: {
  balances: IBalance
  distributions: IBalance
}) => IBalance = (split) => {
  return mergeWith(
    {},
    split.balances,
    split.distributions,
    (o, s) => (o ?? ZERO) + s,
  )
}

const DISTRIBUTE_ETH_NTH_GAS_ESTIMATES = [
  [2, 57390],
  [5, 77119],
  [10, 110069],
  [25, 208574],
  [50, 373070],
  [100, 702505],
  [200, 1363420],
  [500, 3360624],
]

const getDistributeEthNthGasFee: (arg0: number) => number = (numRecipients) => {
  if (numRecipients < 2) throw new Error('Minimum of 2 recipients required')
  if (numRecipients >= 500)
    return DISTRIBUTE_ETH_NTH_GAS_ESTIMATES[
      DISTRIBUTE_ETH_NTH_GAS_ESTIMATES.length - 1
    ][1]

  // eslint-disable-next-line no-loops/no-loops
  for (let i = 0; i < DISTRIBUTE_ETH_NTH_GAS_ESTIMATES.length; i++) {
    const [recipients, gasFee] = DISTRIBUTE_ETH_NTH_GAS_ESTIMATES[i]
    if (recipients === numRecipients) return gasFee

    if (recipients > numRecipients) {
      const [prevRecipients, prevGasFee] =
        DISTRIBUTE_ETH_NTH_GAS_ESTIMATES[i - 1]
      const percentLower =
        (recipients - numRecipients) / (recipients - prevRecipients)
      const percentUpper = 1 - percentLower

      return round(prevGasFee * percentLower + gasFee * percentUpper)
    }
  }

  throw new Error('Should never make it down here')
}

const distributionThresholdToFee = (
  chainId: SupportedChainId | undefined,
  threshold: number,
  numRecipients: number,
): number => {
  if (numRecipients < 2) return -1
  if (threshold === 0) return 0
  const gasFee = getDistributeEthNthGasFee(numRecipients)
  const gasPrice = getGasPrice(chainId)
  const ethGasFee = (gasFee * gasPrice) / GWEI_TO_ETH
  return round((ethGasFee / threshold) * 100, DISTRIBUTOR_FEE_MAX_DECIMALS)
}

const getSplitType: (arg0: ISplit | ILiquidSplit) => string = (split) => {
  if (split.type === 'liquidSplit') return 'liquid'
  if (split.type === 'splitV2') return 'splitV2'
  if (split.type === 'splitV2o1') return 'splitV2o1'
  if (split.type === 'splitV2o2') return 'splitV2o2'

  if (!split.controller || split.controller === ADDRESS_ZERO) return 'immutable'
  return 'mutable'
}

export const isSponsorshipAddress: (arg0: IAddress) => boolean = (address) => {
  return (
    address === SPLITS_ADDRESS ||
    address === SPLITS_DONATION_ADDRESS ||
    address === SPLITS_SAVINGS_ADDRESS
  )
}

const isSponsorshipRecipient: (arg0: { address: IAddress }) => boolean = (
  recipient,
) => {
  return isSponsorshipAddress(recipient.address)
}

export const getSplitSponsorshipPercentage: (
  arg0: ISplit | ILiquidSplit,
) => number = (split) => {
  const roundingPrecision =
    split.type === 'liquidSplit'
      ? LIQUID_RECIPIENT_MAX_DECIMALS
      : SPLIT_RECIPIENT_MAX_DECIMALS
  const recipients =
    split.type === 'liquidSplit' ? split.holders : split.recipients
  return recipients.filter(isSponsorshipRecipient).reduce((acc, recipient) => {
    return (
      acc +
      round(
        (recipient.ownership / split.totalOwnership) * 100,
        roundingPrecision,
      )
    )
  }, 0)
}

export const isSplitSponsor: (arg0: ISplit | ILiquidSplit) => boolean = (
  split,
) => {
  return getSplitSponsorshipPercentage(split) > SPONSORSHIP_THRESHOLD
}

export const getSplitRouterParams: (
  arg0: ISplit | ILiquidSplit,
  arg1?: IAddress,
) => string = (split, account) => {
  const type = getSplitType(split)
  const distributorFee = split.distributorFee
  const controller = isSplit(split) ? split.controller : ADDRESS_ZERO

  const [addresses, allocations] =
    split.type === 'liquidSplit'
      ? sortRecipients(split.holders, account).reduce(
          (acc, holder) => {
            acc[0].push(holder.address)
            acc[1].push(holder.ownership)
            return acc
          },
          [[] as string[], [] as number[]],
        )
      : split.recipients.reduce(
          (acc, recipient) => {
            acc[0].push(recipient.address)
            acc[1].push(recipient.ownership)

            return acc
          },
          [[] as string[], [] as number[]],
        )

  return `type=${type}&distributorFee=${distributorFee}&controller=${controller}&addresses=${addresses.join(
    ',',
  )}&allocations=${allocations.join(',')}&sponsor=${false}`
}

export const isDistributeAndWithdrawForAllChain: (
  arg0?: SupportedChainId,
) => boolean = (chainId) => {
  if (!chainId) return false

  const supportedChains: SupportedChainId[] = [polygon.id]
  return supportedChains.includes(chainId)
}

export const isValidSplit: (
  arg0: IRecipient[],
  arg1: string,
  arg2: number,
) => boolean = (recipients, controller, distributorFee) => {
  if (!isAddress(controller)) return false

  if (distributorFee === undefined) return false
  const formattedDistributorFee = round(
    distributorFee,
    DISTRIBUTOR_FEE_MAX_DECIMALS,
  )
  if (
    formattedDistributorFee < MIN_DISTRIBUTOR_FEE ||
    formattedDistributorFee > MAX_DISTRIBUTOR_FEE
  )
    return false

  let ownershipSum = 0
  const uniqueAddresses = new Set()
  const recipientValidation = recipients.reduce((acc, recipient) => {
    if (!acc) return false

    if (!isAddress(recipient.address)) return false
    if (recipient.ownership === undefined) return false
    if (recipient.ownership < 0 || recipient.ownership >= 100) return false

    ownershipSum += recipient.ownership
    uniqueAddresses.add(recipient.address)

    return true
  }, true)

  if (!recipientValidation) return false
  if (round(ownershipSum, 10000) !== 100) return false
  if (uniqueAddresses.size !== recipients.length) return false

  return true
}

const getRecipientSortedAddressesAndAllocations = (
  recipients: IRecipient[],
): [IAddress[], number[]] => {
  const accounts: IAddress[] = []
  const percentAllocations: number[] = []

  const sortedRecipients = sortBy(recipients, (r) => r.address.toLowerCase())

  sortedRecipients.map((value) => {
    accounts.push(value.address)
    percentAllocations.push(value.ownership)
  })

  return [accounts, percentAllocations]
}

export const getImmutableSplitHash: (
  arg0: IRecipient[],
  arg2: number,
) => string = (recipients, distributorFee) => {
  const [sortedAddresses, sortedPercentAllocations] =
    getRecipientSortedAddressesAndAllocations(recipients)

  const formattedDistributorFee =
    round(Number(PERCENTAGE_SCALE) * distributorFee) / 100

  const splitHash = hashSplitV1(
    sortedAddresses,
    sortedPercentAllocations.map(
      (p) => round(Number(PERCENTAGE_SCALE) * p) / 100,
    ),
    formattedDistributorFee,
  )

  return splitHash
}

export const addSponsorshipRecipient: (
  arg0: IRecipient[],
  arg1: boolean,
  arg2: number,
) => IRecipient[] = (recipients, isLiquidSplit, sponsorshipPercentage) => {
  const roundingPrecision = isLiquidSplit
    ? LIQUID_RECIPIENT_MAX_DECIMALS
    : SPLIT_RECIPIENT_MAX_DECIMALS
  const newRecipients = recipients.map((r) => {
    return {
      ...r,
      ownership: round(
        r.ownership - r.ownership * (sponsorshipPercentage / 100),
        roundingPrecision,
      ),
    }
  })
  const splitsDonationOwnership = round(
    100 - sumBy(newRecipients, 'ownership'),
    roundingPrecision,
  )
  const existingDonationIndex = recipients.findIndex(
    (r) => r.address.toLowerCase() === SPLITS_SAVINGS_ADDRESS.toLowerCase(),
  )
  if (existingDonationIndex === -1) {
    return [
      ...newRecipients,
      {
        address: SPLITS_SAVINGS_ADDRESS,
        ens: 'splits.eth',
        ownership: splitsDonationOwnership,
      },
    ]
  } else {
    newRecipients[existingDonationIndex].ownership = round(
      newRecipients[existingDonationIndex].ownership + splitsDonationOwnership,
      roundingPrecision,
    )
    return newRecipients
  }
}

export const getUpdateSplitBytes = (
  chainId: SupportedChainId,
  splitAddress: IAddress,
  sortedAddresses: IAddress[],
  sortedPercentAllocations: bigint[],
  distributorFee: bigint,
): string => {
  const calldata = encodeFunctionData({
    abi: splitMainEthereumAbi,
    functionName: 'updateSplit',
    args: [
      splitAddress,
      sortedAddresses,
      sortedPercentAllocations.map((val) => Number(val)),
      Number(distributorFee),
    ],
  })

  return calldata
}

const getDefaultDistributionThreshold = (
  chainId: SupportedChainId | undefined,
): number => {
  return chainId
    ? (CHAIN_INFO[chainId].defaultDistributionThreshold ??
        DEFAULT_DISTRIBUTION_THRESHOLD)
    : DEFAULT_DISTRIBUTION_THRESHOLD
}

export const getDefaultDistributionFee = (
  chainId: SupportedChainId | undefined,
  numRecipients: number,
): number => {
  const defaultDistributionThreshold = getDefaultDistributionThreshold(chainId)
  return distributionThresholdToFee(
    chainId,
    defaultDistributionThreshold,
    numRecipients,
  )
}

const getGasPrice = (chainId: SupportedChainId | undefined): number => {
  return chainId
    ? (CHAIN_INFO[chainId].gasPriceGwei ?? DEFAULT_GAS_PRICE_GWEI)
    : DEFAULT_GAS_PRICE_GWEI
}

export const isSplit = (account?: IAccountType): account is ISplit => {
  return isSplitType(account?.type)
}

export const isSplitType = (type?: string) => {
  if (!type) return false

  return isSplitV2Type(type) || type === 'split'
}

export const isSplitV2Type = (type?: string): type is SplitV2Versions => {
  if (!type) return false
  return ['splitV2', 'splitV2o1', 'splitV2o2'].includes(type)
}

/**
 * @param version - The version of the split to get. If not provided it returns the default version.
 * @returns The version of the split to use. If the version is invalid it returns the default version. An invalid version is one that is not a valid split v2 version.
 */
export const getSplitV2Version = (version: string | null): SplitV2Versions => {
  if (!version) return DEFAULT_SPLIT_VERSION

  if (isSplitV2Type(version)) return version

  return DEFAULT_SPLIT_VERSION
}

const DEFAULT_SPLIT_VERSION = 'splitV2o2'
