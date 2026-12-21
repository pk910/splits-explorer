import React, { useState } from 'react'

import _ from 'lodash'

import RecipientCard from '~/components/contract-detail/RecipientCard'
import SankeyChart from '~/components/contract-detail/SankeyChart'
import SankeyLoadingSpinner from '~/components/contract-detail/SplitDetailView/SankeyLoadingSpinner'
import SimpleRecipientsView from '~/components/contract-detail/SplitDetailView/SimpleRecipientsView'
import ViewMoreButton from '~/components/contract-detail/ViewMoreButton'
import { SupportedChainId } from '~/constants/chains'
import useParseTokens from '~/hooks/useParseTokens'
import styles from '~/styles/components/contract-detail/SplitDetailView.module.scss'
import { ISplit, IRecipient, IAddress, IAccountType, IBalance } from '~/types'
import { cn } from '~/utils/tailwind-utils'

export const RESIDUAL_BUCKET_LABEL = 'Other recipients'

const calculateSankeyNodeHeight = (
  numRecipients: number,
  ownership: number,
  recipients: SplitRecipient[],
) => {
  const totalOwnership = _.sumBy(recipients, 'ownership')
  const padding = Math.max(10, 160 - numRecipients * 20)
  const paddingPercent = padding / 500
  const actualHeight = 1 - paddingPercent * (numRecipients - 1)
  const shareOfHeight = (actualHeight * ownership * 100) / totalOwnership
  return shareOfHeight
}

export const seperateImportantRecipients = (
  recipients: SplitRecipient[],
): {
  sortedRecipients: SplitRecipient[]
  primaryRecipients: SplitRecipient[]
  otherRecipients: SplitRecipient[]
  otherRecipientOwnership: number
} => {
  const minimumSankeyRecipients = 3
  const maximumSankeyRecipients = 6

  // Automatically hide in a dropdown any recipient with less than 0.1%
  const sankeyOwnershipThresholdPercent = 0.1

  const sortedRecipients = _.orderBy(recipients, ['ownership'], ['desc'])

  /* Although the cutoff is 6, in the case where there is 7, 
  there would be a dropdown with only a single recipient, which 
  looks dumb. Therefore if there are 7 recipients we adjust the 
  cutoff to allow one additional recipient.*/
  const cutoff =
    sortedRecipients.length === maximumSankeyRecipients + 1
      ? 7
      : maximumSankeyRecipients

  const sortedRecipientsBeforeCutoff = sortedRecipients.slice(0, cutoff)
  const sortedRecipientsAfterCutoff = sortedRecipients.slice(cutoff)

  const primaryRecipients =
    sortedRecipientsBeforeCutoff.length > minimumSankeyRecipients
      ? sortedRecipientsBeforeCutoff.filter(
          ({ ownership }) =>
            ownership >= sankeyOwnershipThresholdPercent * 10000,
        )
      : sortedRecipientsBeforeCutoff

  const otherRecipients =
    sortedRecipients.length > minimumSankeyRecipients
      ? [
          ...sortedRecipientsBeforeCutoff.filter(
            ({ ownership }) =>
              ownership < sankeyOwnershipThresholdPercent * 10000,
          ),
          ...sortedRecipientsAfterCutoff,
        ]
      : []
  const otherRecipientOwnership = otherRecipients.reduce(
    (acc, n) => acc + n.ownership,
    0,
  )
  return {
    sortedRecipients,
    primaryRecipients,
    otherRecipients,
    otherRecipientOwnership,
  }
}
export const getSankeyContainerHeight = (numRecipients: number): number => {
  return Math.max(28, (2 + numRecipients) * 4)
}

type Recipientish = {
  address?: IAddress
  ownership: number
  label?: string
}
export type SplitRecipient = {
  address?: IAddress
  ownership: number
  label?: string
  resultUSD?: number
  isController?: boolean
}

