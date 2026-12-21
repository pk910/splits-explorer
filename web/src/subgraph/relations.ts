// The contracts an address has a role in, as its own object lists them.
//
// A page used to load every related contract in full to show a table of
// them. The address's object now says what the table needs: the contract's
// type, the address's share, the fee, the direction, whether it is paused,
// and when it was last active. From that a partial account is made for each
// related contract: enough for the table and for working out what the
// address can collect from it, not enough to show the contract itself,
// which is loaded when somebody opens it.

import { gql } from '@urql/core'

import { ADDRESS_ZERO } from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import { PERCENTAGE_SCALE } from '~/constants/splits'
import {
  DistributeDirection,
  IAccountType,
  IAddress,
  ILiquidSplit,
  IPassThroughWallet,
  ISplit,
  ISubgraphAccount,
  ISwapper,
  IVestingModule,
  IWaterfallModule,
  SplitType,
} from '~/types'
import { getAddress } from '~/utils/addresses'

export const RELATION_FIELDS_FRAGMENT = gql`
  fragment RelationFieldsFragment on Relation {
    role
    contract
    contractType
    parentEntityType
    idx
    ownership
    totalOwnership
    distributorFee
    distributeDirection
    paused
    split
    sinceBlock
  }
`

export type GqlRelation = {
  role: string
  contract: string
  contractType: IAccountType['type'] | null
  parentEntityType: string | null
  idx: number
  ownership: string
  totalOwnership: string
  distributorFee: string
  distributeDirection: 'push' | 'pull' | null
  paused: boolean
  split: string | null
  sinceBlock: number
}

const SPLIT_TYPES = ['split', 'splitV2', 'splitV2o1', 'splitV2o2']

type Related = Required<Omit<ISubgraphAccount, 'account'>>

// The address lists an account carries about its related contracts.
type RelatedAddresses = {
  [list in keyof Related]: IAddress[]
}

