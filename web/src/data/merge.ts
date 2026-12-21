// Several lists that are each newest first, read as one list that is
// newest first. A further file of a list is read only when the rows of
// that list that are already there have all been used.

import { PagedSource, Pager } from '~/data/paging'

export class MergedPager<T> {
  private lists: { pager: Pager<T>; used: number }[]
  private newerFirst: (a: T, b: T) => number

  // `newerFirst` orders two rows like a sort function: below zero if `a`
  // is shown before `b`.
  constructor(sources: PagedSource<T>[], newerFirst: (a: T, b: T) => number) {
    this.lists = sources.map((source) => ({
      pager: new Pager(source),
      used: 0,
    }))
    this.newerFirst = newerFirst
  }

  // The next `count` rows, fewer at the end.
  async next(count: number): Promise<{ rows: T[]; hasMore: boolean }> {
    const rows: T[] = []
    while (rows.length < count) {
      // A list whose rows are used up may have newer rows in its next file
      // than the other lists have left.
      await Promise.all(
        this.lists.map(async (list) => {
          while (
            list.used >= list.pager.state.rows.length &&
            list.pager.state.hasMore
          )
            await list.pager.loadMore()
        }),
      )
      const ready = this.lists.filter(
        (list) => list.used < list.pager.state.rows.length,
      )
      if (ready.length === 0) break
      const next = ready.reduce((best, list) =>
        this.newerFirst(
          list.pager.state.rows[list.used],
          best.pager.state.rows[best.used],
        ) < 0
          ? list
          : best,
      )
      rows.push(next.pager.state.rows[next.used++])
    }
    return {
      rows,
      hasMore: this.lists.some(
        (list) =>
          list.used < list.pager.state.rows.length || list.pager.state.hasMore,
      ),
    }
  }
}
