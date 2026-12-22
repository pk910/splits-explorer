import {
  getSplitMainAddress,
  getWarehouseAddress,
} from '@0xsplits/splits-sdk/constants'
import {
  splitMainPolygonAbi,
  warehouseAbi,
} from '@0xsplits/splits-sdk/constants/abi'
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { Hex, encodeAbiParameters, encodeEventTopics, pad } from 'viem'

import {
  TailAccount,
  TailLog,
  blockTimes,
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
  assert.deepEqual(tailFilters({ ...user, type: 'swapper' }), [])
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
