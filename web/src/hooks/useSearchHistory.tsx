import { useCallback } from 'react'

import { uniqBy } from 'lodash'
import { useLocalStorage } from 'react-use'

import { SearchResult } from '~/hooks/utils'
import { isSupportedChainId } from '~/utils'

const MAX_SEARCH_HISTORY = 5

const useSearchHistory = (): {
  searchHistory: SearchResult[] | undefined
  addToSearchHistory: (result: SearchResult) => void
} => {
  const [searchHistory, setSearchHistory] = useLocalStorage<SearchResult[]>(
    'searchHistory',
    [],
  )

  const addToSearchHistory = useCallback(
    (result: SearchResult) => {
      const unique = uniqBy([result, ...(searchHistory ?? [])], 'address')
      setSearchHistory(unique.slice(0, MAX_SEARCH_HISTORY))
    },
    [searchHistory, setSearchHistory],
  )

  return {
    searchHistory: searchHistory?.filter((result) =>
      isSupportedChainId(result.chainId),
    ),
    addToSearchHistory,
  }
}

export default useSearchHistory
