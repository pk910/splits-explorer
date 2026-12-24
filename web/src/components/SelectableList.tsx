import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react'

import { Listbox } from '@headlessui/react'
import { CheckIcon, ChevronDownIcon } from '@heroicons/react/20/solid'
import { useConnectModal } from '@rainbow-me/rainbowkit'
import { sortBy } from 'lodash'

import BalanceFilter from '~/components/BalanceFilter'
import EmptyState from '~/components/EmptyState'
import { ChildSegment } from '~/components/Segment'
import SelectAll from '~/components/SelectAll'
import TokenLogo from '~/components/TokenLogo'
import Tooltip from '~/components/Tooltip'
import { SupportedChainId } from '~/constants/chains'
import { useAppSelector } from '~/hooks/redux'
import useParseTokens from '~/hooks/useParseTokens'
import {
  useAreTokensDisplayed,
  useShouldDisplayTokenInBalances,
  useTokenMetadata,
} from '~/hooks/useTokens'
import { useBalanceFilters, useSwitchConnectedNetwork } from '~/hooks/utils'
import {
  selectIsChainMismatch,
  selectWeb3Chain,
  selectWeb3ConnectedAddress,
} from '~/store/splitsSlice'
import { selectTokensMultichain } from '~/store/tokensSlice'
import { IBalance } from '~/types'
import { displayBigNumber } from '~/utils/display'
import { NO_PRICE, displayUsdTotal } from '~/utils/pricing'
import { cn } from '~/utils/tailwind-utils'

