import React, { useEffect, useState } from 'react'

import { PaperAirplaneIcon } from '@heroicons/react/20/solid'
import * as Checkbox from '@radix-ui/react-checkbox'
import { WalletIcon, SplitIcon, CheckIcon, MinusIcon } from 'lucide-react'
import { toast } from 'sonner'

import BalanceFilter from '~/components/BalanceFilter'
import DepositFundsModal from '~/components/DepositFundsModal'
import Message from '~/components/Message'
import TokenLogo from '~/components/TokenLogo'
import Tooltip from '~/components/Tooltip'
import LargeCurrencySmallCents from '~/components/contract-detail/LargeCurrencySmallCents'
import CustomSplitIcon from '~/components/custom-icons/CustomSplitIcon'
import Button from '~/components/ui/button'
import TransactionButton from '~/components/wallet/TransactionButton'
import { SupportedChainId } from '~/constants/chains'
import {
  DISTRIBUTOR_FEE_MAX_DECIMALS,
  MIN_TOKEN_BALANCE,
} from '~/constants/splits'
import { useAppSelector } from '~/hooks/redux'
import useParseTokens from '~/hooks/useParseTokens'
import { useMultiTokenMetadata } from '~/hooks/useTokens'
import { BALANCE_FILTER_UNPRICED, useBalanceFilters } from '~/hooks/utils'
import { selectWeb3ConnectedAddress } from '~/store/splitsSlice'
import { ITokenMetadata } from '~/store/tokensSlice'
import styles from '~/styles/components/contract-detail/BalanceCard.module.scss'
import { IBalance, IAddress, SplitType } from '~/types'
import { displayBigNumberShorthand, displayPercentage } from '~/utils/display'
import {
  SHOW_USD_VALUES,
  displayUsd,
  NO_PRICE,
  unpricedNote,
} from '~/utils/pricing'
import { SelectAllState, selectAllOf } from '~/utils/selectAll'
import { cn } from '~/utils/tailwind-utils'
import { shouldDisplayTokenInBalances } from '~/utils/tokens'

type BalanceBreakdownItem = {
  tokenMetadata: ITokenMetadata
  tokenAmount: bigint
  amountUSD: number
}
const scaleDownLargeNumber = (balance: number): number => {
  // Scale down 0.1 for every digit after the $100,000 place
  return Math.max(0.3, Math.min(1, 1 - (displayUsd(balance).length - 10) / 10))
}

