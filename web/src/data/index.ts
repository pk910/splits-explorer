// What the pages read: accounts, their lists, feeds and the state of the
// data, taken from the files of the store.
//
// A page reads the files of the address it shows. Its first screen is that
// address's file alone; lists continue in further files when the visitor
// scrolls or asks for all rows; what a line of activity reveals when it is
// opened is in a file of its own.

import { ADDRESS_ZERO } from '~/constants/addresses'
import { SupportedChainId } from '~/constants/chains'
import {
  accountOfHead,
  balancesOf,
  holdersOf,
  kindOfHead,
  memberOf,
  oracleOf,
  recipientsOf,
  totalsOf,
} from '~/data/account'
import { TokenTable, toAccountType, toAddress } from '~/data/convert'
import { StoredLine, activityLines, withDetail } from '~/data/events'
import {
  FileError,
  KIND,
  decodeFile,
  keys,
  readFile,
  readJson,
  readRange,
  requireFile,
} from '~/data/file'
import { PagedSource, Pager, unpaged } from '~/data/paging'
import {
  Detail,
  Feed,
  FeedLine as FeedRecord,
  Head,
} from '~/data/records/splits/v1/files_pb'
import { relatedOf, relationsOf } from '~/data/relations'
import {
  AccountView,
  ActivityLine,
  ChainStatus,
  ServiceStatus,
  FeedLine,
  Member,
  Relation,
} from '~/data/types'
import {
  IAccount,
  IAccountEvent,
  IAccountType,
  IAddress,
  IOracle,
  ISubgraphAccount,
  ISwapper,
} from '~/types'

export type { AccountView, ActivityLine, ChainStatus, FeedLine, Member }

// How many tokens a related contract's balance is read for.
const MAX_BALANCE_TOKENS = 10

type Loaded = {
  head: Head
  tokens: TokenTable
  // Undefined for a file that is not an account of the protocol.
  view?: AccountView
}

// The detail of a line, from where the store keeps it: in a file of its
// own, or as a part of a file that packs the details of many events. The
// line says which; the part is byte for byte what the file would be.
// Everything that opens a line reads its detail here.
const readDetail = async (stored: StoredLine, seq: number): Promise<Detail> => {
  const { chainId, address } = stored.owner
  const at = stored.line.detailAt
  if (!at)
    return requireFile(keys.detail(chainId, address, seq), KIND.detail, {
      immutable: true,
    })
  const key = keys.detailPack(chainId, at.batch, at.pack)
  const bytes = await readRange(key, { offset: at.offset, length: at.length })
  if (!bytes) throw new FileError(`${key} is missing`)
  return decodeFile(bytes, KIND.detail)
}

// The line with what its detail lists filled in. A detail in a file of
// its own is the file of the address in whose activity the line stands;
// for a line of a feed that is the contract.
export const loadLineDetail = async (
  line: ActivityLine,
): Promise<ActivityLine> => {
  const stored = line as StoredLine
  if (!line.hasDetail || !stored.line) return line
  return withDetail(stored, await readDetail(stored, line.seq))
}

const viewOf = (
  chainId: SupportedChainId,
  address: IAddress,
  head: Head,
  tokens: TokenTable,
): AccountView | undefined => {
  const account = accountOfHead(chainId, address, head, tokens)
  if (!account) return undefined

  const owner = {
    chainId,
    address,
    type: account.type,
    ...(account.type === 'waterfall' && {
      trancheRecipients: account.tranches.map((tranche) => tranche.recipient),
    }),
  }
  const chunks = head.activity?.chunks ?? 0

  return {
    account,
    tokens: tokens.tokens,
    createdBlock: Number(head.account?.createdBlock ?? 0),
    totals: {
      total: head.totals?.count ?? 0,
      first: totalsOf(chainId, head.totals?.rows ?? [], tokens),
      pages: head.totals?.pages ?? 0,
      layout: 'all',
      loadPage: async (n) => {
        const page = await requireFile(
          keys.totalsPage(chainId, address, n),
          KIND.totalsPage,
        )
        const table = new TokenTable(chainId, page.tokens)
        return totalsOf(chainId, page.rows, table)
      },
    },
    members: {
      total: head.members?.entries ?? 0,
      first: (head.members?.rows ?? []).map((row) => memberOf(row, tokens)),
      pages: head.members?.pages ?? 0,
      layout: 'all',
      loadPage: async (n) => {
        const page = await requireFile(
          keys.membersPage(chainId, address, n),
          KIND.membersPage,
        )
        const table = new TokenTable(chainId, page.tokens)
        return page.rows.map((row) => memberOf(row, table))
      },
    },
    relations: {
      total: head.relations?.count ?? 0,
      first: relationsOf(chainId, head.relations?.rows ?? []),
      pages: head.relations?.chunks ?? 0,
      layout: 'older',
      loadPage: async (n) => {
        const chunk = await requireFile(
          keys.relationsChunk(chainId, address, n),
          KIND.relationsChunk,
        )
        return relationsOf(chainId, chunk.rows)
      },
    },
    activity: {
      total: Number(head.activity?.next ?? 0),
      first: activityLines(owner, head.activity?.lines ?? [], tokens),
      pages: chunks,
      layout: 'older',
      loadPage: async (n) => {
        const chunk = await requireFile(
          keys.activityChunk(chainId, address, n),
          KIND.activityChunk,
          // Every chunk but the newest is full and never written again.
          { immutable: n < chunks - 1 },
        )
        return activityLines(
          owner,
          chunk.lines,
          new TokenTable(chainId, chunk.tokens),
        )
      },
    },
    loadDetail: loadLineDetail,
  }
}

