// Turns the records of a folded account into the row objects the GraphQL
// resolvers expect: the rows of the Splits database (src/gql/db/types), with
// camel-case column names, `_gsChain` as the chain's indexer name, addresses
// as 0x-prefixed lower-case hex and amounts as decimal strings.
//
// The ids are the ones the Splits subgraph gave these rows. The Go package
// `verify` rebuilds the same rows to compare a store with the dump it was
// imported from (indexer/verify/rows.go); the two must agree.

import {
  AccountEventType,
  AccountType,
  DistributeDirection,
  OracleType,
  ParentEntityType,
  TokenAmountKind,
} from '~/spx/records/spx/v1/records_pb'

import type { State } from '~/spx/account'
import type {
  ChainlinkPairDetail,
  Event,
  OracleBase,
  PassThroughSwapBalance,
  Relation,
  Token,
} from '~/spx/records/spx/v1/records_pb'

// The subgraph's names of the enum values, by value (indexer/spxpb/names.go).
const ACCOUNT_TYPE_NAMES = [
  '',
  'user',
  'split',
  'splitV2',
  'splitV2o1',
  'splitV2o2',
  'vesting',
  'waterfall',
  'liquidSplit',
  'swapper',
  'passThroughWallet',
]
const PARENT_ENTITY_TYPE_NAMES = ['', 'liquidSplit', 'recoup', 'diversifier']
const DISTRIBUTE_DIRECTION_NAMES = ['', 'push', 'pull']
const ORACLE_TYPE_NAMES = ['', 'uniswapV3TWAP', 'chainlink', 'unknown']
const EVENT_TYPE_NAMES = [
  '',
  'setSplitEvent',
  'recipientAddedEvent',
  'recipientRemovedEvent',
  'distributionFeeUpdatedEvent',
  'distributionPausedEvent',
  'distributionEvent',
  'receiveDistributionEvent',
  'distributeDistributionEvent',
  'withdrawalEvent',
  'tokenWithdrawalEvent',
  'controlTransferEvent',
  'fromUserControlTransferEvent',
  'toUserControlTransferEvent',
  'createVestingModuleEvent',
  'createVestingStreamEvent',
  'releaseVestingFundsEvent',
  'receiveVestedFundsEvent',
  'createWaterfallModuleEvent',
  'waterfallRecipientAddedEvent',
  'waterfallFundsEvent',
  'receiveWaterfallFundsEvent',
  'recoverNonWaterfallFundsEvent',
  'receiveNonWaterfallFundsEvent',
  'createLiquidSplitEvent',
  'nftTransferEvent',
  'nftAddedEvent',
  'nftRemovedEvent',
  'createSwapperEvent',
  'updateSwapperBeneficiaryEvent',
  'swapperBeneficiaryAddedEvent',
  'swapperBeneficiaryRemovedEvent',
  'updateSwapperTokenEvent',
  'updateSwapperOracleEvent',
  'updateDefaultScaledOfferFactorEvent',
  'updateScaledOfferFactorOverridesEvent',
  'swapFundsEvent',
  'receiveSwappedFundsEvent',
  'createPassThroughWalletEvent',
  'updatePassThroughAccountEvent',
  'passThroughFundsEvent',
  'receivePassThroughFundsEvent',
  'receiveOwnerSwappedDiversifierFundsEvent',
  'ownerSwapDiversifierFundsEvent',
  'warehouseReceivedTransferEvent',
  'warehouseSentTransferEvent',
  'warehouseTransferEvent',
  'warehouseWithdrawEvent',
  'warehouseApprovalEvent',
  'warehouseNonceInvalidationEvent',
  'warehouseOperatorSetEvent',
  'warehouseWithdrawConfigUpdateEvent',
  'walletExecCallEvent',
  'ownershipTransferredEvent',
]

const nameOf = (names: string[], value: number): string | null =>
  names[value] || null

export const accountTypeName = (type: AccountType) =>
  nameOf(ACCOUNT_TYPE_NAMES, type)
