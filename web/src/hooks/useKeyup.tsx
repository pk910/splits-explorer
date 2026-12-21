import { useEffect } from 'react'

const useKeyup = (callback: (event: KeyboardEvent) => void) => {
  useEffect(() => {
    const handleKeyup = (event: KeyboardEvent) => {
      callback(event)
    }

    document.addEventListener('keyup', handleKeyup)

    return () => {
      document.removeEventListener('keyup', handleKeyup)
    }
  }, [callback])
}

export default useKeyup
