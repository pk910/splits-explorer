import {
  getSplitMainAddress,
  getWarehouseAddress,
} from '@0xsplits/splits-sdk/constants'
import {
  passThroughWalletAbi,
  splitMainPolygonAbi,
  swapperAbi,
  vestingAbi,
  warehouseAbi,
  waterfallAbi,
} from '@0xsplits/splits-sdk/constants/abi'
import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  Abi,
  Hex,
  encodeAbiParameters,
  encodeEventTopics,
  getAbiItem,
  getAddress,
  pad,
} from 'viem'

import {
  TailAccount,
  TailLog,
  blockTimes,
  distributedSplits,
  eventKey,
  queryRanges,
  tailEntries,
  tailFilters,
} from '~/data/tail'
import { IAddress } from '~/types'

const USER = '0xd054d510F707db6A75659d136E670bC11212f334' as IAddress
const SPLIT = '0xd982477216daDD4C258094B071b49D17b6271d66' as IAddress
const TOKEN = '0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48' as IAddress
const NATIVE = '0xEeeeeEeeeEeEeeEeEeEeeEEEeeeeEeeeeeeeEEeE' as IAddress
const ZERO = '0x0000000000000000000000000000000000000000'

const user: TailAccount = { chainId: 1, address: USER, type: 'user' }
const split: TailAccount = {
  chainId: 1,
  address: SPLIT,
  type: 'split',
  recipients: [USER],
}

const log = (
  address: string,
  topics: Hex[],
  data: Hex,
  block: number,
  logIndex: number,
): TailLog => ({
  address: address as IAddress,
  topics,
  data,
  blockNumber: `0x${block.toString(16)}`,
  transactionHash: pad(`0x${block.toString(16)}`),
  logIndex: `0x${logIndex.toString(16)}`,
})

const withdrawal = (account: IAddress, block: number, logIndex: number) =>
  log(
    getSplitMainAddress(1),
    encodeEventTopics({
      abi: splitMainPolygonAbi,
      eventName: 'Withdrawal',
      args: { account },
    }) as Hex[],
    encodeAbiParameters(
      [{ type: 'uint256' }, { type: 'address[]' }, { type: 'uint256[]' }],
      [5n, [TOKEN], [7n]],
    ),
    block,
    logIndex,
  )

test('a user is looked for in the indexed fields of the shared contracts', () => {
  const filters = tailFilters(user)
  assert.equal(filters.length, 3)
  const named = pad(USER.toLowerCase() as Hex)
  assert.deepEqual(
    filters.map(({ topics }) => topics),
    [
      [null, named],
      [null, null, named],
      [null, null, null, named],
    ],
  )
  assert.deepEqual(tailFilters({ ...user, type: 'liquidSplit' }), [])
  assert.deepEqual(tailFilters({ ...split, type: 'splitV2' }), [
    { address: SPLIT },
  ])
})

test('withdrawals of a user become lines, newest first, each once', () => {
  const warehouse = log(
    getWarehouseAddress(),
    encodeEventTopics({
      abi: warehouseAbi,
      eventName: 'Withdraw',
      args: { owner: USER, token: NATIVE, withdrawer: USER },
    }) as Hex[],
    encodeAbiParameters([{ type: 'uint256' }, { type: 'uint256' }], [9n, 0n]),
    101,
    4,
  )
  const first = withdrawal(USER, 100, 2)
  const entries = tailEntries(
    user,
    // The same log comes back from more than one query.
    [first, warehouse, first, withdrawal(SPLIT, 100, 3)],
    (block) => block * 10,
  )
  assert.deepEqual(
    entries.map(({ event }) => [event.type, event.timestamp, event.logIndex]),
    [
      ['WarehouseWithdrawEvent', 1010, 4],
      ['WithdrawalEvent', 1000, 2],
    ],
  )
  const [fromWarehouse, fromSplitMain] = entries.map(({ event }) => event)
  assert.equal(
    fromWarehouse.type === 'WarehouseWithdrawEvent' && fromWarehouse.token,
    ZERO,
  )
  assert.deepEqual(
    fromSplitMain.type === 'WithdrawalEvent' && fromSplitMain.balances,
    { [ZERO]: 5n, [TOKEN]: 7n },
  )
})

