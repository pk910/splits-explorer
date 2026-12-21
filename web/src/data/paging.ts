// Lists that continue in numbered files.
//
// An address's file holds the first rows of each of its lists and says how
// many rows there are in all. The rest is in files of their own, loaded when
// the visitor scrolls or asks for all of them. There are three ways the rest
// is laid out:
//
// - 'older': the address's file has the newest rows; file n-1 has the ones
//   before them, file n-2 the ones before those, down to file 0 with the
//   oldest. Within a file the rows are oldest first. (Activity, relations,
//   feeds.)
// - 'all': the files hold every row in display order, including the rows
//   the address's file already showed. Loading file 0 replaces those.
//   (Members, which are sorted by share over all files.)
// - 'rest': the files hold the rows after those of the address's file, in
//   display order. (Token totals.)

export type PagedSource<T> = {
  // Rows in the whole list.
  total: number
  // The rows that came with the address's file, in display order.
  first: T[]
  // Number of further files.
  pages: number
  layout: 'older' | 'all' | 'rest'
  // The rows of file n, as stored.
  loadPage: (n: number) => Promise<T[]>
}

export type PagedState<T> = {
  rows: T[]
  total: number
  hasMore: boolean
}

// Reads a paged list file by file. One Pager per list on screen.
export class Pager<T> {
  private source: PagedSource<T>
  private rows: T[]
  // Files loaded so far.
  private loaded = 0
  // One load at a time; a second call while one runs gets the same result.
  private pending?: Promise<PagedState<T>>

  constructor(source: PagedSource<T>) {
    this.source = source
    this.rows = source.first
  }

  get state(): PagedState<T> {
    return {
      rows: this.rows,
      total: this.source.total,
      hasMore: this.loaded < this.source.pages,
    }
  }

  // Loads the next file, if there is one.
  loadMore(): Promise<PagedState<T>> {
    if (this.pending) return this.pending
    if (this.loaded >= this.source.pages) return Promise.resolve(this.state)

    const { layout, pages, loadPage } = this.source
    const index = layout === 'older' ? pages - 1 - this.loaded : this.loaded
    this.pending = loadPage(index)
      .then((page) => {
        if (layout === 'older') {
          // Stored oldest first, shown newest first.
          this.rows = [...this.rows, ...[...page].reverse()]
        } else if (layout === 'all' && this.loaded === 0) {
          this.rows = page
        } else {
          this.rows = [...this.rows, ...page]
        }
        this.loaded++
        return this.state
      })
      .finally(() => {
        this.pending = undefined
      })
    return this.pending
  }

  // Loads every remaining file: "show all", or an export.
  async loadAll(): Promise<PagedState<T>> {
    while (this.loaded < this.source.pages) await this.loadMore()
    return this.state
  }
}

// A list that is complete in the address's file.
export const unpaged = <T>(rows: T[]): PagedSource<T> => ({
  total: rows.length,
  first: rows,
  pages: 0,
  layout: 'rest',
  loadPage: async () => [],
})