export const eventTypeName = (type: AccountEventType) =>
  nameOf(EVENT_TYPE_NAMES, type)
const parentName = (type: ParentEntityType) =>
  nameOf(PARENT_ENTITY_TYPE_NAMES, type)
const directionName = (direction: DistributeDirection) =>
  nameOf(DISTRIBUTE_DIRECTION_NAMES, direction)
const oracleTypeName = (type: OracleType) => nameOf(ORACLE_TYPE_NAMES, type)

const hex = (bytes: Uint8Array): string => {
  let out = ''
  for (let i = 0; i < bytes.length; i++) {
    out += bytes[i].toString(16).padStart(2, '0')
  }
  return out
}

export const address = (bytes: Uint8Array): string => `0x${hex(bytes)}`

// Amounts are big-endian bytes without leading zeros; empty is zero.
export const amountValue = (bytes: Uint8Array): bigint =>
  bytes.length === 0 ? 0n : BigInt(`0x${hex(bytes)}`)

export const decimal = (bytes: Uint8Array): string =>
  amountValue(bytes).toString()

const optional = <T, R>(
  value: T | undefined,
  map: (value: T) => R,
): R | null => (value === undefined ? null : map(value))

// Every row has these. Goldsky's row id (`_gsGid`) is not stored.
type Base = { id: string; _gsChain: string; _gsGid: string }

const base = (chain: string, id: string): Base => ({
  id,
  _gsChain: chain,
  _gsGid: '',
})

// The row of the `accounts` table.
export const accountRow = (chain: string, id: string, state: State) => {
  const account = state.account
  if (!account) return undefined
  return {
    ...base(chain, id),
    type: accountTypeName(account.type),
    createdBlock: Number(account.createdBlock),
    latestBlock: Number(account.latestBlock),
    latestActivity: Number(account.latestActivity),
  }
}

// The row of the contract table that belongs to an account type (`splits`,
// `swappers`, ...). Undefined if the account has no such record.
export const contractRow = (chain: string, id: string, state: State) => {
  const type = state.account?.type
  const common = { ...base(chain, id), account: id }

  switch (type) {
    case AccountType.SPLIT:
    case AccountType.SPLIT_V2:
    case AccountType.SPLIT_V2O1:
    case AccountType.SPLIT_V2O2: {
      const split = state.split
      if (!split) return undefined
      return {
        ...common,
        parentEntityType: parentName(split.parent),
        controller: address(split.controller),
        newPotentialController: address(split.pendingController),
        distributorFee: decimal(split.distributorFee),
        distributionsPaused: split.paused,
        distributeDirection: directionName(split.direction),
        creator: address(split.creator),
        salt: optional(split.salt, address),
        // Copies of what other accounts are, kept in this record so that
        // showing them needs no other object.
        controllerType: accountTypeName(split.controllerType),
        newPotentialControllerType: accountTypeName(
          split.pendingControllerType,
        ),
        liquidSplit:
          split.liquidSplit.length > 0 ? address(split.liquidSplit) : null,
        // Not a column of the Splits database: set for a mainnet v1 split
        // whose recipients could not be recovered. SplitMain on Ethereum
        // does not emit them; the indexer takes them from the transaction
        // input, which fails for some splits set through another contract.
        recipientsUnknown: split.recipientsUnknown,
      }
    }
    case AccountType.WATERFALL: {
      const waterfall = state.waterfall
      if (!waterfall) return undefined
      return {
        ...common,
        parentEntityType: parentName(waterfall.parent),
        token: address(waterfall.token),
        totalClaimedAmount: decimal(waterfall.totalClaimed),
        nonWaterfallRecipient: address(waterfall.nonWaterfallRecipient),
        nonWaterfallRecipientType: accountTypeName(
          waterfall.nonWaterfallRecipientType,
        ),
      }
    }
    case AccountType.VESTING: {
      const vesting = state.vesting
      if (!vesting) return undefined
      return {
        ...common,
        parentEntityType: parentName(vesting.parent),
        vestingPeriod: decimal(vesting.period),
        beneficiary: address(vesting.beneficiary),
        beneficiaryType: accountTypeName(vesting.beneficiaryType),
      }
    }
    case AccountType.LIQUID_SPLIT: {
      const liquid = state.liquidSplit
      if (!liquid) return undefined
      return {
        ...common,
        parentEntityType: parentName(liquid.parent),
        distributorFee: decimal(liquid.distributorFee),
        split: address(liquid.split),
        isFactoryGenerated: liquid.factoryGenerated,
        // What the split behind the liquid split has distributed.
        splitDistributions: liquid.splitDistributions.map((value) => ({
          token: address(value.token),
          amount: decimal(value.amount),
        })),
      }
    }
    case AccountType.SWAPPER: {
      const swapper = state.swapper
      if (!swapper) return undefined
      return {
        ...common,
        parentEntityType: parentName(swapper.parent),
        owner: address(swapper.owner),
        paused: swapper.paused,
        beneficiary: address(swapper.beneficiary),
        tokenToBeneficiary: address(swapper.tokenToBeneficiary),
        defaultScaledOfferFactor: decimal(swapper.defaultScaledOfferFactor),
        oracle: address(swapper.oracle),
        ownerType: accountTypeName(swapper.ownerType),
        beneficiaryType: accountTypeName(swapper.beneficiaryType),
      }
    }
    case AccountType.PASS_THROUGH_WALLET: {
      const wallet = state.passThroughWallet
      if (!wallet) return undefined
      return {
        ...common,
        parentEntityType: parentName(wallet.parent),
        owner: address(wallet.owner),
        paused: wallet.paused,
        passThroughAccount: address(wallet.passThroughAccount),
        ownerType: accountTypeName(wallet.ownerType),
        passThroughAccountType: accountTypeName(wallet.passThroughAccountType),
      }
    }
    default:
      return undefined
  }
}