test('a split gets its distributions and what an update changed', () => {
  const distributed = log(
    getSplitMainAddress(1),
    encodeEventTopics({
      abi: splitMainPolygonAbi,
      eventName: 'DistributeERC20',
      args: { split: SPLIT, token: TOKEN, distributorAddress: USER },
    }) as Hex[],
    encodeAbiParameters([{ type: 'uint256' }], [40n]),
    7,
    1,
  )
  const updated = log(
    getSplitMainAddress(1),
    encodeEventTopics({
      abi: splitMainPolygonAbi,
      eventName: 'UpdateSplit',
      args: { split: SPLIT },
    }) as Hex[],
    encodeAbiParameters(
      [{ type: 'address[]' }, { type: 'uint32[]' }, { type: 'uint32' }],
      [[TOKEN], [1000000], 0],
    ),
    8,
    0,
  )
  const [update, distribution] = tailEntries(
    split,
    [distributed, updated],
    () => 1,
  ).map(({ event }) => event)
  assert.ok(distribution.type === 'DistributionEvent')
  assert.equal(distribution.amount, 40n)
  assert.equal(distribution.token, TOKEN)
  assert.ok(update.type === 'UpdateSplitEvent')
  assert.deepEqual(update.addedRecipients, [TOKEN])
  assert.deepEqual(update.removedRecipients, [USER])
})

test('the time of a block lies between two known ones', () => {
  const timeOf = blockTimes(
    { block: 100, time: 1000 },
    { block: 110, time: 1120 },
  )
  assert.equal(timeOf(110), 1120)
  assert.equal(timeOf(105), 1060)
  assert.equal(
    blockTimes({ block: 5, time: 50 }, { block: 5, time: 70 })(5),
    70,
  )
})

test('a release from a vesting stream shows on the module and on whom it pays', () => {
  const MODULE = '0x25941dC771bB64514Fc8abBce970307Fb9d477e9' as IAddress
  const release = log(
    MODULE.toLowerCase(),
    encodeEventTopics({
      abi: vestingAbi,
      eventName: 'ReleaseFromVestingStream',
      args: { id: 2n },
    }) as Hex[],
    encodeAbiParameters([{ type: 'uint256' }], [700n]),
    120,
    4,
  )
  const created = log(
    MODULE.toLowerCase(),
    encodeEventTopics({
      abi: vestingAbi,
      eventName: 'CreateVestingStream',
      args: { id: 2n, token: TOKEN },
    }) as Hex[],
    encodeAbiParameters([{ type: 'uint256' }], [1000n]),
    119,
    1,
  )
  const balancesArray = [{ token: TOKEN, amount: 700n }]

  const module: TailAccount = {
    chainId: 1,
    address: MODULE,
    type: 'vesting',
    beneficiary: USER,
    streams: [{ id: 2, token: TOKEN }],
  }
  const [onModule] = tailEntries(module, [release], () => 0)
  assert.deepEqual(
    { ...onModule.event, timestamp: undefined },
    {
      type: 'ReleaseVestingFundsEvent',
      beneficiary: USER,
      balancesArray,
      chainId: 1,
      timestamp: undefined,
      account: MODULE,
      transaction: release.transactionHash,
      logIndex: 4,
    },
  )
  // A stream made in the same blocks tells its token itself.
  assert.deepEqual(
    tailEntries({ ...module, streams: [] }, [release, created], () => 0).map(
      ({ event }) => event.type,
    ),
    ['ReleaseVestingFundsEvent', 'CreateVestingStreamEvent'],
  )
  // Without the token there is no line.
  assert.equal(
    tailEntries({ ...module, streams: [] }, [release], () => 0).length,
    0,
  )

  const paid: TailAccount = { ...user, vesting: [MODULE] }
  assert.deepEqual(tailFilters(paid)[3], {
    address: [MODULE],
    topics: release.topics.slice(0, 1),
  })
  const [received] = tailEntries(paid, [release], () => 0, {
    streamTokens: { [`${MODULE.toLowerCase()}-2`]: TOKEN },
  })
  assert.equal(received.event.type, 'ReceiveVestedFundsEvent')
  assert.deepEqual(
    received.event.type === 'ReceiveVestedFundsEvent' && {
      module: received.event.vestingModule,
      balancesArray: received.event.balancesArray,
    },
    { module: MODULE, balancesArray },
  )
})

// A log of `emitter` for the event of that name: its indexed arguments in
// the topics, the others in the data.
const emitted = (
  emitter: string,
  abi: Abi,
  eventName: string,
  indexed: Record<string, unknown>,
  values: unknown[],
  logIndex: number,
): TailLog => {
  const item = getAbiItem({ abi, name: eventName }) as unknown as {
    inputs: { indexed?: boolean }[]
  }
  return log(
    emitter.toLowerCase(),
    encodeEventTopics({ abi, eventName, args: indexed }) as Hex[],
    encodeAbiParameters(
      item.inputs.filter((input) => !input.indexed) as never,
      values as never,
    ),
    200,
    logIndex,
  )
}

const OTHER = '0x6B175474E89094C44Da98b954EedeAC495271d0F' as IAddress
const PARTY = getAddress('0x2e1a2823b6e65e6ac46bad6e0cc4096976fc265e')

