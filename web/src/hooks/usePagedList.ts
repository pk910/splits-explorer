import { useCallback, useEffect, useMemo, useState } from 'react'

import { PagedSource, PagedState, Pager } from '~/data/paging'
import { captureException } from '~/utils/errors'

// A list on screen whose first rows are there and whose rest loads on
// scroll (loadMore) or on "show all" (loadAll). A new source, for example
// after the address changes, starts over.
export function usePagedList<T>(source: PagedSource<T> | undefined): {
  rows: T[]
  total: number
  hasMore: boolean
  isLoading: boolean
  loadMore: () => void
  loadAll: () => Promise<T[]>
} {
  const pager = useMemo(() => source && new Pager(source), [source])
  const [state, setState] = useState<PagedState<T> | undefined>(pager?.state)
  const [isLoading, setIsLoading] = useState(false)

  useEffect(() => {
    setState(pager?.state)
    setIsLoading(false)
  }, [pager])

  const run = useCallback(
    async (load: (pager: Pager<T>) => Promise<PagedState<T>>) => {
      if (!pager) return []
      setIsLoading(true)
      try {
        const next = await load(pager)
        setState(next)
        return next.rows
      } catch (error) {
        // The rows shown stay; the visitor can try again.
        captureException(error)
        return pager.state.rows
      } finally {
        setIsLoading(false)
      }
    },
    [pager],
  )

  return {
    rows: state?.rows ?? [],
    total: state?.total ?? 0,
    hasMore: state?.hasMore ?? false,
    isLoading,
    loadMore: useCallback(() => void run((p) => p.loadMore()), [run]),
    loadAll: useCallback(() => run((p) => p.loadAll()), [run]),
  }
}