const loadHead = async (
  chainId: SupportedChainId,
  address: string,
  fresh = false,
): Promise<Loaded | undefined> => {
  const head = await readFile(keys.head(chainId, address), KIND.head, { fresh })
  if (!head) return undefined
  const tokens = new TokenTable(chainId, head.tokens)
  // The address as the app writes it.
  const checksummed = toAddress(
    Uint8Array.from(
      (address.replace(/^0x/, '').match(/../g) ?? []).map((byte) =>
        parseInt(byte, 16),
      ),
    ),
  )
  return { head, tokens, view: viewOf(chainId, checksummed, head, tokens) }
}

// The views in use, so that the lists of a page continue from the file its
// first screen came from.
const views = new Map<string, { head: Head; view: AccountView }>()
const viewKey = (chainId: number, address: string) =>
  `${chainId}:${address.toLowerCase()}`

// Everything the page of an address is built from. Undefined if the store
// has nothing about the address on the chain.
export const loadAccountView = async (
  chainId: SupportedChainId,
  address: string,
  fresh = false,
): Promise<AccountView | undefined> => {
  const key = viewKey(chainId, address)
  const kept = views.get(key)
  if (kept && !fresh) return kept.view
  const loaded = await loadHead(chainId, address, fresh)
  if (!loaded?.view) return undefined
  // The same file gives the same view, so that a list on screen and the
  // page around it continue from one object.
  const again = views.get(key)
  if (again?.head === loaded.head) return again.view
  const view = await withOracle(await withAllRows(loaded.view))
  views.set(key, { head: loaded.head, view })
  return view
}

// A page shows every recipient or holder of a contract and its sums in
// every token. Where the address's file does not hold them all, the pages
// that do are read with it.
const withAllRows = async (view: AccountView): Promise<AccountView> => {
  const needsMembers = view.members.first.length < view.members.total
  const needsTotals = view.totals.pages > 0
  if (!needsMembers && !needsTotals) return view

  const [members, totals] = await Promise.all([
    needsMembers ? new Pager(view.members).loadAll() : undefined,
    needsTotals ? new Pager(view.totals).loadAll() : undefined,
  ])
  let account = view.account
  if (members) {
    if ('recipients' in account)
      account = { ...account, ...recipientsOf(members.rows) }
    else if (account.type === 'liquidSplit')
      account = { ...account, ...holdersOf(members.rows) }
  }
  if (totals) {
    const sums = balancesOf(totals.rows)
    account =
      account.type === 'user'
        ? {
            ...account,
            withdrawn: sums.withdrawn,
            splitmainBalances: sums.splitmainBalances,
            warehouseBalances: sums.warehouseBalances,
          }
        : {
            ...account,
            splitmainBalances: sums.splitmainBalances,
            warehouseBalances: sums.warehouseBalances,
            distributions: sums.distributions,
            balanceTokens: totals.rows.map((total) => total.token),
          }
  }
  return {
    ...view,
    account,
    ...(members && { members: unpaged(members.rows) }),
    ...(totals && { totals: unpaged(totals.rows) }),
  }
}

// A swapper names its oracle; the oracle's kind and pairs are in the
// oracle's own file.
const withOracle = async (view: AccountView): Promise<AccountView> => {
  const { account } = view
  if (account.type !== 'swapper' || account.oracle.address === ADDRESS_ZERO)
    return view
  const oracle = await loadHead(account.chainId, account.oracle.address)
  if (!oracle || kindOfHead(oracle.head) !== 'oracle') return view
  const settings =
    oracle.head.contract.case === 'oracle'
      ? oracle.head.contract.value
      : undefined
  return {
    ...view,
    account: {
      ...account,
      oracle: oracleOf(account.oracle.address, settings, oracle.tokens),
    } satisfies ISwapper,
  }
}