// Builds the partial accounts of an address's related contracts.
// `earnedTokens` gives, per contract, the tokens the address has earned
// from it: the tokens worth reading that contract's balance for.
export const relatedFromRelations = (
  relations: GqlRelation[],
  viewer: IAddress,
  chainId: SupportedChainId,
  earnedTokens: (contract: IAddress) => string[],
): { related: Related; addresses: RelatedAddresses } => {
  const related: Related = {
    upstreamSplits: [],
    upstreamWaterfalls: [],
    upstreamVesting: [],
    upstreamLiquidSplits: [],
    upstreamSwappers: [],
    upstreamPassThroughWallets: [],
    controllingSplits: [],
    pendingControlSplits: [],
    ownedSwappers: [],
    ownedPassThroughWallets: [],
  }

  // The newest relations come first.
  relations.forEach((relation) => {
    const type = relation.contractType
    if (!type) return
    const address = getAddress(relation.contract)
    const shared = {
      address,
      chainId,
      // The block in which the address got its role: what a list of related
      // contracts is sorted by. When the contract itself was last active is
      // in the contract's data, not in the relation.
      latestBlock: relation.sinceBlock,
      latestActivity: 0,
      parentEntityType: relation.parentEntityType ?? undefined,
      contractEarnings: {},
      balances: {},
      splitmainBalances: {},
      warehouseBalances: {},
      distributions: {},
      isPartial: true,
      balanceTokens: [] as string[],
    }
    const isSplitType = SPLIT_TYPES.includes(type)

    const split = (overrides: Partial<ISplit>): ISplit => ({
      ...shared,
      type: type as SplitType,
      recipients: [],
      totalOwnership:
        Number(relation.totalOwnership) || Number(PERCENTAGE_SCALE),
      distributorFee: Number(relation.distributorFee),
      distributionsPaused: relation.paused,
      distributeDirection:
        relation.distributeDirection === 'pull'
          ? DistributeDirection.Pull
          : DistributeDirection.Push,
      controller: ADDRESS_ZERO,
      newPotentialController: ADDRESS_ZERO,
      // The hash is over all recipients, which a partial account lacks.
      hash: '',
      ...overrides,
    })

    switch (relation.role) {
      case 'recipient': {
        if (!isSplitType) return
        // An address can be a recipient of the same split more than once.
        const known = related.upstreamSplits.find((s) => s.address === address)
        const entry = { address: viewer, ownership: Number(relation.ownership) }
        if (known) known.recipients.push(entry)
        else {
          related.upstreamSplits.push(
            split({
              recipients: [entry],
              balanceTokens: earnedTokens(address),
            }),
          )
        }
        return
      }
      case 'holder': {
        if (type !== 'liquidSplit') return
        const total = Number(relation.totalOwnership)
        related.upstreamLiquidSplits.push({
          ...shared,
          type: 'liquidSplit',
          splitId: getAddress(relation.split ?? ADDRESS_ZERO),
          distributorFee: Number(relation.distributorFee),
          // Holdings as a share of the whole, on the scale the app uses.
          holders: [
            {
              address: viewer,
              ownership:
                total > 0
                  ? (Number(relation.ownership) * Number(PERCENTAGE_SCALE)) /
                    total
                  : 0,
            },
          ],
          totalOwnership: Number(PERCENTAGE_SCALE),
          isFactoryGenerated: false,
          balanceTokens: earnedTokens(address),
        } as ILiquidSplit)
        return
      }
      case 'trancheRecipient':
      case 'nonWaterfallRecipient': {
        if (type !== 'waterfall') return
        if (related.upstreamWaterfalls.some((w) => w.address === address))
          return
        related.upstreamWaterfalls.push({
          ...shared,
          type: 'waterfall',
          token: ADDRESS_ZERO,
          tranches: [],
          nonWaterfallRecipient: ADDRESS_ZERO,
        } as IWaterfallModule)
        return
      }
      case 'beneficiary': {
        if (type === 'vesting') {
          related.upstreamVesting.push({
            ...shared,
            type: 'vesting',
            beneficiary: viewer,
            vestingPeriod: 0,
          } as IVestingModule)
        } else if (type === 'swapper') {
          related.upstreamSwappers.push(
            swapper(shared, { beneficiary: viewer }),
          )
        }
        return
      }
      case 'passThrough': {
        if (type !== 'passThroughWallet') return
        related.upstreamPassThroughWallets.push(
          wallet(shared, { passThroughAccount: viewer }),
        )
        return
      }
      case 'controller': {
        if (isSplitType) {
          related.controllingSplits.push(split({ controller: viewer }))
        }
        return
      }
      case 'pendingController': {
        if (isSplitType) {
          related.pendingControlSplits.push(
            split({ newPotentialController: viewer }),
          )
        }
        return
      }
      case 'owner': {
        if (type === 'swapper') {
          related.ownedSwappers.push(swapper(shared, { owner: viewer }))
        } else if (type === 'passThroughWallet') {
          related.ownedPassThroughWallets.push(
            wallet(shared, { owner: viewer }),
          )
        }
        return
      }
    }
  })

  const addresses = Object.fromEntries(
    Object.entries(related).map(([list, accounts]) => [
      list,
      accounts.map((account) => account.address),
    ]),
  ) as RelatedAddresses

  return { related, addresses }
}

type Shared = Pick<
  ISwapper,
  | 'address'
  | 'chainId'
  | 'latestBlock'
  | 'latestActivity'
  | 'balances'
  | 'splitmainBalances'
  | 'warehouseBalances'
  | 'distributions'
  | 'contractEarnings'
>

const swapper = (shared: Shared, overrides: Partial<ISwapper>): ISwapper =>
  ({
    ...shared,
    type: 'swapper',
    balanceQuoteAmounts: {},
    swapBalances: {},
    owner: ADDRESS_ZERO,
    beneficiary: ADDRESS_ZERO,
    tokenToBeneficiary: ADDRESS_ZERO,
    defaultScaledOfferFactor: 0,
    scaledOfferFactorOverrides: {},
    paused: false,
    ...overrides,
  }) as ISwapper

const wallet = (
  shared: Shared,
  overrides: Partial<IPassThroughWallet>,
): IPassThroughWallet =>
  ({
    ...shared,
    type: 'passThroughWallet',
    owner: ADDRESS_ZERO,
    passThroughAccount: ADDRESS_ZERO,
    balanceQuoteAmounts: {},
    paused: false,
    swapBalances: {},
    ...overrides,
  }) as IPassThroughWallet
