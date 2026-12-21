import React, { useState } from 'react'

import { sumBy } from 'lodash'

import FlatChart, {
  FlatChartData,
} from '~/components/contract-detail/FlatChart'
import RecipientCard from '~/components/contract-detail/RecipientCard'
import SankeyLoadingSpinner from '~/components/contract-detail/SplitDetailView/SankeyLoadingSpinner'
import {
  RESIDUAL_BUCKET_LABEL,
  SplitRecipient,
} from '~/components/contract-detail/SplitDetailView/SankeyRecipients'
import ViewMoreButton from '~/components/contract-detail/ViewMoreButton'
import { SupportedChainId } from '~/constants/chains'
import styles from '~/styles/components/contract-detail/SplitDetailView.module.scss'

const RECIPIENT_CUTOFF_BEFORE_DROPDOWN = 12

const SimpleRecipientsView = ({
  chainId,
  recipients,
  activeRecipients,
  showUSDAmount = false,
}: {
  chainId: SupportedChainId
  recipients: SplitRecipient[]
  activeRecipients: SplitRecipient[]
  showUSDAmount: boolean
}) => {
  const totalOwnership = sumBy(recipients, 'ownership')

  const [isShowingAllRecipients, setIsShowingAllRecipients] = useState(false)
  const toggleIsShowingAllRecipients = () => {
    setIsShowingAllRecipients(!isShowingAllRecipients)
  }
  const primaryRecipients = recipients.slice(
    0,
    RECIPIENT_CUTOFF_BEFORE_DROPDOWN,
  )
  const belowDropdownRecipients = recipients.slice(
    RECIPIENT_CUTOFF_BEFORE_DROPDOWN,
  )

  return activeRecipients.length === 0 ? (
    <SankeyLoadingSpinner />
  ) : (
    <div className={styles['non-sankey-recipients-wrap']}>
      <div className="mb-1 mt-px h-4">
        <FlatChart
          ownershipData={activeRecipients.map(
            ({ address, ownership }): FlatChartData => ({
              label: `${address}`,
              value: ownership,
            }),
          )}
          totalOwnership={totalOwnership}
        />
      </div>
      <div
        className="mb-2 flex justify-end text-xs"
        style={{ color: `var(--gray-text)` }}
      >
        {recipients.length} Recipients
      </div>

      <div className={styles['contract-recipients-wrap']}>
        {primaryRecipients.map((recipient) => {
          const { address, ownership, resultUSD, isController, label } =
            recipient

          return (
            <RecipientCard
              key={address}
              address={address}
              chainId={chainId}
              ownership={ownership * (1e6 / totalOwnership)}
              resultUSD={resultUSD}
              isController={isController}
              showAmount={showUSDAmount}
              showPercentageLine
              isOtherRecipient={label === RESIDUAL_BUCKET_LABEL}
            >
              {label}
            </RecipientCard>
          )
        })}
      </div>
      <div>
        {!!belowDropdownRecipients.length && (
          <ViewMoreButton
            onClick={() => {
              toggleIsShowingAllRecipients()
            }}
            isExpanded={isShowingAllRecipients}
          >
            <>View All Recipients ({belowDropdownRecipients.length} more)</>
          </ViewMoreButton>
        )}
        {isShowingAllRecipients && (
          <div className={styles['non-sankey-recipients']}>
            {belowDropdownRecipients.map(
              ({ address, ownership, resultUSD, isController }) => {
                return (
                  <RecipientCard
                    key={address}
                    address={address}
                    chainId={chainId}
                    ownership={ownership}
                    resultUSD={resultUSD}
                    isController={isController}
                    showAmount={showUSDAmount}
                    showPercentageLine
                  />
                )
              },
            )}
          </div>
        )}
      </div>
    </div>
  )
}

export default SimpleRecipientsView
