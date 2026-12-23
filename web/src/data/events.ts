// Turns the lines of an activity log, and what their detail files add,
// into the events the activity lists show.

import { ADDRESS_ZERO, WAREHOUSE_NATIVE_TOKEN } from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import {
  TokenTable,
  toAccountType,
  toAddress,
  toBigInt,
  toHash,
} from '~/data/convert'
import {
  AccountType,
  Detail,
  EventKind,
  Line,
  Variant,
} from '~/data/records/splits/v1/files_pb'
import { ActivityLine } from '~/data/types'
import {
  IAccountEvent,
  IAccountType,
  IAddress,
  IBalance,
  SplitType,
} from '~/types'

// Whose log a line stands in.
export type LogOwner = {
  chainId: SupportedChainId
  address: IAddress
  type?: string
  // The recipients of a waterfall's tranches. They never change, so the
  // module's own file names them for the line of its creation.
  trancheRecipients?: IAddress[]
}

// What the log, the line and its detail say the addresses they name are.
const accountTypesOf = (
  owner: LogOwner,
  line: Line,
  detail?: Detail,
): { [address: string]: IAccountType['type'] } => {
  const types: { [address: string]: IAccountType['type'] } = {}
  if (owner.type)
    types[owner.address.toLowerCase()] = owner.type as IAccountType['type']
  const add = (address: Uint8Array, type: AccountType) => {
    const known = toAccountType(type)
    if (known && address.length > 0)
      types[toAddress(address).toLowerCase()] = known
  }
  add(line.contract, line.contractType)
  add(line.party, line.partyType)
  if (detail?.body.case === 'distribution')
    detail.body.value.payments.forEach((payment) =>
      add(payment.recipient, payment.recipientType),
    )
  if (detail?.body.case === 'splitChange')
    [...detail.body.value.added, ...detail.body.value.removed].forEach(
      (entry) => add(entry.address, entry.type),
    )
  return types
}

// The warehouse keeps the chain's own currency under an address of its
// own; the app shows it as the currency.
export const unwrap = (token: IAddress): IAddress =>
  token.toLowerCase() === WAREHOUSE_NATIVE_TOKEN.toLowerCase()
    ? (ADDRESS_ZERO as IAddress)
    : token

const controlAction = (variant: Variant): 'initiate' | 'cancel' | 'transfer' =>
  variant === Variant.INITIATE
    ? 'initiate'
    : variant === Variant.CANCEL
      ? 'cancel'
      : 'transfer'

