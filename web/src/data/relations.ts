// The contracts in which an address has a role, and the accounts the app
// lists for them.
//
// A role names the contract, its type and the share the address has in
// it. That is enough to list the contract and to work out the address's
// part of the contract's balances; everything else about the contract is
// in the contract's own file, read when it is opened.

import { ADDRESS_ZERO } from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import {
  toAccountType,
  toAddress,
  toBigInt,
  toParentKind,
} from '~/data/convert'
import {
  Relation as RelationRecord,
  Role,
} from '~/data/records/splits/v1/files_pb'
import { Relation, RelationRole } from '~/data/types'
import {
  DistributeDirection,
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

const SCALE = 1_000_000

const ROLES: { [role in Role]?: RelationRole } = {
  [Role.RECIPIENT]: 'recipient',
  [Role.CONTROLLER]: 'controller',
  [Role.PENDING_CONTROLLER]: 'pendingController',
  [Role.OWNER]: 'owner',
  [Role.BENEFICIARY]: 'beneficiary',
  [Role.PASS_THROUGH]: 'passThrough',
  [Role.HOLDER]: 'holder',
  [Role.TRANCHE_RECIPIENT]: 'trancheRecipient',
  [Role.NON_WATERFALL_RECIPIENT]: 'nonWaterfallRecipient',
}

// The roles of a file, in the file's order. Roles in contracts the app has
// no page for are left out.
export const relationsOf = (
  chainId: SupportedChainId,
  rows: RelationRecord[],
): Relation[] =>
  rows.flatMap((row) => {
    const type = toAccountType(row.contractType)
    const role = ROLES[row.role]
    if (!type || !role) return []
    return [
      {
        address: toAddress(row.contract),
        chainId,
        type,
        parentEntityType: toParentKind(row.parent),
        role,
        ...(row.share.length > 0 && { share: toBigInt(row.share) }),
        ...(row.shareTotal.length > 0 && {
          shareTotal: toBigInt(row.shareTotal),
        }),
        since: Number(row.sinceBlock),
        ended: row.ended,
      },
    ]
  })

export type Related = Required<Omit<ISubgraphAccount, 'account'>>

// The address lists an account carries about its related contracts.
export type RelatedAddresses = {
  [list in keyof Related]: IAddress[]
}

const SPLIT_TYPES = ['split', 'splitV2', 'splitV2o1', 'splitV2o2']

// Builds the accounts of an address's related contracts from its current
// roles. `balanceTokens` are the tokens worth reading a contract's balance
// for: the ones the address has had anything in.
export const relatedOf = (
  relations: Relation[],
  viewer: IAddress,
  balanceTokens: string[],
  viewerType?: string,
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

  relations.forEach((relation) => {
    if (relation.ended) return
    const { address, chainId, type } = relation
    const shared = {
      address,
      chainId,
      // The block in which the address got its role: what a list of related
      // contracts is sorted by.
      latestBlock: relation.since,
      latestActivity: 0,
      parentEntityType: relation.parentEntityType,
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
      totalOwnership: Number(relation.shareTotal ?? 0n) || SCALE,
      distributorFee: 0,
      distributionsPaused: false,
      distributeDirection: DistributeDirection.Push,
      controller: ADDRESS_ZERO,
      newPotentialController: ADDRESS_ZERO,
      ...overrides,
    })
    const swapper = (overrides: Partial<ISwapper>): ISwapper =>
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

    switch (relation.role) {
      case 'recipient': {
        if (!isSplitType) return
        // The split that pays out for a liquid split has the liquid
        // split's holders as recipients. They see the liquid split.
        if (relation.parentEntityType === 'liquidSplit') return
        // An address can be a recipient of the same split more than once.
        const known = related.upstreamSplits.find((s) => s.address === address)
        const entry = {
          address: viewer,
          ownership: Number(relation.share ?? 0n),
        }
        if (known) known.recipients.push(entry)
        else
          related.upstreamSplits.push(
            split({ recipients: [entry], balanceTokens }),
          )
        return
      }
      case 'holder': {
        if (type !== 'liquidSplit') return
        const total = Number(relation.shareTotal ?? 0n)
        related.upstreamLiquidSplits.push({
          ...shared,
          type: 'liquidSplit',
          splitId: ADDRESS_ZERO,
          distributorFee: 0,
          // The holding and the whole it is a part of, as whole numbers:
          // amounts are worked out from them without a fraction.
          holders: [
            {
              address: viewer,
              ownership: total > 0 ? Number(relation.share ?? 0n) : 0,
            },
          ],
          totalOwnership: total > 0 ? total : SCALE,
          isFactoryGenerated: false,
          balanceTokens,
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
        if (type === 'vesting')
          related.upstreamVesting.push({
            ...shared,
            type: 'vesting',
            beneficiary: viewer,
            vestingPeriod: 0,
          } as IVestingModule)
        else if (type === 'swapper')
          related.upstreamSwappers.push(swapper({ beneficiary: viewer }))
        return
      }
      case 'passThrough': {
        if (type === 'passThroughWallet')
          related.upstreamPassThroughWallets.push(
            wallet({ passThroughAccount: viewer }),
          )
        return
      }
      case 'controller': {
        // A liquid split controls the split that pays out for it. That
        // split is part of the liquid split, not a contract of its own
        // there.
        if (
          viewerType === 'liquidSplit' &&
          relation.parentEntityType === 'liquidSplit'
        )
          return
        if (isSplitType)
          related.controllingSplits.push(split({ controller: viewer }))
        return
      }
      case 'pendingController': {
        if (isSplitType)
          related.pendingControlSplits.push(
            split({ newPotentialController: viewer }),
          )
        return
      }
      case 'owner': {
        if (type === 'swapper')
          related.ownedSwappers.push(swapper({ owner: viewer }))
        else if (type === 'passThroughWallet')
          related.ownedPassThroughWallets.push(wallet({ owner: viewer }))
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
