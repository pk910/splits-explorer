import React, { useCallback, useEffect, useRef } from 'react'

import { Dialog } from '@headlessui/react'
import {
  ArrowsUpDownIcon,
  MagnifyingGlassIcon,
  XMarkIcon,
} from '@heroicons/react/20/solid'
import { useForm, SubmitHandler } from 'react-hook-form'

import AccountType from '~/components/AccountType'
import ChainLogo from '~/components/ChainLogo'
import LoadingSpinner from '~/components/LoadingSpinner'
import Modal from '~/components/Modal'
import SplitsAvatar from '~/components/SplitsAvatar'
import AccountPopover from '~/components/account-preview/AccountPopover'
import { useDisplayName } from '~/hooks/useENS'
import useKeyup from '~/hooks/useKeyup'
import { useListArrows } from '~/hooks/useListArrows'
import { useNavigation } from '~/hooks/useNavigation'
import useSearchHistory from '~/hooks/useSearchHistory'
import { SearchResult, useInstantSearch, useSearchAddress } from '~/hooks/utils'
import { getAddress } from '~/utils/addresses'
import { cn } from '~/utils/tailwind-utils'

type SearchForm = {
  searchText: string
}

// NOTE: navigating to first chain, if multiple chains
const navigateToResult = (
  result: SearchResult,
  navigate: (path: string) => void,
) => {
  navigate(`/accounts/${result.address}?chainId=${result.chainId}`)
}

export const SearchModal = ({
  onClose,
}: {
  onClose: () => void
}): JSX.Element => {
  const navigate = useNavigation()
  const { searchAddress, isLoading } = useSearchAddress()

  const onSubmit: SubmitHandler<SearchForm> = useCallback(
    async ({ searchText }) => {
      if (isLoading) return

      const { address } = await searchAddress(searchText)
      if (address) {
        navigate(`/accounts/${address}`)
      } else {
        navigate(`/search?query=${searchText}`)
      }
      onClose()
    },
    [isLoading, searchAddress, onClose, navigate],
  )

  return (
    <Modal onClose={onClose}>
      <div className={'flex items-center justify-center'}>
        <Dialog.Overlay className={'fixed inset-0 z-40'} />
        <div className="blurred z-50 mx-2 mt-16 w-full max-w-md rounded-2xl md:mx-0">
          <Search
            onSubmit={onSubmit}
            onClose={onClose}
            renderResults={(results, addToSearchHistory, currentFocus) => {
              return (
                <div className="no-scrollbar max-h-96 space-y-2 overflow-y-scroll p-3">
                  <div className="px-2 text-xs text-gray-400 dark:text-gray-500">
                    Search results
                  </div>
                  {results.length > 0 ? (
                    <ul className="space-y-1">
                      {results.map((result, index) => (
                        <SearchEntry
                          key={`search-result-${index}`}
                          focus={currentFocus === index + 1}
                          result={result}
                          performSearch={() => {
                            addToSearchHistory(result)
                            navigateToResult(result, navigate)
                            onClose()
                          }}
                        />
                      ))}
                    </ul>
                  ) : (
                    <div className="py-4 text-center text-xs text-gray-400 dark:text-gray-500">
                      No results
                    </div>
                  )}
                </div>
              )
            }}
          />
        </div>
      </div>
    </Modal>
  )
}

const NUM_LOADING_RESULTS = 3

const SearchResultsLoader = (): JSX.Element => {
  return (
    <div className="space-y-2 p-3">
      <div className="px-2 text-xs text-gray-400 dark:text-gray-500">
        Search results
      </div>
      <div>
        {[...Array(NUM_LOADING_RESULTS).keys()].map((i) => (
          <div
            key={i}
            className="flex w-full items-center justify-between p-3 text-xs md:text-sm"
          >
            <div className="flex items-center space-x-2.5">
              <AccountType type={undefined} />
              <div className="h-5 w-5 animate-pulse rounded-full bg-black/5 dark:bg-white/5" />
              <div
                className={
                  'h-4 w-24 animate-pulse rounded bg-black/5 dark:bg-white/5'
                }
              />
            </div>
          </div>
        ))}
      </div>
    </div>
  )
}

