// The contracts of a chain in the order they were created, read newest
// first: for one chain or several as one list, for one type or all.

import { toAccountType } from '~/data/convert'
import { KIND, keys, readFile } from '~/data/file'
import { MergedPager, RowPager } from '~/data/merge'
import { PagedSource } from '~/data/paging'
import { ContractPage } from '~/data/records/splits/v1/files_pb'
import { IAccountType } from '~/types'

// The lists the store keeps per chain: one of all contracts and one per
// type it tells apart.
export const SERIES = {
  all: 'all',
  split: 'split',
  splitV2: 'split-v2',
  splitV2o1: 'split-v2o1',
  splitV2o2: 'split-v2o2',
  vesting: 'vesting',
  waterfall: 'waterfall',
  liquidSplit: 'liquid-split',
  swapper: 'swapper',
  passThroughWallet: 'pass-through-wallet',
} as const

export type Series = keyof typeof SERIES

export type ListedContract = {
  chainId: number
  address: `0x${string}`
  type: IAccountType['type']
  // The block it was created in.
  block: number
  // When that was, in seconds since 1970, to the minute. Undefined on a
  // chain whose blocks the store has no times for.
  created?: number
}

const toAddress = (bytes: Uint8Array): `0x${string}` =>
  `0x${[...bytes].map((byte) => byte.toString(16).padStart(2, '0')).join('')}`

// The contracts of a file, newest first as the file has them. A file
// names the times of its newest and its oldest block; a contract between
// them is dated by where its block stands between those two.
export const contractsOf = (
  chainId: number,
  page: ContractPage,
): ListedContract[] => {
  const entries = page.contracts
  if (entries.length === 0) return []
  const newestTime = Number(page.newestTime)
  const oldestTime = Number(page.oldestTime)
  const newestBlock = Number(entries[0].createdBlock)
  const oldestBlock = Number(entries[entries.length - 1].createdBlock)
  const isDated = newestTime > 0 && oldestTime > 0
  return entries.flatMap((entry) => {
    const type = toAccountType(entry.type)
    if (!type || type === 'user') return []
    const block = Number(entry.createdBlock)
    const created = !isDated
      ? undefined
      : newestBlock === oldestBlock
        ? newestTime
        : Math.round(
            oldestTime +
              ((block - oldestBlock) * (newestTime - oldestTime)) /
                (newestBlock - oldestBlock),
          )
    return [
      { chainId, address: toAddress(entry.address), type, block, created },
    ]
  })
}

// One list of a chain: how many contracts it has and its files, each
// newest first. Undefined if the chain has no such list.
export type ContractListSource = (
  chainId: number,
  series: Series,
) => Promise<PagedSource<ListedContract> | undefined>

// The index and the newest file of a list change; a copy of them is
// reused for this long. Every other file is full and never changes.
const NEWEST_TTL_MS = 30_000

// A list as the store keeps it.
export const storedContractList: ContractListSource = async (
  chainId,
  series,
) => {
  const index = await readFile(
    keys.contractList(chainId, SERIES[series]),
    KIND.contractList,
    { ttl: NEWEST_TTL_MS },
  )
  if (!index) return undefined
  return {
    total: index.count,
    first: [],
    pages: index.pages,
    // The newest file has the highest number.
    layout: 'older',
    loadPage: async (n) => {
      const page = await readFile(
        keys.contractPage(chainId, SERIES[series], n),
        KIND.contractPage,
        n < index.pages - 1 ? { immutable: true } : { ttl: NEWEST_TTL_MS },
      )
      return page ? contractsOf(chainId, page) : []
    },
  }
}

export type ContractList = {
  // Contracts in the lists together.
  total: number
  pager: RowPager<ListedContract>
}

// Several lists as one, newest first. Reads the index of each list now
// and a file of a list only when its rows are due. Contracts without a
// time come after all that have one.
export const openContractList = async (
  source: ContractListSource,
  chainIds: number[],
  series: Series[],
): Promise<ContractList> => {
  const lists = (
    await Promise.all(
      chainIds.flatMap((chainId) => series.map((one) => source(chainId, one))),
    )
  ).filter((list) => list !== undefined)
  return {
    total: lists.reduce((sum, list) => sum + list.total, 0),
    pager: new MergedPager(
      lists,
      (a, b) =>
        (b.created ?? 0) - (a.created ?? 0) ||
        a.chainId - b.chainId ||
        b.block - a.block ||
        a.address.localeCompare(b.address),
    ),
  }
}
