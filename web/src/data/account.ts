// Turns the file of an address into the account the pages show.

import { ADDRESS_ZERO, isLegacyNativeToken } from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import {
  TokenTable,
  toAccountType,
  toAddress,
  toBigInt,
  toContractKind,
  toNumber,
  toParentKind,
} from '~/data/convert'
import {
  Direction,
  Head,
  Member as MemberRecord,
  Oracle,
  OracleKind,
  SwapTotal,
  Total,
} from '~/data/records/splits/v1/files_pb'
import { Member, TokenTotal } from '~/data/types'
import {
  DistributeDirection,
  IAccountType,
  IAddress,
  IBalance,
  IChainlinkPairDetails,
  IHolder,
  ILiquidSplit,
  IOracle,
  IPassThroughWallet,
  IPassThroughWalletSwapBalance,
  IRecipient,
  ISplit,
  ISwapBalance,
  ISwapper,
  ISwapperScaledOfferFactorOverrides,
  IUniswapV3TWAPPairDetails,
  IUser,
  IVestingModule,
  IWaterfallModule,
  SplitType,
} from '~/types'

// The scale shares are shown on: a million is the whole.
const SCALE = 1_000_000
const totalOf = (total: Total, tokens: TokenTable): TokenTotal => ({
  token: tokens.address(total.token),
  earned: toBigInt(total.earned, total.earnedNegative),
  withdrawn: toBigInt(total.withdrawn, total.withdrawnNegative),
  splitmainBalance: toBigInt(
    total.splitMainBalance,
    total.splitMainBalanceNegative,
  ),
  warehouseBalance: toBigInt(
    total.warehouseBalance,
    total.warehouseBalanceNegative,
  ),
  distributed: toBigInt(total.distributed),
})

// The totals of the rows, without those the store may hold for a token
// face of the chain's own currency.
export const totalsOf = (
  chainId: number,
  rows: Total[],
  tokens: TokenTable,
): TokenTotal[] =>
  rows
    .map((row) => totalOf(row, tokens))
    .filter((total) => !isLegacyNativeToken(chainId, total.token))

export const memberOf = (member: MemberRecord, tokens: TokenTable): Member => ({
  address: toAddress(member.address),
  ownership: toNumber(member.share),
  type: toAccountType(member.type) ?? null,
  allocation: toBigInt(member.share),
  index: member.index,
  former: member.former,
  earned: tokens.balances(member.earned),
})

// The sums of an account by token, as the account types carry them.
export const balancesOf = (
  totals: TokenTotal[],
): Pick<IUser, 'withdrawn' | 'splitmainBalances' | 'warehouseBalances'> & {
  distributions: IBalance
} => {
  // The chain's own currency can have two totals, one under each of its
  // addresses; they are one token for the app.
  const pick = (
    field: keyof Omit<TokenTotal, 'token'>,
    held = false,
  ): IBalance =>
    totals.reduce((acc, total) => {
      // The contracts leave one unit of a balance behind to save gas. It
      // cannot be withdrawn and is not shown.
      const amount =
        held && total[field] > 0n ? total[field] - 1n : total[field]
      if (amount !== 0n) acc[total.token] = (acc[total.token] ?? 0n) + amount
      return acc
    }, {} as IBalance)
  return {
    withdrawn: pick('withdrawn'),
    splitmainBalances: pick('splitmainBalance', true),
    warehouseBalances: pick('warehouseBalance', true),
    distributions: pick('distributed'),
  }
}

// The recipients of a split as the app lists them, and what each member,
// former ones included, has earned.
export const recipientsOf = (
  members: Member[],
): {
  recipients: IRecipient[]
  recipientEarnings: { [recipient: string]: IBalance }
} => ({
  recipients: members
    .filter((member) => !member.former)
    .map(({ address, ownership, type, index }) => ({
      address,
      ownership,
      type,
      index,
    })),
  recipientEarnings: earningsOf(members),
})

const earningsOf = (members: Member[]): { [recipient: string]: IBalance } =>
  members.reduce(
    (acc, member) => {
      if (Object.keys(member.earned).length > 0)
        acc[member.address] = { ...acc[member.address], ...member.earned }
      return acc
    },
    {} as { [recipient: string]: IBalance },
  )