const calculatePercentageOfDistribution = (
  parseTokensToCurrency: (arg0: IBalance, chainId: SupportedChainId) => number,
  split: ISplit,
  accounts: IAccountType[],
) => {
  const totalDistributed = parseTokensToCurrency(
    split.distributions,
    split.chainId,
  )
  const distributionRecipients: Recipientish[] = []
  let totalDistributedToCurrentRecipients = 0

  accounts.forEach((account) => {
    if (account) {
      const { address, contractEarnings } = account
      //Todo: check if contract earnings the distributions, or inclusive of balance
      if (split.address in contractEarnings) {
        const normalizedAmount = parseTokensToCurrency(
          contractEarnings[split.address],
          split.chainId,
        )
        distributionRecipients.push({
          address,
          ownership: Math.trunc(
            (1_000_000 * normalizedAmount) / totalDistributed,
          ),
        })
        totalDistributedToCurrentRecipients += normalizedAmount
      } else {
        distributionRecipients.push({
          address,
          ownership: 0,
        })
      }
    }
  })
  const discrepancy = totalDistributed - totalDistributedToCurrentRecipients
  const discrepancyAllowanceUSD = 1

  if (discrepancy > discrepancyAllowanceUSD) {
    distributionRecipients.push({
      label: RESIDUAL_BUCKET_LABEL,
      ownership: Math.trunc((1_000_000 * discrepancy) / totalDistributed),
    })
  }

  return {
    distributionRecipients,
    discrepancy,
  }
}

/*
  Here's the situation: We always have a total amount, but we either have
  individual ownership amounts, and need to calculate USD share, or we
  have resulting USD, and have to calculate ownership amount (in order
  to visualize)
*/
const SankeyRecipients = ({
  split,
  isPlayingAnimation = false,
  // eslint-disable-next-line
  viewingAsAddress,
  isShowingTotalDistributions = false,
  recipientAccounts = [],
  totalBalance = 0,
  disableSankeyChart = false,
}: {
  split: ISplit
  isPlayingAnimation?: boolean
  viewingAsAddress?: IAddress
  isShowingTotalDistributions?: boolean
  recipientAccounts?: IAccountType[]
  totalBalance?: number
  disableSankeyChart?: boolean
}) => {
  const { parseTokensToCurrency } = useParseTokens()

  const { distributionRecipients, discrepancy } =
    calculatePercentageOfDistribution(
      parseTokensToCurrency,
      split,
      recipientAccounts,
    )

  const recipients: IRecipient[] | Recipientish[] = isShowingTotalDistributions
    ? distributionRecipients
    : split.recipients

  const activeRecipients: SplitRecipient[] = []
  const sortedRecipients: SplitRecipient[] = (
    _.orderBy(recipients, ['ownership'], ['desc']) as
      IRecipient[] | Recipientish[]
  ).map((recipient) => {
    const { address, ownership } = recipient
    const label = (recipient as SplitRecipient).label ?? ''
    const recipientAccount = recipientAccounts.find(
      (r) => r?.address === address,
    )
    const totalEarnings =
      label === RESIDUAL_BUCKET_LABEL
        ? discrepancy
        : parseTokensToCurrency(
            recipientAccount?.contractEarnings[split.address] ?? {},
            split.chainId,
          )

    const shareOfBalance = (ownership * totalBalance) / 1000000
    const ret = {
      address,
      ownership,
      label,
      resultUSD: isShowingTotalDistributions ? totalEarnings : shareOfBalance,
      isController: split.controller === address,
    }
    if (!label) {
      activeRecipients.push(ret)
    }
    return ret
  })
  if (disableSankeyChart) {
    return (
      <SimpleRecipientsView
        chainId={split.chainId}
        recipients={sortedRecipients}
        activeRecipients={activeRecipients}
        showUSDAmount={isShowingTotalDistributions || isPlayingAnimation}
      />
    )
  }
  return (
    <SankeyRecipientsView
      chainId={split.chainId}
      recipients={sortedRecipients}
      activeRecipients={activeRecipients}
      showUSDAmount={isShowingTotalDistributions || isPlayingAnimation}
    />
  )
}

