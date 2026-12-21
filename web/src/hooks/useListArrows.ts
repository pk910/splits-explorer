import { useCallback, useState, useEffect } from 'react'

export const useListArrows = (
  listLength: number,
): { currentFocus: number; resetFocus: () => void } => {
  const [currentFocus, setCurrentFocus] = useState(0)

  const handleKeyDown = useCallback(
    (e) => {
      if (e.keyCode === 40) {
        // Down arrow
        e.preventDefault()
        setCurrentFocus(currentFocus === listLength - 1 ? 0 : currentFocus + 1)
      } else if (e.keyCode === 38) {
        // Up arrow
        e.preventDefault()
        setCurrentFocus(currentFocus === 0 ? listLength - 1 : currentFocus - 1)
      }
    },
    [listLength, currentFocus, setCurrentFocus],
  )

  useEffect(() => {
    document.addEventListener('keydown', handleKeyDown, false)
    return () => {
      document.removeEventListener('keydown', handleKeyDown, false)
    }
  }, [handleKeyDown])

  const resetFocus = useCallback(() => setCurrentFocus(0), [setCurrentFocus])

  return { currentFocus, resetFocus }
}