const SelectableList = ({
  title,
  tooltip,
  showTooltipOnContentHover,
  count,
  listItems,
  emptyListMessage,
  submitOptions,
  isActionProcessing,
  sortByUsd = true,
  chainId,
  isFiltered = false,
  isWide = false,
  controls,
  isOneAtATime,
}: {
  title: string
  tooltip?: string | JSX.Element
  showTooltipOnContentHover?: boolean
  count: string
  listItems: {
    id: string
    token: string
    amount: bigint
    outputs?: IBalance
    leftDisplay?: (isSelected: boolean) => JSX.Element
    bottomDisplay?: (isSelected: boolean) => JSX.Element
    isSelectable?: boolean
  }[]
  emptyListMessage?: string
  submitOptions?: {
    buttonFullText: string
    buttonSelectedItemsText?: string[]
    submitActionFn: (ids: string[]) => void
  }[]
  isActionProcessing?: boolean
  sortByUsd?: boolean
  chainId: SupportedChainId
  // The list follows the filter of the balances and offers it beside its
  // action.
  isFiltered?: boolean
  // The card is wide enough for the filter and the controls to stand in
  // the row of the title, beside the action.
  isWide?: boolean
  // Shown beside the action, before it.
  controls?: JSX.Element
  // The action takes one row at a time, so the rows are not offered to be
  // ticked together.
  isOneAtATime?: boolean
}): JSX.Element => {
  const { parseTokenToCurrency, hasPrice } = useParseTokens()
  const tokens = useAppSelector(selectTokensMultichain)
  const { showZero, showUnpriced } = useBalanceFilters()
  // Whether the filter keeps the token of a row from showing. A token
  // whose price is not known yet shows until it is.
  const isHidden = (token: string, amount: bigint): boolean => {
    if (!isFiltered || tokens[chainId]?.[token]?.price === undefined)
      return false
    if (!hasPrice(token, chainId)) return !showUnpriced
    return !showZero && parseTokenToCurrency(token, amount, chainId) < 0.01
  }
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)

  const chainMismatch = useAppSelector(selectIsChainMismatch)

  const [selectedIds, setSelectedIds] = useState<{ [key: string]: boolean }>({})
  const isActionProcessingPrev = useRef(isActionProcessing)

  const isActionDisabled =
    isActionProcessing ||
    listItems.length === 0 ||
    Object.keys(selectedIds).length === 0 ||
    connectedAddress === undefined ||
    chainMismatch
  const isActionable = submitOptions && submitOptions.length > 0
  const canSelectItems = isActionable && connectedAddress !== undefined

  const performAction = useCallback(
    (submitActionFn: (ids: string[]) => void) => {
      if (isActionDisabled) return

      const idsToProcess =
        Object.keys(selectedIds).length === 0
          ? listItems.map((listItem) => listItem.id)
          : Object.keys(selectedIds)

      if (!submitActionFn) throw new Error('Action function required')
      submitActionFn(idsToProcess)
    },
    [isActionDisabled, listItems, selectedIds],
  )

  useEffect(() => {
    // Clear selected ids when action processing goes from true to false
    if (!isActionProcessing && isActionProcessingPrev.current) {
      setSelectedIds({})
    }
    isActionProcessingPrev.current = isActionProcessing
  }, [isActionProcessing])

  const shownListItems = listItems.filter(
    (listItem) => !isHidden(listItem.token, listItem.amount),
  )
  const displayListItems = sortByUsd
    ? sortBy(shownListItems, (listItem) => {
        return -parseTokenToCurrency(listItem.token, listItem.amount, chainId)
      })
    : shownListItems

  // The rows that draw themselves: a token the app does not show has an
  // entry in the list but no row.
  const displayTokensKey = displayListItems
    .map((listItem) => listItem.token)
    .join(',')
  const displayTokens = useMemo(
    () => displayTokensKey.split(',').filter((token) => token !== ''),
    [displayTokensKey],
  )
  const isDisplayed = useAreTokensDisplayed(displayTokens, chainId)
  const selectAllRows = displayListItems.map((listItem, index) => ({
    isSelected: !!selectedIds[listItem.id],
    isSelectable:
      (listItem.isSelectable ?? !!canSelectItems) && isDisplayed[index],
  }))

  // Nothing that is not shown is acted on: a tick on a row that a change
  // of the filter hides is dropped.
  const shownIdsKey = displayListItems.map((listItem) => listItem.id).join(',')
  useEffect(() => {
    const shownIds = new Set(shownIdsKey.split(','))
    setSelectedIds((prevIds) => {
      const hidden = Object.keys(prevIds).filter((id) => !shownIds.has(id))
      if (hidden.length === 0) return prevIds
      const newIds = { ...prevIds }
      hidden.forEach((id) => delete newIds[id])
      return newIds
    })
  }, [shownIdsKey])

  const listBody =
    displayListItems && displayListItems.length > 0 ? (
      <div className="divide-y divide-dotted divide-gray-200 dark:divide-gray-700">
        {canSelectItems && !isOneAtATime && (
          <SelectAll
            rows={selectAllRows}
            isDisabled={isActionProcessing}
            onToggle={(positions) =>
              setSelectedIds((prevIds) => {
                const newIds = { ...prevIds }
                positions.forEach((position) => {
                  const { id } = displayListItems[position]
                  if (newIds[id]) delete newIds[id]
                  else newIds[id] = true
                })
                return newIds
              })
            }
          />
        )}
        {displayListItems.map((listItem, index) => (
          <SelectableListItem
            key={`${title}-selectable-list-item-${index}`}
            id={listItem.id}
            token={listItem.token}
            amount={listItem.amount}
            leftDisplay={listItem.leftDisplay}
            bottomDisplay={listItem.bottomDisplay}
            outputs={listItem.outputs}
            isActionable={listItem.isSelectable ?? !!canSelectItems}
            isRequestProcessing={isActionProcessing}
            isSelected={selectedIds[listItem.id]}
            onSelect={(id) => {
              if (selectedIds[id]) {
                setSelectedIds((prevIds) => {
                  const newIds = { ...prevIds }
                  delete newIds[id]
                  return newIds
                })
              } else {
                setSelectedIds((prevIds) => {
                  return {
                    ...prevIds,
                    [id]: true,
                  }
                })
              }
            }}
            chainId={chainId}
          />
        ))}
      </div>
    ) : emptyListMessage ? (
      <EmptyState>{emptyListMessage}</EmptyState>
    ) : (
      <></>
    )

  // Whether the controls stand in the row of the title.
  const hasTitleControls = isWide
    ? !!controls || isFiltered
    : !isFiltered && !!controls

  return (
    <ChildSegment
      title={title}
      tooltip={tooltip}
      showTooltipOnContentHover={showTooltipOnContentHover}
      count={count}
      titleButton={
        isActionable || hasTitleControls ? (
          <div className="flex items-center gap-1">
            {hasTitleControls && controls}
            {hasTitleControls && isFiltered && <BalanceFilter />}
            {isActionable && (
              <SelectableListSubmit
                canSelectItems={!!canSelectItems}
                isDisabled={isActionDisabled}
                isProcessing={isActionProcessing ?? false}
                selectedIdsArray={Object.keys(selectedIds)}
                submitOptions={submitOptions}
                performAction={performAction}
              />
            )}
          </div>
        ) : undefined
      }
      body={
        <>
          {/* The filter and another control are more than the row of the
              title holds in a narrow card: there they get a row of their
              own above the list. */}
          {isFiltered && !isWide && (
            <div className="mb-1 flex items-center justify-end gap-1 text-gray-500">
              {controls}
              <BalanceFilter />
            </div>
          )}
          {listBody}
        </>
      }
    />
  )
}