// An account as the old server's account loaders returned it: the `accounts`
// row joined with the row of its contract table. A user is the `accounts`
// row alone; a contract account without its contract record is no result,
// as with the inner join.
export const joinedAccountRow = (chain: string, id: string, state: State) => {
  const account = accountRow(chain, id, state)
  if (!account) return undefined
  if (state.account?.type === AccountType.USER) return account
  const contract = contractRow(chain, id, state)
  if (!contract) return undefined
  return {
    ...contract,
    ...account,
    // Per-recipient amounts, for the list of recipients or holders.
    recipientAmounts: recipientAmountRows(chain, id, state),
  }
}

const compareBigInt = (a: bigint, b: bigint): number =>
  a < b ? -1 : a > b ? 1 : 0

// split_recipients, by ownership descending.
export const splitRecipientRows = (chain: string, id: string, state: State) =>
  [...(state.split?.recipients ?? [])]
    .sort(
      (a, b) =>
        compareBigInt(amountValue(b.ownership), amountValue(a.ownership)) ||
        a.idx - b.idx,
    )
    .map((recipient) => {
      const account = address(recipient.account)
      return {
        ...base(chain, `${id}-${account}-${recipient.idx}`),
        split: id,
        account,
        ownership: decimal(recipient.ownership),
        idx: recipient.idx,
        accountType: accountTypeName(recipient.accountType),
      }
    })

// waterfall_tranches, by start amount.
export const waterfallTrancheRows = (chain: string, id: string, state: State) =>
  [...(state.waterfall?.tranches ?? [])]
    .sort(
      (a, b) =>
        compareBigInt(amountValue(a.startAmount), amountValue(b.startAmount)) ||
        a.idx - b.idx,
    )
    .map((tranche) => ({
      ...base(chain, `${id}-${tranche.idx}`),
      account: id,
      startAmount: decimal(tranche.startAmount),
      size: optional(tranche.size, decimal),
      claimedAmount: decimal(tranche.claimedAmount),
      recipient: address(tranche.recipient),
      recipientType: accountTypeName(tranche.recipientType),
    }))