const SankeyRecipientsView = ({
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
  const totalOwnership = _.sumBy(recipients, 'ownership')
  const [isShowingAllRecipients, setIsShowingAllRecipients] = useState(false)
  const toggleIsShowingAllRecipients = () => {
    setIsShowingAllRecipients(!isShowingAllRecipients)
  }

  const { primaryRecipients, otherRecipients, otherRecipientOwnership } =
    seperateImportantRecipients(recipients)

  // if there is a dropdown, we add one to the sankey diagram.
  const visualRecipients = otherRecipients.length
    ? primaryRecipients.length + 1
    : primaryRecipients.length
  const otherShareOfHeight = calculateSankeyNodeHeight(
    visualRecipients,
    otherRecipientOwnership,
    recipients,
  )

  return activeRecipients.length === 0 ? (
    <SankeyLoadingSpinner />
  ) : (
    <>
      <div className={styles['sankey-recipients-wrap']}>
        <div
          className={styles['sankey-diagram']}
          style={{
            height: `${getSankeyContainerHeight(primaryRecipients.length)}rem `,
          }}
        >
          <SankeyChart
            recipients={primaryRecipients}
            animate={showUSDAmount}
            otherRecipients={otherRecipients}
          />
        </div>
        <div>
          <div
            className={styles['contract-recipients-wrap']}
            style={{
              height: `${getSankeyContainerHeight(
                primaryRecipients.length,
              )}rem `,
            }}
          >
            {primaryRecipients.map((recipient) => {
              const { address, ownership, resultUSD, isController, label } =
                recipient
              const shareOfHeight = calculateSankeyNodeHeight(
                visualRecipients,
                ownership,
                recipients,
              )

              return (
                <div
                  key={address}
                  className={styles['recipient-card-share-placement']}
                  style={{
                    flex: `0 0 ${shareOfHeight}%`,
                    height: `${shareOfHeight}%`,
                  }}
                >
                  <RecipientCard
                    key={address}
                    address={address}
                    chainId={chainId}
                    ownership={ownership * (1e6 / totalOwnership)}
                    resultUSD={resultUSD}
                    isController={isController}
                    showAmount={showUSDAmount}
                    isOtherRecipient={label === RESIDUAL_BUCKET_LABEL}
                  >
                    {label}
                  </RecipientCard>
                </div>
              )
            })}
            {!!otherRecipients.length && (
              <>
                <div
                  style={{
                    flex: `0 0 ${otherShareOfHeight}%`,
                    height: `${otherShareOfHeight}%`,
                  }}
                  className={cn(
                    styles['other-recipients-card'],
                    styles['recipient-card-share-placement'],
                  )}
                >
                  <RecipientCard
                    chainId={chainId}
                    ownership={otherRecipientOwnership * (1e6 / totalOwnership)}
                    resultUSD={_.sumBy(otherRecipients, 'resultUSD')}
                    showAmount={showUSDAmount}
                  >
                    <strong>
                      {otherRecipients.length} Other Recipient
                      {otherRecipients.length !== 1 && 's'}
                    </strong>
                  </RecipientCard>
                </div>
              </>
            )}
          </div>
          <div>
            {!!otherRecipients.length && (
              <ViewMoreButton
                onClick={() => {
                  toggleIsShowingAllRecipients()
                }}
                isExpanded={isShowingAllRecipients}
              >
                View Other Recipients
              </ViewMoreButton>
            )}
            {isShowingAllRecipients && (
              <div className={styles['non-sankey-recipients']}>
                {otherRecipients.map((recipient) => {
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
                    >
                      {label}
                    </RecipientCard>
                  )
                })}
              </div>
            )}
          </div>
        </div>
      </div>
      <div className={styles['sankey-recipients-mobile-fallback']}>
        <SimpleRecipientsView
          chainId={chainId}
          recipients={recipients}
          activeRecipients={activeRecipients}
          showUSDAmount={showUSDAmount}
        />
      </div>
    </>
  )
}

export default SankeyRecipients