// The oracle at an address, with its kind and pairs, from its own file.
// Undefined if the store has no oracle there.
export const loadOracle = async (
  chainId: SupportedChainId,
  address: string,
): Promise<IOracle | undefined> => {
  const oracle = await loadHead(chainId, address)
  if (!oracle || kindOfHead(oracle.head) !== 'oracle') return undefined
  return oracleOf(
    address as IAddress,
    oracle.head.contract.case === 'oracle'
      ? oracle.head.contract.value
      : undefined,
    oracle.tokens,
  )
}

// The account of an address, from its file.
export const loadAccount = async (
  address: string,
  chainId: number,
  fresh = false,
): Promise<IAccountType | undefined> =>
  (await loadAccountView(chainId as SupportedChainId, address, fresh))?.account

// What a preview of an address or a row of a list shows: the address's
// file and nothing else. Its largest recipients, with the number of all of
// them; its most recently changed totals; the contracts of its newest
// roles.
export const loadAccountPreview = async (
  address: string,
  chainId: number,
): Promise<IAccountType | undefined> => {
  const view = (await loadHead(chainId as SupportedChainId, address))?.view
  if (!view) return undefined
  const { addresses } = relatedOf(
    view.relations.first,
    view.account.address,
    [],
    view.account.type,
  )
  const isHeadOnly =
    view.members.first.length < view.members.total ||
    view.totals.pages > 0 ||
    view.relations.pages > 0
  return { ...view.account, ...addresses, ...(isHeadOnly && { isHeadOnly }) }
}

// Added to the time of a contract's newest activity so that it orders
// above every block number.
const ACTIVITY_FIRST = 1e11

// How many related contracts a page lists at most, newest first.
const MAX_RELATED = 1000

// The newest roles of an address, up to MAX_RELATED: those of its file and
// as many further files as that takes.
const newestRelations = async (view: AccountView): Promise<Relation[]> => {
  const pager = new Pager(view.relations)
  while (pager.state.rows.length < MAX_RELATED && pager.state.hasMore)
    await pager.loadMore()
  return pager.state.rows.slice(0, MAX_RELATED)
}

// The tokens worth reading the balance of a related contract for: the
// ones the address has most recently had anything in.
const balanceTokensOf = (view: AccountView): string[] =>
  view.totals.first.slice(0, MAX_BALANCE_TOKENS).map((total) => total.token)

// The account of an address together with the contracts it has a role in,
// as far as its own file names them.
export const loadFullAccount = async (
  address: string,
  chainId: number,
): Promise<ISubgraphAccount> => {
  const view = await loadAccountView(chainId as SupportedChainId, address, true)
  const response: ISubgraphAccount = {}
  if (!view) return response

  const { account } = view
  const { related, addresses } = relatedOf(
    await newestRelations(view),
    account.address,
    balanceTokensOf(view),
    account.type,
  )
  // Contracts the address has activity from are listed first, the most
  // recently active first. Times are far above block numbers, which order
  // the rest.
  const newest = new Map<string, number>()
  view.activity.first.forEach((line) => {
    const { contract, timestamp } = (line as StoredLine).line
    const address = toAddress(contract)
    if (contract.length > 0 && !newest.has(address))
      newest.set(address, Number(timestamp))
  })
  Object.values(related)
    .flat()
    .forEach((contract) => {
      const time = newest.get(contract.address)
      contract.listedOrder = time ? ACTIVITY_FIRST + time : contract.latestBlock
    })
  Object.assign(response, related)
  response.account = { ...account, ...addresses }

  // A diversifier is a wallet in front of a split whose recipients are
  // swappers. Its page shows all three layers, so the split and the
  // swappers are part of what it loads.
  if (
    account.type === 'passThroughWallet' &&
    account.parentEntityType === 'diversifier'
  ) {
    const split = await loadAccount(account.passThroughAccount, chainId)
    if (split && 'recipients' in split) {
      response.upstreamSplits = [...(response.upstreamSplits ?? []), split]
      const swappers = await Promise.all(
        split.recipients
          .filter((recipient) => recipient.type === 'swapper')
          .map((recipient) => loadAccount(recipient.address, chainId)),
      )
      response.upstreamSwappers = [
        ...(response.upstreamSwappers ?? []),
        ...swappers.filter(
          (swapper): swapper is ISwapper => swapper?.type === 'swapper',
        ),
      ]
    }
  }

  return response
}

// The newest activity of an address: the lines of its file.
export const loadAccountEvents = async (
  account: IAccount,
): Promise<IAccountEvent[]> => {
  const view = await loadAccountView(account.chainId, account.address)
  return view ? view.activity.first.map((line) => line.event) : []
}

// Every recipient or holder of a contract, former ones included.
export const loadAllMembers = async (account: IAccount): Promise<Member[]> => {
  const view = await loadAccountView(account.chainId, account.address)
  if (!view) return []
  return (await new Pager(view.members).loadAll()).rows
}