// The event of a line, or undefined for a kind the lists do not show.
// `tokens` is the table of the file the line stands in, `detailTokens`
// that of the detail file.
export const eventOfLine = (
  owner: LogOwner,
  line: Line,
  tokens: TokenTable,
  detail?: Detail,
  detailTokens?: TokenTable,
): IAccountEvent | undefined => {
  const base = {
    chainId: owner.chainId,
    timestamp: Number(line.timestamp),
    account: owner.address,
    transaction: toHash(line.txHash),
    logIndex: line.logIndex,
    accountTypes: accountTypesOf(owner, line, detail),
  }
  const amounts = line.amounts.map((entry) => tokens.amount(entry))
  const first = amounts[0] ?? { token: ADDRESS_ZERO as IAddress, amount: 0n }
  const second = amounts[1] ?? { token: ADDRESS_ZERO as IAddress, amount: 0n }
  const contract = toAddress(line.contract)
  const party = toAddress(line.party)
  const splitType = (toAccountType(line.contractType) ??
    owner.type ??
    'split') as SplitType

  // The amounts of a line with many tokens: the first few stand in the
  // line, all of them in its detail.
  const balances = (unwrapTokens = false): IBalance => {
    const entries =
      detail?.body.case === 'amounts' && detailTokens
        ? detail.body.value.amounts.map((entry) => detailTokens.amount(entry))
        : amounts
    return entries.reduce((acc, { token, amount }) => {
      const key = unwrapTokens ? unwrap(token) : token
      if (amount > 0n) acc[key] = (acc[key] ?? 0n) + amount
      return acc
    }, {} as IBalance)
  }

  switch (line.kind) {
    case EventKind.SPLIT_SET: {
      const change =
        detail?.body.case === 'splitChange' ? detail.body.value : undefined
      const addedRecipients = (change?.added ?? []).map((entry) =>
        toAddress(entry.address),
      )
      // How many were added is on the line; who they are is in the detail.
      const addedCount = change ? addedRecipients.length : line.count
      if (line.variant === Variant.CREATED)
        return {
          ...base,
          type: 'CreateSplitEvent',
          addedRecipients,
          addedCount,
        }
      return {
        ...base,
        type: 'UpdateSplitEvent',
        addedRecipients,
        addedCount,
        removedRecipients: (change?.removed ?? []).map((entry) =>
          toAddress(entry.address),
        ),
      }
    }
    case EventKind.RECIPIENT_ADDED:
      return {
        ...base,
        type: 'RecipientAddedEvent',
        split: contract,
        ownership: toBigInt(line.share),
        totalAllocation: toBigInt(line.shareTotal),
      }
    case EventKind.RECIPIENT_REMOVED:
      return { ...base, type: 'RecipientRemovedEvent', split: contract }
    case EventKind.DISTRIBUTION: {
      const payments =
        detail?.body.case === 'distribution'
          ? detail.body.value.payments.map((payment) => ({
              address: toAddress(payment.recipient),
              amount: toBigInt(payment.amount, payment.negative),
            }))
          : undefined
      return {
        ...base,
        type: 'DistributionEvent',
        token: first.token,
        amount: first.amount,
        splitType: (owner.type ?? splitType) as SplitType,
        receiveDistributions: payments ?? [],
        // The second amount is the distributor's fee, if one was paid.
        ...(amounts.length > 1 &&
          party !== ADDRESS_ZERO && {
            distributeDistribution: { address: party, amount: second.amount },
          }),
      }
    }
    case EventKind.DISTRIBUTION_RECEIVED:
      return {
        ...base,
        type: 'ReceiveDistributionEvent',
        split: contract,
        splitType,
        ...first,
      }
    case EventKind.DISTRIBUTION_FEE_RECEIVED:
      return {
        ...base,
        type: 'DistributeDistributionEvent',
        split: contract,
        splitType,
        ...first,
      }
    case EventKind.WITHDRAWAL:
      return { ...base, type: 'WithdrawalEvent', balances: balances(true) }
    case EventKind.CONTROL_TRANSFER: {
      const fromUser = toAddress(line.oldValue)
      const toUser = toAddress(line.newValue)
      if (fromUser === ADDRESS_ZERO) return undefined
      return {
        ...base,
        type: 'ControlTransferEvent',
        action:
          toUser === ADDRESS_ZERO ? 'immutable' : controlAction(line.variant),
        fromUser,
        toUser,
      }
    }
    case EventKind.CONTROL_TRANSFER_FROM:
      return {
        ...base,
        type: 'FromUserControlTransferEvent',
        action:
          party === ADDRESS_ZERO ? 'immutable' : controlAction(line.variant),
        split: contract,
        toUser: party,
      }
    case EventKind.CONTROL_TRANSFER_TO:
      return {
        ...base,
        type: 'ToUserControlTransferEvent',
        action: controlAction(line.variant),
        split: contract,
        fromUser: party,
      }
    case EventKind.VESTING_MODULE_CREATED:
      return { ...base, type: 'CreateVestingModuleEvent' }
    case EventKind.VESTING_STREAM_CREATED:
      return { ...base, type: 'CreateVestingStreamEvent', ...first }
    case EventKind.VESTING_FUNDS_RELEASED:
      return {
        ...base,
        type: 'ReleaseVestingFundsEvent',
        beneficiary: party,
        balancesArray: amounts,
      }
    case EventKind.VESTED_FUNDS_RECEIVED:
      return {
        ...base,
        type: 'ReceiveVestedFundsEvent',
        vestingModule: contract,
        balancesArray: amounts,
      }
    case EventKind.WATERFALL_MODULE_CREATED:
      return {
        ...base,
        type: 'CreateWaterfallModuleEvent',
        addedRecipients: owner.trancheRecipients ?? [],
        addedCount: owner.trancheRecipients?.length ?? line.count,
      }
    case EventKind.WATERFALL_RECIPIENT_ADDED:
      return {
        ...base,
        type: 'WaterfallRecipientAddedEvent',
        waterfallModule: contract,
      }
    case EventKind.WATERFALL_FUNDS:
      return {
        ...base,
        type: 'WaterfallFundsEvent',
        ...first,
        receiveDistributions:
          detail?.body.case === 'distribution'
            ? detail.body.value.payments.map((payment) => ({
                address: toAddress(payment.recipient),
                amount: toBigInt(payment.amount, payment.negative),
              }))
            : [],
      }
    case EventKind.WATERFALL_FUNDS_RECEIVED:
      return {
        ...base,
        type: 'ReceiveWaterfallFundsEvent',
        waterfallModule: contract,
        ...first,
      }
    case EventKind.NON_WATERFALL_FUNDS_RECOVERED:
      return {
        ...base,
        type: 'RecoverNonWaterfallFundsEvent',
        ...first,
        receiver: party,
      }
    case EventKind.NON_WATERFALL_FUNDS_RECEIVED:
      return {
        ...base,
        type: 'ReceiveNonWaterfallFundsEvent',
        waterfallModule: contract,
        ...first,
      }
    case EventKind.LIQUID_SPLIT_CREATED:
      return { ...base, type: 'CreateLiquidSplitEvent' }
    case EventKind.NFT_TRANSFER: {
      const fromUser = toAddress(line.oldValue)
      const toUser = toAddress(line.newValue)
      return {
        ...base,
        type: 'LiquidSplitNFTTransferEvent',
        transferType:
          line.variant === Variant.MINT
            ? 'mint'
            : toUser === ADDRESS_ZERO
              ? 'burn'
              : 'transfer',
        transactionsList: [
          { amount: Number(toBigInt(line.share)), fromUser, toUser },
        ],
      }
    }
    case EventKind.NFT_ADDED:
      return {
        ...base,
        type: 'LiquidSplitNFTAddedEvent',
        transferType: party === ADDRESS_ZERO ? 'mint' : 'transfer',
        transactionsList: [
          {
            amount: Number(toBigInt(line.share)),
            liquidSplit: contract,
            fromUser: party,
          },
        ],
      }
    case EventKind.NFT_REMOVED:
      return {
        ...base,
        type: 'LiquidSplitNFTRemovedEvent',
        transferType: party === ADDRESS_ZERO ? 'burn' : 'transfer',
        transactionsList: [
          {
            amount: Number(toBigInt(line.share)),
            liquidSplit: contract,
            toUser: party,
          },
        ],
      }
    case EventKind.SWAPPER_CREATED:
      return {
        ...base,
        type: 'CreateSwapperEvent',
        token: first.token,
        beneficiary: party,
      }
    case EventKind.SWAPPER_BENEFICIARY_UPDATED:
      return {
        ...base,
        type: 'UpdateSwapperBeneficiaryEvent',
        oldBeneficiary: toAddress(line.oldValue),
        newBeneficiary: toAddress(line.newValue),
      }
    case EventKind.SWAPPER_BENEFICIARY_ADDED:
      return {
        ...base,
        type: 'SwapperBeneficiaryAddedEvent',
        swapper: contract,
      }
    case EventKind.SWAPPER_BENEFICIARY_REMOVED:
      return {
        ...base,
        type: 'SwapperBeneficiaryRemovedEvent',
        swapper: contract,
      }
    case EventKind.SWAPPER_TOKEN_UPDATED:
      return {
        ...base,
        type: 'UpdateSwapperTokenEvent',
        oldToken: first.token,
        newToken: second.token,
      }
    case EventKind.SWAP_FUNDS:
      return {
        ...base,
        type: 'SwapFundsEvent',
        inputToken: first.token,
        inputAmount: first.amount,
        outputToken: second.token,
        outputAmount: second.amount,
        recipient: party,
      }
    case EventKind.SWAPPED_FUNDS_RECEIVED:
      return {
        ...base,
        type: 'ReceiveSwappedFundsEvent',
        swapper: contract,
        ...second,
      }
    case EventKind.PASS_THROUGH_WALLET_CREATED:
      return {
        ...base,
        type: 'CreatePassThroughWalletEvent',
        passThroughAccount: party,
      }
    case EventKind.PASS_THROUGH_ACCOUNT_UPDATED:
      return {
        ...base,
        type: 'UpdatePassThroughAccountEvent',
        oldPassThroughAccount: toAddress(line.oldValue),
        newPassThroughAccount: toAddress(line.newValue),
      }
    case EventKind.PASS_THROUGH_FUNDS:
      return {
        ...base,
        type: 'PassThroughFundsEvent',
        balances: balances(),
        recipient: party,
      }
    case EventKind.PASS_THROUGH_FUNDS_RECEIVED:
      return {
        ...base,
        type: 'ReceivePassThroughFundsEvent',
        passThroughWallet: contract,
        balances: balances(),
      }
    case EventKind.DIVERSIFIER_FUNDS_SWAPPED:
      return {
        ...base,
        type: 'OwnerSwapDiversifierFundsEvent',
        // What the wallet gave, per token.
        balances:
          detail?.body.case === 'swaps' && detailTokens
            ? detail.body.value.swaps.reduce((acc, swap) => {
                const token = detailTokens.address(swap.inputToken)
                acc[token] = (acc[token] ?? 0n) + toBigInt(swap.inputAmount)
                return acc
              }, {} as IBalance)
            : {},
      }
    case EventKind.DIVERSIFIER_SWAPPED_FUNDS_RECEIVED:
      return {
        ...base,
        type: 'ReceiveOwnerSwappedDiversifierFundsEvent',
        passThroughWallet: contract,
        balances: second.amount > 0n ? { [second.token]: second.amount } : {},
      }
    case EventKind.WAREHOUSE_WITHDRAWAL:
      return {
        ...base,
        type: 'WarehouseWithdrawEvent',
        token: unwrap(first.token),
        amount: first.amount,
      }
    default:
      return undefined
  }
}

