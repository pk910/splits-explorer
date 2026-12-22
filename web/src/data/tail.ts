// The activity of an address in the blocks after the newest one the stored
// data covers, read from a node. The stored data follows the chain at a
// distance; with a wallet connected the page asks a node for what happened
// since and shows it above the stored lines.
//
// Only events that a node can find by the contract that emits them or by an
// address in one of their indexed fields are read, and what the vesting
// modules paying the account released. Whatever else an address received
// from a contract that does not name it that way arrives with the stored
// data.
import {
  getSplitMainAddress,
  getWarehouseAddress,
} from '@0xsplits/splits-sdk/constants'
import {
  passThroughWalletAbi,
  splitMainPolygonAbi,
  splitV2ABI,
  swapperAbi,
  vestingAbi,
  warehouseAbi,
  waterfallAbi,
} from '@0xsplits/splits-sdk/constants/abi'
import {
  Abi,
  Hex,
  decodeEventLog,
  decodeFunctionResult,
  encodeEventTopics,
  encodeFunctionData,
  getAddress,
  pad,
} from 'viem'

import { ADDRESS_ZERO } from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import { unwrap } from '~/data/events'
import {
  IAccountEvent,
  IAccountType,
  IAddress,
  IBalance,
  SplitType,
} from '~/types'

// One log query covers at most this many blocks; the public endpoints
// refuse much more.
export const TAIL_QUERY_BLOCKS = 5000

// A longer gap than this is not a tail: the data of the chain is far
// behind, and reading that much is not what a page view should do. A chain
// with five blocks a second is this far ahead of its final blocks after
// about an hour, and normally a third of that.
export const TAIL_MAX_BLOCKS = 4 * TAIL_QUERY_BLOCKS

// What of the account on the page the events need.
export type TailAccount = {
  chainId: SupportedChainId
  address: IAddress
  type: IAccountType['type']
  // A split: who controls it and who its recipients are.
  controller?: IAddress
  newPotentialController?: IAddress
  recipients?: IAddress[]
  // A waterfall: the token it pays out.
  token?: IAddress
  // A vesting module: the token of each of its streams.
  streams?: { id: number; token: IAddress }[]
  // A vesting module or a swapper: whom it pays.
  beneficiary?: IAddress
  // The vesting modules that pay the account.
  vesting?: IAddress[]
  // A swapper: whom it pays and in which token.
  tokenToBeneficiary?: IAddress
  // A pass-through wallet: where it passes its funds on to.
  passThroughAccount?: IAddress
}

// The vesting modules of one account that are asked about; an account paid
// by more is rare, and a node refuses a query that names too many.
const MAX_VESTING_MODULES = 50

const RELEASE_TOPIC = encodeEventTopics({
  abi: vestingAbi,
  eventName: 'ReleaseFromVestingStream',
})[0]

const payingModules = (account: TailAccount): IAddress[] =>
  (account.vesting ?? [])
    .filter((module) => module !== account.address)
    .slice(0, MAX_VESTING_MODULES)

// The token of each vesting stream, by module and stream id.
export type StreamTokens = { [stream: string]: IAddress }

// What the events need that neither the account nor the logs tell.
export type TailFacts = {
  streamTokens?: StreamTokens
  // The distributor's fee of splits, in millionths, by lower-cased address.
  distributorFees?: { [split: string]: number }
}
const FEE_SCALE = 1_000_000n
const streamKey = (module: IAddress, id: bigint | number): string =>
  `${module.toLowerCase()}-${id}`

// A log as a node returns it.
export type TailLog = {
  address: IAddress
  topics: Hex[]
  data: Hex
  blockNumber: Hex
  transactionHash: Hex
  logIndex: Hex
  removed?: boolean
}

// The part of a node this needs: any client that passes requests on.
export type TailClient = {
  request: (args: { method: string; params: unknown[] }) => Promise<unknown>
}

type LogFilter = { address: IAddress | IAddress[]; topics?: (Hex | null)[] }

const V2_SPLITS = ['splitV2', 'splitV2o1', 'splitV2o2']

const singletons = (chainId: number): IAddress[] => {
  try {
    return [
      getSplitMainAddress(chainId) as IAddress,
      getWarehouseAddress() as IAddress,
    ]
  } catch {
    // The protocol's first contracts are not on this chain.
    return [getWarehouseAddress() as IAddress]
  }
}

