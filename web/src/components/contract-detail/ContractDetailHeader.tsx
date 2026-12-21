import React from 'react'

import ChainLogo from '~/components/ChainLogo'
import CopyableAddress from '~/components/CopyableAddress'
import SplitsToggle from '~/components/SplitsToggle'
import SponsorBadge from '~/components/account-detail/SponsorBadge'
import LargeCurrencySmallCents from '~/components/contract-detail/LargeCurrencySmallCents'
import { useDisplayName } from '~/hooks/useENS'
import useParseTokens from '~/hooks/useParseTokens'
import { useMultiTokenMetadata } from '~/hooks/useTokens'
import styles from '~/styles/components/contract-detail/ContractDetailHeader.module.scss'
import { ISplit } from '~/types'
import { isMobileDevice } from '~/utils/devices'
import { SHOW_USD_VALUES, displayUsdTotal, unpricedNote } from '~/utils/pricing'
import { isSplitSponsor } from '~/utils/splits'
import { cn } from '~/utils/tailwind-utils'
const ContractDetailHeader = ({
  split,
  isShowingTotalDistributions,
  toggleShowingTotalDistributions,
}: {
  split: ISplit
  isShowingTotalDistributions: boolean
  toggleShowingTotalDistributions: () => void
}) => {
  const { distributions } = split
  const isMobile = isMobileDevice()
  const { parseTokensToCurrency } = useParseTokens()

  const distributionTokenMetadata = useMultiTokenMetadata(
    Object.keys(split.distributions),
    split.chainId,
  )
  const distributionPricesLoading = distributionTokenMetadata.some(
    (t) => !t || t.price === undefined,
  )
  const totalDistributed = parseTokensToCurrency(
    split.distributions,
    split.chainId,
  )

  // The sum where tokens have a price, with a note about those that have
  // none; the number of tokens where none has.
  const distributedSummary = parseTokensToCurrency.summary(
    split.distributions,
    split.chainId,
  )
  const totalDistributedDisplay =
    distributedSummary.priced === 0 ? (
      <span>{displayUsdTotal(distributedSummary) || '0 tokens'}</span>
    ) : (
      <>
        <LargeCurrencySmallCents amount={totalDistributed} />
        {distributedSummary.unpriced > 0 && (
          <div className="text-xs font-normal text-gray-500">
            {unpricedNote(distributedSummary)}
          </div>
        )}
      </>
    )

  const hasDistributions = Object.keys(distributions).length

  const displayName = useDisplayName(split.address, split.chainId)

  const sponsorshipBadge = isSplitSponsor(split) ? (
    <SponsorBadge split={split} />
  ) : undefined
  return (
    <div className={styles.wrap}>
      <div className={styles['contract-header']}>
        <div className={styles['contract-title-wrap']}>
          <div className="mb-2 inline-block">{sponsorshipBadge}</div>
          <h1 className={cn(styles['contract-title'])}>{displayName}</h1>
        </div>
        <div className={styles['contract-header-left']}>
          <div className={styles['contract-metadata']}>
            <div className={styles['contract-metadata-item']}>
              <div className={cn('text-s', styles.subtext)}>Network</div>
              <div className={cn(styles.text, 'flex flex-row gap-2')}>
                <ChainLogo
                  chainId={split.chainId}
                  withLabel
                  textColor="black"
                />
              </div>
            </div>
            <div className={styles['contract-metadata-item']}>
              <div className={cn('text-s', styles.subtext)}>Address</div>
              <div className={styles.text}>
                <CopyableAddress
                  address={split.address}
                  chainId={split.chainId}
                />
              </div>
            </div>
          </div>
        </div>
        <div
          className={cn(styles['contract-header-right'], {
            [styles['selected']]: isShowingTotalDistributions,
          })}
        >
          {hasDistributions && !isMobile ? (
            <button onClick={toggleShowingTotalDistributions}>
              {SHOW_USD_VALUES && (
                <>
                  <div className={styles.label}>Total Distributed</div>
                  <div className={cn(styles.amount)}>
                    {distributionPricesLoading ? (
                      <div className="ml-auto h-8 w-28 animate-pulse rounded bg-black/5 dark:bg-white/5" />
                    ) : (
                      totalDistributedDisplay
                    )}
                  </div>
                </>
              )}
              <div className={styles['button-text']}>
                View Breakdown
                <SplitsToggle
                  isEnabled={isShowingTotalDistributions}
                  setValue={() => {}}
                  wrapperComponent={'div'}
                />
              </div>
            </button>
          ) : !SHOW_USD_VALUES ? null : (
            <div>
              <div className={styles.label}>Total Distributed</div>
              <div className={cn(styles.amount)}>
                {distributionPricesLoading ? (
                  <div className="ml-auto h-8 w-28 animate-pulse rounded bg-black/5 dark:bg-white/5" />
                ) : (
                  totalDistributedDisplay
                )}
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}

export default ContractDetailHeader