// On which of the chains the store knows the address, and as what.
export const accountLookup = async (
  address: IAddress,
  chainIds: SupportedChainId[],
): Promise<
  | { address: IAddress; type: IAccountType['type']; chainIds: string[] }
  | undefined
> => {
  const found = (
    await Promise.all(
      chainIds.map(async (chainId) => {
        const loaded = await loadHead(chainId, address).catch(() => undefined)
        return loaded?.view ? { chainId, account: loaded.view.account } : null
      }),
    )
  ).filter((entry) => entry !== null)
  if (found.length === 0) return undefined
  return {
    address: found[0].account.address,
    type: found[0].account.type,
    chainIds: found.map(({ chainId }) => chainId.toString()),
  }
}

// The address of a split, if the store knows it as one.
export const splitLookup = async (
  splitId: string,
  chainId: SupportedChainId,
): Promise<string | undefined> => {
  const account = (await loadHead(chainId, splitId))?.view?.account
  return account && 'recipients' in account ? account.address : undefined
}

type StatusFile = {
  version: number
  chains: {
    id: number
    name: string
    block: number
    blockTime: number
    commitTime: number
    frozen: boolean
  }[]
} & ServiceStatus

const STATUS_TTL_MS = 10_000

// How far every chain has been read.
export const loadStatus = async (): Promise<ChainStatus[]> => {
  const status = await readJson<StatusFile>(keys.status(), STATUS_TTL_MS)
  return (status?.chains ?? []).map((chain) => ({
    chainId: chain.id,
    name: chain.name,
    block: chain.block,
    blockTime: chain.blockTime,
    updated: chain.commitTime,
    frozen: chain.frozen,
  }))
}

// What the status says about the indexer itself and the work it does
// beside reading the chains. The same file as loadStatus reads.
export const loadServices = async (): Promise<ServiceStatus> => {
  const status = await readJson<StatusFile>(keys.status(), STATUS_TTL_MS)
  return {
    indexer: status?.indexer,
    prices: status?.prices,
    hints: status?.hints,
    cache: status?.cache,
    oversized: status?.oversized,
  }
}

const feedLines = (
  chainId: SupportedChainId | undefined,
  lines: FeedRecord[],
  tokens: (chainId: SupportedChainId) => TokenTable,
): FeedLine[] =>
  lines.flatMap((entry) => {
    const chain = (chainId ?? Number(entry.chain)) as SupportedChainId
    const contractType = toAccountType(entry.contractType)
    if (!entry.line || !contractType) return []
    const contract = toAddress(entry.contract)
    const [line] = activityLines(
      { chainId: chain, address: contract, type: contractType },
      [entry.line],
      tokens(chain),
    )
    return line ? [{ ...line, contract, contractType }] : []
  })

// The newest activity of contracts: on one chain, where the list continues
// in further files, or over all chains, where it is the newest lines only.
export const loadFeed = async (
  chainId?: SupportedChainId,
): Promise<PagedSource<FeedLine>> => {
  const feed: Feed | undefined = await readFile(keys.feed(chainId), KIND.feed)
  if (!feed)
    return {
      total: 0,
      first: [],
      pages: 0,
      layout: 'older',
      loadPage: async () => [],
    }

  // The feed over all chains has one table for the tokens of all of them;
  // which chain a token belongs to follows from the line that names it.
  const tables = new Map<number, TokenTable>()
  const table = (chain: SupportedChainId) => {
    const hit = tables.get(chain)
    if (hit) return hit
    const made = new TokenTable(
      chain,
      chainId === undefined ? tokensNamedOn(feed, chain) : feed.tokens,
    )
    tables.set(chain, made)
    return made
  }
  const first = feedLines(chainId, feed.lines, table)
  const chunks = chainId === undefined ? 0 : feed.chunks

  return {
    total: first.length,
    first,
    pages: chunks,
    layout: 'older',
    loadPage: async (n) => {
      const chunk = await requireFile(
        keys.feedChunk(chainId as number, n),
        KIND.feedChunk,
        { immutable: n < chunks - 1 },
      )
      const chunkTable = new TokenTable(chainId as number, chunk.tokens)
      return feedLines(chainId, chunk.lines, () => chunkTable)
    },
  }
}

// The token table of the feed over all chains, with only the entries the
// lines of one chain name filled in, so that a token of one chain is not
// remembered for another.
const tokensNamedOn = (feed: Feed, chain: number): Feed['tokens'] => {
  const named = new Set<number>()
  feed.lines.forEach((entry) => {
    if (Number(entry.chain) === chain)
      entry.line?.amounts.forEach((amount) => named.add(amount.token))
  })
  return feed.tokens.map((token, position) =>
    named.has(position)
      ? token
      : { ...token, symbol: undefined, decimals: undefined },
  )
}
