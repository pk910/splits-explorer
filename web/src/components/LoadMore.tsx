import React, { useEffect, useRef, useState } from 'react'

import LoadingSpinner from '~/components/LoadingSpinner'

// The end of a list that continues in further files: the next file loads
// when this comes into view after the visitor has scrolled.
const LoadMore = ({
  hasMore,
  isLoading,
  loadMore,
}: {
  hasMore: boolean
  isLoading: boolean
  loadMore: () => void
}): JSX.Element | null => {
  const sentinel = useRef<HTMLDivElement>(null)

  // A short list has its end on the first screen. Nothing further is read
  // for that alone.
  const [hasScrolled, setHasScrolled] = useState(false)
  useEffect(() => {
    if (hasScrolled) return
    const onFirstScroll = () => setHasScrolled(true)
    window.addEventListener('scroll', onFirstScroll, { once: true })
    return () => window.removeEventListener('scroll', onFirstScroll)
  }, [hasScrolled])

  useEffect(() => {
    const element = sentinel.current
    if (!element || !hasMore || isLoading || !hasScrolled) return
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) loadMore()
      },
      { rootMargin: '200px' },
    )
    observer.observe(element)
    return () => observer.disconnect()
  }, [hasMore, hasScrolled, isLoading, loadMore])

  if (!hasMore) return null

  return (
    <div ref={sentinel} className="flex h-8 items-center">
      {isLoading && <LoadingSpinner />}
    </div>
  )
}

export default LoadMore