// vesting_streams, by stream id.
export const vestingStreamRows = (chain: string, id: string, state: State) =>
  [...(state.vesting?.streams ?? [])]
    .sort((a, b) => compareBigInt(a.streamId, b.streamId))
    .map((stream) => ({
      ...base(chain, `${id}-${stream.streamId}`),
      streamId: stream.streamId.toString(),
      token: address(stream.token),
      totalAmount: decimal(stream.totalAmount),
      startTime: stream.startTime.toString(),
      account: id,
      claimedAmount: decimal(stream.claimedAmount),
    }))

// holders with a positive ownership, by ownership.
export const holderRows = (chain: string, id: string, state: State) =>
  (state.liquidSplit?.holders ?? [])
    .filter((holder) => amountValue(holder.ownership) > 0n)
    .sort(
      (a, b) =>
        compareBigInt(amountValue(a.ownership), amountValue(b.ownership)) ||
        (hex(a.account) < hex(b.account) ? -1 : 1),
    )
    .map((holder) => {
      const account = address(holder.account)
      return {
        ...base(chain, `${id}-${account}`),
        liquidSplit: id,
        account,
        ownership: decimal(holder.ownership),
        accountType: accountTypeName(holder.accountType),
      }
    })

const signed = (amount: Uint8Array, negative: boolean): string =>
  `${negative && amount.length > 0 ? '-' : ''}${decimal(amount)}`

// What each recipient earned from this split and withdrew from it, per
// token. In a liquid split: the same for the split behind it.
export const recipientAmountRows = (chain: string, id: string, state: State) =>
  state.recipientAmounts.map((amount) => {
    const recipient = address(amount.recipient)
    const token = address(amount.token)
    return {
      ...base(chain, `${id}-${recipient}-${token}`),
      recipient,
      token,
      earned: signed(amount.earned, amount.earnedNegative),
      withdrawn: signed(amount.withdrawn, amount.withdrawnNegative),
    }
  })

const ROLE_NAMES = [
  '',
  'recipient',
  'controller',
  'pendingController',
  'owner',
  'beneficiary',
  'passThrough',
  'holder',
  'trancheRecipient',
  'nonWaterfallRecipient',
  'oracle',
]

// A relation of an address: a contract it has a role in, with what a list
// of such contracts shows about the contract. `account` is the address
// whose relation it is.
export const relationRow = (
  chain: string,
  account: string,
  relation: Relation,
) => {
  const contract = address(relation.contract)
  const role = nameOf(ROLE_NAMES, relation.role)
  return {
    ...base(chain, `${account}-${role}-${contract}-${relation.idx}`),
    role,
    contract,
    contractType: accountTypeName(relation.contractType),
    parentEntityType: parentName(relation.parent),
    idx: relation.idx,
    ownership: decimal(relation.ownership),
    totalOwnership: decimal(relation.totalOwnership),
    distributorFee: decimal(relation.distributorFee),
    distributeDirection: directionName(relation.direction),
    paused: relation.paused,
    // For a holder: the split behind the liquid split.
    split: relation.split.length > 0 ? address(relation.split) : null,
    latestActivity: Number(relation.latestActivity),
    sinceBlock: Number(relation.sinceBlock),
  }
}

// Every address a contract's own records name, with its account type:
// what the object says about others, for answering "what is this address"
// without reading that address. An address without an account record has
// the type null.
export const referencedAccountTypes = (
  state: State,
): { address: string; type: string | null }[] => {
  const out: { address: string; type: string | null }[] = []
  const add = (
    bytes: Uint8Array | undefined,
    type: AccountType | undefined,
  ) => {
    if (bytes && bytes.length > 0 && type !== undefined) {
      out.push({ address: address(bytes), type: accountTypeName(type) })
    }
  }
  state.split?.recipients.forEach((r) => add(r.account, r.accountType))
  add(state.split?.controller, state.split?.controllerType)
  add(state.split?.pendingController, state.split?.pendingControllerType)
  state.liquidSplit?.holders.forEach((h) => add(h.account, h.accountType))
  state.waterfall?.tranches.forEach((t) => add(t.recipient, t.recipientType))
  add(
    state.waterfall?.nonWaterfallRecipient,
    state.waterfall?.nonWaterfallRecipientType,
  )
  add(state.vesting?.beneficiary, state.vesting?.beneficiaryType)
  add(state.swapper?.owner, state.swapper?.ownerType)
  add(state.swapper?.beneficiary, state.swapper?.beneficiaryType)
  add(state.passThroughWallet?.owner, state.passThroughWallet?.ownerType)
  add(
    state.passThroughWallet?.passThroughAccount,
    state.passThroughWallet?.passThroughAccountType,
  )
  return out
}