// The holders of a liquid split. A holding is stored on the scale shares
// are shown on, as a part of the whole supply, so a holder's share does not
// grow when other tokens lose their holder.
export const holdersOf = (
  members: Member[],
): {
  holders: IHolder[]
  recipientEarnings: { [recipient: string]: IBalance }
} => ({
  holders: members
    .filter((member) => !member.former)
    .map(({ address, ownership, type }) => ({ address, ownership, type })),
  recipientEarnings: earningsOf(members),
})

const swapBalancesOf = (
  totals: SwapTotal[],
  tokens: TokenTable,
): ISwapBalance =>
  totals.reduce((acc, total) => {
    const input = tokens.address(total.inputToken)
    total.outputs.forEach((output) => {
      const { token, amount } = tokens.amount(output)
      const id = `${input}-${token}`
      const sum = acc[id] ?? { inputAmount: 0n, outputAmount: 0n }
      acc[id] = {
        inputAmount: sum.inputAmount + toBigInt(total.inputAmount),
        outputAmount: sum.outputAmount + amount,
      }
    })
    return acc
  }, {} as ISwapBalance)

const walletSwapBalancesOf = (
  totals: SwapTotal[],
  tokens: TokenTable,
): IPassThroughWalletSwapBalance =>
  totals.reduce((acc, total) => {
    acc[tokens.address(total.inputToken)] = {
      inputAmount: toBigInt(total.inputAmount),
      outputs: tokens.balances(total.outputs),
    }
    return acc
  }, {} as IPassThroughWalletSwapBalance)

// The oracle a swapper names, from the oracle's own file.
export const oracleOf = (
  address: IAddress,
  oracle: Oracle | undefined,
  tokens: TokenTable,
): IOracle => {
  if (oracle?.kind === OracleKind.UNISWAP_V3_TWAP) {
    return {
      address,
      type: 'uniswapV3TWAP',
      defaultPeriod: toNumber(oracle.defaultPeriod),
      // A pair is quoted in both directions.
      pairDetails: oracle.pairs.reduce((acc, pair) => {
        const base = tokens.address(pair.base)
        const quote = tokens.address(pair.quote)
        const details = {
          pool: toAddress(pair.pool),
          fee: pair.fee,
          period: toNumber(pair.period),
        }
        acc[`${base}-${quote}`] = { base, quote, ...details }
        acc[`${quote}-${base}`] = { base: quote, quote: base, ...details }
        return acc
      }, {} as IUniswapV3TWAPPairDetails),
    }
  }
  if (oracle?.kind === OracleKind.CHAINLINK) {
    return {
      address,
      type: 'chainlink',
      ...(oracle.sequencerFeed && {
        sequencerFeed: toAddress(oracle.sequencerFeed),
      }),
      chainlinkPairDetails: oracle.pairs.reduce((acc, pair) => {
        const base = tokens.address(pair.base)
        const quote = tokens.address(pair.quote)
        acc[`${base}-${quote}`] = { base, quote }
        return acc
      }, {} as IChainlinkPairDetails),
    }
  }
  return { address, type: 'unknown' }
}