// The log queries for an account: each by emitting contract and, for the
// protocol's shared contracts, by the account in an indexed field. At most
// three, and one more for an account that vesting modules pay.
export const tailFilters = (account: TailAccount): LogFilter[] => {
  const modules = payingModules(account)
  return [
    ...ownFilters(account),
    ...(modules.length > 0
      ? [{ address: modules, topics: [RELEASE_TOPIC] }]
      : []),
  ]
}

const ownFilters = (account: TailAccount): LogFilter[] => {
  const named = pad(account.address.toLowerCase() as Hex)
  const shared = singletons(account.chainId)
  switch (account.type) {
    case 'user':
      return [
        { address: shared, topics: [null, named] },
        { address: shared, topics: [null, null, named] },
        { address: shared, topics: [null, null, null, named] },
      ]
    case 'split':
      return [{ address: shared, topics: [null, named] }]
    case 'splitV2':
    case 'splitV2o1':
    case 'splitV2o2':
    case 'passThroughWallet':
    case 'waterfall':
    case 'vesting':
    case 'swapper':
      return [{ address: account.address }]
    default:
      return []
  }
}

const abiOf = (account: TailAccount, emitter: IAddress): Abi | undefined => {
  if (emitter === account.address) {
    if (V2_SPLITS.includes(account.type)) return splitV2ABI as Abi
    if (account.type === 'passThroughWallet') return passThroughWalletAbi as Abi
    if (account.type === 'waterfall') return waterfallAbi as Abi
    if (account.type === 'vesting') return vestingAbi as Abi
    if (account.type === 'swapper') return swapperAbi as Abi
    return undefined
  }
  if (payingModules(account).includes(emitter)) return vestingAbi as Abi
  if (emitter === getWarehouseAddress()) return warehouseAbi as Abi
  return splitMainPolygonAbi as Abi
}

const sumByToken = (tokens: IAddress[], amounts: bigint[]): IBalance =>
  tokens.reduce((acc, token, i) => {
    const key = unwrap(getAddress(token))
    if (amounts[i] > 0n) acc[key] = (acc[key] ?? 0n) + amounts[i]
    return acc
  }, {} as IBalance)

// The recipients a new list adds to and takes from the current one.
const recipientChange = (account: TailAccount, next: IAddress[]) => {
  const current = account.recipients ?? []
  const added = next.filter((address) => !current.includes(address))
  return {
    addedRecipients: added,
    addedCount: added.length,
    removedRecipients: current.filter((address) => !next.includes(address)),
  }
}

type Decoded = { eventName: string; args: Record<string, unknown> }

// The swaps of one trade with a swapper: one per token the swapper gave,
// each with what the beneficiary got for it. What the trader paid beyond
// the price counts as the beneficiary's token given for itself.
const swapsOf = (args: Record<string, unknown>): EventBody[] => {
  const outputToken = getAddress(args.tokenToBeneficiary as string)
  const recipient = getAddress(args.beneficiary as string)
  const quotes = args.quoteParams as {
    quotePair: { base: string }
    baseAmount: bigint
  }[]
  const amounts = args.amountsToBeneficiary as bigint[]
  const excess = args.excessToBeneficiary as bigint
  const swaps = new Map<string, { input: bigint; output: bigint }>()
  const add = (token: IAddress, input: bigint, output: bigint) => {
    const swap = swaps.get(token) ?? { input: 0n, output: 0n }
    swaps.set(token, {
      input: swap.input + input,
      output: swap.output + output,
    })
  }
  quotes.forEach((quote, i) =>
    add(getAddress(quote.quotePair.base), quote.baseAmount, amounts[i] ?? 0n),
  )
  if (excess > 0n) add(outputToken, excess, excess)
  return [...swaps].map(([inputToken, { input, output }]) => ({
    type: 'SwapFundsEvent',
    inputToken: inputToken as IAddress,
    inputAmount: input,
    outputToken,
    outputAmount: output,
    recipient,
  }))
}

// The part of an event that depends on what happened; the caller adds
// where and when.
type EventBody = IAccountEvent extends infer E
  ? E extends IAccountEvent
    ? Omit<E, 'chainId' | 'timestamp' | 'account' | 'transaction' | 'logIndex'>
    : never
  : never