type SubmitActionFn = (ids: string[]) => void

const SelectableListSubmit = ({
  canSelectItems,
  isDisabled,
  isProcessing,
  selectedIdsArray,
  submitOptions,
  performAction,
}: {
  canSelectItems: boolean
  isDisabled: boolean
  isProcessing: boolean
  selectedIdsArray: string[]
  submitOptions: {
    buttonFullText: string
    buttonSelectedItemsText?: string[]
    submitActionFn: SubmitActionFn
  }[]
  performAction: (fn: SubmitActionFn) => void
}): JSX.Element => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const chain = useAppSelector(selectWeb3Chain)
  const isChainMismatch = useAppSelector(selectIsChainMismatch)
  const buttonText =
    selectedIdsArray.length === 0 || !submitOptions[0].buttonSelectedItemsText
      ? submitOptions[0].buttonFullText
      : `${submitOptions[0].buttonSelectedItemsText[0]} ${
          selectedIdsArray.length
        } ${submitOptions[0].buttonSelectedItemsText[1]}${
          selectedIdsArray.length !== 1 ? 's' : ''
        }`

  const { openConnectModal } = useConnectModal()
  const switchNetwork = useSwitchConnectedNetwork()

  const isTooltipDisabled =
    !!connectedAddress &&
    selectedIdsArray.length > 0 &&
    !isChainMismatch &&
    canSelectItems &&
    !isDisabled
  const tooltipMessage = !connectedAddress
    ? 'Connect a wallet'
    : isChainMismatch
      ? `Update your connected wallet to ${chain?.name}`
      : 'Select at least 1 item'

  return (
    <Tooltip content={tooltipMessage} delay={0} isDisabled={isTooltipDisabled}>
      <div
        className={`flex items-stretch justify-center divide-x divide-white/30 rounded border border-black bg-black text-xs text-white focus:outline-none dark:divide-black/30 dark:border-white dark:bg-white dark:text-black ${
          isDisabled ? `cursor-not-allowed opacity-30` : `hover:shadow`
        }`}
      >
        <button
          className={`px-2 py-1 ${
            submitOptions.length ? `rounded-l-sm` : `rounded-sm`
          } transition ${
            isDisabled
              ? `cursor-not-allowed`
              : isProcessing
                ? `cursor-waiting`
                : `cursor-pointer hover:bg-white/30 dark:hover:bg-black/30`
          }`}
          onClick={() =>
            connectedAddress
              ? isChainMismatch
                ? switchNetwork(chain?.id)
                : performAction(submitOptions[0].submitActionFn)
              : openConnectModal?.()
          }
        >
          {buttonText}
        </button>
        {submitOptions.length > 1 && (
          <Listbox
            disabled={isDisabled}
            value={submitOptions[0].submitActionFn}
            onChange={performAction}
          >
            {({ open }) => (
              <div className={'relative flex'}>
                <Listbox.Button
                  className={`rounded-r-sm px-1 py-0.5 transition ${
                    isDisabled
                      ? `cursor-not-allowed`
                      : open
                        ? `bg-white/30 dark:bg-black/30`
                        : `cursor-pointer hover:bg-white/30 dark:hover:bg-black/30`
                  }`}
                >
                  <ChevronDownIcon className="h-4 w-4" />
                </Listbox.Button>
                <Listbox.Options
                  className={`absolute -right-px top-full z-40 mt-0.5 w-52 overflow-hidden rounded bg-black py-1 text-xs focus:outline-none md:shadow-lg`}
                >
                  {submitOptions
                    .slice(1)
                    .map(
                      (
                        {
                          buttonFullText,
                          buttonSelectedItemsText,
                          submitActionFn,
                        },
                        idx,
                      ) => {
                        const dropdownOptionText =
                          selectedIdsArray.length === 0 ||
                          !buttonSelectedItemsText
                            ? buttonFullText
                            : `${buttonSelectedItemsText[0]} ${
                                selectedIdsArray.length
                              } ${buttonSelectedItemsText[1]}${
                                selectedIdsArray.length !== 1 ? 's' : ''
                              }`
                        return (
                          <Listbox.Option key={idx} value={submitActionFn}>
                            {() => {
                              return (
                                <div
                                  className={
                                    'w-full cursor-pointer items-center justify-between px-3 py-1.5 text-left text-white transition hover:bg-blue-500 focus:outline-none'
                                  }
                                >
                                  <div>{dropdownOptionText}</div>
                                </div>
                              )
                            }}
                          </Listbox.Option>
                        )
                      },
                    )}
                </Listbox.Options>
              </div>
            )}
          </Listbox>
        )}
      </div>
    </Tooltip>
  )
}

