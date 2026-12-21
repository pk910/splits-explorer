import React, { useEffect, useRef, useState } from 'react'

import LoadingSpinner from '~/components/LoadingSpinner'
import Button from '~/components/ui/button'

// The end of a list that continues in further files: the next file loads
// when this comes into view, and "Show all" loads every remaining one.
const LoadMore = ({
  shown,
  total,
  hasMore,
  isLoading,
  loadMore,
  loadAll,
  onScroll = true,
}: {
  shown: number
  total: number
  hasMore: boolean
  isLoading: boolean
  loadMore: () => void
  loadAll?: () => void
  // False for lists that should only grow on a click.
  onScroll?: boolean
}): JSX.Element | null => {
  const sentinel = useRef<HTMLDivElement>(null)

  // Nothing further is read before the visitor has scrolled: a short list
  // has its end on the first screen, and the first screen is one file.
  const [hasScrolled, setHasScrolled] = useState(false)
  useEffect(() => {
    if (hasScrolled) return
    const onFirstScroll = () => setHasScrolled(true)
    window.addEventListener('scroll', onFirstScroll, { once: true })
    return () => window.removeEventListener('scroll', onFirstScroll)
  }, [hasScrolled])

  useEffect(() => {
    const element = sentinel.current
    if (!element || !hasMore || isLoading || !onScroll || !hasScrolled) return
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) loadMore()
      },
      { rootMargin: '200px' },
    )
    observer.observe(element)
    return () => observer.disconnect()
  }, [hasMore, hasScrolled, isLoading, loadMore, onScroll, shown])

  if (!hasMore) return null

  return (
    <div
      ref={sentinel}
      className="flex items-center gap-3 py-2 text-xs/5 text-gray-500 dark:text-gray-400"
    >
      <div>
        {shown.toLocaleString()} of {total.toLocaleString()}
      </div>
      {isLoading ? (
        <LoadingSpinner />
      ) : (
        <>
          <Button size="xs" variant="secondary" onClick={loadMore}>
            Show more
          </Button>
          {loadAll && (
            <Button size="xs" variant="secondary" onClick={loadAll}>
              Show all
            </Button>
          )}
        </>
      )}
    </div>
  )
}

export default LoadMore