const bodyOf = (
  account: TailAccount,
  emitter: IAddress,
  { eventName, args }: Decoded,
  { streamTokens = {}, distributorFees = {} }: TailFacts,
): EventBody | EventBody[] | undefined => {
  const address = (name: string) => getAddress(args[name] as string)
  const isOwn = (name: string) => address(name) === account.address
  const isSelf = emitter === account.address

  if (eventName === 'ReleaseFromVestingStream') {
    const token = streamTokens[streamKey(emitter, args.id as bigint)]
    if (!token) return undefined
    const balancesArray = [{ token, amount: args.amount as bigint }]
    if (payingModules(account).includes(emitter))
      return {
        type: 'ReceiveVestedFundsEvent',
        vestingModule: emitter,
        balancesArray,
      }
    return account.type === 'vesting' && isSelf && account.beneficiary
      ? {
          type: 'ReleaseVestingFundsEvent',
          beneficiary: account.beneficiary,
          balancesArray,
        }
      : undefined
  }

  if (account.type === 'user') {
    if (eventName === 'Withdrawal' && isOwn('account'))
      return {
        type: 'WithdrawalEvent',
        balances: sumByToken(
          [ADDRESS_ZERO as IAddress, ...(args.tokens as IAddress[])],
          [args.ethAmount as bigint, ...(args.tokenAmounts as bigint[])],
        ),
      }
    if (eventName === 'Withdraw' && isOwn('owner'))
      return {
        type: 'WarehouseWithdrawEvent',
        token: unwrap(address('token')),
        amount: args.amount as bigint,
      }
    if (eventName === 'ControlTransfer' && isOwn('previousController'))
      return {
        type: 'FromUserControlTransferEvent',
        action:
          address('newController') === ADDRESS_ZERO ? 'immutable' : 'transfer',
        split: address('split'),
        toUser: address('newController'),
      }
    if (eventName === 'ControlTransfer' && isOwn('newController'))
      return {
        type: 'ToUserControlTransferEvent',
        action: 'transfer',
        split: address('split'),
        fromUser: address('previousController'),
      }
    // What the account earned by distributing a split.
    if (
      (eventName === 'DistributeETH' || eventName === 'DistributeERC20') &&
      isOwn('distributorAddress')
    ) {
      const fee = distributorFees[address('split').toLowerCase()]
      if (!fee) return undefined
      return {
        type: 'DistributeDistributionEvent',
        split: address('split'),
        splitType: 'split',
        token:
          eventName === 'DistributeETH'
            ? (ADDRESS_ZERO as IAddress)
            : address('token'),
        amount: ((args.amount as bigint) * BigInt(fee)) / FEE_SCALE,
      }
    }
    return undefined
  }

  if (account.type === 'split') {
    if (isSelf || !('split' in args) || !isOwn('split')) return undefined
    switch (eventName) {
      case 'DistributeETH':
      case 'DistributeERC20':
        return {
          type: 'DistributionEvent',
          token:
            eventName === 'DistributeETH'
              ? (ADDRESS_ZERO as IAddress)
              : address('token'),
          amount: args.amount as bigint,
          splitType: 'split',
          receiveDistributions: [],
        }
      case 'UpdateSplit':
        return {
          type: 'UpdateSplitEvent',
          ...recipientChange(
            account,
            (args.accounts as string[]).map((entry) => getAddress(entry)),
          ),
        }
      case 'InitiateControlTransfer':
        return account.controller
          ? {
              type: 'ControlTransferEvent',
              action: 'initiate',
              fromUser: account.controller,
              toUser: address('newPotentialController'),
            }
          : undefined
      case 'CancelControlTransfer':
        return account.controller && account.newPotentialController
          ? {
              type: 'ControlTransferEvent',
              action: 'cancel',
              fromUser: account.controller,
              toUser: account.newPotentialController,
            }
          : undefined
      case 'ControlTransfer':
        return {
          type: 'ControlTransferEvent',
          action:
            address('newController') === ADDRESS_ZERO
              ? 'immutable'
              : 'transfer',
          fromUser: address('previousController'),
          toUser: address('newController'),
        }
      default:
        return undefined
    }
  }

  if (!isSelf) return undefined

  if (V2_SPLITS.includes(account.type)) {
    if (eventName === 'SplitDistributed')
      return {
        type: 'DistributionEvent',
        token: unwrap(address('token')),
        amount: args.amount as bigint,
        splitType: account.type as SplitType,
        receiveDistributions: [],
      }
    if (eventName === 'SplitUpdated')
      return {
        type: 'UpdateSplitEvent',
        ...recipientChange(
          account,
          ((args._split as { recipients: string[] }).recipients ?? []).map(
            (entry) => getAddress(entry),
          ),
        ),
      }
    if (
      eventName === 'OwnershipTransferred' &&
      address('oldOwner') !== ADDRESS_ZERO
    )
      return {
        type: 'ControlTransferEvent',
        action: address('newOwner') === ADDRESS_ZERO ? 'immutable' : 'transfer',
        fromUser: address('oldOwner'),
        toUser: address('newOwner'),
      }
    return undefined
  }

  if (
    account.type === 'passThroughWallet' &&
    eventName === 'SetPassThrough' &&
    account.passThroughAccount
  )
    return {
      type: 'UpdatePassThroughAccountEvent',
      oldPassThroughAccount: account.passThroughAccount,
      newPassThroughAccount: address('passThrough'),
    }

  if (account.type === 'waterfall' && eventName === 'RecoverNonWaterfallFunds')
    return {
      type: 'RecoverNonWaterfallFundsEvent',
      token: address('nonWaterfallToken'),
      amount: args.amount as bigint,
      receiver: address('recipient'),
    }

  if (account.type === 'swapper') {
    if (eventName === 'Flash') return swapsOf(args)
    if (eventName === 'SetBeneficiary' && account.beneficiary)
      return {
        type: 'UpdateSwapperBeneficiaryEvent',
        oldBeneficiary: account.beneficiary,
        newBeneficiary: address('beneficiary'),
      }
    if (eventName === 'SetTokenToBeneficiary' && account.tokenToBeneficiary)
      return {
        type: 'UpdateSwapperTokenEvent',
        oldToken: account.tokenToBeneficiary,
        newToken: address('tokenToBeneficiary'),
      }
    return undefined
  }

  if (account.type === 'passThroughWallet' && eventName === 'PassThrough')
    return {
      type: 'PassThroughFundsEvent',
      balances: sumByToken(args.tokens as IAddress[], args.amounts as bigint[]),
      recipient: address('passThrough'),
    }

  if (
    account.type === 'waterfall' &&
    eventName === 'WaterfallFunds' &&
    account.token
  ) {
    const payouts = args.payouts as bigint[]
    return {
      type: 'WaterfallFundsEvent',
      token: account.token,
      amount: payouts.reduce((sum, payout) => sum + payout, 0n),
      receiveDistributions: (args.recipients as string[]).map(
        (recipient, i) => ({
          address: getAddress(recipient),
          amount: payouts[i],
        }),
      ),
    }
  }

  if (account.type === 'vesting' && eventName === 'CreateVestingStream')
    return {
      type: 'CreateVestingStreamEvent',
      token: address('token'),
      amount: args.amount as bigint,
    }

  return undefined
}