const BalanceBreakdown = ({
  balances,
  isClickable = true,
  showTokenAmount = false,
  selectedTokens = [],
  onSelectItem = () => {},
  selectAll,
}: {
  balances: BalanceBreakdownItem[]
  isClickable?: boolean
  showTokenAmount?: boolean
  selectedTokens?: string[]
  onSelectItem?: (item: BalanceBreakdownItem) => void
  // The row that ticks all rows, where the list has rows to tick.
  selectAll?: { state: SelectAllState; onToggle: () => void }
}) => {
  return (
    <div className={styles['balance-breakdown']}>
      {selectAll && (
        <Checkbox.Root
          className={styles['balance-breakdown-item']}
          style={{ cursor: 'pointer' }}
          checked={
            selectAll.state === 'all'
              ? true
              : selectAll.state === 'some'
                ? 'indeterminate'
                : false
          }
          onCheckedChange={selectAll.onToggle}
        >
          <div className={styles['balance-breakdown-left']}>
            <span className={styles['balance-breakdown-currency']}>
              Select all
            </span>
          </div>
          <div className={styles['balance-breakdown-right']}>
            <div className={styles.checkbox}>
              <Checkbox.Indicator className={styles['checkbox-indicator']}>
                {selectAll.state === 'some' ? <MinusIcon /> : <CheckIcon />}
              </Checkbox.Indicator>
            </div>
          </div>
        </Checkbox.Root>
      )}
      {balances.length ? (
        balances.map((lineItem) => {
          const { tokenMetadata, amountUSD, tokenAmount } = lineItem
          return (
            <Checkbox.Root
              key={tokenMetadata.address}
              className={styles['balance-breakdown-item']}
              name={tokenMetadata.address}
              style={{ cursor: isClickable ? 'pointer' : 'default' }}
              checked={selectedTokens.includes(tokenMetadata.address)}
              onCheckedChange={() => {
                if (isClickable) {
                  onSelectItem(lineItem)
                }
              }}
            >
              <div className={styles['balance-breakdown-left']}>
                <TokenLogo tokenMetadata={tokenMetadata} size={22} />

                {showTokenAmount ? (
                  <>
                    <span className={styles['balance-breakdown-amount']}>
                      {displayBigNumberShorthand({
                        amount: tokenAmount,
                        tokenDecimals: tokenMetadata?.decimals,
                      })}
                    </span>
                    <span className={styles['balance-breakdown-currency']}>
                      {tokenMetadata?.symbol}
                    </span>
                  </>
                ) : (
                  <Tooltip
                    content={displayBigNumberShorthand({
                      amount: tokenAmount,
                      tokenDecimals: tokenMetadata?.decimals,
                    })}
                  >
                    <span className={styles['balance-breakdown-currency']}>
                      {tokenMetadata?.symbol}
                    </span>
                  </Tooltip>
                )}
              </div>
              <div className={styles['balance-breakdown-right']}>
                <div className={styles['balance-breakdown-usd']}>
                  {/* A token without a price has no value to show; without
                      dollar values the amount stands here. */}
                  {!SHOW_USD_VALUES ? (
                    displayBigNumberShorthand({
                      amount: tokenAmount,
                      tokenDecimals: tokenMetadata?.decimals,
                    })
                  ) : tokenMetadata?.price ? (
                    <LargeCurrencySmallCents amount={amountUSD} percent={60} />
                  ) : (
                    <span className="text-sm text-gray-500 dark:text-gray-400">
                      {NO_PRICE}
                    </span>
                  )}
                </div>
                {isClickable && (
                  <div className={styles.checkbox}>
                    <Checkbox.Indicator
                      className={styles['checkbox-indicator']}
                    >
                      <CheckIcon />
                    </Checkbox.Indicator>
                  </div>
                )}
              </div>
            </Checkbox.Root>
          )
        })
      ) : (
        <div
          className={cn(
            styles['balance-breakdown-item'],
            styles['balance-breakdown-empty'],
          )}
        >
          No ETH or ERC-20 Tokens
        </div>
      )}
    </div>
  )
}