export const swapBalanceRows = (chain: string, id: string, state: State) =>
  (state.swapper?.swapBalances ?? []).map((balance) => {
    const inputToken = address(balance.inputToken)
    const outputToken = address(balance.outputToken)
    return {
      ...base(chain, `${id}-${inputToken}-${outputToken}`),
      swapper: id,
      inputToken,
      inputAmount: decimal(balance.inputAmount),
      outputToken,
      outputAmount: decimal(balance.outputAmount),
    }
  })

export const swapperPairOverrideRows = (
  chain: string,
  id: string,
  state: State,
) =>
  (state.swapper?.overrides ?? []).map((override) => {
    const baseToken = address(override.base)
    const quote = address(override.quote)
    return {
      ...base(chain, `${id}-${baseToken}-${quote}`),
      swapper: id,
      base: baseToken,
      quote,
      scaledOfferFactor: decimal(override.scaledOfferFactor),
    }
  })

const walletSwapBalanceId = (id: string, balance: PassThroughSwapBalance) =>
  `${id}-${address(balance.inputToken)}`

export const walletSwapBalanceRows = (
  chain: string,
  id: string,
  state: State,
) =>
  (state.passThroughWallet?.swapBalances ?? []).map((balance) => ({
    ...base(chain, walletSwapBalanceId(id, balance)),
    inputToken: address(balance.inputToken),
    inputAmount: decimal(balance.inputAmount),
    passThroughWallet: id,
  }))

// The outputs of one swap balance of a pass-through wallet, given the id of
// the swap balance row.
export const walletSwapBalanceOutputRows = (
  chain: string,
  id: string,
  state: State,
  swapBalanceId: string,
) =>
  (state.passThroughWallet?.swapBalances ?? [])
    .filter((balance) => walletSwapBalanceId(id, balance) === swapBalanceId)
    .flatMap((balance) =>
      balance.outputs.map((output) => {
        const token = address(output.token)
        return {
          ...base(chain, `${swapBalanceId}-${token}`),
          token,
          amount: decimal(output.amount),
          passThroughWalletSwapBalance: swapBalanceId,
        }
      }),
    )

export const withdrawConfigRow = (chain: string, id: string, state: State) =>
  state.withdrawConfig && {
    ...base(chain, id),
    account: id,
    incentive: decimal(state.withdrawConfig.incentive),
    paused: state.withdrawConfig.paused,
  }

const AMOUNT_ID_PREFIX: { [kind: number]: string } = {
  [TokenAmountKind.BALANCE]: 'b',
  [TokenAmountKind.EARNINGS]: 'e',
  [TokenAmountKind.WITHDRAWN]: 'w',
  [TokenAmountKind.DEPOSITED]: 'd',
}

// The rows of one of the per-token tables: contract_account_balances,
// _earnings, _withdrawals, _deposits (by kind), or token_distributions.
export const tokenAmountRows = (
  chain: string,
  id: string,
  state: State,
  kind: TokenAmountKind,
) =>
  state.amounts
    .filter((amount) => amount.kind === kind)
    .map((amount) => {
      const token = address(amount.token)
      const value = `${amount.negative ? '-' : ''}${decimal(amount.amount)}`
      if (kind === TokenAmountKind.DISTRIBUTED) {
        return {
          ...base(chain, `d-${id}-${token}`),
          token,
          amount: value,
          account: id,
          contract: '',
        }
      }
      const contract = address(amount.contract)
      return {
        ...base(chain, `${AMOUNT_ID_PREFIX[kind]}-${contract}-${token}-${id}`),
        token,
        amount: value,
        account: id,
        contract,
      }
    })

