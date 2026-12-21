'use client'

import React, { useCallback } from 'react'

import { groupBy } from 'lodash'
import { useSearchParams } from 'next/navigation'

import Search, { SearchEntry } from '~/components/Search'
import OneColumnLayout from '~/components/page-layouts/OneColumnLayout'
import { useNavigation } from '~/hooks/useNavigation'
import { useSearchAddress } from '~/hooks/utils'
import { IAccountType } from '~/types'
import { displaySearchResultType } from '~/utils/display'

const SearchPage = (): JSX.Element => {
  const searchParams = useSearchParams()
  const query = searchParams.get('query')
  const navigate = useNavigation()
  const { searchAddress, isLoading } = useSearchAddress()

  const onSubmit = useCallback(
    async ({ searchText }) => {
      if (isLoading) return

      const { address } = await searchAddress(searchText)
      if (address) {
        navigate(`/accounts/${address}`)
      }
    },
    [isLoading, navigate, searchAddress],
  )

  return (
    <OneColumnLayout narrow>
      <Search
        onSubmit={onSubmit}
        initialQuery={query ?? ''}
        showFooter={false}
        showHistory={false}
        showLoader={false}
        dialogView={false}
        renderResults={(results, addToSearchHistory) => {
          return (
            <div className="space-y-2 px-4 pb-4">
              {results.length > 0 ? (
                Object.entries(groupBy(results, 'type')).map(
                  ([type, group], index) => (
                    <div key={index}>
                      <div className="px-3 pb-1 pt-2 text-xs text-gray-400 dark:text-gray-500">
                        {displaySearchResultType(type as IAccountType['type'])}
                      </div>
                      <ul>
                        {group.map((result, index) => (
                          <SearchEntry
                            key={`search-result-${index}`}
                            focus={false}
                            result={result}
                            performSearch={() => {
                              addToSearchHistory(result)
                              navigate(
                                `/accounts/${result.address}/?chainId=${result.chainId}`,
                              )
                            }}
                          />
                        ))}
                      </ul>
                    </div>
                  ),
                )
              ) : (
                <div className="px-3 pb-1 pt-2 text-xs text-gray-400 dark:text-gray-500">
                  No results found
                </div>
              )}
            </div>
          )
        }}
      />
    </OneColumnLayout>
  )
}

export default SearchPage