export const SelectableListItem = ({
  isRequestProcessing,
  isActionable,
  id,
  token,
  amount,
  outputs = {},
  leftDisplay,
  bottomDisplay,
  isSelected,
  onSelect,
  isDisabled,
  tooltip,
  subtext,
  chainId,
}: {
  isRequestProcessing?: boolean
  isActionable: boolean
  id: string
  token: string
  amount: bigint
  outputs?: IBalance
  leftDisplay?: (isSelected: boolean) => JSX.Element
  bottomDisplay?: (isSelected: boolean) => JSX.Element
  isSelected: boolean
  onSelect: (id: string) => void
  isDisabled?: boolean
  tooltip?: string
  subtext?: string
  chainId: SupportedChainId
}): JSX.Element => {
  const shouldDisplayToken = useShouldDisplayTokenInBalances(token, chainId)
  const tokenMetadata = useTokenMetadata(token)
  const { parseTokensToCurrency } = useParseTokens()

  const totalBalances =
    Object.keys(outputs).length > 0 ? outputs : { [token]: amount }

  const value = displayUsdTotal(
    parseTokensToCurrency.summary(totalBalances, chainId),
  )

  if (!shouldDisplayToken) return <></>

  return (
    <Tooltip content={tooltip ?? ''} isDisabled={!tooltip} position="left">
      <div
        onClick={() => {
          if (!isActionable) return
          if (isRequestProcessing) return
          if (isDisabled) return
          onSelect(id)
        }}
        className={cn(
          'group flex w-full flex-col space-y-2.5 py-3 text-left text-xs transition',
          {
            'cursor-wait opacity-40': isRequestProcessing,
            'cursor-pointer md:hover:bg-gray-50 md:dark:hover:bg-white/5':
              isActionable,
            'cursor-not-allowed opacity-50': isDisabled,
          },
        )}
      >
        <div className={`flex w-full items-start justify-between`}>
          <div className={'flex items-start space-x-2.5'}>
            {isActionable && (
              <div className="flex pt-px">
                {isSelected ? (
                  <CheckIcon className="h-3.5 w-3.5 rounded-sm bg-black text-white dark:bg-white dark:text-black" />
                ) : (
                  <div className="h-3.5 w-3.5 rounded-sm border border-gray-400 transition group-hover:border-black dark:border-gray-500 group-hover:dark:border-white" />
                )}
              </div>
            )}
            {leftDisplay ? (
              leftDisplay(isSelected)
            ) : (
              <>
                <TokenLogo tokenMetadata={tokenMetadata} size={18} />
                <div className="-space-y-px">
                  <div className="flex items-center">
                    {displayBigNumber({
                      amount,
                      tokenDecimals: tokenMetadata?.decimals,
                    })}{' '}
                    {tokenMetadata?.symbol}
                  </div>
                  {subtext && (
                    <div className="text-[12px] text-gray-400 dark:text-gray-500">
                      {subtext}
                    </div>
                  )}
                </div>
              </>
            )}
          </div>
          <div
            className={cn(
              value === NO_PRICE && 'text-gray-500 dark:text-gray-400',
            )}
          >
            {value}
          </div>
        </div>
        {bottomDisplay && (
          <div className="pl-6">{bottomDisplay(isSelected)}</div>
        )}
      </div>
    </Tooltip>
  )
}

export default SelectableList