const decodeVesting = (log: TailLog): Decoded | undefined => {
  try {
    return decodeEventLog({
      abi: vestingAbi,
      data: log.data,
      topics: log.topics as [Hex, ...Hex[]],
    }) as unknown as Decoded
  } catch {
    return undefined
  }
}

// The stream tokens that need no asking: those of the module on the page,
// and those of streams made in the blocks read.
const knownStreamTokens = (
  account: TailAccount,
  logs: TailLog[],
): StreamTokens => {
  const tokens: StreamTokens = {}
  ;(account.streams ?? []).forEach(({ id, token }) => {
    tokens[streamKey(account.address, id)] = token
  })
  logs.forEach((log) => {
    const decoded = decodeVesting(log)
    if (decoded?.eventName !== 'CreateVestingStream') return
    tokens[streamKey(log.address, decoded.args.id as bigint)] = getAddress(
      decoded.args.token as string,
    )
  })
  return tokens
}

// The tokens of the streams that the logs release from and that are not
// known otherwise, asked from the modules: one call per such stream.
export const readStreamTokens = async (
  client: TailClient,
  account: TailAccount,
  logs: TailLog[],
): Promise<StreamTokens> => {
  const known = knownStreamTokens(account, logs)
  const missing = new Map<string, { module: IAddress; id: bigint }>()
  logs.forEach((log) => {
    if (log.removed || log.topics[0] !== RELEASE_TOPIC) return
    const decoded = decodeVesting(log)
    if (!decoded) return
    const id = decoded.args.id as bigint
    const key = streamKey(log.address, id)
    if (!known[key]) missing.set(key, { module: log.address, id })
  })
  const read = await Promise.all(
    [...missing].map(async ([key, { module, id }]) => {
      const result = (await client.request({
        method: 'eth_call',
        params: [
          {
            to: module,
            data: encodeFunctionData({
              abi: vestingAbi,
              functionName: 'vestingStream',
              args: [id],
            }),
          },
          'latest',
        ],
      })) as Hex
      const stream = decodeFunctionResult({
        abi: vestingAbi,
        functionName: 'vestingStream',
        data: result,
      })
      return [key, getAddress(stream.token)] as const
    }),
  )
  return Object.fromEntries(read)
}