const BalanceCard = ({
  balances,
  splitAddress,
  ownerAddress,
  distributionsPaused,
  distributorFee,
  chainId,
  onHoverCTAStart,
  onHoverCTAEnd,
  onCTAClick,
  selectedTokens = [], // maybe move these logic to redux
  setSelectedTokens = () => {},
  isEarnings = false,
  splitType,
  totalOwnership,
  distributeDisabledReason,
  controls,
}: {
  balances: IBalance
  splitAddress: IAddress
  ownerAddress: IAddress
  distributionsPaused: boolean
  distributorFee?: number
  chainId: SupportedChainId
  onHoverCTAStart?: () => void
  onHoverCTAEnd?: () => void
  onCTAClick?: (distributionTokens: string[]) => void
  selectedTokens?: string[] // maybe move these logic to redux
  setSelectedTokens?: (nextState: string[]) => void
  isEarnings?: boolean
  splitType: SplitType
  totalOwnership: number
  // Set where the split cannot be distributed from here at all.
  distributeDisabledReason?: string
  // Shown beside the filter of the balances.
  controls?: JSX.Element
}) => {
  const connectedAddress = useAppSelector(selectWeb3ConnectedAddress)
  const { selected, setSelected, showZero, showUnpriced } = useBalanceFilters()

  const isOwner = !!connectedAddress && connectedAddress === ownerAddress

  const { parseTokenToCurrency, hasPrice } = useParseTokens()
  const [isDepositFundsModalOpen, setIsDepositFundsModalOpen] =
    useState<boolean>(false)

  let totalBalanceUSD = 0
  const tokenMetadataArray = useMultiTokenMetadata(
    Object.keys(balances),
    chainId,
  )
  // Prices load async — don't render a stale $0 while waiting
  const pricesLoading = tokenMetadataArray.some(
    (t) => !t || t.price === undefined,
  )
  const computedBalances: BalanceBreakdownItem[] = []
  // Tokens without a price that are held but not listed.
  let hiddenUnpricedCount = 0
  tokenMetadataArray.forEach((tokenMetadata) => {
    const tokenAddress = tokenMetadata?.address
    if (tokenMetadata) {
      if (tokenAddress) {
        const tokenAmount = balances[tokenAddress]
        const amountUSD = parseTokenToCurrency(
          tokenAddress,
          tokenAmount,
          chainId,
        )
        const isPriced = hasPrice(tokenAddress, chainId)
        const isDisplayable = shouldDisplayTokenInBalances(
          tokenMetadata.address,
          chainId,
          tokenMetadata,
          // A token without a price has the value 0 whatever its amount, so
          // only a token that has a price is hidden for being worth nothing.
          SHOW_USD_VALUES && isPriced && !showZero,
          amountUSD,
        )
        // A token without a price is listed only when asked for.
        const isHiddenUnpriced =
          SHOW_USD_VALUES && isDisplayable && !isPriced && !showUnpriced
        if (isHiddenUnpriced && tokenAmount > MIN_TOKEN_BALANCE)
          hiddenUnpricedCount++
        if (isDisplayable && !isHiddenUnpriced) {
          totalBalanceUSD += amountUSD
          computedBalances.push({
            tokenMetadata,
            tokenAmount,
            amountUSD,
          })
        }
      }
    }
  })

  const filteredBalances = computedBalances
    .filter(({ tokenAmount }) => tokenAmount > MIN_TOKEN_BALANCE)
    .sort((a, b) => b.amountUSD - a.amountUSD)

  const pricedCount = filteredBalances.filter((b) => b.amountUSD > 0).length
  const unpricedCount =
    filteredBalances.length - pricedCount + hiddenUnpricedCount
  const unpriced = unpricedNote({
    value: 0,
    priced: pricedCount,
    unpriced: unpricedCount,
  })

  // "Select all" acts on the rows the card shows.
  const shownTokens: string[] = filteredBalances.map(
    ({ tokenMetadata }) => tokenMetadata.address,
  )
  const { isOffered: isSelectAllOffered, state: selectAllState } = selectAllOf(
    shownTokens.map((token) => ({
      isSelected: selectedTokens.includes(token),
      isSelectable: true,
    })),
  )

  // A tick on a row that a change of the filter hides is dropped: nothing
  // that is not shown is distributed. Not while the prices are loading,
  // when no row shows yet.
  const hiddenSelection = pricesLoading
    ? ''
    : selectedTokens.filter((token) => !shownTokens.includes(token)).join(',')
  useEffect(() => {
    if (hiddenSelection === '') return
    const hidden = hiddenSelection.split(',')
    setSelectedTokens(selectedTokens.filter((token) => !hidden.includes(token)))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hiddenSelection])

  const depositDisabled = !connectedAddress
  const handleDistribute = () => {
    if (onCTAClick && selectedTokens.length) {
      onCTAClick(selectedTokens)
    } else {
      toast.warning('No tokens selected.')
    }
  }

  const cannotDistributePausedSplit = !isOwner && distributionsPaused

  return (
    <div className={cn(styles['wrap'], { [styles['earnings']]: isEarnings })}>
      {isEarnings ? (
        <div className={styles['top']}>
          <div className={styles['label']}>
            <div
              className={styles['label-icon']}
              style={{ transform: 'rotate(90deg)' }}
            >
              <SplitIcon />
            </div>
            Total Distributions
          </div>
        </div>
      ) : (
        <div className={styles['top']}>
          <div className={styles['label']}>
            <div className={styles['label-icon']}>
              <WalletIcon />
            </div>
            Balance
          </div>
          {!isEarnings && (
            <Tooltip
              position="bottom"
              content={
                connectedAddress
                  ? 'Deposit funds'
                  : 'Connect wallet to deposit funds'
              }
            >
              <Button
                size="sm"
                suffix={<PaperAirplaneIcon />}
                variant="tertiary"
                isDisabled={depositDisabled}
                onClick={() => {
                  if (!depositDisabled) {
                    setIsDepositFundsModalOpen(true)
                  }
                }}
              >
                Deposit
              </Button>
            </Tooltip>
          )}
        </div>
      )}
      {SHOW_USD_VALUES && (
        <h1
          className={styles['balance']}
          style={{
            transform: `scale(${scaleDownLargeNumber(totalBalanceUSD)})`,
          }}
        >
          {pricesLoading ? (
            <div className="mx-auto h-10 w-32 animate-pulse rounded bg-black/5 dark:bg-white/5" />
          ) : (
            <LargeCurrencySmallCents amount={totalBalanceUSD} align="center" />
          )}
        </h1>
      )}
      {SHOW_USD_VALUES && !pricesLoading && unpricedCount > 0 && (
        <div className="text-center text-sm text-gray-500">
          {hiddenUnpricedCount > 0 ? (
            // The tokens the note counts are one click away.
            <button
              className="underline underline-offset-2 focus:outline-none"
              onClick={() =>
                setSelected([...selected, BALANCE_FILTER_UNPRICED])
              }
            >
              {unpriced}
            </button>
          ) : (
            unpriced
          )}
        </div>
      )}
      {!isEarnings && SHOW_USD_VALUES && (
        <div className="my-2 flex items-center justify-end gap-1 text-sm text-gray-500">
          {controls}
          <BalanceFilter />
        </div>
      )}
      <BalanceBreakdown
        balances={filteredBalances}
        isClickable={!isEarnings}
        selectAll={
          !isEarnings && isSelectAllOffered
            ? {
                state: selectAllState,
                onToggle: () =>
                  setSelectedTokens(
                    selectAllState === 'all'
                      ? selectedTokens.filter(
                          (token) => !shownTokens.includes(token),
                        )
                      : [...new Set([...selectedTokens, ...shownTokens])],
                  ),
              }
            : undefined
        }
        showTokenAmount
        selectedTokens={selectedTokens}
        onSelectItem={(checkedItem: BalanceBreakdownItem) => {
          setSelectedTokens(
            selectedTokens.includes(checkedItem.tokenMetadata.address)
              ? selectedTokens.filter(
                  (a) => a !== checkedItem.tokenMetadata.address,
                )
              : [...selectedTokens, checkedItem.tokenMetadata.address],
          )
        }}
      />
      <div className="flex flex-col gap-4">
        {!!distributorFee && (
          <Message className="text-xs">
            <>
              <strong>
                {displayPercentage(
                  distributorFee,
                  DISTRIBUTOR_FEE_MAX_DECIMALS,
                  totalOwnership,
                )}
              </strong>{' '}
              distribution bounty
            </>
          </Message>
        )}
        {!isEarnings && (
          <TransactionButton
            fullWidth
            chainId={chainId}
            isDisabled={
              !selectedTokens.length ||
              cannotDistributePausedSplit ||
              !!distributeDisabledReason
            }
            disabledReason={
              distributeDisabledReason ??
              (cannotDistributePausedSplit
                ? 'Split distributions are paused'
                : 'No tokens selected')
            }
            onMouseOver={() => {
              if (selectedTokens.length && onHoverCTAStart) {
                onHoverCTAStart()
              }
            }}
            onMouseOut={onHoverCTAEnd}
            onClick={handleDistribute}
          >
            <div className="flex w-full flex-row items-center justify-between">
              <div>
                {connectedAddress
                  ? 'Distribute Balance' +
                    (selectedTokens.length === 1 ? '' : 's')
                  : 'Connect Wallet'}
              </div>
              <CustomSplitIcon />
            </div>
          </TransactionButton>
        )}
      </div>
      {isDepositFundsModalOpen && (
        <DepositFundsModal
          id={splitAddress}
          setIsFormOpen={setIsDepositFundsModalOpen}
          type={splitType}
        />
      )}
    </div>
  )
}
export default BalanceCard
