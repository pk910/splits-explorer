import { RefObject, useEffect, useState } from 'react'

// True once the element has been on screen. With `enabled` false nothing
// is watched, and the answer stays what it was.
export const useOnScreen = (
  ref: RefObject<Element>,
  enabled = true,
): boolean => {
  const [wasOnScreen, setWasOnScreen] = useState(false)

  useEffect(() => {
    const element = ref.current
    if (!element || !enabled || wasOnScreen) return
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((entry) => entry.isIntersecting)) setWasOnScreen(true)
    })
    observer.observe(element)
    return () => observer.disconnect()
  }, [enabled, ref, wasOnScreen])

  return wasOnScreen
}

// True once the visitor has scrolled the page.
export const useHasScrolled = (): boolean => {
  const [hasScrolled, setHasScrolled] = useState(false)
  useEffect(() => {
    if (hasScrolled) return
    const onFirstScroll = () => setHasScrolled(true)
    window.addEventListener('scroll', onFirstScroll, { once: true })
    return () => window.removeEventListener('scroll', onFirstScroll)
  }, [hasScrolled])
  return hasScrolled
}