// Token addresses an account has amounts of, for token discovery.
export const amountTokens = (state: State): string[] => [
  ...new Set(state.amounts.map((amount) => address(amount.token))),
]

const oracleBase = (
  chain: string,
  id: string,
  oracle: OracleBase | undefined,
) => ({
  ...base(chain, id),
  type: oracle ? oracleTypeName(oracle.type) : null,
  createdBlock: optional(oracle?.createdBlock, Number),
  latestBlock: optional(oracle?.latestBlock, Number),
  latestActivity: optional(oracle?.latestActivity, Number),
  owner: optional(oracle?.owner, address),
  paused: optional(oracle?.paused, Boolean),
})

// The row of one of the three oracle tables.
export const oracleRow = (
  chain: string,
  id: string,
  state: State,
  table: 'uniswapV3twapOracles' | 'chainlinkOracles' | 'unknownOracles',
) => {
  if (table === 'uniswapV3twapOracles') {
    return (
      state.univ3Oracle && {
        ...oracleBase(chain, id, state.univ3Oracle.base),
        defaultPeriod: optional(state.univ3Oracle.defaultPeriod, decimal),
      }
    )
  }
  if (table === 'chainlinkOracles') {
    return (
      state.chainlinkOracle && {
        ...oracleBase(chain, id, state.chainlinkOracle.base),
        sequencerFeed: optional(state.chainlinkOracle.sequencerFeed, address),
      }
    )
  }
  return state.unknownOracle && oracleBase(chain, id, state.unknownOracle.base)
}

export const uniswapPairDetailRows = (
  chain: string,
  id: string,
  state: State,
) =>
  (state.univ3Oracle?.pairDetails ?? []).map((detail) => {
    const baseToken = address(detail.base)
    const quote = address(detail.quote)
    return {
      ...base(chain, `${id}-${baseToken}-${quote}`),
      oracle: id,
      base: baseToken,
      quote,
      pool: address(detail.pool),
      fee: detail.fee,
      period: decimal(detail.period),
    }
  })

const chainlinkPairDetailId = (id: string, detail: ChainlinkPairDetail) =>
  `${id}-${address(detail.base)}-${address(detail.quote)}`

export const chainlinkPairDetailRows = (
  chain: string,
  id: string,
  state: State,
) =>
  (state.chainlinkOracle?.pairDetails ?? []).map((detail) => ({
    ...base(chain, chainlinkPairDetailId(id, detail)),
    oracle: id,
    base: address(detail.base),
    quote: address(detail.quote),
    inverted: detail.inverted,
  }))

// The feeds of one pair detail of a Chainlink oracle, given the id of the
// pair detail row.
export const chainlinkFeedRows = (
  chain: string,
  id: string,
  state: State,
  pairDetailId: string,
) =>
  (state.chainlinkOracle?.pairDetails ?? [])
    .filter((detail) => chainlinkPairDetailId(id, detail) === pairDetailId)
    .flatMap((detail) =>
      detail.feeds.map((feed) => {
        const aggregatorV3 = address(feed.aggregatorV3)
        return {
          ...base(chain, `${pairDetailId}-${aggregatorV3}`),
          chainlinkPairDetail: pairDetailId,
          aggregatorV3,
          decimals: decimal(feed.decimals),
          staleAfter: decimal(feed.staleAfter),
          mul: feed.mul,
        }
      }),
    )

export const tokenRow = (chain: string, token: Token) => ({
  ...base(chain, address(token.address)),
  symbol: token.symbol,
  decimals: token.decimals,
})

// ---------------------------------------------------------------------------
// Events
// ---------------------------------------------------------------------------

