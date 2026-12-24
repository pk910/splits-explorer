import { SupportedChainId } from '~/constants/chains'
import { PagedSource } from '~/data/paging'
import {
  IAccountEvent,
  IAccountType,
  IAddress,
  IHolder,
  IRecipient,
} from '~/types'

// What the pages are built from. These are the shapes the data layer hands
// to components; how a file is encoded stays inside the data layer.

// A token as the file that mentions it names it. Symbol and decimals are
// missing where the token contract does not answer.
export type TokenInfo = {
  address: IAddress
  symbol?: string
  decimals?: number
}

// One line of an address's activity. The event holds what the line shows.
// Lists that only a click reveals (the recipients of a distribution, the
// members a change added and removed, the tokens of a large withdrawal, the
// calls of a batch) are empty until the detail is loaded; `count` says how
// many entries there are.
export type ActivityLine = {
  // The number of the event in the address's activity, counted from 0.
  seq: number
  event: IAccountEvent
  count?: number
  hasDetail: boolean
}

// An activity line of a feed: the line and the contract it belongs to.
export type FeedLine = ActivityLine & {
  contract: IAddress
  contractType: IAccountType['type']
}

export type RelationRole =
  | 'recipient'
  | 'holder'
  | 'controller'
  | 'pendingController'
  | 'owner'
  | 'beneficiary'
  | 'trancheRecipient'
  | 'nonWaterfallRecipient'
  | 'passThrough'

// A contract in which the address has a role. It carries nothing that
// changes when the contract is used; the contract's own file has that.
export type Relation = {
  address: IAddress
  chainId: SupportedChainId
  type: IAccountType['type']
  parentEntityType?: string
  role: RelationRole
  // The share the role has, and what it is a share of.
  share?: bigint
  shareTotal?: bigint
  // The block in which the role began.
  since: number
  ended: boolean
}

// What an address or contract has moved of one token.
export type TokenTotal = {
  token: IAddress
  earned: bigint
  withdrawn: bigint
  splitmainBalance: bigint
  warehouseBalance: bigint
  distributed: bigint
}

// A recipient or holder with what it has earned from the contract.
export type Member = (IRecipient | IHolder) & {
  // The share exactly as the contract holds it.
  allocation: bigint
  // The position in the contract's own list.
  index: number
  // No longer a member; listed for what it earned. Its share is zero.
  former: boolean
  earned: { [token: string]: bigint }
}

// Everything the page of one address is built from: the first screen, and
// the four lists that continue in further files.
export type AccountView = {
  account: IAccountType
  tokens: TokenInfo[]
  createdBlock: number
  totals: PagedSource<TokenTotal>
  members: PagedSource<Member>
  relations: PagedSource<Relation>
  activity: PagedSource<ActivityLine>
  // The line with its lists filled in. Resolves to the line itself when it
  // has no detail.
  loadDetail: (line: ActivityLine) => Promise<ActivityLine>
}

// How far one chain has been read.
export type ChainStatus = {
  chainId: number
  name: string
  // The newest block whose events are in the data, and its time.
  block: number
  blockTime: number
  // When the data was last written.
  updated: number
  // True when the chain is no longer read; its data stays as it is.
  frozen: boolean
}

// What the status says that is not about a chain. Every part is there only
// if the indexer that wrote the status has it. Times are in seconds since
// 1970; zero means not since the indexer started.
export type ServiceStatus = {
  indexer?: { version: string; started: number; time: number }
  prices?: {
    time: number
    defiLlama?: number
    dexScreener?: number
    coinGecko?: number
  }
  hints?: { pulled: number; checked: number; pending: number; waiting: number }
  cache?: { writeFailures: number }
  oversized?: number
}