// A line together with what it was made from, which its detail needs.
export type StoredLine = ActivityLine & {
  owner: LogOwner
  line: Line
  tokens: TokenTable
}

// The line with what its detail lists filled in.
export const withDetail = (stored: StoredLine, detail: Detail): StoredLine => {
  const event = eventOfLine(
    stored.owner,
    stored.line,
    stored.tokens,
    detail,
    new TokenTable(stored.owner.chainId, detail.tokens),
  )
  return event ? { ...stored, event } : stored
}

// Whether what a line shows before it is opened depends on its detail:
// the sum of a withdrawal or of passed-on funds over all its tokens, what
// a diversifier swapped. In a feed also how many recipients an update
// removed.
export const summaryNeedsDetail = (
  { hasDetail, event }: ActivityLine,
  inFeed = false,
): boolean =>
  hasDetail &&
  (event.type === 'WithdrawalEvent' ||
    event.type === 'PassThroughFundsEvent' ||
    event.type === 'ReceivePassThroughFundsEvent' ||
    event.type === 'OwnerSwapDiversifierFundsEvent' ||
    (inFeed && event.type === 'UpdateSplitEvent'))

// The lines of a file as the lists show them, in the file's order. Kinds
// the lists do not show are left out.
const NFT_EVENTS = [
  'LiquidSplitNFTTransferEvent',
  'LiquidSplitNFTAddedEvent',
  'LiquidSplitNFTRemovedEvent',
]