// The original string id of an event (indexer/spxpb/event.go, ID).
export const eventId = (event: Event): string => {
  if (
    event.rawId !== '' ||
    (event.idPrefix === '' && event.txHash.length === 0)
  ) {
    return event.rawId
  }
  return `${event.idPrefix}-0x${hex(event.txHash)}-${event.logIndex}${event.idSuffix}`
}

const jsonString = (text: string): string => {
  let out = '"'
  for (let i = 0; i < text.length; i++) {
    const char = text[i]
    const code = text.charCodeAt(i)
    if (char === '"' || char === '\\') out += `\\${char}`
    else if (code < 0x20) out += `\\u00${code.toString(16).padStart(2, '0')}`
    else out += char
  }
  return `${out}"`
}

// The event's data string as the subgraph stored it (indexer/spxpb/event.go,
// DataString). Null if the event has no data.
export const eventData = (event: Event): string | null => {
  if (event.rawData !== undefined) return event.rawData
  if (event.data.length === 0) return null
  const pairs = event.data.map(
    (pair) => `${jsonString(pair.key)}:${jsonString(pair.value)}`,
  )
  return `{${pairs.join(',')}}`
}

// The transaction hash the source row references (indexer/spxpb/event.go,
// Transaction).
const eventTransaction = (event: Event): string | null => {
  if (event.noTransaction) return null
  if (event.transactionOverride.length > 0) {
    return address(event.transactionOverride)
  }
  return event.txHash.length > 0 ? address(event.txHash) : null
}

export const upstreamEventId = (event: Event): string | null => {
  if (event.upstreamEvent) return eventId(event.upstreamEvent)
  return event.upstreamRawId || null
}

// The row of account_events. `owner` is the account the event belongs to:
// the account whose object a top-level event is in, or the `account` of an
// embedded copy. `upstreamId` is the id of the event it derives from; an
// embedded child does not carry it itself.
export const eventRow = (
  chain: string,
  owner: string,
  event: Event,
  upstreamId: string | null,
) => ({
  ...base(chain, eventId(event)),
  eventType: eventTypeName(event.type),
  account: owner,
  timestamp: Number(event.timestamp),
  upstreamAccount:
    event.upstreamAccount.length > 0 ? address(event.upstreamAccount) : null,
  // What kind of account the upstream account is, for example which kind
  // of split a distribution came from.
  upstreamAccountType: accountTypeName(event.upstreamAccountType),
  // The other side of a control transfer or an NFT transfer.
  counterparty:
    event.counterparty.length > 0 ? address(event.counterparty) : null,
  upstreamEventId: upstreamId,
  logIndex: Number(event.logIndex),
  transaction: eventTransaction(event),
  data: eventData(event),
})

// pass_through_funds_balances of an event.
export const fundsBalanceRows = (chain: string, event: Event) => {
  const id = eventId(event)
  return event.balances.map((balance) => {
    const token = address(balance.token)
    return {
      ...base(chain, `${id}-${token}`),
      token,
      amount: decimal(balance.amount),
      passThroughFundsEvent: id,
    }
  })
}

// swap_diversifier_funds_balances carried by an event. On an
// ownerSwapDiversifierFundsEvent these are its own rows; on a
// receiveOwnerSwappedDiversifierFundsEvent it is a copy of the one row of
// the upstream event that the event refers to.
export const swapDiversifierBalanceRows = (
  chain: string,
  event: Event,
  ownerEventId: string | null,
) =>
  event.swapBalances.map((balance) => {
    const inputToken = address(balance.inputToken)
    const outputToken = address(balance.outputToken)
    const id =
      balance.rawId ||
      `${ownerEventId}-${address(balance.account)}-${inputToken}-${outputToken}`
    return {
      ...base(chain, id),
      inputToken,
      inputAmount: decimal(balance.inputAmount),
      outputToken,
      outputAmount: decimal(balance.outputAmount),
      ownerSwapDiversifierFundsEvent: ownerEventId,
    }
  })
