import React from 'react'

import { InfiniteLoader, List, RowRendererParams } from 'react-virtualized'
import { AutoSizer } from 'react-virtualized-auto-sizer'

import LoadingSpinner from '~/components/LoadingSpinner'

// https://github.com/bvaughn/react-virtualized/blob/master/docs/creatingAnInfiniteLoadingList.md
function InfiniteScroll<T>({
  hasNextPage,
  isNextPageLoading,
  list,
  loadNextPage,
  renderItem,
  itemHeight = 90,
}: {
  hasNextPage: boolean
  isNextPageLoading: boolean
  list: T[]
  loadNextPage: () => Promise<T[] | undefined>
  renderItem: (event: T) => JSX.Element
  itemHeight?: number
}) {
  const rowCount = hasNextPage ? list.length + 1 : list.length

  const loadMoreRows = async () => {
    if (isNextPageLoading) {
      return
    }
    await loadNextPage()
  }

  const isRowLoaded = ({ index }: { index: number }) =>
    !hasNextPage || index < list.length

  const rowRenderer = ({ index, key, style }: RowRendererParams) => {
    return (
      <div key={key} style={style}>
        {isRowLoaded({ index }) ? (
          renderItem(list[index])
        ) : (
          <div className="flex h-16 items-center justify-center">
            <LoadingSpinner />
          </div>
        )}
      </div>
    )
  }

  return (
    <InfiniteLoader
      isRowLoaded={isRowLoaded}
      loadMoreRows={loadMoreRows}
      rowCount={rowCount}
      threshold={25}
    >
      {({ onRowsRendered, registerChild }) => (
        <AutoSizer
          // Zero width so the list's pixel width doesn't stop flex parents
          // from shrinking, as v9's AutoSizer did. It measures its parent.
          className="w-0"
          renderProp={({ width }) =>
            width !== undefined ? (
              <List
                className="no-scrollbar !overflow-visible"
                ref={registerChild}
                onRowsRendered={onRowsRendered}
                rowRenderer={rowRenderer}
                rowCount={rowCount}
                rowHeight={itemHeight}
                width={width}
                scrollElement="window"
              />
            ) : null
          }
        />
      )}
    </InfiniteLoader>
  )
}

export default InfiniteScroll
