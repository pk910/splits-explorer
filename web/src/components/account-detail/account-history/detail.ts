import { createContext } from 'react'

// What a row of the activity list tells the line it belongs to: the row
// was opened, so the lists behind it are wanted now.
export const ActivityDetailContext = createContext<{
  onOpen: () => void
  isLoading: boolean
}>({ onOpen: () => undefined, isLoading: false })
