import type { AccountType } from '../db/types/enums'

export type AccountArgs = {
  id: string
  chainId: string
}

export type GQWhereClause<T> = {
  [P in keyof T]?: T[P]
}

export type AccountEventsQueryArgs = {
  accountFilters?: AccountArgs[]
  chainIdFilters?: string[]
  accountTypeFilters?: AccountType[]
  upstreamAccountFilters?: AccountArgs[]
  latestTimestamp?: number
  latestLogIndex?: number
  first: number
}