// The splits that the logs show the account distributing: what it earned
// by that depends on the split's fee.
export const distributedSplits = (
  account: TailAccount,
  logs: TailLog[],
): IAddress[] => {
  if (account.type !== 'user') return []
  const splits = logs.flatMap((log) => {
    if (log.removed || abiOf(account, getAddress(log.address)) === undefined)
      return []
    try {
      const { eventName, args } = decodeEventLog({
        abi: splitMainPolygonAbi,
        data: log.data,
        topics: log.topics as [Hex, ...Hex[]],
      })
      return (eventName === 'DistributeETH' ||
        eventName === 'DistributeERC20') &&
        getAddress(args.distributorAddress) === account.address
        ? [getAddress(args.split)]
        : []
    } catch {
      return []
    }
  })
  return [...new Set(splits)]
}

// A log and the event the activity list shows for it.
export type TailEntry = { log: TailLog; event: IAccountEvent }

// The key of an event that tells whether two lines are the same one. One
// trade with a swapper gives a line per token the swapper gave.
export const eventKey = (event: {
  transaction: string
  logIndex: number
  type?: string
  inputToken?: string
}): string =>
  `${event.transaction.toLowerCase()}-${event.logIndex}${
    event.type === 'SwapFundsEvent' && event.inputToken
      ? `-${event.inputToken.toLowerCase()}`
      : ''
  }`

// The events of the logs that the account's activity list shows, newest
// first. `timeOf` gives the time of a block.
export const tailEntries = (
  account: TailAccount,
  logs: TailLog[],
  timeOf: (block: number) => number,
  facts: TailFacts = {},
): TailEntry[] => {
  const known: TailFacts = {
    ...facts,
    streamTokens: {
      ...facts.streamTokens,
      ...knownStreamTokens(account, logs),
    },
  }
  const entries = logs.flatMap((log): TailEntry[] => {
    if (log.removed) return []
    const emitter = getAddress(log.address)
    const abi = abiOf(account, emitter)
    if (!abi) return []
    let decoded: Decoded
    try {
      decoded = decodeEventLog({
        abi,
        data: log.data,
        topics: log.topics as [Hex, ...Hex[]],
      }) as unknown as Decoded
    } catch {
      // An event of the contract that the list does not know.
      return []
    }
    const bodies = bodyOf(account, emitter, decoded, known) ?? []
    return [bodies].flat().map((body) => ({
      log,
      event: {
        ...body,
        chainId: account.chainId,
        timestamp: timeOf(Number(log.blockNumber)),
        account: account.address,
        transaction: log.transactionHash,
        logIndex: Number(log.logIndex),
      } as IAccountEvent,
    }))
  })
  const seen = new Set<string>()
  return entries
    .filter(({ event }) => {
      const key = eventKey(event)
      if (seen.has(key)) return false
      seen.add(key)
      return true
    })
    .sort(
      (a, b) =>
        Number(b.log.blockNumber) - Number(a.log.blockNumber) ||
        b.event.logIndex - a.event.logIndex,
    )
}

// The newest block of a chain and its time.
export type ChainHead = { block: number; time: number }

export const readHead = async (client: TailClient): Promise<ChainHead> => {
  const block = (await client.request({
    method: 'eth_getBlockByNumber',
    params: ['latest', false],
  })) as { number: Hex; timestamp: Hex }
  return { block: Number(block.number), time: Number(block.timestamp) }
}

// The blocks from..to, both included, in ranges a query may cover.
export const queryRanges = (from: number, to: number): [number, number][] =>
  from > to
    ? []
    : [
        [from, Math.min(to, from + TAIL_QUERY_BLOCKS - 1)],
        ...queryRanges(from + TAIL_QUERY_BLOCKS, to),
      ]

// The logs of the account's queries in the blocks from..to, both included.
export const readTailLogs = async (
  client: TailClient,
  account: TailAccount,
  from: number,
  to: number,
): Promise<TailLog[]> => {
  const results = await Promise.all(
    tailFilters(account).flatMap((filter) =>
      queryRanges(from, to).map(
        ([first, last]) =>
          client.request({
            method: 'eth_getLogs',
            params: [
              {
                ...filter,
                fromBlock: `0x${first.toString(16)}`,
                toBlock: `0x${last.toString(16)}`,
              },
            ],
          }) as Promise<TailLog[]>,
      ),
    ),
  )
  return results.flat()
}

// The time of a block between two blocks whose time is known.
export const blockTimes =
  (known: ChainHead, head: ChainHead) =>
  (block: number): number => {
    if (head.block <= known.block) return head.time
    const perBlock = (head.time - known.time) / (head.block - known.block)
    return Math.round(head.time - (head.block - block) * perBlock)
  }