// The account of a head file. An address that only holds roles or only
// has activity has a file without an account part: it is a user. Undefined
// for a file that is not an account of the protocol (an oracle).
export const accountOfHead = (
  chainId: SupportedChainId,
  address: IAddress,
  head: Head,
  tokens: TokenTable,
): IAccountType | undefined => {
  const type = head.account ? toAccountType(head.account.type) : 'user'
  if (!type) return undefined

  const totalRows = totalsOf(chainId, head.totals?.rows ?? [], tokens)
  const memberRows = (head.members?.rows ?? []).map((row) =>
    memberOf(row, tokens),
  )
  const newest = head.activity?.lines[0]
  const sums = balancesOf(totalRows)

  const shared = {
    address,
    chainId,
    latestBlock: Number(newest?.block ?? head.account?.createdBlock ?? 0),
    latestActivity: Number(newest?.timestamp ?? 0),
    parentEntityType: head.account && toParentKind(head.account.parent),
    contractEarnings: {},
    ...(head.members && { memberCount: head.members.count }),
  }
  const contract = {
    ...shared,
    balances: {},
    splitmainBalances: sums.splitmainBalances,
    warehouseBalances: sums.warehouseBalances,
    distributions: sums.distributions,
    // Every token the store names for the contract, also one it lists
    // without any sum because the contract was seen to hold it.
    balanceTokens: totalRows.map((total) => total.token),
  }

  switch (head.contract.case) {
    case 'split': {
      const split = head.contract.value
      const liquidSplit = toAddress(split.liquidSplit)
      return {
        ...contract,
        type: type as SplitType,
        ...recipientsOf(memberRows),
        totalOwnership: toNumber(split.totalAllocation) || SCALE,
        distributorFee: toNumber(split.distributorFee),
        distributionsPaused: split.paused,
        distributeDirection:
          split.direction === Direction.PULL
            ? DistributeDirection.Pull
            : DistributeDirection.Push,
        controller: toAddress(split.controller),
        newPotentialController: toAddress(split.pendingController),
        ...(liquidSplit !== ADDRESS_ZERO && { liquidSplitId: liquidSplit }),
        ...(split.recipientsUnknown && { recipientsUnknown: true }),
      } satisfies ISplit
    }
    case 'liquidSplit': {
      const liquid = head.contract.value
      return {
        ...contract,
        type: 'liquidSplit',
        splitId: toAddress(liquid.split),
        distributorFee: toNumber(liquid.distributorFee),
        ...holdersOf(memberRows),
        totalOwnership: SCALE,
        isFactoryGenerated: liquid.factoryCreated,
      } satisfies ILiquidSplit
    }
    case 'waterfall': {
      const waterfall = head.contract.value
      return {
        ...contract,
        type: 'waterfall',
        token: tokens.address(waterfall.token),
        tranches: waterfall.tranches.map((tranche) => ({
          startAmount: toBigInt(tranche.start),
          size: tranche.size === undefined ? undefined : toBigInt(tranche.size),
          claimedAmount: toBigInt(tranche.claimed),
          // Worked out from the module's balance once that is read.
          fundedAmount: 0n,
          recipient: toAddress(tranche.recipient),
          recipientType: toAccountType(tranche.recipientType) ?? null,
        })),
        nonWaterfallRecipient: toAddress(waterfall.nonWaterfallRecipient),
      } satisfies IWaterfallModule
    }
    case 'vesting': {
      const vesting = head.contract.value
      return {
        ...contract,
        type: 'vesting',
        beneficiary: toAddress(vesting.beneficiary),
        vestingPeriod: toNumber(vesting.period),
        streams: vesting.streams.map((stream) => ({
          streamId: Number(stream.id),
          startTime: Number(stream.startTime),
          totalAmount: toBigInt(stream.total),
          claimedAmount: toBigInt(stream.claimed),
          token: tokens.address(stream.token),
        })),
      } satisfies IVestingModule
    }
    case 'swapper': {
      const swapper = head.contract.value
      return {
        ...contract,
        type: 'swapper',
        balanceQuoteAmounts: {},
        swapBalances: swapBalancesOf(swapper.swapTotals, tokens),
        owner: toAddress(swapper.owner),
        beneficiary: toAddress(swapper.beneficiary),
        tokenToBeneficiary: tokens.address(swapper.outputToken),
        defaultScaledOfferFactor: toNumber(swapper.defaultOfferFactor),
        scaledOfferFactorOverrides: swapper.overrides.reduce((acc, pair) => {
          const base = tokens.address(pair.base)
          const quote = tokens.address(pair.quote)
          acc[`${base}-${quote}`] = {
            base,
            quote,
            scaledOfferFactor: toNumber(pair.offerFactor),
          }
          return acc
        }, {} as ISwapperScaledOfferFactorOverrides),
        // The oracle's kind and pairs are in the oracle's own file.
        oracle: { address: toAddress(swapper.oracle), type: 'unknown' },
        paused: swapper.paused,
      } satisfies ISwapper
    }
    case 'passThroughWallet': {
      const wallet = head.contract.value
      return {
        ...contract,
        type: 'passThroughWallet',
        owner: toAddress(wallet.owner),
        passThroughAccount: toAddress(wallet.passThroughAccount),
        balanceQuoteAmounts: {},
        paused: wallet.paused,
        swapBalances: walletSwapBalancesOf(wallet.swapTotals, tokens),
      } satisfies IPassThroughWallet
    }
    default:
      return {
        ...shared,
        type: 'user',
        withdrawn: sums.withdrawn,
        splitmainBalances: sums.splitmainBalances,
        warehouseBalances: sums.warehouseBalances,
      } satisfies IUser
  }
}

// What kind of contract a head file describes.
export const kindOfHead = (head: Head) =>
  head.account ? toContractKind(head.account.type) : undefined