test('a swapper shows its trades, one line per token given, and its changes', () => {
  const swapper: TailAccount = {
    chainId: 1,
    address: SPLIT,
    type: 'swapper',
    beneficiary: USER,
    tokenToBeneficiary: TOKEN,
  }
  assert.deepEqual(tailFilters(swapper), [{ address: SPLIT }])
  const quote = (base: string, baseAmount: bigint) => ({
    quotePair: { base, quote: TOKEN },
    baseAmount,
    data: '0x',
  })
  const flash = emitted(
    SPLIT,
    swapperAbi as Abi,
    'Flash',
    { beneficiary: USER, trader: PARTY },
    [
      [quote(ZERO, 5n), quote(OTHER, 7n), quote(ZERO, 1n)],
      TOKEN,
      [50n, 70n, 10n],
      3n,
    ],
    2,
  )
  const swaps = tailEntries(swapper, [flash], () => 0).map(({ event }) => event)
  assert.deepEqual(
    swaps.map(
      (event) =>
        event.type === 'SwapFundsEvent' && [
          event.inputToken,
          event.inputAmount,
          event.outputToken,
          event.outputAmount,
          event.recipient,
        ],
    ),
    [
      [ZERO, 6n, TOKEN, 60n, USER],
      [OTHER, 7n, TOKEN, 70n, USER],
      [TOKEN, 3n, TOKEN, 3n, USER],
    ],
  )
  assert.equal(new Set(swaps.map(eventKey)).size, 3)

  const changes = tailEntries(
    swapper,
    [
      emitted(SPLIT, swapperAbi as Abi, 'SetBeneficiary', {}, [PARTY], 3),
      emitted(
        SPLIT,
        swapperAbi as Abi,
        'SetTokenToBeneficiary',
        {},
        [OTHER],
        4,
      ),
    ],
    () => 0,
  ).map(({ event }) => event)
  assert.deepEqual(
    changes.map((event) =>
      event.type === 'UpdateSwapperTokenEvent'
        ? [event.oldToken, event.newToken]
        : event.type === 'UpdateSwapperBeneficiaryEvent' && [
            event.oldBeneficiary,
            event.newBeneficiary,
          ],
    ),
    [
      [TOKEN, OTHER],
      [USER, PARTY],
    ],
  )
})

test('recovered funds of a waterfall and a new pass-through account', () => {
  const [recovered] = tailEntries(
    { chainId: 1, address: SPLIT, type: 'waterfall', token: TOKEN },
    [
      emitted(
        SPLIT,
        waterfallAbi as Abi,
        'RecoverNonWaterfallFunds',
        {},
        [OTHER, PARTY, 9n],
        1,
      ),
    ],
    () => 0,
  )
  assert.deepEqual(
    recovered.event.type === 'RecoverNonWaterfallFundsEvent' && [
      recovered.event.token,
      recovered.event.amount,
      recovered.event.receiver,
    ],
    [OTHER, 9n, PARTY],
  )

  const [moved] = tailEntries(
    {
      chainId: 1,
      address: SPLIT,
      type: 'passThroughWallet',
      passThroughAccount: USER,
    },
    [
      emitted(
        SPLIT,
        passThroughWalletAbi as Abi,
        'SetPassThrough',
        {},
        [PARTY],
        1,
      ),
    ],
    () => 0,
  )
  assert.deepEqual(
    moved.event.type === 'UpdatePassThroughAccountEvent' && [
      moved.event.oldPassThroughAccount,
      moved.event.newPassThroughAccount,
    ],
    [USER, PARTY],
  )
})

test('the fee a user earned by distributing a split', () => {
  const distributed = emitted(
    getSplitMainAddress(1),
    splitMainPolygonAbi as Abi,
    'DistributeERC20',
    { split: SPLIT, token: TOKEN, distributorAddress: USER },
    [1_000_000n],
    6,
  )
  assert.deepEqual(distributedSplits(user, [distributed]), [SPLIT])
  // Without the split's fee there is no line; with a fee of 1% there is.
  assert.equal(tailEntries(user, [distributed], () => 0).length, 0)
  const [fee] = tailEntries(user, [distributed], () => 0, {
    distributorFees: { [SPLIT.toLowerCase()]: 10_000 },
  })
  assert.deepEqual(
    fee.event.type === 'DistributeDistributionEvent' && [
      fee.event.split,
      fee.event.splitType,
      fee.event.token,
      fee.event.amount,
    ],
    [SPLIT, 'split', TOKEN, 10_000n],
  )
})

test('a long gap is read in several queries', () => {
  assert.deepEqual(queryRanges(11, 10), [])
  assert.deepEqual(queryRanges(10, 10), [[10, 10]])
  assert.deepEqual(queryRanges(1, 6700), [
    [1, 5000],
    [5001, 6700],
  ])
})