const Search = ({
  onClose,
  onSubmit,
  initialQuery = '',
  renderResults,
  showLoader = true,
  showFooter = true,
  showHistory = true,
  dialogView = true,
}: {
  onClose?: () => void
  onSubmit: SubmitHandler<SearchForm>
  initialQuery?: string
  renderResults: (
    results: SearchResult[],
    addToSearchHistory: (result: SearchResult) => void,
    currentFocus: number,
  ) => JSX.Element
  showLoader?: boolean
  showFooter?: boolean
  showHistory?: boolean
  dialogView?: boolean
}): JSX.Element => {
  const { searchHistory, addToSearchHistory } = useSearchHistory()
  const { register, handleSubmit, setFocus, watch, setValue } =
    useForm<SearchForm>({
      defaultValues: { searchText: initialQuery },
    })
  const query = watch('searchText', initialQuery)

  const { results, isLoading } = useInstantSearch(query)
  const { currentFocus, resetFocus } = useListArrows(
    (results.length > 0 ? results.length : (searchHistory?.length ?? 0)) + 1,
  )

  useEffect(() => {
    if (currentFocus === 0) {
      setFocus('searchText')
    }
  }, [currentFocus, setFocus])

  const handlePageKeyup = useCallback(
    (event: KeyboardEvent) => {
      if (event.code === 'Slash') {
        setFocus('searchText')
        resetFocus()
      }
    },
    [resetFocus, setFocus],
  )

  useKeyup(handlePageKeyup)

  const closeIcon = onClose ? (
    <div
      className="flex cursor-pointer items-center rounded border border-gray-300 px-1 text-center dark:border-gray-700"
      style={{ fontSize: 10 }}
      onClick={() => onClose()}
    >
      Esc
    </div>
  ) : (
    <XMarkIcon
      className="h-4 w-4 flex-shrink-0 cursor-pointer text-gray-400"
      onClick={() => setValue('searchText', '')}
    />
  )

  const inputIcon = isLoading ? (
    <LoadingSpinner />
  ) : (
    <MagnifyingGlassIcon className="h-4 w-4 text-gray-400" />
  )

  return (
    <form
      onSubmit={handleSubmit(onSubmit)}
      autoComplete={'off'}
      spellCheck={'false'}
      className={'overflow-x-hidden bg-white dark:bg-black dark:text-white'}
    >
      <div
        className={cn('px-4 pt-4', {
          'pb-4': !dialogView,
        })}
      >
        <div
          className={
            'flex items-center rounded-lg bg-gray-50 p-3 transition focus-within:bg-gray-100 dark:bg-gray-700 dark:focus-within:bg-gray-600'
          }
        >
          <div className="w-7">{inputIcon}</div>
          <div className="flex w-full items-center justify-between">
            <input
              {...register('searchText', {
                required: {
                  value: true,
                  message: 'Required',
                },
              })}
              value={query}
              required
              id="addressSearch"
              placeholder="Search accounts"
              className={
                'form-control m-0 w-full bg-transparent text-base placeholder-gray-400 transition ease-in-out focus:outline-none lg:text-sm dark:placeholder-gray-500'
              }
            />
            {closeIcon}
          </div>
        </div>
      </div>
      {query !== '' &&
        (!isLoading
          ? renderResults(results, addToSearchHistory, currentFocus)
          : showLoader && <SearchResultsLoader />)}
      {query === '' && showHistory && (
        <SearchHistory
          searchHistory={searchHistory}
          addToSearchHistory={addToSearchHistory}
          currentFocus={currentFocus}
          onClose={onClose}
        />
      )}
      {showFooter && <SearchFooter />}
    </form>
  )
}

const SearchHistory = ({
  searchHistory,
  addToSearchHistory,
  currentFocus,
  onClose,
}: {
  searchHistory: SearchResult[] | undefined
  addToSearchHistory: (result: SearchResult) => void
  currentFocus: number
  onClose?: () => void
}): JSX.Element => {
  const navigate = useNavigation()
  return (
    <div className="space-y-2 p-3">
      <div className="px-2 text-xs text-gray-400 dark:text-gray-500">
        Recent searches
      </div>
      <ul className="space-y-1">
        {searchHistory?.map((result, index) => (
          <SearchEntry
            key={`search-history-${index}`}
            focus={currentFocus === index + 1}
            result={result}
            performSearch={() => {
              addToSearchHistory(result)
              navigateToResult(result, navigate)
              if (onClose) {
                onClose()
              }
            }}
          />
        ))}
      </ul>
    </div>
  )
}

const SearchFooter = (): JSX.Element => {
  return (
    <div className="hidden justify-between px-6 py-3 text-[10px] text-gray-500 desktop:flex">
      <div className="flex space-x-2">
        <div className="flex items-center space-x-1">
          <ArrowsUpDownIcon className="h-3.5 w-3.5" />
          <div>to select</div>
        </div>
        <div className="flex items-center space-x-1">
          <div>⏎</div>
          <div>to navigate</div>
        </div>
      </div>
      <div>Partial ENS search not supported</div>
    </div>
  )
}

export const SearchEntry = ({
  focus,
  result,
  performSearch,
}: {
  focus: boolean
  result: SearchResult | string
  performSearch: () => void
}): JSX.Element => {
  const ref = useRef<HTMLLIElement>(null)
  const handleSelect = useCallback(() => {
    performSearch()
  }, [performSearch])

  const handleKeyPress = (e: React.KeyboardEvent) => {
    if (e.code !== 'Enter') return
    performSearch()
  }

  useEffect(() => {
    if (focus) {
      ref.current?.focus()
    }
  }, [focus])

  const displayName = useDisplayName(
    typeof result === 'string' ? undefined : getAddress(result.address),
    typeof result === 'string' ? undefined : result.chainId,
  )

  const entry = (
    <li
      tabIndex={-1}
      ref={ref}
      onClick={handleSelect}
      onKeyPress={handleKeyPress}
      className="flex cursor-pointer items-center justify-between overflow-hidden rounded-lg p-3 text-sm hover:bg-gray-100 focus:bg-gray-100 focus:outline-none dark:hover:bg-white/5 dark:focus:bg-white/5"
    >
      {typeof result === 'string' ? (
        result
      ) : (
        <>
          <div className="flex items-center space-x-2.5">
            <SplitsAvatar
              address={result.address}
              fallbackType={result.type}
              size={18}
            />
            <div className="shrink-0">{displayName}</div>
          </div>
          {result.chainId && <ChainLogo chainId={result.chainId} />}
        </>
      )}
    </li>
  )

  if (typeof result === 'string') {
    return entry
  }
  return <AccountPopover account={result}>{entry}</AccountPopover>
}

export default Search