// The transfers of a liquid split's tokens in one transaction are one line
// with all of them. In a file they stand next to each other.
const joinTransfers = (lines: StoredLine[]): StoredLine[] =>
  lines.reduce((joined, line) => {
    const last = joined.at(-1)
    if (
      last &&
      NFT_EVENTS.includes(line.event.type) &&
      last.event.type === line.event.type &&
      last.event.transaction === line.event.transaction &&
      'transactionsList' in last.event &&
      'transactionsList' in line.event
    ) {
      joined[joined.length - 1] = {
        ...last,
        event: {
          ...last.event,
          transactionsList: [
            ...last.event.transactionsList,
            ...line.event.transactionsList,
          ],
        } as IAccountEvent,
      }
    } else joined.push(line)
    return joined
  }, [] as StoredLine[])

export const activityLines = (
  owner: LogOwner,
  lines: Line[],
  tokens: TokenTable,
): StoredLine[] => joinTransfers(linesOf(owner, lines, tokens))

const linesOf = (
  owner: LogOwner,
  lines: Line[],
  tokens: TokenTable,
): StoredLine[] =>
  lines.flatMap((line) => {
    const event = eventOfLine(owner, line, tokens)
    return event
      ? [
          {
            seq: Number(line.seq),
            event,
            ...(line.count > 0 && { count: line.count }),
            hasDetail: line.detail || line.detailAt !== undefined,
            owner,
            line,
            tokens,
          },
        ]
      : []
  })
